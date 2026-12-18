# Caddy

Caddy's `forward_auth` directive asks the gate about every request and, when the gate does not answer with a 2xx status,
hands the gate's answer (the page, the redirect, the refusal) straight to the visitor. This is the simplest setup.

Tested with Caddy 2.11 (`deploy/caddy/Caddyfile` passes `caddy validate`, and the project's end-to-end walk runs against a
real Caddy). The compose project in `deploy/caddy/` is the complete example.

## The Caddyfile

```caddyfile
# The gate: every request to a protected site is checked here first.
(gate) {
	forward_auth knockknockie:8080 {
		uri /verify
		# Proves to the gate that the question comes from this proxy. It replaces anything the visitor sent.
		header_up X-KK-Proxy-Secret {$KK_PROXY_SECRET}
		# Caddy passes the visitor's headers on to the gate. Caddy writes X-Forwarded-For/Proto/Host/Method/Uri itself;
		# these are the other ways of describing a request that the gate understands, which Caddy does not set: remove
		# them, so nothing a visitor sends can describe the request to the gate. (X-KK-Country matters only if you name
		# it as country_header; the default is none.)
		header_up -X-KK-Method
		header_up -X-KK-Host
		header_up -X-KK-Uri
		header_up -X-KK-Ip
		header_up -X-KK-Country
		header_up -X-Original-URL
		header_up -X-Original-Method
	}
}

# The app API (Knockie): signed JSON calls and the event stream. Not behind the gate (it has its own signatures).
knock.{$KK_COOKIE_DOMAIN} {
	reverse_proxy knockknockie:8081 {
		flush_interval -1 # server-sent events must not be buffered
	}
}

# The web console (the admin UI), published like any protected site: behind the gate. It still asks for an API key.
# The console checks the proxy secret itself, so it is sent here too.
console.{$KK_COOKIE_DOMAIN} {
	import gate
	reverse_proxy knockknockie:8082 {
		header_up X-KK-Proxy-Secret {$KK_PROXY_SECRET}
		header_up -X-KK-Pass # the signed pass is for the gate
		flush_interval -1    # server-sent events must not be buffered
	}
}

# A protected site. Repeat the block (or list more hosts) for every site behind the gate.
app.{$KK_COOKIE_DOMAIN} {
	import gate
	reverse_proxy whoami:80 {
		header_up -X-KK-Pass # the signed pass is for the gate, not for the app
	}
}
```

`{$KK_PROXY_SECRET}` and `{$KK_COOKIE_DOMAIN}` are environment variables read when Caddy loads the file; the compose
project passes them to the Caddy container. Outside compose, write the domain and the secret into the file or set the
variables for the Caddy process.

What each part does:

- **`forward_auth knockknockie:8080 { uri /verify }`**: for every request Caddy sends `GET /verify` to the gate with the
  original method, host, URI and client address in `X-Forwarded-Method`, `X-Forwarded-Uri`, `X-Forwarded-Host` and
  `X-Forwarded-For`, plus the original headers (the gate reads `Cookie`, `User-Agent`, `Accept`, `Sec-Fetch-*` and the
  pass header). A 2xx answer lets the request continue to the next directive; any other answer is sent to the visitor as it
  is, including `Set-Cookie` and `Location`. The gate's refusal is `403`, its page navigation answer is `403` with the HTML,
  and the redirects (after a press, after an approval) are `303`.
- **`header_up X-KK-Proxy-Secret`**: sets the shared secret on the question to the gate, replacing whatever a visitor
  sent. Without it the gate answers `404` to everything (when `proxy_secret` is configured).
- **`header_up -X-KK-Method`, `-X-KK-Host`, `-X-KK-Uri`, `-X-KK-Ip`, `-X-KK-Country`, `-X-Original-URL`, `-X-Original-Method`**: Caddy forwards
  the visitor's own headers to the gate and writes only the `X-Forwarded-*` family itself. The gate also understands the explicit
  `X-KK-*` headers and nginx's `X-Original-*`; if two families disagree it refuses the request, but the clean answer is to remove the
  ones Caddy does not set, as the nginx example does. By default the gate records no country (`country_header` is empty); if you name a
  header there, name one that a visitor cannot send. The country is only shown to you and is never used for a decision.
