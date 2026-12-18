package main

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"time"
)

// What the console's setup guide needs: whether the proxy asks the gate, which phones are paired, the push
// credentials, and the proxy snippets with this server's own values.

func (g *integ) status(w http.ResponseWriter) {
	var seen *string
	var host *string
	var calls int64
	if g.gate != nil {
		at, h, n := g.gate.lastSeen()
		if !at.IsZero() {
			seen, host = strPtr(iso(at)), strPtr(h)
		}
		calls = n
	}
	devs := g.st.listDevices()
	approvers, withPush := 0, 0
	for _, d := range devs {
		if d.Approve {
			approvers++
		}
		if d.Push != nil {
			withPush++
		}
	}
	open := g.gate != nil && g.gate.setup.open()
	out := map[string]any{
		"gate":      map[string]any{"seenAt": seen, "host": host, "calls": calls, "secretSet": g.cfg.ProxySecret != ""},
		"devices":   map[string]any{"total": len(devs), "approvers": approvers, "push": withPush},
		"setupOpen": open,
		"now":       iso(g.st.now()),
	}
	if g.push != nil {
		out["push"] = g.push.status()
	}
	writeJSON(w, http.StatusOK, out)
}

// pushRoutes: GET /push, PUT|DELETE /push/apns|fcm, POST /push/test.
func (g *integ) pushRoutes(w http.ResponseWriter, r *http.Request, p principal, sub string) {
	if !need(w, p, scopeAdmin) {
		return
	}
	if g.push == nil {
		apiErr(w, http.StatusNotFound, "not_found")
		return
	}
	fixed := func(err error) bool {
		if errors.Is(err, errFixed) {
			apiErrDetails(w, http.StatusUnprocessableEntity, "fixed", []string{"these credentials are set by the configuration or the environment; change them there"})
			return true
		}
		return false
	}
	switch {
	case sub == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, g.push.status())
	case sub == "apns" && r.Method == http.MethodPut:
		b, ok := body(w, r, 64<<10)
		if !ok {
			return
		}
		var in apnsCreds
		if !decodeBody(w, b, &in) {
			return
		}
		bad, err := g.push.setAPNs(in)
		g.pushResult(w, bad, err, fixed)
	case sub == "fcm" && r.Method == http.MethodPut:
		b, ok := body(w, r, 64<<10)
		if !ok {
			return
		}
		var in fcmCreds
		if !decodeBody(w, b, &in) {
			return
		}
		bad, err := g.push.setFCM(in.ServiceAccount)
		g.pushResult(w, bad, err, fixed)
	case (sub == "apns" || sub == "fcm") && r.Method == http.MethodDelete:
		if err := g.push.remove(sub); err != nil {
			if !fixed(err) {
				g.log.log("push_credentials_error", "error", err.Error())
				apiErr(w, http.StatusInternalServerError, errStorage)
			}
			return
		}
		writeJSON(w, http.StatusOK, g.push.status())
	case sub == "test" && r.Method == http.MethodPost:
		b, ok := body(w, r, maxBody)
		if !ok {
			return
		}
		var in struct {
			DeviceID string `json:"deviceId"`
		}
		if !decodeBody(w, b, &in) {
			return
		}
		res, err := g.adm.pusher.sendTest(r.Context(), in.DeviceID)
		if err != nil {
			apiErr(w, http.StatusConflict, "no_push_registration")
			return
		}
		writeJSON(w, http.StatusOK, res)
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE, POST")
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}

func (g *integ) pushResult(w http.ResponseWriter, bad map[string]string, err error, fixed func(error) bool) {
	switch {
	case len(bad) > 0:
		fields := make([]string, 0, len(bad))
		for _, k := range []string{"key", "keyId", "teamId", "bundleId", "environment", "serviceAccount"} {
			if m, ok := bad[k]; ok {
				fields = append(fields, k+": "+m)
			}
		}
		apiErrDetails(w, http.StatusBadRequest, "invalid", fields)
	case err != nil:
		if !fixed(err) {
			g.log.log("push_credentials_error", "error", err.Error())
			apiErr(w, http.StatusInternalServerError, errStorage)
		}
	default:
		writeJSON(w, http.StatusOK, g.push.status())
	}
}

// ---- proxy snippets ----

// gateAddress is where the proxy reaches the gate. A wildcard listen address (the container image) has no name to give,
// so the compose service name stands in.
func gateAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "knockknockie"
	}
	return net.JoinHostPort(host, port)
}

// snippets are the proxy settings for one protected site with this server's values filled in. The proxy secret is never
// sent: the snippets read it from the environment (KK_PROXY_SECRET), where the deploy examples keep it.
func (g *integ) snippets() map[string]any {
	c := g.cfg
	gate := gateAddress(c.Listen)
	site := "app." + c.CookieDomain
	r := strings.NewReplacer("@GATE@", gate, "@SITE@", site, "@PREFIX@", c.ReservedPrefix)
	return map[string]any{
		"gate": gate, "site": site, "secretOption": "proxy_secret", "secretVar": "KK_PROXY_SECRET",
		"caddy":   r.Replace(caddySnippet),
		"traefik": r.Replace(traefikSnippet),
		"nginx":   r.Replace(nginxSnippet),
		"checked": g.st.now().Format(time.RFC3339),
		"cdn":     cdnSnippets,
	}
}

