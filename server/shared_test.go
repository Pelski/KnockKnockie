package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const ssoHost = "id.example.com"

func sharedApps(c *config) {
	c.Apps = []app{
		{ID: "stats", Name: "Stats", Match: []string{"stats.example.com"}},
		{ID: "sso", Name: "Sign-in", Match: []string{ssoHost}, Shared: true},
	}
}

// A shared app comes with every approval: a session with any live grant is let in, and the shared coverage is not a
// grant of its own.
func TestSharedAppIsCoveredByAnyLiveGrantAndByNothingElse(t *testing.T) {
	e := newEnv(t, sharedApps)
	b := e.browser("198.51.100.7")

	if got := b.at(ssoHost, "/login"); got.Code != 403 {
		t.Fatalf("a browser with no grant still has to knock at a shared app: %d", got.Code)
	}
	b.host = testHost
	b.admit(3600) // for stats.example.com only
	if got := b.at(ssoHost, "/login"); got.Code != 200 {
		t.Fatalf("the sign-in host must come with the approval: %d", got.Code)
	}
	if got := b.at("wiki.example.com", "/x"); got.Code != 403 {
		t.Errorf("the shared app must not widen anything else: %d", got.Code)
	}
	if got := b.at("stats.example.com", "/x"); got.Code != 200 {
		t.Errorf("the approved app: %d", got.Code)
	}
	// the session lists the one grant it has; coverage of the shared app is not a grant
	v := e.state()
	if len(v.Sessions) != 1 || len(v.Sessions[0].Grants) != 1 || v.Sessions[0].Grants[0].App != "stats" {
		t.Fatalf("sessions: %+v", v.Sessions)
	}
	// when the grant is over, so is the coverage
	e.clk.Advance(2 * time.Hour)
	if got := b.at(ssoHost, "/login"); got.Code != 403 {
		t.Errorf("the shared app after the only grant expired: %d", got.Code)
	}
}

func TestSharedAppStaysCoveredWhileAnyGrantLives(t *testing.T) {
	e := newEnv(t, sharedApps)
	b := e.browser("198.51.100.7")
	b.admit(600) // stats for ten minutes
	b.host = "wiki.example.com"
	r := b.knock("/")
	if code, msg := e.decide(r.ID, "approve", 7200); code != 200 {
		t.Fatalf("approve: %d %s", code, msg)
	}
	b.nav("/")
	e.clk.Advance(20 * time.Minute) // the first grant is over, the second lives
	if got := b.at(ssoHost, "/x"); got.Code != 200 {
		t.Errorf("a live grant for another app covers the shared app: %d", got.Code)
	}
	if got := b.at("stats.example.com", "/x"); got.Code != 403 {
		t.Errorf("the expired grant: %d", got.Code)
	}
}

