package main

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func (e *env) consoleGet(method, path string, hdr map[string]string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.uiDo(method, path, uiOpts{https: true, headers: hdr})
}

// The console is one page with real addresses: every screen of its route table is served the page (and a state of the
// screen inside it), an unknown address gets the page with a 404 so that the page can say so inside its frame, and
// nothing that is not a navigation is turned into the page.
func TestConsoleAddressesAreServedThePage(t *testing.T) {
	e := newEnv(t)
	html := map[string]string{"Accept": "text/html,application/xhtml+xml,*/*;q=0.8", "Sec-Fetch-Dest": "document", "Sec-Fetch-Mode": "navigate"}
	for _, p := range []string{"/", "/overview", "/rules", "/rules/advanced", "/apps", "/apps/new", "/devices", "/devices/pair", "/keys", "/keys/new", "/webhooks", "/webhooks/new",
		"/appearance", "/limits", "/about", "/guide", "/guide/signin", "/guide/cannot", "/setup"} {
		rec := e.consoleGet("GET", p, html)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<div id="app">`) || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
			t.Errorf("GET %s: %d", p, rec.Code)
		}
		if rec := e.consoleGet("HEAD", p, html); rec.Code != 200 {
			t.Errorf("HEAD %s: %d", p, rec.Code)
		}
		if rec := e.consoleGet("POST", p, html); rec.Code != 405 {
			t.Errorf("POST %s: %d", p, rec.Code)
		}
	}
	// the first-run page is /setup alone: nothing below it is a page
	for _, p := range []string{"/setup/other"} {
		if rec := e.consoleGet("GET", p, nil); rec.Code != 404 || strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	// an address that is no screen: a person following an old link gets the page, with the status that says it is not found
	for _, p := range []string{"/nope", "/rules2", "/guide-x", "/keys/new/extra/deep"} {
		rec := e.consoleGet("GET", p, html)
		wantPage := p == "/keys/new/extra/deep" // a state we do not know, inside a screen that exists: the screen draws itself
		if wantPage && rec.Code != 200 || !wantPage && (rec.Code != 404 || !strings.Contains(rec.Body.String(), `<div id="app">`)) {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	// and nothing else is turned into the page: scripts, images, the API, assets that do not exist, other methods
	for name, c := range map[string]struct {
		path string
		hdr  map[string]string
	}{
		"json":        {"/nope", map[string]string{"Accept": "application/json"}},
		"no accept":   {"/nope", nil},
		"image":       {"/nope", map[string]string{"Accept": "text/html", "Sec-Fetch-Dest": "image"}},
		"asset":       {"/ui/nope.js", html},
		"api":         {"/api/v1/nope", html},
		"favicon.ico": {"/favicon.ico", map[string]string{"Accept": "image/avif,image/*,*/*"}},
	} {
		rec := e.consoleGet("GET", c.path, c.hdr)
		if rec.Code != 404 && rec.Code != 401 || strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("%s %s: %d %.60q", name, c.path, rec.Code, rec.Body.String())
		}
	}
	// only the console listener serves the page: the gate listener and the app API do not
	for _, p := range []string{"/", "/rules", "/guide", "/setup"} {
		g := httptest.NewRequest("GET", p, nil)
		g.Header.Set(secretHdr, testSecret)
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, g)
		if rec.Code != 404 || strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("gate listener %s: %d", p, rec.Code)
		}
		a := httptest.NewRequest("GET", p, nil)
		rec = httptest.NewRecorder()
		e.rt.api.ServeHTTP(rec, a)
		if rec.Code != 404 || strings.Contains(rec.Body.String(), `<div id="app">`) {
			t.Errorf("api listener %s: %d", p, rec.Code)
		}
	}
}

// The page's own route table and the server's agree, and nothing is routed through the fragment any more.
func TestConsoleScriptRouteTable(t *testing.T) {
	b, err := os.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	table := regexp.MustCompile(`const PATHS = \{([^}]*)\}`).FindStringSubmatch(js)
	screens := regexp.MustCompile(`const SCREEN_OF = \{([^}]*)\}`).FindStringSubmatch(js)
	if table == nil || screens == nil {
		t.Fatal("the route tables of the script are not where the test looks")
	}
	paths := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w+): '(/[a-z]*)'`).FindAllStringSubmatch(table[1], -1) {
		paths[m[1]] = m[2]
	}
	if len(paths) != 11 {
		t.Fatalf("PATHS: %v", paths)
	}
	for name, p := range paths {
		first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
		if !consolePages[first] || !consolePage(p) {
			t.Errorf("%s: %s is not served by the console", name, p)
		}
	}
	segs := map[string]string{}
	for _, m := range regexp.MustCompile(`(\w*): '(\w+)'`).FindAllStringSubmatch(screens[1], -1) {
		segs[m[1]] = m[2]
		if !consolePages[m[1]] || m[1] == "setup" || m[1] == "recover" {
			t.Errorf("SCREEN_OF: %q is not a page of the console", m[1])
		}
	}
	for seg := range consolePages {
		if seg != "setup" && seg != "recover" && segs[seg] == "" {
			t.Errorf("the server serves /%s but the script has no screen for it", seg)
		}
	}
	for name := range paths {
		if !strings.Contains(js, "const screens = {") || !regexp.MustCompile(`\b`+name+`: \[`).MatchString(js) {
			t.Errorf("no screen function for %s", name)
		}
	}
	// the navigation items use the table, every screen of NAV has a path, and the fragment carries nothing any more
	for _, m := range regexp.MustCompile(`\['(\w+)', '[A-Za-z ]+', '(?:read|admin)'\]`).FindAllStringSubmatch(js, -1) {
		if paths[m[1]] == "" {
			t.Errorf("NAV names %s, which has no path", m[1])
		}
	}
	for _, bad := range []string{"'#/", "\"#/", "hashchange", "location.hash = "} {
		if strings.Contains(js, bad) {
			t.Errorf("the script still routes through the fragment: %s", bad)
		}
	}
	for _, want := range []string{"history.pushState", "'popstate'", "history.scrollRestoration = 'manual'", "document.title", "h1.focus(", "history.replaceState"} {
		if !strings.Contains(js, want) {
			t.Errorf("the script lacks %s", want)
		}
	}
	// the first-run token page keeps /setup and its fragment, and old bookmarks are converted once at the start: nothing
	// else reads the fragment
	if i := strings.Index(js, "// ---- start ----"); i < 0 || strings.Contains(js[:i], "location.hash") {
		t.Error("location.hash is read outside the start of the script")
	}
}
