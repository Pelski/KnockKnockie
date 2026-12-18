//go:build e2e

package e2e

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

// TestFirstRunSetup: with no admin key the server prints a one-time link; the console's setup page makes the first key
// from it, the gate lets that page through for no one else, and the link is spent.
func TestFirstRunSetup(t *testing.T) {
	s := newSystem(t)
	s.env = append(s.env, "KNOCKKNOCKIE_CONSOLE_URL=https://"+consoleHost)
	s.start()
	m := regexp.MustCompile(`https://` + regexp.QuoteMeta(consoleHost) + `/setup#([A-Za-z0-9_-]{43})`).FindStringSubmatch(s.out.String())
	if m == nil {
		t.Fatalf("no setup link in the output:\n%s", s.out.String())
	}
	token := m[1]
	if !strings.Contains(s.out.String(), `"event":"setup_link_issued"`) {
		t.Error("the log event is missing")
	}
	for _, line := range strings.Split(s.out.String(), "\n") {
		if strings.HasPrefix(line, "{") && strings.Contains(line, token) {
			t.Errorf("the token is in the structured log: %s", line)
		}
	}
	c := s.console()

	if page := c.do("GET", "/setup", map[string]string{"Accept": "text/html"}, nil); page.Code != 200 || !strings.Contains(page.Body, `<div id="app">`) {
		t.Fatalf("the setup page: %d", page.Code)
	}
	if js := c.do("GET", "/ui/app.js", nil, nil); js.Code != 200 {
		t.Fatalf("the script of the setup page: %d", js.Code)
	}
	if c.v != nil {
		// behind a real proxy: nothing but the setup page is open to a stranger
		if r := c.v.nav("/"); r.Code != 403 || strings.Contains(r.Body, `id="app"`) {
			t.Fatalf("the console is not open to a stranger: %d", r.Code)
		}
		if r := c.v.fetch("/api/v1/state"); r.Code != 403 {
			t.Fatalf("the API of the console host is not open: %d", r.Code)
		}
	}
	if c.v == nil {
		// direct: the console is one page with real addresses, and an address that is no screen says so inside the page
		for p, want := range map[string]int{"/rules": 200, "/guide/signin": 200, "/overview": 200, "/nope": 404} {
			if r := c.do("GET", p, map[string]string{"Accept": "text/html"}, nil); r.Code != want || !strings.Contains(r.Body, `<div id="app">`) {
				t.Errorf("console %s: %d", p, r.Code)
			}
		}
	} else {
		// behind the gate: the first-run window is /setup and the few files it needs, no screen of the console
		for _, p := range []string{"/rules", "/guide", "/guide/signin", "/overview"} {
			if r := c.v.nav(p); r.Code != 403 || strings.Contains(r.Body, `id="app"`) {
				t.Errorf("console %s at the gate: %d", p, r.Code)
			}
		}
	}
	if r := c.write("POST", "/ui/setup", "", map[string]string{"token": "wrong"}); r.Code != 403 {
		t.Fatalf("a wrong token: %d %s", r.Code, r.Body)
	}
	r := c.write("POST", "/ui/setup", "", map[string]string{"token": token})
	if r.Code != 200 {
		t.Fatalf("setup: %d %s\n%s", r.Code, r.Body, s.out.String())
	}
	var out struct {
		Key             string `json:"key"`
		Name            string `json:"name"`
		PasskeyRequired bool   `json:"passkeyRequired"`
	}
	json.Unmarshal([]byte(r.Body), &out)
	if !keyRe.MatchString(out.Key) || !out.PasskeyRequired {
		t.Fatalf("the first key: %+v", out)
	}
	// signed in, and the key works as a bearer key
	if sess := c.do("GET", "/ui/session", nil, nil); sess.Code != 200 || !strings.Contains(sess.Body, `"name":"Console"`) {
		t.Fatalf("session after setup: %d %s", sess.Code, sess.Body)
	}
	if code, _ := s.bearer(out.Key, "GET", "/api/v1/status", nil); code != 200 {
		t.Fatalf("the new key on the API: %d", code)
	}
	// spent: the token is refused and the window is shut
	if r := c.write("POST", "/ui/setup", "", map[string]string{"token": token}); r.Code != 403 {
		t.Errorf("the link works once: %d", r.Code)
	}
	if c.v != nil {
		stranger := s.visitor()
		stranger.host = consoleHost
		if r := stranger.nav("/setup"); r.Code != 403 {
			t.Errorf("the gate shuts the setup page with the window: %d", r.Code)
		}
	}
}
