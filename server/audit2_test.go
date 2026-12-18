package main

import (
	"bytes"
	"encoding/base64"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// M5: calls without a well-formed token cost nothing, and a valid key is never refused.
func TestBearerLockoutCannotBeUsedToCutOffValidKeys(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("home", scopeRead)
	from := "198.51.100.150"
	for i := 0; i < 50; i++ { // what any web page can make a browser send: no token, a junk token
		e.keyCallFrom("", from, "GET", "/api/v1/state", nil, nil)
		e.keyCallFrom("junk", from, "GET", "/api/v1/state", nil, nil)
	}
	if c := e.keyCallFrom(tok, from, "GET", "/api/v1/state", nil, nil); c != 200 {
		t.Fatalf("a valid key after junk from the same address: %d", c)
	}
	wrong := "kk_" + strings.Repeat("0", 12) + "_" + strings.Repeat("A", 43)
	if c := e.keyCallFrom(wrong, from, "GET", "/api/v1/state", nil, nil); c != 401 {
		t.Errorf("junk must not have used up the guessing budget: %d", c)
	}
	// well-formed guesses do count, and then the address is limited for guessing but not for a valid key
	limited := false
	for i := 0; i < e.cfg.PairAttempts+3; i++ {
		limited = limited || e.keyCallFrom(wrong, from, "GET", "/api/v1/state", nil, nil) == 429
	}
	if !limited {
		t.Error("well-formed wrong tokens are counted")
	}
	if c := e.keyCallFrom(tok, from, "GET", "/api/v1/state", nil, nil); c != 200 {
		t.Errorf("a valid key from a limited address: %d", c)
	}
}

// M6: without api_admin the admin scope is not honoured on the public app API listener (nor the read it implies); the
// console listener and the socket honour it.
func TestAdminScopeIsNotHonouredOnTheAPIHostByDefault(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIAdmin = false })
	_, admin := e.newKey("admin", scopeAdmin)
	_, both := e.newKey("both", scopeAdmin, scopeRead, scopeRelay)
	for _, path := range []string{"/api/v1/keys", "/api/v1/settings", "/api/v1/webhooks", "/api/v1/devices", "/api/v1/meta"} {
		var out struct{ Error string }
		if c := e.keyCall(admin, "GET", path, nil, &out); c != 403 || out.Error != "admin_listener_only" {
			t.Errorf("%s with an admin key on the app API: %d %s", path, c, out.Error)
		}
	}
	var out struct{ Error string }
	if c := e.keyCall(admin, "GET", "/api/v1/state", nil, &out); c != 403 || out.Error != "scope" {
		t.Errorf("admin implies read only where admin is honoured: %d %s", c, out.Error)
	}
	if c := e.keyCall(both, "GET", "/api/v1/state", nil, nil); c != 200 {
		t.Errorf("an explicit read scope still works: %d", c)
	}
	if c := e.keyCall(both, "GET", "/api/v1/keys", nil, nil); c != 403 {
		t.Errorf("the admin scope of that key is not honoured: %d", c)
	}
	// the console listener: Bearer and a signed-in session both honour it
	req := httptest.NewRequest("GET", "/api/v1/keys", nil)
	req.RemoteAddr = "127.0.0.1:1"
	req.Header.Set(secretHdr, testSecret)
	req.Header.Set("Authorization", "Bearer "+admin)
	rec := httptest.NewRecorder()
	e.rt.ui.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Errorf("bearer on the console listener: %d", rec.Code)
	}
	c, _ := e.uiSignIn(admin, true)
	if rec := e.uiDo("GET", "/api/v1/keys", uiOpts{https: true, cookie: c}); rec.Code != 200 {
		t.Errorf("session on the console listener: %d", rec.Code)
	}
	// and the option turns it on
	on := newEnv(t, func(c *config) { c.APIAdmin = true })
	_, adm := on.newKey("admin", scopeAdmin)
	if c := on.keyCall(adm, "GET", "/api/v1/keys", nil, nil); c != 200 {
		t.Errorf("api_admin=true: %d", c)
	}
}

