package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

type uiOpts struct {
	https   bool // reached through a proxy that says https
	headers map[string]string
	cookie  *http.Cookie
	csrf    string
	host    string // the Host header of a direct (not https) request
	noProxy bool   // no X-KK-Proxy-Secret
	body    any
	raw     string
	ctype   string
}

// uiDo calls the console. By default the request comes through the proxy over https, with the proxy secret.
func (e *env) uiDo(method, path string, o uiOpts) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd *bytes.Reader
	switch {
	case o.raw != "":
		rd = bytes.NewReader([]byte(o.raw))
	case o.body != nil:
		b, _ := json.Marshal(o.body)
		rd = bytes.NewReader(b)
	default:
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "127.0.0.1:40000"
	if !o.https {
		req.Host = "127.0.0.1:8082" // a browser on this machine, at the listener's own address
	}
	if !o.noProxy {
		req.Header.Set(secretHdr, testSecret)
	}
	if o.https {
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-For", "198.51.100.50")
		req.Header.Set("X-Forwarded-Host", "console.example.com")
		req.Host = "console.example.com"
	}
	if o.host != "" {
		req.Host = o.host
	}
	if o.body != nil || o.raw != "" {
		ct := o.ctype
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
	}
	if o.cookie != nil {
		req.AddCookie(o.cookie)
	}
	if o.csrf != "" {
		req.Header.Set("X-CSRF-Token", o.csrf)
	}
	for k, v := range o.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.rt.ui.ServeHTTP(rec, req)
	return rec
}

// uiSignIn opens a console session of the kind a person has after signing in with a passkey (the console is unusable
// without one) and returns its cookie and CSRF token. The ceremony itself is tested in passkeys_test.go; most tests only
// need a signed-in console, so this stands a stored passkey behind the session instead of running it.
func (e *env) uiSignIn(https bool) (*http.Cookie, string) {
	e.t.Helper()
	if e.rt.st.passkeyCount() == 0 {
		k := newSoftKey(e.t, algES256)
		if err := e.rt.st.addPasskey(k.record("Test passkey", "console.example.com", e.clk.Now())); err != nil {
			e.t.Fatal(err)
		}
	}
	id := e.rt.st.listPasskeys()[0].ID
	req := httptest.NewRequest("POST", "/ui/passkey/login/finish", nil)
	if https {
		req.Header.Set("X-Forwarded-Proto", "https")
	}
	rec := httptest.NewRecorder()
	h := e.rt.ui.startSession(rec, req, uiSession{cred: id, asserted: e.clk.Now()})
	for _, c := range rec.Result().Cookies() {
		return c, e.rt.ui.csrf(h)
	}
	e.t.Fatal("no cookie")
	return nil, ""
}

