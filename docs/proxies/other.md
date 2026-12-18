# Any other proxy: the contract

Caddy, Traefik and nginx have tested examples ([caddy.md](caddy.md), [traefik.md](traefik.md), [nginx.md](nginx.md)). Any
proxy that can ask an HTTP service whether a request may pass can use KnockKnockie, if it keeps to the contract below. This
page is that contract, with the reasons, so you can check a setup you build for HAProxy, Apache, Envoy, a Kubernetes ingress
or anything else. Those were not tested by the project.

## The three listeners

| Listener | Default | Exposed to | Endpoints |
|---|---|---|---|
| Gate (`listen`) | `127.0.0.1:8080` | the proxy only | `/verify` (any method is accepted), `GET /verify/status`, `/page` (any method), `GET /healthz` |
| App API (`api_listen`) | `127.0.0.1:8081` | the internet, through a host of its own | `/v1/*` for Knockie, and `/api/v1/*` for [integrations](../api.md) |
| Console (`admin_listen`) | `127.0.0.1:8082` | you, through a host of its own, **behind the gate** | the web UI and the admin API ([../console.md](../console.md)) |

Everything else on the gate listener is an empty `404`. The gate listener is not for visitors and never should be reachable by
them. It listens on the loopback address by default. If you bind it to anything reachable beyond the machine the server refuses to
start without `proxy_secret` (unless `allow_open_gate` says the network itself is trusted). Put it on a private network, and set `proxy_secret`.

## What the proxy sends to the gate

**The secret.** Every request to the gate carries `X-KK-Proxy-Secret: <proxy_secret>` (compared in constant time). Without it, or
with a wrong value, the gate answers `404` and does nothing. `/healthz` is the only path that does not need it. The proxy must
set the header itself, replacing anything a visitor sent.

**The original request.** The gate learns what the visitor asked for from headers, in these families:

| Fact | Explicit | Caddy / Traefik style | nginx style |
|---|---|---|---|
| method | `X-KK-Method` | `X-Forwarded-Method` | `X-Original-Method` |
| host | `X-KK-Host` | `X-Forwarded-Host` | host part of `X-Original-URL` |
| URI (path and query) | `X-KK-Uri` | `X-Forwarded-Uri` | path part of `X-Original-URL` |

Send one family, completely. The method defaults to the method of the question itself, the URI to `/`. A host must be
present, otherwise the request is refused.

**If two families are present and disagree, the gate refuses the request** (and logs `gate_bad_request`). This is deliberate: a
header your proxy does not overwrite is controlled by the visitor, and a visitor who could pick the host or URI could talk the
gate into approving something else. So: for every header in the table above that your proxy does *not* set, make sure it is
removed from what reaches the gate. The Traefik example does it with an allow-list of request headers, the nginx example by
clearing them.

**The visitor's address.** Exactly one header is trusted for it, `client_ip_header` (default `X-Forwarded-For`). If the header
holds a comma-separated list, the gate takes the `client_ip_hops`-th entry from the right (`1`: the last entry, which is the one
your nearest proxy appended). Counting from the right is what makes it spoof-resistant: a visitor can only add entries on the
left. Set `client_ip_hops` to the number of proxies of yours in front of the gate that append an address. If the proxy replaces
the header with a single address (nginx: `X-Forwarded-For $remote_addr`), the default `1` is right. The explicit `X-KK-Ip` is
ignored unless you set `client_ip_header: X-KK-Ip`. An unreadable or missing address becomes `unknown`.

**The country** (optional, shown on your phone): by default none is recorded. If you set `country_header` to a header your proxy
or CDN fills in (`CF-IPCountry`, `X-KK-Country`), the gate records its value (a short code such as `PL`). Name only a header the
visitor cannot send, and make sure your proxy removes any visitor-supplied value of the others. The country is shown to you
and is never used for a decision.

**What else the gate reads from the visitor's request**, so these must be passed through to it: `Cookie` (the session and
the ticket), `User-Agent` (shown to you as "Safari, iPhone"), `Accept` and `Sec-Fetch-Mode` / `Sec-Fetch-Dest` (to tell a page
navigation from an API call), and the pass header (default `X-KK-Pass`, see [../own-clients.md](../own-clients.md)). A request
gets the landing page when it is a `GET` and `Sec-Fetch-Dest` is `document`, or `Sec-Fetch-Dest` is `empty` or absent and either `Sec-Fetch-Mode` is `navigate` or `Accept` contains `text/html`
(this covers a service worker that re-fetches a navigation, and browsers without Fetch Metadata). Any other `Sec-Fetch-Dest` (image, script, style, worker, manifest, iframe, frame, embed, object) never gets a page (the pages forbid framing),
and a request that is not a `GET` never does. Every other refusal is a short text body (`Forbidden`, with `Content-Type: text/plain; charset=utf-8` and `X-Content-Type-Options: nosniff`, never a `Content-Disposition`).

The gate never reads a body.

## What the gate answers

