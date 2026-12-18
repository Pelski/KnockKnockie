//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

const wikiHost = "wiki.example.test"

var jsonAccept = map[string]string{"Accept": "application/json"}

// pendingFor waits for the pending request of a host (one address has at most one pending request at a time).
func (s *system) pendingFor(host string) map[string]any {
	s.t.Helper()
	for i := 0; i < 150; i++ {
		for _, p := range s.pending() {
			if str(p, "host") == host {
				return p
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.t.Fatalf("no pending request for %s\n%s", host, s.out.String())
	return nil
}

// admit asks for uri as the visitor, has the phone approve with the scope, and collects the session. It returns the
// request the phone saw.
func (s *system) admit(v *visitor, uri, scope string) map[string]any {
	s.t.Helper()
	land := v.nav(uri)
	if land.Code != 403 || !strings.Contains(land.Body, "autofocus") {
		s.t.Fatalf("landing for %s%s: %d %q", v.host, uri, land.Code, land.Body)
	}
	if p := v.press(land.Body); p.Code != 303 {
		s.t.Fatalf("press: %d", p.Code)
	}
	req := s.pendingFor(v.host)
	app, _ := req["app"].(map[string]any)
	if code, out := s.decideScope(str(req, "id"), str(req, "challenge"), str(req, "code"), str(app, "id"), str(req, "host"), str(req, "ip"), "approve", 3600, scope); code != 200 {
		s.t.Fatalf("approve: %d %v", code, out)
	}
	if got := v.nav(uri); got.Code != 303 {
		s.t.Fatalf("collect: %d %q", got.Code, got.Body)
	}
	return req
}

func (v *visitor) fetch(uri string) result { return v.send("GET", uri, jsonAccept, nil) }

func (v *visitor) mustPass(uri string) {
	v.s.t.Helper()
	if r := v.fetch(uri); r.Code != 200 || !r.Upstream {
		v.s.t.Errorf("%s%s: %d, want the app", v.host, uri, r.Code)
	}
}

func (v *visitor) mustChallenge(uri string) {
	v.s.t.Helper()
	if r := v.fetch(uri); r.Code != 403 || r.Upstream {
		v.s.t.Errorf("%s%s: %d, want a refusal", v.host, uri, r.Code)
	}
}

func (v *visitor) mustBlock(uri string) {
	v.s.t.Helper()
	if r := v.fetch(uri); r.Code != 404 || r.Upstream {
		v.s.t.Errorf("%s%s: %d, want the block status 404", v.host, uri, r.Code)
	}
}

// Rules with paths, ambiguous paths, apps, grants added to a session, scope all, and ending one grant: all through the
// real binary (and behind each proxy, when one is used).
func TestPolicyAndGrants(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")

	v := s.visitor()
	// --- rules with paths: allow, block, and paths that must never be allowed by a path rule ---
	v.mustPass("/public/app.css")
	v.mustPass("/public")
	v.mustChallenge("/publicity")
	for _, p := range []string{"/private", "/private/x", "/public/../private", "/private/%2e%2e/private", "/public/%2e%2e/private/x"} {
		v.mustBlock(p)
	}
	for _, p := range []string{"/public/a%2fb", "/public/..%2fprivate", "/public\\..\\x", "/public/%2e%2e", "/public;x/../y"} {
		if r := v.fetch(p); r.Upstream {
			t.Errorf("the ambiguous path %q reached the app", p)
		}
	}
	if s.upstream.count() != 2 {
		t.Fatalf("the app was reached %d times by rules alone, want 2", s.upstream.count())
	}

	// --- apps: an approval is for one app; a browser with a session gains a grant, and keeps one session ---
	v2 := s.visitor()
	req := s.admit(v2, "/docs/x", "app")
	if app, _ := req["app"].(map[string]any); str(app, "id") != "docs" || str(app, "name") != "Docs" {
		t.Fatalf("the docs app: %v", req["app"])
	}
	v2.mustPass("/docs/y")
	v2.mustChallenge("/other")
	v2.mustChallenge("/docsx") // not the same segment
	before := v2.cookies["__Secure-w"]
	req = s.admit(v2, "/other", "app")
	if app, _ := req["app"].(map[string]any); str(app, "id") != appHost {
		t.Fatalf("the implicit app of a host is the host: %v", req["app"])
	}
	if v2.cookies["__Secure-w"] == before || v2.cookies["__Secure-w"] == "" {
		t.Fatal("a grant must renew the cookie value")
	}
	v2.mustPass("/docs/y")
	v2.mustPass("/other")
	v2.host = wikiHost
	v2.mustChallenge("/")
	s.admit(v2, "/", "app")
	v2.mustPass("/page")
	v2.host = "third.example.test"
	v2.mustChallenge("/")
	// the old cookie value stops working
	old := s.visitor()
	old.cookies["__Secure-w"] = before
	old.mustChallenge("/docs/y")

	// --- block beats a session ---
	v2.host = appHost
	v2.mustBlock("/private/secret")

	// --- one session with three grants, shown to the phone ---
	_, st := s.signedAPI(s.phone, "GET", "/v1/state", nil)
	sessions, _ := st["sessions"].([]any)
	var mine map[string]any
	for _, x := range sessions {
		m := x.(map[string]any)
		if g, _ := m["grants"].([]any); len(g) == 3 {
			mine = m
		}
	}
	if mine == nil {
		t.Fatalf("no session with three grants: %v", st["sessions"])
	}
	// --- the phone ends one grant (the signature names the app), the others stay ---
	sid, challenge := str(mine, "id"), str(mine, "challenge")
	end := func(appID string) int {
		msg := fmt.Sprintf("kk-end-grant-v1\n%s\n%s\n%s", sid, challenge, appID)
		code, _ := s.signedAPI(s.phone, "POST", "/v1/endings", map[string]any{"sessionId": sid, "appId": appID, "signature": s.phone.sign(msg)})
		return code
	}
	if c := end("nope"); c != 404 {
		t.Errorf("ending a grant the session does not have: %d", c)
	}
	if c := end("docs"); c != 200 {
		t.Fatalf("end grant: %d", c)
	}
	v2.mustChallenge("/docs/y")
	v2.mustPass("/other")
	v2.host = wikiHost
	v2.mustPass("/")

	// --- scope all: one approval for every app ---
	v3 := s.visitor()
	v3.host = "stats.example.test"
	s.admit(v3, "/", "all")
	for _, h := range []string{"stats.example.test", appHost, wikiHost, "anything.example.test"} {
		v3.host = h
		v3.mustPass("/x")
	}
	v3.host = appHost
	v3.mustBlock("/private") // all means all the apps, not the rules

	// --- the visitor cannot widen a session: a ticket from another browser adds nothing to this one ---
	thief := s.visitor()
	thief.host = "wiki2.example.test"
	thief.mustChallenge("/")
}
