# Traefik

Traefik's `ForwardAuth` middleware asks the gate about every request and returns the gate's answer to the visitor when
it is not a 2xx. Tested with Traefik 3.8 (the project's end-to-end walk runs against a real Traefik). The compose
project in `deploy/traefik/` is the complete example: Traefik with the file provider only (the Docker socket is not mounted
into the internet-facing proxy), Let's Encrypt over the HTTP challenge, the API router on its own host and a protected `whoami`
service on a network the gate is not on.

## The middlewares

`deploy/traefik/dynamic/knockknockie.yml` (routers and services are in the same file; see below):

```yaml
http:
  middlewares:
    kk-secret:
      headers:
        customRequestHeaders:
          X-KK-Proxy-Secret: '{{ env "KK_PROXY_SECRET" }}'

    kk-gate:
      forwardAuth:
        address: "http://knockknockie:8080/verify"
        trustForwardHeader: false
        authRequestHeaders:
          - Cookie
          - User-Agent
          - Accept
          - Sec-Fetch-Mode
          - Sec-Fetch-Dest
          - X-KK-Proxy-Secret
          - X-KK-Pass

    kk-strip:
      headers:
        customRequestHeaders:
          X-KK-Proxy-Secret: ""
          X-KK-Pass: ""

    # For the web console only: it checks the proxy secret itself, so only the signed pass is removed.
    kk-console-strip:
      headers:
        customRequestHeaders:
          X-KK-Pass: ""
```

A protected router uses all three, **in this order**:

```yaml
middlewares: [kk-secret, kk-gate, kk-strip]
```

Why it looks like this:

- **ForwardAuth cannot add a header to the question it sends**, so the shared secret is first put on the incoming request
  by the `kk-secret` middleware (replacing whatever a visitor sent) and then passed to the gate because
  `X-KK-Proxy-Secret` is in `authRequestHeaders`. The file is a Go template: `{{ env "KK_PROXY_SECRET" }}` is replaced when
  Traefik reads it, so the Traefik container needs `KK_PROXY_SECRET` in its environment (the compose file sets it).
- **`authRequestHeaders` is an allow-list.** Traefik sends the gate only these request headers, plus the `X-Forwarded-*`
  headers it writes itself. A visitor's `X-KK-Ip`, `X-KK-Host`, `X-KK-Country` and the like cannot reach the gate.
- **`trustForwardHeader: false`**: Traefik discards `X-Forwarded-*` that arrive from the visitor and writes its own, so
  the method, host, URI and client address the gate sees are Traefik's.
- **`kk-strip` runs after the gate has let the request through** and removes the proxy secret and the signed pass, so the
  protected application never sees them (an application that knew the secret could ask the gate questions itself). An empty value
  removes a header. The end-to-end walk checks that the application receives neither header, and fails if `kk-strip` is left out.
- **The console router** ([../console.md](../console.md)) uses `kk-secret, kk-gate, kk-console-strip`: it is behind the gate like any protected site, but the console
  listener checks `X-KK-Proxy-Secret` itself, so unlike an application it must still receive it; `kk-console-strip` removes only the signed pass. Traefik adds
  `X-Forwarded-Proto` and `X-Forwarded-For`, which the console needs. The flush interval keeps its event stream flowing.
- Traefik appends the peer address to `X-Forwarded-For`; the gate takes the entry `client_ip_hops` (default `1`) from the
  right, which is the address Traefik saw. Both the gate and the API example read `X-Forwarded-For`.
- The gate's answers are returned to the visitor as they are. Redirects are absolute URLs (the gate builds them from
  `X-Forwarded-Proto` and the host), because Traefik would otherwise resolve a relative `Location` against the gate's
  private address. If TLS ends before Traefik and `X-Forwarded-Proto` is not trusted, set `public_scheme: https`.

## Routers and services

The example defines them in the same dynamic file (`providers.file.directory` in `traefik.yml`), using `{{ env "KK_COOKIE_DOMAIN" }}`
from the Traefik container's environment:

```yaml
http:
  routers:
    # The app API on its own host: no gate, its requests are signed.
    kk-api:
      rule: 'Host(`knock.{{ env "KK_COOKIE_DOMAIN" }}`)'
      entryPoints: [websecure]
      tls:
        certResolver: le
      service: kk-api

    # The web console, behind the gate like any protected site. It checks the proxy secret itself, so it gets it (kk-secret)
    # and only loses the signed pass (kk-console-strip: the normal kk-strip would also remove the secret).
    kk-console:
      rule: 'Host(`console.{{ env "KK_COOKIE_DOMAIN" }}`)'
      entryPoints: [websecure]
      tls:
        certResolver: le
      middlewares: [kk-secret, kk-gate, kk-console-strip]
      service: kk-console

    # A protected site. Copy the router and the service for every site behind the gate.
    app:
      rule: 'Host(`app.{{ env "KK_COOKIE_DOMAIN" }}`)'
      entryPoints: [websecure]
      tls:
        certResolver: le
      middlewares: [kk-secret, kk-gate, kk-strip]
      service: app

  services:
    kk-api:
      loadBalancer:
        servers:
          - url: "http://knockknockie:8081"
        responseForwarding:
          flushInterval: "1ms" # server-sent events
    kk-console:
      loadBalancer:
        servers:
          - url: "http://knockknockie:8082"
        responseForwarding:
          flushInterval: "1ms" # server-sent events
    app:
      loadBalancer:
        servers:
          - url: "http://whoami:80"
```

The API router has **no** gate middleware, and its short flush interval keeps the event stream flowing. Docker labels work too
(`traefik.http.routers.app.middlewares: kk-secret@file,kk-gate@file,kk-strip@file`), but they need the Docker socket in the proxy, which
the example avoids (anyone who controls Traefik can read the socket).

**Networks.** The compose file puts the gate on `gate` (shared with Traefik only) and the protected apps on `apps` (also shared with
Traefik only). A compromised application cannot reach the gate or the API.

## Notes

- Set your e-mail in `deploy/traefik/traefik.yml` before the first start, or Let's Encrypt registration fails.
- The image is pinned by tag and digest in the compose file; update it on purpose.
- Behind another proxy or a CDN: set `entryPoints.websecure.forwardedHeaders.trustedIPs` to the address range of the proxy in
  front, so that Traefik keeps its `X-Forwarded-For`, and set `client_ip_hops` to `2` (and `api_client_ip_hops` for the API); read
  [../security.md](../security.md) on caching and on trusting the address. This chain was not tested.
- Keep `proxy_secret` set: Traefik's secret header is the only thing that distinguishes the proxy from anyone else who can reach
  port 8080 (the container image listens on all interfaces, so the server refuses to start without it).
