//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
)

// consoleClient reaches the web UI the way a browser would: through the proxy, behind the gate, as consoleHost (proxy
// mode), or on the admin listener itself over loopback (direct mode).
type consoleClient struct {
	s       *system
	v       *visitor
	cookies map[string]string
	origin  string
	secure  bool
}

func (s *system) console() *consoleClient {
	c := &consoleClient{s: s, cookies: map[string]string{}}
	if s.proxyURL != "" {
		c.v = s.visitor()
		c.v.host = consoleHost
		c.origin, c.secure = "https://"+consoleHost, true
	} else {
		// a browser on this machine: passkeys need a name, so it is localhost and not the bare address
		_, port, _ := net.SplitHostPort(s.adminAddr)
		c.origin = "http://localhost:" + port
	}
	return c
}

func (c *consoleClient) do(method, path string, hdr map[string]string, body any) result {
	c.s.t.Helper()
	extra := map[string]string{"Accept": "application/json"}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
		extra["Content-Type"] = "application/json"
	}
	for k, v := range hdr {
		extra[k] = v
	}
	if c.v != nil {
		res := c.v.send(method, path, extra, rd)
		c.v.absorb(res)
		return res
	}
	req, _ := http.NewRequest(method, "http://"+c.s.adminAddr+path, rd)
	req.Host = strings.TrimPrefix(c.origin, "http://")
	req.Header.Set(secretHeader, secret)
	var cs []string
	for k, v := range c.cookies {
		cs = append(cs, k+"="+v)
	}
	if len(cs) > 0 {
		req.Header.Set("Cookie", strings.Join(cs, "; "))
	}
	for k, v := range extra {
		req.Header.Set(k, v)
	}
	res := do(c.s.t, c.s.httpc, req)
	(&visitor{cookies: c.cookies}).absorb(res)
	return res
}

const secretHeader = "X-KK-Proxy-Secret"

func (c *consoleClient) cookie(name string) string {
	if c.v != nil {
		return c.v.cookies[name]
	}
	return c.cookies[name]
}

func (c *consoleClient) write(method, path, csrf string, body any) result {
	hdr := map[string]string{"Origin": c.origin, "Sec-Fetch-Site": "same-origin"}
	if csrf != "" {
		hdr["X-CSRF-Token"] = csrf
	}
	return c.do(method, path, hdr, body)
}