func TestConsoleAssetsAreStrictAndUncached(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/", "/ui/app.js", "/ui/app.css", "/ui/mark.svg", "/ui/favicon-light.svg", "/ui/favicon-dark.svg", "/ui/session", "/nothing"} {
		rec := e.uiDo("GET", path, uiOpts{https: true})
		h := rec.Header()
		if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "DENY" || h.Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s: headers %v", path, h)
		}
		csp := h.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "style-src 'self'", "frame-ancestors 'none'", "form-action 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP lacks %s: %s", path, want, csp)
			}
		}
		if strings.Contains(csp, "unsafe") || strings.Contains(csp, "*") {
			t.Errorf("%s: loose CSP %s", path, csp)
		}
		if h.Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: no HSTS over https", path)
		}
	}
	index := e.uiDo("GET", "/", uiOpts{https: true})
	if index.Code != 200 {
		t.Fatal(index.Code)
	}
	body := index.Body.String()
	inline := false
	for _, tag := range regexp.MustCompile(`(?i)<script[^>]*>`).FindAllString(body, -1) {
		inline = inline || !strings.Contains(tag, "src=")
	}
	if inline || regexp.MustCompile(`(?i)\son[a-z]+=`).MatchString(body) || strings.Contains(body, "style=") || strings.Contains(body, "javascript:") {
		t.Errorf("inline code in the page:\n%s", body)
	}
	js := e.uiDo("GET", "/ui/app.js", uiOpts{https: true}).Body.String()
	if strings.Contains(js, "innerHTML") || strings.Contains(js, "outerHTML") || strings.Contains(js, "insertAdjacentHTML") || strings.Contains(js, "document.write") || strings.Contains(js, "eval(") || strings.Contains(js, "localStorage") {
		t.Error("the console script builds markup from strings, evals, or stores something in the browser")
	}
	if !strings.HasPrefix(e.uiDo("GET", "/ui/app.js", uiOpts{https: true}).Header().Get("Content-Type"), "text/javascript") {
		t.Error("script content type")
	}
	// plain http on loopback has no HSTS
	if e.uiDo("GET", "/", uiOpts{}).Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS over plain http")
	}
	// the proxy secret is required when one is set
	if rec := e.uiDo("GET", "/", uiOpts{https: true, noProxy: true}); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Errorf("without the proxy secret: %d", rec.Code)
	}
}

func TestConsoleSignInAndCookies(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	_, relay := e.newKey("relay-only", scopeRelay)
	var first string
	for name, body := range map[string]map[string]string{
		"wrong":      {"key": "kk_" + strings.Repeat("0", 12) + "_" + strings.Repeat("A", 43)},
		"empty":      {"key": ""},
		"relay only": {"key": relay}, // a key with no read cannot see anything
	} {
		rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: body})
		if rec.Code != 401 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if first == "" {
			first = rec.Body.String()
		} else if rec.Body.String() != first {
			t.Errorf("%s: a different answer %q", name, rec.Body.String())
		}
	}
	// over https (through the proxy): __Host- prefix, Secure, Path=/, no Domain, HttpOnly, SameSite=Strict
	c, csrf := e.uiSignIn(true)
	if c.Name != "__Host-kk_ui" || !c.Secure || !c.HttpOnly || c.Path != "/" || c.Domain != "" || c.SameSite != http.SameSiteStrictMode || c.MaxAge <= 0 || csrf == "" {
		t.Errorf("cookie: %+v", c)
	}
	if strings.Contains(c.Value, admin) {
		t.Error("the cookie holds the key")
	}
	// directly on loopback over http: a plain name, still HttpOnly and Strict
	c2, _ := e.uiSignIn(false)
	if c2.Name != "kk_ui" || c2.Secure || !c2.HttpOnly || c2.SameSite != http.SameSiteStrictMode {
		t.Errorf("loopback cookie: %+v", c2)
	}
	// plain http through a proxy (a visitor on http): refused
	rec := e.uiDo("POST", "/ui/login", uiOpts{body: map[string]string{"key": admin}, headers: map[string]string{"X-Forwarded-For": "198.51.100.50", "X-Forwarded-Proto": "http"}})
	if rec.Code != 403 || !strings.Contains(rec.Body.String(), "https_required") {
		t.Errorf("sign-in over plain http via a proxy: %d %s", rec.Code, rec.Body.String())
	}
	// a plain-named cookie is not accepted over https, and the __Host- one is not accepted over http
	if rec := e.uiDo("GET", "/ui/session", uiOpts{https: true, cookie: &http.Cookie{Name: "kk_ui", Value: c2.Value}}); rec.Code != 401 {
		t.Errorf("plain cookie over https: %d", rec.Code)
	}
	if rec := e.uiDo("GET", "/ui/session", uiOpts{cookie: &http.Cookie{Name: "__Host-kk_ui", Value: c.Value}}); rec.Code != 401 {
		t.Errorf("__Host- cookie over http: %d", rec.Code)
	}
	if rec := e.uiDo("GET", "/ui/session", uiOpts{https: true, cookie: c}); rec.Code != 200 || !strings.Contains(rec.Body.String(), csrf) {
		t.Errorf("session: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(e.logbuf.String(), admin) || strings.Contains(e.logbuf.String(), c.Value) {
		t.Error("a key or a session value is in the log")
	}
}