- The secret is added only to the question to the gate (`header_up` inside `forward_auth`), so the protected application never
  receives it. The compose project also puts the application on a network (`apps`) that the gate is not on.
- **`header_up -X-KK-Pass`** on the protected app: the signed pass for [own clients](../own-clients.md) is meant for the gate;
  the app should not see it.
- **The console block** publishes the web console ([../console.md](../console.md)) at `console.<domain>`, behind the same gate as your sites: a stranger never sees
  its sign-in page, and you let yourself in from your phone before you can sign in (with a passkey; the very first time with an admin key). The console listener checks `X-KK-Proxy-Secret` like the gate, so
  the block sets it on the request to the console (and removes the signed pass). Caddy adds `X-Forwarded-Proto` and `X-Forwarded-For`, which the console needs (it
  refuses to sign in over plain http unless the connection is straight from loopback).
- **`flush_interval -1`** on the API: the app keeps an event stream (`GET /v1/events`) open; Caddy must not buffer it.

The gate trusts exactly one header for the client address: `client_ip_header`, default `X-Forwarded-For`, counting `1` entry
from the right (`client_ip_hops`). When Caddy is the first proxy that talks to the visitor, it replaces any
`X-Forwarded-For` the visitor sent, so the gate sees the real address. The API listener needs the same address for its
per-address rate limit: the example sets `KNOCKKNOCKIE_API_CLIENT_IP_HEADER=X-Forwarded-For`.

## Several sites, wildcard certificates

List more site addresses in the same block, or add blocks that import `gate`:

```caddyfile
app.example.com, files.example.com {
	import gate
	reverse_proxy app:3000
}

git.example.com {
	import gate
	reverse_proxy gitea:3000
}
```

They share one cookie, but an approval covers an **app**: by default every host is its own app, so letting a browser in "only for this app" at `app.example.com`
does not open `files.example.com`; "everything" opens both ([../rules.md](../rules.md#apps)). To leave some hosts or paths open, block some, or let your home network in, use
**rules** in the gate's settings (the console, or `knockknockie settings`), not the proxy: a host the rules `allow` is let through by the gate even though Caddy asks it.

To cover a wildcard site, import `gate` in a wildcard block (Caddy needs a DNS challenge plugin for a wildcard certificate; that is Caddy's configuration, not the
gate's) and write a rule or an app pattern with `*.example.com`.

## Behind another proxy or a CDN

If Caddy itself sits behind a load balancer or a CDN, Caddy has to be told to trust that hop, and the gate has to be told
which entry of `X-Forwarded-For` is the visitor.

```caddyfile
{
	servers {
		trusted_proxies static 203.0.113.0/24   # the address range of the proxy in front of Caddy
	}
}
```

With a trusted proxy in front, `X-Forwarded-For` reaching the gate is `visitor, proxy-in-front` (Caddy appends the peer
address), so set `client_ip_hops` to `2` (the proxy in front must append the visitor's address to `X-Forwarded-For`; check with the log of a test request, whose `ip` field must be your own address). With a CDN that sets its own header (for example `CF-Connecting-IP` and
`CF-IPCountry` on Cloudflare) you can instead set `client_ip_header` and `country_header` to those names and drop the
`header_up -X-KK-Country` line (the country header you name must not be one a visitor can send); only do that when your origin accepts connections from the CDN alone,
otherwise a visitor can send those headers straight to you. These proxy-chain and CDN settings are not among the setups
that were tested. Read [../security.md](../security.md) on CDN caching: the gate's responses must never be cached.

## If TLS ends before Caddy

If Caddy receives plain HTTP from a TLS terminator, the gate must still send `https` redirects and set `Secure` cookies.
Caddy only forwards `X-Forwarded-Proto` it trusts: either list the terminator under `trusted_proxies` as above, or set
`public_scheme` to `https` in the gate's configuration.

## Checks

```sh
caddy validate --config Caddyfile --adapter caddyfile      # syntax
curl -si https://app.example.com/                          # 403, header X-W: 1, no body
curl -si -H 'Accept: text/html' https://app.example.com/   # 403 and the landing page
```
