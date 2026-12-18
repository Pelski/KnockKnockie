# A single sign-on page behind the gate

You protect `stats.example.com` with the gate and with a sign-in provider (Authentik, Authelia, Keycloak, Zitadel, Pocket ID, ...). You approve the knock, the site redirects you to the sign-in host
(`id.example.com`), and **the gate asks again**, because `id.example.com` is a host of its own and your approval was for `stats.example.com`. This page is how to stop that, and how to put the two checks
in the right order.

The console's setup guide ([console.md](console.md#the-setup-guide)), step 5 *Sign-in page* (optional; `https://console.example.com/guide/signin`), does the first part in one click; the rest is proxy configuration, which the guide shows with your values.

## The fix: the sign-in host is a shared app

An app can be **shared** (`"shared": true`, shown as "comes with every approval", [rules.md](rules.md#shared-apps)): a browser whose session holds **at least one live grant, for any app**, is also let into every shared app,
with no knock and without a new grant. So:

```json
{ "id": "authentik-sign-in", "name": "Authentik sign-in", "match": ["id.example.com"], "shared": true }
```

- A browser approved for `stats.example.com` is let into `id.example.com` without a second knock, and into **nothing else** it was not approved for.
- A browser with **no** approval still knocks at the sign-in host as usual (and that approval is a grant for that app only).
- Block rules still apply; an ambiguous or uncertain path is still covered only by an "everything" grant.

**In the console:** *Setup*, step 5. Pick your provider (Authentik, Authelia, Keycloak, Zitadel, Pocket ID, Other, or None), type the sign-in address (the guide suggests hosts it has seen that start with
`id.`, `auth.`, `sso.`, `login.`, `accounts.` or `idp.`) and press **Add the sign-in page**. It creates the shared app "<Provider> sign-in" for that host, or marks an app that already matches the host as shared. Without
the console, add the same entry to `apps` in the configuration or the settings ([configuration.md](configuration.md)). Remember what shared means: anyone with a grant for any one app can reach the sign-in host,
which is the point, and is why it should hold nothing but the login pages.

## The order in the proxy: gate first

For each protected site the proxy must ask **the gate first, and the provider's forward auth after it**. Then a stranger meets the gate and never your login page (which would otherwise be a page anyone can probe),
and an approved visitor is sent on to sign in. The reverse order shows the login page to everyone, and the gate's approval only after it.

The guide prints these for your site and provider (`GET /api/v1/setup/signin`, [api.md](api.md)); the shapes follow. `(gate)` is the snippet from [proxies/caddy.md](proxies/caddy.md), `kk-secret, kk-gate, kk-strip` are the
middlewares of [proxies/traefik.md](proxies/traefik.md) and the nginx locations are those of [proxies/nginx.md](proxies/nginx.md).

### Caddy

`route` keeps the written order, so the gate runs before the provider:

```caddyfile
app.example.com {
	route {
		import gate
		forward_auth authelia:9091 {
			uri /api/authz/forward-auth
			copy_headers Remote-User Remote-Groups Remote-Email Remote-Name
		}
		reverse_proxy your-app:80 {
			header_up -X-KK-Pass
		}
	}
}
```

The provider's block differs; the rest does not:

| Provider | Inside `route`, after `import gate` |
|---|---|
| Authentik | `reverse_proxy /outpost.goauthentik.io/* http://authentik-server:9000`, then `forward_auth authentik-server:9000 { uri /outpost.goauthentik.io/auth/caddy; copy_headers X-Authentik-Username X-Authentik-Groups X-Authentik-Email X-Authentik-Name X-Authentik-Uid }` |
| Authelia | `forward_auth authelia:9091 { uri /api/authz/forward-auth; copy_headers Remote-User Remote-Groups Remote-Email Remote-Name }` |
| Keycloak, Zitadel, Pocket ID | `forward_auth oauth2-proxy:4180 { uri /oauth2/auth; copy_headers X-Auth-Request-User X-Auth-Request-Email }` (these have no forward auth of their own: oauth2-proxy, or your proxy's OIDC plugin, is the check that follows the gate) |
| Other | `forward_auth your-auth:PORT { uri /your-forward-auth-path }`: your provider's, or oauth2-proxy's, address |

### Traefik

The router lists the gate's middlewares first and the provider's last: the list order is the order of the checks.

```yaml
http:
  routers:
    app:
      rule: 'Host(`app.example.com`)'
      entryPoints: [websecure]
      tls: { certResolver: le }
      middlewares: [kk-secret, kk-gate, kk-strip, authelia]
      service: app
  middlewares:
    authelia:
      forwardAuth:
        address: "http://authelia:9091/api/authz/forward-auth"
        trustForwardHeader: true
        authResponseHeaders: [Remote-User, Remote-Groups, Remote-Email, Remote-Name]
```

Provider middleware addresses: Authentik `http://authentik-server:9000/outpost.goauthentik.io/auth/traefik`, Authelia `http://authelia:9091/api/authz/forward-auth`, and for Keycloak, Zitadel and Pocket ID oauth2-proxy
`http://oauth2-proxy:4180/oauth2/auth`.

### nginx: two hops, because it allows one `auth_request` per location

nginx runs **one `auth_request` per location**, and a second one nested in an internal location is silently ignored. So the two checks are two hops of the same nginx: the outer server block asks the gate (as in
[proxies/nginx.md](proxies/nginx.md)) and passes the request to an inner server on loopback, which asks the provider and proxies to the application.  The outcomes are: neither check passed shows the gate's page; only the
gate passed shows the provider's redirect; both passed shows the app.

**This example checks access, not identity.** It does not forward a verified username or groups to the app.
Do not trust client-supplied identity headers. If your app uses header-based sign-in, explicitly strip those headers
and set them only from the provider's authenticated response, following that provider's nginx instructions.
Choose an unused loopback port for both hops below. The console example uses `8081`, which conflicts with the default
API listener on the same host; this example uses `9081`.

```nginx
server {
	listen 443 ssl;
	server_name app.example.com;
	# ssl_certificate ...; the locations /_kk_verify, @kk_page and /_w/ of proxies/nginx.md go here unchanged
	location / {
		auth_request /_kk_verify;
		error_page 403 = @kk_page;
		proxy_pass http://127.0.0.1:9081;          # the inner server, not the app
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-KK-Pass "";
	}
}
server {
	listen 127.0.0.1:9081;
	location = /_sso {
		internal;
		proxy_pass http://authentik-server:9000/outpost.goauthentik.io/auth/nginx;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		proxy_set_header X-Original-Method $request_method;
		proxy_set_header X-Original-URL "$scheme://$http_host$request_uri";
		proxy_set_header X-Forwarded-For $http_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto https;
		proxy_set_header X-Forwarded-Host $http_host;
	}
	location @sso_signin { return 302 https://id.example.com/; }
	location / {
		auth_request /_sso;
		error_page 401 = @sso_signin;
		proxy_pass http://your-app:80;
		proxy_set_header Host $http_host;
	}
}
```

The `/_sso` upstream is Authentik `authentik-server:9000/outpost.goauthentik.io/auth/nginx`, Authelia `authelia:9091/api/authz/auth-request` (and `error_page 401 =302 https://<sign-in host>/?rd=$scheme://$http_host$request_uri`),
and oauth2-proxy `oauth2-proxy:4180/oauth2/auth` for Keycloak, Zitadel and Pocket ID. Keep the inner listener on loopback: it has no gate in front of it.

## Facts that hold for every provider

- **The provider's own paths on a protected host** (for example Authentik's `/outpost.goauthentik.io/...`) need nothing extra: they are only reached after the visitor was let in.
- **The sign-in host is a shared app**, as above: approved for any app means let into it; no approval means a knock there too.
- **Native and mobile clients** that call the provider's OIDC token endpoints have no browser and cannot knock. Give such a tool a **pass device** (*Devices*, with pass hosts, [own-clients.md](own-clients.md)), or let the
  exact token paths in (below).

## Letting the token endpoints in (off by default)

The guide offers, per provider, a one-click **Always let the chosen paths in** that creates **one allow rule** named "<Provider> token endpoints" with exact paths. Nothing is chosen for you. The lists are each provider's
documented defaults, **so check them against the provider's own discovery document** (`/.well-known/openid-configuration`) before relying on them:

| Provider | Paths |
|---|---|
| Authentik | `/application/o/token/`, `/application/o/userinfo/`, `/application/o/introspect/`, `/application/o/revoke/`, `/application/o/device/`, and with the application slug `/application/o/<slug>/jwks/` and `/application/o/<slug>/.well-known/openid-configuration` |
| Authelia | `/api/oidc/token`, `/api/oidc/userinfo`, `/api/oidc/introspection`, `/api/oidc/revocation`, `/api/oidc/device-authorization`, `/jwks.json`, `/.well-known/openid-configuration` |
| Keycloak | `/realms/<realm>/protocol/openid-connect/token`, `/userinfo`, `/token/introspect`, `/certs`, `/auth/device` (all under `/realms/<realm>/protocol/openid-connect/`) and `/realms/<realm>/.well-known/openid-configuration` (the guide asks for the realm, default `master`) |
| Zitadel | `/oauth/v2/token`, `/oauth/v2/introspect`, `/oauth/v2/revoke`, `/oauth/v2/device_authorization`, `/oauth/v2/keys`, `/oidc/v1/userinfo`, `/.well-known/openid-configuration` |
| Pocket ID | `/api/oidc/token`, `/api/oidc/userinfo`, `/api/oidc/introspect`, `/api/oidc/device/token`, `/.well-known/jwks.json`, `/.well-known/openid-configuration` |

These are paths on the **sign-in host**, and they are let in for everybody (the endpoints do their own authentication with client credentials and tokens). Exact paths only: a path rule matches whole segments and only paths in normal
form ([rules.md](rules.md#patterns)). Remove the rule under *Rules* when you no longer need it.

## Checking it

Step 5 shows **What the gate does now**: the rule tester ([rules.md](rules.md#trying-a-change)) for an example URL, once as a stranger and once as you. From the command line:

```sh
knockknockie rules test --url https://id.example.com/login --ip 203.0.113.9
# challenge (the default action)
#   host id.example.com, path /login, app Authentik sign-in (authentik-sign-in)
#   shared app: covered by any approval
```

The tester cannot know about sessions; it says that the app is shared. The real check is a private window: knock at `stats.example.com`, approve, follow the redirect, and you should land on the login page without a second knock.