func TestConsoleSignInIsRateLimited(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	limited := false
	for i := 0; i < e.cfg.PairAttempts+3; i++ {
		rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": "kk_" + strings.Repeat("0", 12) + "_" + strings.Repeat("A", 43)}})
		limited = limited || rec.Code == 429
	}
	if !limited {
		t.Error("failed sign-ins are limited per address")
	}
	if rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": admin}}); rec.Code != 200 {
		t.Errorf("a valid key is never refused, whatever the address did before: %d", rec.Code)
	}
	// another address is not affected
	rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": admin}, headers: map[string]string{"X-Forwarded-For": "198.51.100.99"}})
	if rec.Code != 200 {
		t.Errorf("another address: %d", rec.Code)
	}
}

func TestConsoleWritesNeedCSRFAndTheSameOrigin(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.uiSignIn(true)
	var cur struct {
		ETag     string
		Settings settingsDoc
	}
	rec := e.uiDo("GET", "/api/v1/settings", uiOpts{https: true, cookie: c})
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	json.Unmarshal(rec.Body.Bytes(), &cur)
	cur.Settings.Page.Title = "From the console"
	put := func(o uiOpts) int {
		o.https = true
		o.cookie = c
		o.body = map[string]any{"etag": cur.ETag, "settings": cur.Settings}
		return e.uiDo("PUT", "/api/v1/settings", o).Code
	}
	if code := put(uiOpts{}); code != 403 {
		t.Errorf("no CSRF token: %d", code)
	}
	if code := put(uiOpts{csrf: strings.Repeat("0", 64)}); code != 403 {
		t.Errorf("wrong CSRF token: %d", code)
	}
	if code := put(uiOpts{csrf: csrf, headers: map[string]string{"Origin": "https://evil.example.org"}}); code != 403 {
		t.Errorf("cross origin: %d", code)
	}
	if code := put(uiOpts{csrf: csrf, headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}); code != 403 {
		t.Errorf("cross site: %d", code)
	}
	if code := put(uiOpts{csrf: csrf, ctype: "text/plain"}); code != 415 {
		t.Errorf("a form-style content type: %d", code)
	}
	if e.rt.st.eff().doc.Page.Title == "From the console" {
		t.Fatal("a refused write was applied")
	}
	if code := put(uiOpts{csrf: csrf, headers: map[string]string{"Origin": "https://console.example.com", "Sec-Fetch-Site": "same-origin"}}); code != 200 {
		t.Errorf("a proper write: %d", code)
	}
	if e.rt.st.eff().doc.Page.Title != "From the console" {
		t.Error("the write was not applied")
	}
	// a CSRF token belongs to its session
	c2, csrf2 := e.uiSignIn(true)
	_ = c2
	if code := put(uiOpts{csrf: csrf2}); code != 403 {
		t.Errorf("another session's token: %d", code)
	}
	// reads need no token but do need the session
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true}); rec.Code != 401 {
		t.Errorf("no session: %d", rec.Code)
	}
	// logout also needs the token and ends the session
	if rec := e.uiDo("POST", "/ui/logout", uiOpts{https: true, cookie: c}); rec.Code != 403 {
		t.Errorf("logout without a token: %d", rec.Code)
	}
	if rec := e.uiDo("POST", "/ui/logout", uiOpts{https: true, cookie: c, csrf: csrf}); rec.Code != 200 {
		t.Errorf("logout: %d", rec.Code)
	}
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 401 {
		t.Errorf("the session survived the logout: %d", rec.Code)
	}
}

