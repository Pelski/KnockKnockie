package main

import (
	"net/http"
	"strings"
)

// Sign-in providers: what the setup guide shows for a site whose visitors are sent to a login page on another address
// (a single sign-on host). The gate must come first in the proxy, the sign-in host is a shared app (it comes with every
// approval), and the provider's token endpoints, which phone apps and scripts call without a browser, can be let in by
// exact path. The paths are each provider's documented defaults; the guide says to check them against the provider's own
// discovery document.

type signinExtra struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Default string `json:"default"`
}

type signinPath struct {
	Path  string `json:"path"` // {realm} and {slug} stand for the extra value
	Label string `json:"label"`
}

type signinProvider struct {
	ID      string       `json:"id"`
	Name    string       `json:"name"`
	Facts   []string     `json:"facts"`
	Extra   *signinExtra `json:"extra,omitempty"`
	Paths   []signinPath `json:"paths"`
	Caddy   string       `json:"-"`
	Traefik string       `json:"-"`
	Nginx   string       `json:"-"`
	Hint    string       `json:"hint"` // a typical address, as a hint for the input
}

const (
	factOrder     = "The gate comes first in the proxy, the provider's forward auth after it: a stranger meets the gate, never your sign-in page. The snippets below keep that order."
	factShared    = "The sign-in page is added as a shared app (\"comes with every approval\"): a browser approved for one site is let into it without a second knock, and into nothing else."
	factNative    = "Phone apps and scripts that call the provider's token endpoints have no browser and cannot knock. Give such a tool a pass device (Devices), or let the exact paths in below (off by default)."
	oidcWellKnown = "/.well-known/openid-configuration"
)