// One body limit: the app API takes 64 KiB; only the console and the socket take a settings document with a logo.
func TestSettingsBodiesAreLimitedOnTheAPIHostOnly(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("admin", scopeAdmin)
	var cur struct {
		ETag     string
		Settings settingsDoc
	}
	if c := e.keyCall(admin, "GET", "/api/v1/settings", nil, &cur); c != 200 {
		t.Fatal(c)
	}
	logo := append(append([]byte{}, defaultLogo...), bytes.Repeat([]byte{0}, 100<<10)...)
	cur.Settings.Page.Logo = base64.StdEncoding.EncodeToString(logo)
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": cur.ETag, "settings": cur.Settings}, nil); c != 413 {
		t.Errorf("a 130 KB settings document on the app API: %d", c)
	}
	c, csrf := e.uiSignIn(admin, true)
	rec := e.uiDo("PUT", "/api/v1/settings", uiOpts{https: true, cookie: c, csrf: csrf, body: map[string]any{"etag": cur.ETag, "settings": cur.Settings}})
	if rec.Code != 200 {
		t.Errorf("the same document on the console: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPatternsThatCanNeverMatchAreRefused(t *testing.T) {
	for _, bad := range []string{"example.com/żółw", "example.com/a?b=1", "example.com/a#b", "example.com/a b", "example.com/ü", "example.com/a|b", "example.com/a\"b", "example.com/<x>", "example.com/a%2Bb", "example.com/%64ocs", "example.com/a{b}", "example.com/a*b"} {
		if _, err := parsePattern(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"example.com/%C5%BC%C3%B3%C5%82w", "example.com/a+b", "example.com/a%2Ab", "example.com/a%7Bb%7D", "example.com/a,b=c", "example.com/user@x:1", "example.com/~u/_a-b.c"} {
		if _, err := parsePattern(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	// the tester takes the path as typed and shows the browser's reading separately
	if _, path, _ := splitTestURL("https://example.com/żółw?x=1"); path != "/żółw" {
		t.Errorf("tester path %q", path)
	}
	if got := browserForm("/żółw a{b}"); got != "/%C5%BC%C3%B3%C5%82w%20a%7Bb%7D" {
		t.Errorf("browser form %q", got)
	}
	if got := browserForm("/a/%2e/b?x"); got != "/a/%2e/b?x" {
		t.Errorf("an escape is left alone: %q", got)
	}
	if _, path, _ := splitTestURL("example.com/a#frag"); path != "/a#frag" {
		t.Errorf("a # stays in the path, as the gate sees it: %q", path)
	}
}

func TestAnAppIdCannotBeAHostName(t *testing.T) {
	_, errs := compilePolicy(nil, []app{{ID: "wiki.example.com", Name: "Wiki", Match: []string{"wiki.example.com/private"}}}, "challenge")
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, ""), "no dot") {
		t.Errorf("a host-shaped app id: %v", errs)
	}
	if _, errs := compilePolicy(nil, []app{{ID: "wiki", Name: "Wiki", Match: []string{"wiki.example.com/private"}}}, "challenge"); len(errs) != 0 {
		t.Errorf("%v", errs)
	}
	// but the implicit app of a host (its own name) can still have its grant ended
	if !validAppID("wiki.example.com") || !validAppID("*") {
		t.Error("endings name implicit apps by host")
	}
}

func TestLineSecondsIsBoundedAndPagesNeverPanic(t *testing.T) {
	_, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LINE_SECONDS": "2305843009213693952"}))
	if !hasProblem(errs, "page_line_seconds") {
		t.Errorf("a huge value: %v", errs)
	}
	_, errs, _ = loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LINE_SECONDS": "3601"}))
	if !hasProblem(errs, "page_line_seconds") {
		t.Errorf("3601: %v", errs)
	}
	_, errs, _ = loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LINE_SECONDS": "3600"}))
	if hasProblem(errs, "page_line_seconds") {
		t.Errorf("3600: %v", errs)
	}
	for _, secs := range []int{0, 1, 3600, 1 << 40} {
		p := newPages(pageConfig{Title: "{host}", Lang: "en", Accent: "#fff", Background: "#000", Text: "#999", Font: "monospace", Landing: "x", Waiting: []string{"a", "b", "c"}, LineSeconds: secs})
		p.render(pageData{Host: "h", Code: "12", ReqID: "id"}, time.Unix(testStart, 0))
	}
}

// The default look of the gate's pages: small, quiet, upper-case, monospace, a big gap under the logo; on the waiting
// page the lines of text come first and the small dots beneath them, still phase-locked to the clock.
func TestTheDefaultLookOfThePages(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	for _, want := range []string{"font:10px/1.8 ui-monospace,SFMono-Regular,Menlo,Consolas,", "text-transform:uppercase", "letter-spacing:.24em", "margin-bottom:40px",
		"repeat(3,6px);gap:3px", "width:6px;height:6px", ".c{display:flex;gap:14px"} {
		if !strings.Contains(land.Body, want) {
			t.Errorf("the default look lacks %q", want)
		}
	}
	r := b.knock("/")
	wait := b.nav("/")
	if wait.Code != 403 || r.ID == "" {
		t.Fatal(wait.Code)
	}
	text, dots := strings.Index(wait.Body, `class="t"`), strings.Index(wait.Body, `class="c"`)
	if text < 0 || dots < 0 || text > dots {
		t.Errorf("the line of text comes first, the dots beneath: text at %d, dots at %d", text, dots)
	}
	if strings.Count(wait.Body, `<div class="g">`) != 2 || !strings.Contains(wait.Body, "animation-delay") || !strings.Contains(wait.Body, `class="l"`) {
		t.Error("two dot squares and phase-locked animations")
	}
	if !strings.Contains(e.cfg.PageFont, "ui-monospace") {
		t.Errorf("the default font stack: %q", e.cfg.PageFont)
	}
}

func TestPushTextsCanNameTheApp(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.PushTitle = "Knock on {app}: {host}"
		c.Apps = []app{{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}}}
	})
	title, _ := e.rt.pusher.compose(request{Host: "stats.example.com", AppName: "Grafana", Code: "12", IP: "198.51.100.7"})
	if title != "Knock on Grafana: stats.example.com" {
		t.Errorf("title %q", title)
	}
	for _, o := range e.cfg.options() {
		if o.key == "push_title" && !strings.Contains(o.doc, "{app}") {
			t.Error("the option text lists {app}")
		}
	}
}