func TestConsoleSessionsExpireAndFollowTheirPasskey(t *testing.T) {
	e := newEnv(t)
	c, _ := e.uiSignIn(true)
	e.clk.t = e.clk.t.Add(uiIdle - time.Minute)
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 200 {
		t.Fatalf("within the idle time: %d", rec.Code)
	}
	// the page's own polling is not activity: reading the state again and again does not keep the session alive (L1)
	if rec := e.uiDo("GET", "/api/v1/keys", uiOpts{https: true, cookie: c}); rec.Code != 200 { // a real call: activity
		t.Fatalf("keys: %d", rec.Code)
	}
	e.clk.t = e.clk.t.Add(uiIdle - time.Minute)
	if rec := e.uiDo("GET", "/api/v1/keys", uiOpts{https: true, cookie: c}); rec.Code != 200 {
		t.Fatalf("activity keeps it alive: %d", rec.Code)
	}
	e.clk.t = e.clk.t.Add(uiIdle + time.Minute)
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 401 {
		t.Errorf("idle: %d", rec.Code)
	}
	c, _ = e.uiSignIn(true)
	for i := 0; i < 60; i++ { // busy, but never longer than the absolute limit
		e.clk.t = e.clk.t.Add(uiIdle - time.Minute)
		if rec := e.uiDo("GET", "/api/v1/keys", uiOpts{https: true, cookie: c}); rec.Code == 401 {
			if elapsed := time.Duration(i+1) * (uiIdle - time.Minute); elapsed < uiAbsolute {
				t.Errorf("ended early after %v", elapsed)
			}
			goto absolute
		}
	}
	t.Error("a session must not outlive the absolute limit")
absolute:
	c, _ = e.uiSignIn(true)
	if err := e.rt.st.removePasskey(e.rt.st.listPasskeys()[0].ID, false); err != nil {
		t.Fatal(err)
	}
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 401 {
		t.Errorf("a removed passkey's session: %d", rec.Code)
	}
	// the number of console sessions is bounded
	for i := 0; i < maxUISessions+5; i++ {
		e.uiSignIn(true)
		e.rt.ui.signins = newWindowLimiter(e.clk.Now, 1000, time.Minute, 100)
	}
	e.rt.ui.mu.Lock()
	n := len(e.rt.ui.sessions)
	e.rt.ui.mu.Unlock()
	if n > maxUISessions {
		t.Errorf("%d console sessions", n)
	}
}

func TestConsoleActsAsTheOwnerAndBearerKeysKeepTheirScopes(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.uiSignIn(true)
	for _, path := range []string{"/api/v1/state", "/api/v1/settings", "/api/v1/keys", "/api/v1/devices", "/api/v1/webhooks"} {
		if rec := e.uiDo("GET", path, uiOpts{https: true, cookie: c}); rec.Code != 200 {
			t.Errorf("%s from the console: %d", path, rec.Code)
		}
	}
	if rec := e.uiDo("POST", "/ui/pairing", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{}}); rec.Code != 201 {
		t.Errorf("pairing from the console: %d", rec.Code)
	}
	// a key that only reads cannot sign in to the console (it could not register a passkey)
	_, read := e.newKey("watcher", scopeRead)
	if rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": read}}); rec.Code == 200 {
		t.Error("a read key signed in")
	}
	// a bearer key works on the console listener too (scripts), with no cookie and no CSRF, with its own scopes
	bearer := func(token, path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "127.0.0.1:1"
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		e.rt.ui.ServeHTTP(rec, req)
		return rec.Code
	}
	_, admin := e.newKey("script", scopeAdmin)
	if code := bearer(admin, "/api/v1/keys"); code != 200 {
		t.Errorf("bearer on the console listener: %d", code)
	}
	if code := bearer(read, "/api/v1/state"); code != 200 {
		t.Errorf("read key, state: %d", code)
	}
	if code := bearer(read, "/api/v1/keys"); code != 403 {
		t.Errorf("read key, keys: %d", code)
	}
}