var signinProviders = []signinProvider{
	{
		ID: "authentik", Name: "Authentik", Hint: "auth.example.com",
		Facts: []string{factOrder, "authentik's own paths on a protected site (/outpost.goauthentik.io/...) need nothing extra: they are only reached after the visitor was let in. " + factShared, factNative},
		Extra: &signinExtra{Key: "slug", Label: "Application slug (for its metadata and keys)", Default: ""},
		Paths: []signinPath{
			{"/application/o/token/", "token endpoint"}, {"/application/o/userinfo/", "userinfo"}, {"/application/o/introspect/", "token introspection"},
			{"/application/o/revoke/", "token revocation"}, {"/application/o/device/", "device authorization"},
			{"/application/o/{slug}/jwks/", "signing keys (needs the slug)"}, {"/application/o/{slug}" + oidcWellKnown, "discovery document (needs the slug)"},
		},
		Caddy: `		# authentik's outpost: its own paths, then the forward auth
		reverse_proxy /outpost.goauthentik.io/* http://authentik-server:9000
		forward_auth authentik-server:9000 {
			uri /outpost.goauthentik.io/auth/caddy
			copy_headers X-Authentik-Username X-Authentik-Groups X-Authentik-Email X-Authentik-Name X-Authentik-Uid
		}`,
		Traefik: `    authentik:
      forwardAuth:
        address: "http://authentik-server:9000/outpost.goauthentik.io/auth/traefik"
        trustForwardHeader: true
        authResponseHeaders: [X-authentik-username, X-authentik-groups, X-authentik-email, X-authentik-name, X-authentik-uid]`,
		Nginx: `		auth_request /_sso;
		error_page 401 = @sso_signin;`,
	},
	{
		ID: "authelia", Name: "Authelia", Hint: "auth.example.com",
		Facts: []string{factOrder, "Authelia's portal is the sign-in host. Its forward-auth check runs between the proxy and Authelia and never goes through the gate. " + factShared, factNative},
		Paths: []signinPath{
			{"/api/oidc/token", "token endpoint"}, {"/api/oidc/userinfo", "userinfo"}, {"/api/oidc/introspection", "token introspection"},
			{"/api/oidc/revocation", "token revocation"}, {"/api/oidc/device-authorization", "device authorization"},
			{"/jwks.json", "signing keys"}, {oidcWellKnown, "discovery document"},
		},
		Caddy: `		forward_auth authelia:9091 {
			uri /api/authz/forward-auth
			copy_headers Remote-User Remote-Groups Remote-Email Remote-Name
		}`,
		Traefik: `    authelia:
      forwardAuth:
        address: "http://authelia:9091/api/authz/forward-auth"
        trustForwardHeader: true
        authResponseHeaders: [Remote-User, Remote-Groups, Remote-Email, Remote-Name]`,
		Nginx: `		auth_request /_sso;
		error_page 401 =302 https://@SIGNIN@/?rd=$scheme://$http_host$request_uri;`,
	},
	{
		ID: "keycloak", Name: "Keycloak", Hint: "id.example.com",
		Facts: []string{factOrder + " Keycloak has no forward auth of its own: sites are usually guarded by oauth2-proxy (or the proxy's OIDC plugin) in front of it; that is the check that follows the gate.", factShared, factNative},
		Extra: &signinExtra{Key: "realm", Label: "Realm", Default: "master"},
		Paths: []signinPath{
			{"/realms/{realm}/protocol/openid-connect/token", "token endpoint"}, {"/realms/{realm}/protocol/openid-connect/userinfo", "userinfo"},
			{"/realms/{realm}/protocol/openid-connect/token/introspect", "token introspection"}, {"/realms/{realm}/protocol/openid-connect/certs", "signing keys"},
			{"/realms/{realm}/protocol/openid-connect/auth/device", "device authorization"}, {"/realms/{realm}" + oidcWellKnown, "discovery document"},
		},
		Caddy: `		forward_auth oauth2-proxy:4180 {
			uri /oauth2/auth
			copy_headers X-Auth-Request-User X-Auth-Request-Email
		}`,
		Traefik: `    oauth2-proxy:
      forwardAuth:
        address: "http://oauth2-proxy:4180/oauth2/auth"
        trustForwardHeader: true
        authResponseHeaders: [X-Auth-Request-User, X-Auth-Request-Email]`,
		Nginx: `		auth_request /_sso;
		error_page 401 = @sso_signin;`,
	},
	{
		ID: "zitadel", Name: "Zitadel", Hint: "id.example.com",
		Facts: []string{factOrder + " Zitadel is usually used through oauth2-proxy or the proxy's OIDC support; that check follows the gate.", factShared, factNative},
		Paths: []signinPath{
			{"/oauth/v2/token", "token endpoint"}, {"/oidc/v1/userinfo", "userinfo"}, {"/oauth/v2/introspect", "token introspection"},
			{"/oauth/v2/revoke", "token revocation"}, {"/oauth/v2/device_authorization", "device authorization"},
			{"/oauth/v2/keys", "signing keys"}, {oidcWellKnown, "discovery document"},
		},
		Caddy: `		forward_auth oauth2-proxy:4180 {
			uri /oauth2/auth
			copy_headers X-Auth-Request-User X-Auth-Request-Email
		}`,
		Traefik: `    oauth2-proxy:
      forwardAuth:
        address: "http://oauth2-proxy:4180/oauth2/auth"
        trustForwardHeader: true
        authResponseHeaders: [X-Auth-Request-User, X-Auth-Request-Email]`,
		Nginx: `		auth_request /_sso;
		error_page 401 = @sso_signin;`,
	},
	{
		ID: "pocketid", Name: "Pocket ID", Hint: "id.example.com",
		Facts: []string{factOrder + " Pocket ID is an OIDC provider: sites are usually guarded by oauth2-proxy (or a similar forward-auth service) that follows the gate.", factShared, factNative},
		Paths: []signinPath{
			{"/api/oidc/token", "token endpoint"}, {"/api/oidc/userinfo", "userinfo"}, {"/api/oidc/introspect", "token introspection"},
			{"/api/oidc/device/token", "device token"}, {"/.well-known/jwks.json", "signing keys"}, {oidcWellKnown, "discovery document"},
		},
		Caddy: `		forward_auth oauth2-proxy:4180 {
			uri /oauth2/auth
			copy_headers X-Auth-Request-User X-Auth-Request-Email
		}`,
		Traefik: `    oauth2-proxy:
      forwardAuth:
        address: "http://oauth2-proxy:4180/oauth2/auth"
        trustForwardHeader: true
        authResponseHeaders: [X-Auth-Request-User, X-Auth-Request-Email]`,
		Nginx: `		auth_request /_sso;
		error_page 401 = @sso_signin;`,
	},
	{
		ID: "other", Name: "Other", Hint: "login.example.com",
		Facts: []string{factOrder + " Replace your-auth:PORT and the path with your provider's forward-auth (or oauth2-proxy) address.", factShared, factNative},
		Paths: []signinPath{{oidcWellKnown, "discovery document"}},
		Caddy: `		forward_auth your-auth:PORT {
			uri /your-forward-auth-path
		}`,
		Traefik: `    your-signin:
      forwardAuth:
        address: "http://your-auth:PORT/your-forward-auth-path"
        trustForwardHeader: true`,
		Nginx: `		auth_request /_sso;
		error_page 401 = @sso_signin;`,
	},
}