// N4: a missing settings.json next to existing state is as bad as a damaged one; reset_settings warns at every start.
func TestMissingSettingsFileNextToExistingStateRefusesToStart(t *testing.T) {
	e := newEnv(t)
	e.setDoc(func(d *settingsDoc) {
		d.Rules = []rule{{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"}}
	})
	e.rt.st.persist(fDevices | fSessions)
	e.rt.lock.Close()
	if err := os.Remove(filepath.Join(e.dir, "settings.json")); err != nil {
		t.Fatal(err)
	}
	_, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err == nil || !strings.Contains(err.Error(), "reset_settings") || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("a lost settings.json next to devices.json: %v", err)
	}
	e.cfg.ResetSettings = true
	e.logbuf.b.Reset()
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	if !strings.Contains(e.logbuf.String(), "reset_settings is on") {
		t.Errorf("reset_settings must warn at every start: %s", e.logbuf.String())
	}
	if d := rt.st.degradedList(); len(d) != 1 || !strings.Contains(d[0], "missing") {
		t.Errorf("degraded: %v", d)
	}
	_, _, warns := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_RESET_SETTINGS": "true"}))
	if !hasProblem(warns, "reset_settings is on") {
		t.Errorf("config check must warn: %v", warns)
	}
	// a first start (no state at all) just seeds
	fresh := newEnv(t)
	if _, err := os.Stat(filepath.Join(fresh.dir, "settings.json")); err != nil {
		t.Errorf("first start: %v", err)
	}
}

// N5: a press for an ambiguous target on a host with path apps creates no knock, and an app id of "" in an old grant is
// not an everything grant.
func TestUncertainPressesAndEmptyGrants(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Apps = []app{{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}}}
	})
	b := e.browser("198.51.100.7")
	land := b.nav("/x")
	token := strings.TrimPrefix(strings.SplitN(actionOf(t, land.Body), "?", 2)[0], "/_w/")
	if r := b.send("POST", "/_w/"+token+"?r=/x/..%2fgrafana/a", nil); r.Code != 403 || len(e.rt.st.reqs) != 0 {
		t.Errorf("a press for an uncertain target: %d, %d requests", r.Code, len(e.rt.st.reqs))
	}
	// a grant whose app is empty (old state) covers nothing
	b.admit(3600)
	e.rt.st.mu.Lock()
	for _, s := range e.rt.st.sessions {
		s.Grants[0].App = ""
	}
	e.rt.st.mu.Unlock()
	if r := b.at(testHost, "/x/..%2fgrafana/a"); r.Code/100 == 2 {
		t.Errorf("an empty grant covered an uncertain path: %d", r.Code)
	}
}

func TestLandingButtonHasNoUnderlineWhenFocused(t *testing.T) {
	e := newEnv(t)
	land := e.browser("198.51.100.7").nav("/")
	if strings.Contains(land.Body, "underline") || !strings.Contains(land.Body, "button:focus-visible{outline:0;color:#") {
		t.Error("a focused landing line is lighter, never underlined")
	}
}