func TestConsole(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")
	admin := s.newKey("e2e-console", "admin")
	relay := s.newKey("e2e-relay-only", "relay")
	c := s.console()

	if c.v != nil {
		// behind the proxy the console is published behind the gate: a stranger gets the gate's page, never the console
		if r := c.v.nav("/"); r.Code != 403 || strings.Contains(r.Body, `id="app"`) || !strings.Contains(r.Body, "autofocus") {
			t.Fatalf("an unapproved visitor reached the console host: %d %q", r.Code, r.Body)
		}
		if r := c.v.fetch("/api/v1/settings"); r.Code != 403 {
			t.Fatalf("the admin API of the console host is open: %d", r.Code)
		}
		s.admit(c.v, "/", "app")
	}

	if c.v == nil {
		// a browser on this machine reaches a loopback admin listener directly, without the proxy secret
		req, _ := http.NewRequest("GET", "http://"+s.adminAddr+"/", nil)
		if r := do(t, s.httpc, req); r.Code != 200 || !strings.Contains(r.Body, `<div id="app">`) {
			t.Fatalf("the console from loopback without the proxy secret: %d", r.Code)
		}
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		if r := do(t, s.httpc, req); r.Code != 404 {
			t.Fatalf("with proxy headers and no secret it must be refused: %d", r.Code)
		}
	}
	r := c.do("GET", "/", map[string]string{"Accept": "text/html"}, nil)
	if r.Code != 200 || !strings.Contains(r.Body, `<div id="app">`) || !strings.Contains(r.Header.Get("Content-Security-Policy"), "script-src 'self'") || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("console page: %d %v\n%s", r.Code, r.Header, r.Body)
	}
	if js := c.do("GET", "/ui/app.js", nil, nil); js.Code != 200 || !strings.HasPrefix(js.Body, "'use strict'") || !strings.HasPrefix(js.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("script: %d %s", js.Code, js.Header.Get("Content-Type"))
	}
	if r := c.do("GET", "/api/v1/state", nil, nil); r.Code != 401 {
		t.Fatalf("no session: %d", r.Code)
	}

	// --- sign in ---
	for name, key := range map[string]string{"wrong": "kk_" + keyID(admin) + "_" + strings.Repeat("A", 43), "no read scope": relay} {
		if r := c.write("POST", "/ui/login", "", map[string]string{"key": key}); r.Code != 401 {
			t.Errorf("%s: %d", name, r.Code)
		}
	}
	login := c.write("POST", "/ui/login", "", map[string]string{"key": admin})
	if login.Code != 200 {
		t.Fatalf("login: %d %s\n%s", login.Code, login.Body, s.out.String())
	}
	var sess struct{ CSRF, Name string }
	json.Unmarshal([]byte(login.Body), &sess)
	name, flags := "kk_ui", []string{"HttpOnly", "SameSite=Strict"}
	if c.secure {
		name, flags = "__Host-kk_ui", []string{"HttpOnly", "SameSite=Strict", "Secure", "Path=/"}
	}
	var setCookie string
	for _, l := range login.Header.Values("Set-Cookie") {
		if strings.HasPrefix(l, name+"=") {
			setCookie = l
		}
	}
	for _, f := range flags {
		if !strings.Contains(setCookie, f) {
			t.Errorf("console cookie %q lacks %s", setCookie, f)
		}
	}
	if strings.Contains(setCookie, "Domain=") || sess.CSRF == "" || c.cookie(name) == "" {
		t.Fatalf("session: %q %+v", setCookie, sess)
	}

	// --- an admin key opens nothing but the passkey registration; the passkey opens the console ---
	if r := c.do("GET", "/api/v1/state", nil, nil); r.Code != 403 || !strings.Contains(r.Body, "passkey_required") {
		t.Fatalf("the console before a passkey: %d %s", r.Code, r.Body)
	}
	sess.CSRF, _ = c.registerPasskey(t, sess.CSRF)
	if r := c.write("POST", "/ui/login", "", map[string]string{"key": admin}); r.Code != 403 {
		t.Fatalf("the key signs in to the console once a passkey exists: %d %s", r.Code, r.Body)
	}

	// --- the console speaks the same API, with CSRF on writes ---
	if r := c.do("GET", "/api/v1/state", nil, nil); r.Code != 200 || !strings.Contains(r.Body, `"pending"`) {
		t.Fatalf("state: %d %s", r.Code, r.Body)
	}
	got := c.do("GET", "/api/v1/settings", nil, nil)
	var cur struct {
		ETag     string
		Settings map[string]any
	}
	json.Unmarshal([]byte(got.Body), &cur)
	if got.Code != 200 || cur.ETag == "" {
		t.Fatalf("settings: %d %s", got.Code, got.Body)
	}
	cur.Settings["page"].(map[string]any)["title"] = "Console gate {host}"
	put := map[string]any{"etag": cur.ETag, "settings": cur.Settings}
	if r := c.write("PUT", "/api/v1/settings", "", put); r.Code != 403 {
		t.Errorf("a write without the CSRF token: %d", r.Code)
	}
	if r := c.do("PUT", "/api/v1/settings", map[string]string{"X-CSRF-Token": sess.CSRF, "Origin": "https://evil.example.org"}, put); r.Code != 403 {
		t.Errorf("a write from another origin: %d", r.Code)
	}
	if r := c.write("PUT", "/api/v1/settings", sess.CSRF, put); r.Code != 200 {
		t.Fatalf("put: %d %s", r.Code, r.Body)
	}
	if land := s.visitor().nav("/"); !strings.Contains(land.Body, "<title>Console gate app.example.test</title>") {
		t.Errorf("the change from the console is not live:\n%s", land.Body)
	}

	// --- a pairing with a QR, and the appearance preview ---
	pr := c.write("POST", "/ui/pairing", sess.CSRF, map[string]any{"name": "From the console"})
	if pr.Code != 201 || !strings.Contains(pr.Body, `"qr":"data:image/svg+xml;base64,`) || !strings.Contains(pr.Body, "knockie://pair?") {
		t.Fatalf("pairing: %d %s", pr.Code, pr.Body)
	}
	pv := c.write("POST", "/ui/preview", sess.CSRF, map[string]any{"page": cur.Settings["page"]})
	var tok struct{ Token string }
	json.Unmarshal([]byte(pv.Body), &tok)
	if pv.Code != 201 || tok.Token == "" {
		t.Fatalf("preview: %d %s", pv.Code, pv.Body)
	}
	if fr := c.do("GET", "/ui/preview/"+tok.Token+"/landing", map[string]string{"Accept": "text/html"}, nil); fr.Code != 200 || !strings.Contains(fr.Body, "Console gate stats.example.com") ||
		!strings.Contains(fr.Header.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Errorf("preview page: %d %v", fr.Code, fr.Header)
	}

	// --- sign out ---
	if r := c.write("POST", "/ui/logout", sess.CSRF, nil); r.Code != 200 {
		t.Errorf("logout: %d", r.Code)
	}
	if r := c.do("GET", "/api/v1/state", nil, nil); r.Code != 401 {
		t.Errorf("after logout: %d", r.Code)
	}
	for _, k := range []string{admin, relay} {
		if strings.Contains(s.out.String(), k) {
			t.Error("a key is in the log")
		}
	}
}

// The default: an admin key is honoured on the console listener (behind the gate) and not on the public app API host,
// so a leaked admin key is not enough on its own.
func TestAdminScopeStaysOffTheAPIHostByDefault(t *testing.T) {
	s := newSystem(t)
	s.env = append(s.env, "KNOCKKNOCKIE_API_ADMIN=false")
	s.start()
	admin := s.newKey("e2e-admin", "admin")
	reader := s.newKey("e2e-reader", "read")
	for _, p := range []string{"/api/v1/keys", "/api/v1/settings", "/api/v1/webhooks"} {
		if code, out := s.bearer(admin, "GET", p, nil); code != 403 || str(out, "error") != "admin_listener_only" {
			t.Errorf("%s on the API host with an admin key: %d %v", p, code, out)
		}
	}
	if code, _ := s.bearer(reader, "GET", "/api/v1/state", nil); code != 200 {
		t.Errorf("a read key still works on the API host: %d", code)
	}
	c := s.console()
	if c.v != nil {
		s.pair(s.phone, "ios")
		s.admit(c.v, "/", "app")
	}
	if r := c.do("GET", "/api/v1/keys", map[string]string{"Authorization": "Bearer " + admin}, nil); r.Code != 200 {
		t.Errorf("the admin key on the console listener: %d %s", r.Code, r.Body)
	}
	if out, err := s.cli("keys"); err != nil || !strings.Contains(out, "e2e-admin") {
		t.Errorf("the CLI (the socket) honours admin: %v %s", err, out)
	}
}