func TestConsolePairingGivesAScriptFreeQR(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.uiSignIn(true)
	rec := e.uiDo("POST", "/ui/pairing", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{"name": "Phone"}})
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var p struct{ ID, Link, Code, QR string }
	json.Unmarshal(rec.Body.Bytes(), &p)
	if !strings.HasPrefix(p.QR, "data:image/svg+xml;base64,") || !strings.HasPrefix(p.Link, "knockknockie") && !strings.HasPrefix(p.Link, "knockie://pair?") || p.Code == "" {
		t.Fatalf("pairing: %+v", p)
	}
	svg := decodeDataURL(t, p.QR)
	if strings.Contains(svg, "<script") || strings.Contains(svg, "href") || strings.Contains(svg, "on") && strings.Contains(svg, "onload") {
		t.Error("the QR image must hold no script or reference")
	}
	if !strings.HasPrefix(svg, "<svg") {
		t.Error(svg[:20])
	}
}

func TestConsolePreviewRendersTheGatesPageFromADraft(t *testing.T) {
	e := newEnv(t)
	c, csrf := e.uiSignIn(true)
	_, doc, _ := e.rt.st.set.current()
	page := doc.Page
	page.Title = "Draft title for {host}"
	page.Accent = "#ff8800"
	rec := e.uiDo("POST", "/ui/preview", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{"page": page}})
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var tok struct{ Token string }
	json.Unmarshal(rec.Body.Bytes(), &tok)
	for _, state := range []string{"landing", "waiting"} {
		r := e.uiDo("GET", "/ui/preview/"+tok.Token+"/"+state, uiOpts{https: true, cookie: c})
		if r.Code != 200 || !strings.Contains(r.Body.String(), "Draft title for stats.example.com") || !strings.Contains(r.Body.String(), "#ff8800") {
			t.Errorf("%s: %d %s", state, r.Code, r.Body.String())
		}
		csp := r.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "frame-ancestors 'self'") || strings.Contains(csp, "script-src") || strings.Contains(csp, "unsafe") || r.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("%s: framing policy %q %q", state, csp, r.Header().Get("X-Frame-Options"))
		}
	}
	if e.rt.st.eff().doc.Page.Title == page.Title {
		t.Error("a preview must not change the live settings")
	}
	if r := e.uiDo("GET", "/ui/preview/"+tok.Token+"/landing", uiOpts{https: true}); r.Code != 401 {
		t.Errorf("a preview needs the session: %d", r.Code)
	}
	if r := e.uiDo("GET", "/ui/preview/nope/landing", uiOpts{https: true, cookie: c}); r.Code != 404 {
		t.Errorf("unknown token: %d", r.Code)
	}
	bad := page
	bad.Accent = "javascript:alert(1)"
	if r := e.uiDo("POST", "/ui/preview", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{"page": bad}}); r.Code != 400 {
		t.Errorf("an invalid draft: %d", r.Code)
	}
	for i := 0; i < maxPreviews+3; i++ {
		e.uiDo("POST", "/ui/preview", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{"page": page}})
	}
	e.rt.ui.mu.Lock()
	n := len(e.rt.ui.previews)
	e.rt.ui.mu.Unlock()
	if n > maxPreviews {
		t.Errorf("%d previews kept", n)
	}
	e.clk.t = e.clk.t.Add(previewLife + time.Minute)
	if r := e.uiDo("GET", "/ui/preview/"+tok.Token+"/landing", uiOpts{https: true, cookie: c}); r.Code != 401 && r.Code != 404 {
		t.Errorf("an old preview: %d", r.Code)
	}
}