// cdnSnippets: what changes when a CDN (Cloudflare and similar) stands in front of the proxy. The visitor's address and
// country arrive in headers the CDN sets, which is only safe when the proxy accepts traffic from the CDN alone; and a
// page the gate let through must never be cached for the next visitor.
var cdnSnippets = map[string]string{
	"env": "# the gate reads the visitor's address and country from the CDN's headers\nKNOCKKNOCKIE_CLIENT_IP_HEADER=CF-Connecting-IP\nKNOCKKNOCKIE_CLIENT_IP_HOPS=1\nKNOCKKNOCKIE_COUNTRY_HEADER=CF-IPCountry\n",
	"caddy": "# in every protected site block: a CDN must not keep a page the gate let through\nheader ?Cache-Control \"private, no-store\"\n" +
		"# and let the proxy accept traffic from the CDN only (firewall, or the CDN's authenticated origin pulls)\n",
	"traefik": "# the gate's middleware also forwards the CDN's headers\nkk-gate:\n  forwardAuth:\n    authRequestHeaders:\n      - CF-Connecting-IP\n      - CF-IPCountry\n      # ... and the others of step 1\n" +
		"# a middleware for the protected routers: a CDN must not keep a page the gate let through\nkk-nocache:\n  headers:\n    customResponseHeaders:\n      Cache-Control: \"private, no-store\"\n",
	"nginx": "# in every protected server block: a CDN must not keep a page the gate let through\nadd_header Cache-Control \"private, no-store\" always;\n" +
		"# nginx passes the CDN's headers to the gate as they are; accept traffic from the CDN's addresses only\n",
}

const caddySnippet = `# Caddyfile: the gate, once, then one line in every protected site.
(gate) {
	forward_auth @GATE@ {
		uri /verify
		header_up X-KK-Proxy-Secret {$KK_PROXY_SECRET}
		header_up -X-KK-Method
		header_up -X-KK-Host
		header_up -X-KK-Uri
		header_up -X-KK-Ip
		header_up -X-KK-Country
		header_up -X-Original-URL
		header_up -X-Original-Method
	}
}

@SITE@ {
	import gate
	reverse_proxy your-app:80 {
		header_up -X-KK-Pass
	}
}
`

const traefikSnippet = `# Traefik file provider: the middlewares once, then use them on every protected router.
http:
  routers:
    app:
      rule: 'Host(` + "`@SITE@`" + `)'
      entryPoints: [websecure]
      tls: { certResolver: le }
      middlewares: [kk-secret, kk-gate, kk-strip]
      service: app
  services:
    app:
      loadBalancer:
        servers:
          - url: "http://your-app:80"
  middlewares:
    kk-secret:
      headers:
        customRequestHeaders:
          X-KK-Proxy-Secret: '{{ env "KK_PROXY_SECRET" }}'
    kk-gate:
      forwardAuth:
        address: "http://@GATE@/verify"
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
`

const nginxSnippet = `# /etc/nginx/snippets/gate-headers.conf
proxy_set_header X-KK-Proxy-Secret $kk_secret;
proxy_set_header X-Original-Method $request_method;
proxy_set_header X-Original-URL "$scheme://$host$request_uri";
proxy_set_header X-Forwarded-For $remote_addr;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-KK-Method "";
proxy_set_header X-KK-Host "";
proxy_set_header X-KK-Uri "";
proxy_set_header X-KK-Ip "";
proxy_set_header X-KK-Country "";
proxy_set_header X-Forwarded-Method "";
proxy_set_header X-Forwarded-Host "";
proxy_set_header X-Forwarded-Uri "";

# nginx.conf (http {}): the secret as a variable. Fill it in from your environment or secret store.
map "" $kk_secret { default "<the value of proxy_secret>"; }

# one server block per protected site
server {
	listen 443 ssl;
	server_name @SITE@;
	# ssl_certificate ...;

	location = /_kk_verify {
		internal;
		proxy_pass http://@GATE@/verify/status;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}
	location @kk_page {
		rewrite ^ /page break;
		proxy_pass http://@GATE@;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}
	location @PREFIX@ {
		rewrite ^ /page break;
		proxy_pass http://@GATE@;
		proxy_pass_request_body off;
		proxy_set_header Content-Length "";
		include /etc/nginx/snippets/gate-headers.conf;
	}
	location / {
		auth_request /_kk_verify;
		error_page 403 = @kk_page;
		proxy_pass http://your-app:80;
		proxy_set_header Host $host;
		proxy_set_header X-Forwarded-For $remote_addr;
		proxy_set_header X-KK-Pass "";
	}
}
`