func TestKnockingAtASharedAppGrantsOnlyThatApp(t *testing.T) {
	e := newEnv(t, sharedApps)
	b := e.browser("198.51.100.7")
	b.host = ssoHost
	r := b.knock("/")
	if !r.AppShared || r.AppID != "sso" {
		t.Fatalf("the request must say its app is shared: %+v", r)
	}
	var shown *requestView
	for i, p := range e.state().Pending {
		if p.ID == r.ID {
			shown = &e.state().Pending[i]
		}
	}
	if shown == nil || !shown.App.Shared || shown.App.ID != "sso" {
		t.Fatalf("the views show the app as shared: %+v", shown)
	}
	if code, msg := e.decide(r.ID, "approve", 3600); code != 200 {
		t.Fatalf("approve: %d %s", code, msg)
	}
	if got := b.nav("/"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	if got := b.at(ssoHost, "/x"); got.Code != 200 {
		t.Errorf("the shared app after its own approval: %d", got.Code)
	}
	if got := b.at("stats.example.com", "/x"); got.Code != 403 {
		t.Errorf("an approval for a shared app must not open the others: %d", got.Code)
	}
}

func TestBlockRulesBeatSharedCoverage(t *testing.T) {
	e := newEnv(t, func(c *config) {
		sharedApps(c)
		c.BlockStatus = 451
		c.Rules = []rule{{ID: "no-setup", Match: []string{ssoHost + "/admin"}, Action: "block"}}
	})
	b := e.browser("198.51.100.7")
	b.admit(3600)
	if got := b.at(ssoHost, "/login"); got.Code != 200 {
		t.Fatalf("shared coverage: %d", got.Code)
	}
	if got := b.at(ssoHost, "/admin/x"); got.Code != 451 {
		t.Errorf("a block rule wins over shared coverage: %d", got.Code)
	}
}

func TestPathScopedSharedAppAndUncertainPaths(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Apps = []app{{ID: "sso", Name: "Sign-in", Match: []string{"stats.example.com/sso"}, Shared: true}}
	})
	b := e.browser("198.51.100.7")
	b.host = "wiki.example.com"
	b.admit(3600) // an app-scoped grant elsewhere
	b.host = testHost
	if got := b.at(testHost, "/sso/callback"); got.Code != 200 {
		t.Errorf("the shared path: %d", got.Code)
	}
	if got := b.at(testHost, "/sso"); got.Code != 200 {
		t.Errorf("the shared path itself: %d", got.Code)
	}
	if got := b.at(testHost, "/other"); got.Code != 403 {
		t.Errorf("the rest of the host is its own app: %d", got.Code)
	}
	if got := b.at(testHost, "/ssonet"); got.Code != 403 {
		t.Errorf("a path that only starts with the shared one: %d", got.Code)
	}
	// an ambiguous path on a host with a narrower app: which app it is for is not known, so the shared coverage must
	// not apply; only a grant for everything covers it
	if got := b.at(testHost, "/sso/a%2fb"); got.Code != 403 {
		t.Errorf("an uncertain path under shared coverage: %d", got.Code)
	}
	all := e.browser("198.51.100.8")
	all.host = "wiki.example.com"
	all.admitScope(3600, scopeAll)
	if got := all.at(testHost, "/sso/a%2fb"); got.Code != 200 {
		t.Errorf("an uncertain path with a grant for everything: %d", got.Code)
	}
}

func TestSharedFlagInSettingsAndPolicyTest(t *testing.T) {
	e := newEnv(t, sharedApps)
	_, admin := e.newKey("tester", "admin")
	var out struct {
		Notes []string
		App   appRef
	}
	if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": "https://" + ssoHost + "/login", "ip": "198.51.100.7"}, &out); c != 200 {
		t.Fatalf("policy test: %d", c)
	}
	if !out.App.Shared || !strings.Contains(strings.Join(out.Notes, " "), "shared app: covered by any approval") {
		t.Errorf("the test must say the host is shared: %+v", out)
	}
	var plain struct {
		Notes []string
		App   appRef
	}
	if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": "https://stats.example.com/", "ip": "198.51.100.7"}, &plain); c != 200 || plain.App.Shared || strings.Contains(strings.Join(plain.Notes, " "), "shared") {
		t.Errorf("an ordinary app is not shared: %+v", plain)
	}
	// the flag is part of the document, default false and left out when false
	b, _ := json.Marshal(app{ID: "a", Name: "A", Match: []string{"a.example.com"}})
	if strings.Contains(string(b), "shared") {
		t.Errorf("an ordinary app must not carry the flag: %s", b)
	}
	var settings struct{ Settings settingsDoc }
	if c := e.keyCall(admin, "GET", "/api/v1/settings", nil, &settings); c != 200 {
		t.Fatalf("settings: %d", c)
	}
	if len(settings.Settings.Apps) != 2 || settings.Settings.Apps[0].Shared || !settings.Settings.Apps[1].Shared {
		t.Errorf("settings apps: %+v", settings.Settings.Apps)
	}
	// the document can set and clear it
	e.setDoc(func(d *settingsDoc) { d.Apps[0].Shared = true; d.Apps[1].Shared = false })
	if p := e.rt.st.eff().Policy.evaluate("stats.example.com", "/", "198.51.100.7"); !p.App.Shared {
		t.Errorf("the changed document must apply: %+v", p)
	}
	if p := e.rt.st.eff().Policy.evaluate(ssoHost, "/", "198.51.100.7"); p.App.Shared {
		t.Errorf("the cleared flag must apply: %+v", p)
	}
}