func TestConsoleCannotBeUsedAsAnOpenGate(t *testing.T) {
	// the gate paths do not exist on the console listener
	e := newEnv(t)
	for _, p := range []string{"/verify", "/page", "/v1/state", "/healthz"} {
		if rec := e.uiDo("GET", p, uiOpts{https: true}); rec.Code != 404 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

var stdB64 = base64.StdEncoding

func decodeDataURL(t *testing.T, s string) string {
	t.Helper()
	_, b64s, _ := strings.Cut(s, "base64,")
	b, err := b64.DecodeString(strings.TrimRight(b64s, "="))
	if err != nil {
		bb, err2 := stdB64.DecodeString(b64s)
		if err2 != nil {
			t.Fatal(err)
		}
		return string(bb)
	}
	return string(b)
}

func TestConsolePollingDoesNotKeepASessionAlive(t *testing.T) {
	e := newEnv(t)
	c, _ := e.uiSignIn(true)
	for i := 0; i < 3; i++ { // the Overview polls every 15 s; here every 10 minutes, past the 15 minute idle limit
		e.clk.t = e.clk.t.Add(10 * time.Minute)
		rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c})
		if i < 1 && rec.Code != 200 {
			t.Fatalf("poll %d: %d", i, rec.Code)
		}
		if i == 1 && rec.Code != 401 {
			t.Errorf("a console left open with only its own polling must sign out: %d", rec.Code)
		}
	}
	c, _ = e.uiSignIn(true)
	e.clk.t = e.clk.t.Add(10 * time.Minute)
	e.uiDo("GET", "/api/v1/pairings/abc", uiOpts{https: true, cookie: c}) // polling as well
	e.uiDo("GET", "/api/v1/devices", uiOpts{https: true, cookie: c})      // a person clicking
	e.clk.t = e.clk.t.Add(10 * time.Minute)
	if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 200 {
		t.Errorf("a click keeps it alive: %d", rec.Code)
	}
}