func providerMiddleware(p *signinProvider) string {
	switch p.ID {
	case "authentik", "authelia":
		return p.ID
	case "other":
		return "your-signin"
	}
	return "oauth2-proxy"
}

// signinSnippets: the proxy settings with the gate first and the provider's forward auth after it, for one site.
func signinSnippets(p *signinProvider, gate, site, signinHost, prefix string) map[string]string {
	r := strings.NewReplacer("@GATE@", gate, "@SITE@", site, "@PREFIX@", prefix, "@SIGNIN@", signinHost)
	caddy := r.Replace(`# Caddyfile. (gate) is the snippet of step 1.
# route keeps the written order: the gate, then the sign-in check.
@SITE@ {
	route {
		import gate
` + p.Caddy + `
		reverse_proxy your-app:80 {
			header_up -X-KK-Pass
		}
	}
}
`)
	mw := providerMiddleware(p)
	traefik := r.Replace(`# Traefik file provider. The router lists the gate's middlewares first
# and the sign-in check last: that is the order of the checks.
http:
  routers:
    app:
      rule: 'Host(` + "`@SITE@`" + `)'
      entryPoints: [websecure]
      tls: { certResolver: le }
      middlewares: [kk-secret, kk-gate, kk-strip, ` + mw + `]
      service: app
  middlewares:
` + p.Traefik + `
`)
	nginxSSO := `	location = /_sso {
		internal;
		proxy_pass http://` + nginxProviderAddr(p) + `;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		proxy_set_header X-Original-Method $request_method;
		proxy_set_header X-Original-URL "$scheme://$http_host$request_uri";
		proxy_set_header X-Forwarded-For $http_x_forwarded_for;
		proxy_set_header X-Forwarded-Proto https;
		proxy_set_header X-Forwarded-Host $http_host;
	}
	location @sso_signin { return 302 https://@SIGNIN@/; }
`
	nginx := r.Replace(`# nginx allows one auth_request per location, so the two checks are two hops of the same nginx: the outer server asks the
# gate, then hands the request to the inner one, which asks the sign-in provider. Everything of step 1 stays as it is,
# except that the outer location proxies to the inner server instead of the app.
server {
	listen 443 ssl;
	server_name @SITE@;
	# ssl_certificate ...; the locations /_kk_verify, @kk_page and @PREFIX@ of step 1 go here unchanged
	location / {
		auth_request /_kk_verify;
		error_page 403 = @kk_page;
		proxy_pass http://127.0.0.1:8081;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-Forwarded-Proto $scheme;
		proxy_set_header X-KK-Pass "";
	}
}
server {
	listen 127.0.0.1:8081;
` + nginxSSO + `	location / {
` + p.Nginx + `
		proxy_pass http://your-app:80;
		proxy_set_header Host $http_host;
	}
}
`)
	return map[string]string{"caddy": caddy, "traefik": traefik, "nginx": nginx}
}

func nginxProviderAddr(p *signinProvider) string {
	switch p.ID {
	case "authentik":
		return "authentik-server:9000/outpost.goauthentik.io/auth/nginx"
	case "authelia":
		return "authelia:9091/api/authz/auth-request"
	case "other":
		return "your-auth:PORT/your-forward-auth-path"
	}
	return "oauth2-proxy:4180/oauth2/auth"
}

// signinGuide answers the setup guide's sign-in step: every provider with its facts, its token paths and the snippets.
func (g *integ) signinGuide(w http.ResponseWriter, r *http.Request) {
	c := g.cfg
	gate := gateAddress(c.Listen)
	site := "app." + c.CookieDomain
	signinHost := validQueryHost(r.URL.Query().Get("host"), "auth."+c.CookieDomain)
	type out struct {
		signinProvider
		Snippets map[string]string `json:"snippets"`
	}
	list := make([]out, 0, len(signinProviders))
	for i := range signinProviders {
		p := &signinProviders[i]
		list = append(list, out{*p, signinSnippets(p, gate, site, signinHost, c.ReservedPrefix)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": list})
}

// validQueryHost takes a host the guide typed, or the fallback: it only goes into text the visitor copies.
func validQueryHost(v, fallback string) string {
	if n := normHost(v); n != "" && !strings.ContainsAny(n, " /\\\"'`$;{}") {
		return n
	}
	return fallback
}