| Answer | Meaning | What the proxy must do |
|---|---|---|
| `200` | let the request through | continue to the application |
| `403` (`refusal_status`) with `X-W: 1` (`marker_header`) and `Cache-Control: no-store`, no body | refused | return it to the visitor |
| `403` with an HTML body, `Content-Security-Policy`, maybe `Set-Cookie: __Host-wt=...` | the landing or waiting page | return it to the visitor unchanged, with headers |
| `303` with `Location` (absolute URL), maybe `Set-Cookie` | after a press, or the browser collecting its approval | return it to the visitor unchanged, with headers |
| `404` | wrong or missing secret, unknown path | this is a configuration error; do not pass the request on |

The proxy must treat **every non-2xx answer as a refusal and never let the request through**, and must return the status, the
body and at least `Location`, `Set-Cookie`, `Content-Type` and `Content-Security-Policy` of the answer to the visitor (that is
what Caddy's `forward_auth` and Traefik's `ForwardAuth` do). Cookies are set only by the gate; the proxy must not strip them.
The refusal status is never `401`, see [../security.md](../security.md).

**The host is the proxy's word.** The gate decides on the host the proxy reports. If your proxy can route a request to the
protected application on a host that differs from the one it told the gate (a default or wildcard server, a request line that
disagrees with the `Host` header: nginx needs `$host` for that reason), the request is judged as the wrong host. Make the host
you report the host you route on.

Redirects are absolute (`https://app.example.com/path`) whenever the proxy told the gate the scheme and host, because some
proxies resolve a relative `Location` against the gate's own address. The scheme comes from `public_scheme` (default `auto`:
from `X-Forwarded-Proto`, or from `X-Original-URL`). If neither is sent, and `public_scheme` is `auto`, the redirects are
relative.

## When the proxy cannot return the gate's answer to the visitor

Some proxies can only use the status of the auth call (nginx's `auth_request` is the example). For them:

1. Ask `GET /verify/status` (a path of its own; a `mode` query parameter on `/verify` does nothing). The answer is only `200` or `403` (always `403`, even if `refusal_status` is something else), and the call has no side effects (nothing is created,
   consumed or counted).
2. When the answer is `403`, send the *original* request, with the same description headers, to `/page` (any method). It renders the
   pages and handles everything `/verify` would have done, and its answers are meant for the visitor.
3. Route the reserved path prefix (default `/_w/`, option `reserved_prefix`) to `/page` as well: the landing page's button
   posts there (`POST <prefix><token>?r=<path>`). Your route must match the gate's setting.

`/page` applies the same rules: a request the rules let through (an excluded host, a valid session) is answered with a `303` back
to the page.

## The API host

Route a host of its own (`public_url`) to the API listener, without the gate in front of it. Requirements:

- do not buffer responses of `GET /v1/events` (server-sent events; a comment line is sent every 25 seconds), and allow long
  reads;
- a request body limit of 64 KiB is enough;
- replace `X-Forwarded-For` with the connecting address, and set `api_client_ip_header: X-Forwarded-For`; otherwise the API
  sees only the proxy's address and every phone shares one rate-limit bucket. `api_client_ip_hops` (default `1`) is the
  API's own count from the right, separate from `client_ip_hops` of the gate. Bind `api_listen` so that only the proxy can
  reach it: with the header set and the API reachable by others, they could choose their own address;
- no CORS headers are needed, and none are sent.

## The console host

Publish the console listener on a host of its own, **protected like any other site** (ask the gate first), and make the proxy: send `X-KK-Proxy-Secret` to the console
(it checks it like the gate does, a `404` otherwise), send `X-Forwarded-Proto: https` and the visitor's address in `X-Forwarded-For` (the console refuses to sign in
over plain http except from a direct loopback connection, and limits sign-ins per address), not buffer responses (event stream), allow request bodies up to 1 MiB, and
remove the signed pass header. See [../console.md](../console.md).

## The application behind the gate

Remove the pass header (`X-KK-Pass`) before the request reaches the application, and do not forward the proxy secret. Keep
the application reachable only through the proxy: a direct route to it bypasses the gate.

## Test your setup

With a browser or `curl` against a protected host:

1. A request without cookie: `403`, header `X-W: 1`, no body, `Cache-Control: no-store`.
2. The same with `-H 'Accept: text/html'`: `403` with the landing page and a `Set-Cookie: __Host-wt=...`.
3. A visitor-supplied `X-KK-Host: other.example.com`, `X-KK-Country: XX` or `X-Forwarded-For: 198.51.100.1` must change
   nothing: the first is refused or ignored, the second is dropped, the third is overwritten or counted from the right. Look
   at the `request_created` log line after a press: the `ip` and `country` fields must be what the proxy saw.
4. Pair a phone, press, approve: the browser is sent to the page it asked for and the application answers `200`.
5. Open the API host: `GET /v1/state` answers `401 {"error":"unauthorized"}` (no signature) through the proxy.
6. A pass from a [own client](../own-clients.md) reaches the application, and the application does not see the pass header.