// With proxy_secret set, a browser on this machine reaches a loopback admin listener directly; anything that comes with
// proxy headers, or reaches a listener bound beyond loopback, needs the secret.
func TestConsoleOnLoopbackNeedsNoSecretFromTheLocalBrowser(t *testing.T) {
	e := newEnv(t)
	if rec := e.uiDo("GET", "/", uiOpts{noProxy: true}); rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="app"`) {
		t.Errorf("a direct loopback connection: %d", rec.Code)
	}
	for name, hdr := range map[string]map[string]string{
		"X-Forwarded-For":  {"X-Forwarded-For": "198.51.100.50"},
		"X-Forwarded-Host": {"X-Forwarded-Host": "console.example.com"},
		"Forwarded":        {"Forwarded": "for=198.51.100.50"},
	} {
		if rec := e.uiDo("GET", "/", uiOpts{noProxy: true, headers: hdr}); rec.Code != 404 {
			t.Errorf("%s without the secret: %d", name, rec.Code)
		}
		if rec := e.uiDo("GET", "/", uiOpts{headers: hdr}); rec.Code != 200 {
			t.Errorf("%s with the secret: %d", name, rec.Code)
		}
	}
	// a Host that is not a loopback name with the listener's port is not the owner's browser (a headerless local
	// forwarder, or a page that reached the listener by DNS rebinding)
	for name, f := range map[string]func(*http.Request){
		"another host name":   func(r *http.Request) { r.Host = "console.example.com" },
		"no port":             func(r *http.Request) { r.Host = "127.0.0.1" },
		"another port":        func(r *http.Request) { r.Host = "127.0.0.1:9999" },
		"a lookalike":         func(r *http.Request) { r.Host = "127.0.0.1.example.com:8082" },
		"a cross-site Origin": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.org") },
		"another origin port": func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:9999") },
		"cross-site fetch":    func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = "127.0.0.1:8082"
		f(req)
		rec := httptest.NewRecorder()
		e.rt.ui.ServeHTTP(rec, req)
		if rec.Code != 404 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	for _, host := range []string{"localhost:8082", "[::1]:8082", "LOCALHOST:8082"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = host
		req.Header.Set("Origin", "http://"+host)
		rec := httptest.NewRecorder()
		e.rt.ui.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("%s: %d", host, rec.Code)
		}
	}
	// sign-in over plain http is accepted only from that same local browser
	_, admin0 := e.newKey("console0", scopeAdmin)
	bad := httptest.NewRequest("POST", "/ui/login", strings.NewReader(`{"key":"`+admin0+`"}`))
	bad.RemoteAddr = "127.0.0.1:40000"
	bad.Host = "console.example.com"
	bad.Header.Set("Content-Type", "application/json")
	bad.Header.Set(secretHdr, testSecret)
	brec := httptest.NewRecorder()
	e.rt.ui.ServeHTTP(brec, bad)
	if brec.Code != 403 || !strings.Contains(brec.Body.String(), "https_required") {
		t.Errorf("a headerless forwarder must not get a plain-http sign-in: %d %s", brec.Code, brec.Body.String())
	}
	// a peer that is not loopback needs it too
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "198.51.100.9:4000"
	rec := httptest.NewRecorder()
	e.rt.ui.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("a remote peer without the secret: %d", rec.Code)
	}
	// a listener bound beyond loopback never waives it, even for a local connection
	wide := newEnv(t, func(c *config) { c.AdminListen = "0.0.0.0:8082" })
	if rec := wide.uiDo("GET", "/", uiOpts{noProxy: true}); rec.Code != 404 {
		t.Errorf("a non-loopback bind, direct local connection without the secret: %d", rec.Code)
	}
	if rec := wide.uiDo("GET", "/", uiOpts{}); rec.Code != 200 {
		t.Errorf("a non-loopback bind with the secret: %d", rec.Code)
	}
	// and signing in over that direct connection works (plain http on loopback)
	_, admin := e.newKey("console", scopeAdmin)
	rec2 := e.uiDo("POST", "/ui/login", uiOpts{noProxy: true, body: map[string]string{"key": admin}})
	if rec2.Code != 200 {
		t.Errorf("sign in directly: %d %s", rec2.Code, rec2.Body.String())
	}
}

// The console script appends children only through put(), which skips null (Element.append(null) writes the text
// "null" into the page, as the Rules screen once did); children are replaced through fill() for the same reason; and
// nothing sets inline style markup (the CSP forbids it). Long values in the timeline are cut with an ellipsis, with the
// full value in a title.
func TestConsoleScriptAndStyleDetails(t *testing.T) {
	e := newEnv(t)
	js := e.uiDo("GET", "/ui/app.js", uiOpts{https: true}).Body.String()
	if n := strings.Count(js, ".append("); n != 1 {
		t.Errorf("%d direct append calls; only put() may append", n)
	}
	if !strings.Contains(js, "function put(parent, ...kids)") || !strings.Contains(js, "kid === null") {
		t.Error("put() must skip null")
	}
	if n := regexp.MustCompile(`replaceChildren\([^)]`).FindAllString(js, -1); len(n) != 0 {
		t.Errorf("replaceChildren with children writes the text null for a null child; use fill(): %v", n)
	}
	for _, bad := range []string{"setAttribute('style'", `setAttribute("style"`, "cssText", "style=\""} {
		if strings.Contains(js, bad) {
			t.Errorf("inline style markup: %s", bad)
		}
	}
	css := e.uiDo("GET", "/ui/app.css", uiOpts{https: true}).Body.String()
	for _, want := range []string{".trunc{overflow:hidden;text-overflow:ellipsis;white-space:nowrap", ".ev .l1", "prefers-color-scheme:dark", ":focus-visible", "prefers-reduced-motion"} {
		if !strings.Contains(css, want) {
			t.Errorf("the style lacks %q", want)
		}
	}
	if !strings.Contains(js, "title: o[0] + ' · ' + when(e.at)") {
		t.Error("timeline rows carry what happened and when as a title")
	}
}
