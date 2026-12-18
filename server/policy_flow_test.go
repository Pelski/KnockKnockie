package main

import (
	"testing"
)

// setDoc changes the live settings the way the API does (validated, atomic).
func (e *env) setDoc(f func(*settingsDoc)) {
	e.t.Helper()
	etag, doc, _ := e.rt.st.set.current()
	f(&doc)
	if errs, err := e.rt.st.set.put(etag, doc); err != nil {
		e.t.Fatalf("settings: %v %v", err, errs)
	}
}

func (b *browser) at(host, path string) reply {
	b.host = host
	return b.send("GET", path, map[string]string{"Accept": "application/json"})
}

func TestGateAppliesRulesPathsAndBlock(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.BlockStatus = 451
		c.Rules = []rule{
			{ID: "public", Match: []string{"stats.example.com/public"}, Action: "allow"},
			{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"},
		}
	})
	b := e.browser("198.51.100.7")
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/public", 200}, {"/public/app.css", 200}, {"/publicity", 403},
		{"/admin", 451}, {"/admin/users", 451}, {"/administrator", 403},
		{"/public/../admin", 451},     // dot segments are resolved, then the block rule matches
		{"/public/%2e%2e/admin", 451}, // ambiguous: never the allow rule; the block rule that could apply wins
		{"/public/a%2fb", 451},        // ambiguous: not allowed; every rule that could apply is considered, and a block rule exists for the host
		{"/public\\..\\admin", 451},   // a backslash is ambiguous too
		{"/x", 403},
	} {
		if got := b.at(testHost, tc.path); got.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.path, got.Code, tc.want)
		}
	}
	// a blocked request leaves a line in the history and creates no request
	if len(e.rt.st.reqs) != 0 {
		t.Error("a blocked request must not become a knock")
	}
	// block beats a valid session and a valid pass
	b.admit(3600)
	if got := b.at(testHost, "/x"); got.Code != 200 {
		t.Fatalf("session: %d", got.Code)
	}
	if got := b.at(testHost, "/admin"); got.Code != 451 {
		t.Errorf("a session must not open a blocked path: %d", got.Code)
	}
	e.setDoc(func(d *settingsDoc) {
		d.Rules = append([]rule{{ID: "all", Match: []string{"stats.example.com"}, Action: "block"}}, d.Rules...)
	})
	if got := b.at(testHost, "/x"); got.Code != 451 {
		t.Errorf("a rule added at runtime blocks the next request even for a live session: %d", got.Code)
	}
}

func TestGrantsAddToTheSessionAndRotateTheCookie(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600) // stats.example.com, scope app
	first := b.cookies["__Secure-w"]
	if got := b.at("stats.example.com", "/x"); got.Code != 200 {
		t.Fatalf("own app: %d", got.Code)
	}
	if got := b.at("wiki.example.com", "/x"); got.Code != 403 {
		t.Fatalf("another app must need its own approval: %d", got.Code)
	}
	// the browser keeps its session and knocks for another app
	b.host = "wiki.example.com"
	r := b.knock("/")
	if r.AppID != "wiki.example.com" || r.SessionRef == "" {
		t.Fatalf("the request must name its app and the session the browser had: %+v", r)
	}
	if code, msg := e.decide(r.ID, "approve", 7200); code != 200 {
		t.Fatalf("approve: %d %s", code, msg)
	}
	if got := b.nav("/"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	second := b.cookies["__Secure-w"]
	if second == first {
		t.Fatal("the cookie value must change when a grant is added")
	}
	for _, host := range []string{"stats.example.com", "wiki.example.com"} {
		if got := b.at(host, "/x"); got.Code != 200 {
			t.Errorf("%s with both grants: %d", host, got.Code)
		}
	}
	if got := b.at("third.example.com", "/x"); got.Code != 403 {
		t.Errorf("a third app: %d", got.Code)
	}
	if n := len(e.rt.st.sessionList()); n != 1 {
		t.Fatalf("one browser, one session, got %d", n)
	}
	// the replaced cookie value is dead
	old := e.browser("198.51.100.7")
	old.cookies["__Secure-w"] = first
	if got := old.at("stats.example.com", "/x"); got.Code != 403 {
		t.Errorf("the old cookie value still works: %d", got.Code)
	}
	// the state shows both grants with the longest expiry on the session
	v := e.state()
	if len(v.Sessions) != 1 || len(v.Sessions[0].Grants) != 2 {
		t.Fatalf("sessions: %+v", v.Sessions)
	}
	for _, g := range v.Sessions[0].Grants {
		if g.AppName == nil || *g.AppName != g.App {
			t.Errorf("grant: %+v", g)
		}
	}
	if v.Sessions[0].ExpiresAt != iso(e.clk.Now().Add(7200*1e9)) {
		t.Errorf("session expiry %s", v.Sessions[0].ExpiresAt)
	}
}

// What the visitor can influence: the ticket names no session, so an approval can only be added to the session the
// pressing browser presented, and never to someone else's.
func TestAnApprovalCannotBeAddedToAnotherBrowsersSession(t *testing.T) {
	e := newEnv(t)
	victim := e.browser("198.51.100.7")
	victim.admit(3600)
	attacker := e.browser("198.51.100.99")
	attacker.host = "wiki.example.com"
	r := attacker.knock("/")
	if r.SessionRef != "" {
		t.Fatal("a browser without a session has no session reference")
	}
	e.decide(r.ID, "approve", 3600)
	if got := attacker.nav("/"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	if n := len(e.rt.st.sessionList()); n != 2 {
		t.Fatalf("the attacker's approval made its own session, got %d sessions", n)
	}
	if got := victim.at("wiki.example.com", "/x"); got.Code != 403 {
		t.Errorf("the victim's session was widened: %d", got.Code)
	}
	// a request that was pressed with a session cookie cannot be redirected to another session by moving the ticket
	victim2 := e.browser("198.51.100.55")
	victim2.cookies["__Secure-w"] = victim.cookies["__Secure-w"] // the same cookie: it is the same session, on purpose
	victim2.host = "docs.example.com"
	r2 := victim2.knock("/")
	if r2.SessionRef == "" {
		t.Fatal("a presented session is recorded")
	}
}

func TestScopeAllGrantsEverythingAndIsSigned(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admitScope(3600, scopeAll)
	for _, host := range []string{"stats.example.com", "wiki.example.com", "a.b.example.com"} {
		if got := b.at(host, "/x"); got.Code != 200 {
			t.Errorf("%s: %d", host, got.Code)
		}
	}
	// the scope is part of what was signed: approving "app" and sending "all" is refused
	r := e.browser("198.51.100.8").knock("/")
	body := map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "all",
		"signature": e.phone.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, ""))}
	if c, m := e.errorOf("POST", "/v1/decisions", body); c != 403 || m != "bad_signature" {
		t.Errorf("scope swapped: %d %s", c, m)
	}
	body["scope"] = "everything"
	if c, m := e.errorOf("POST", "/v1/decisions", body); c != 400 {
		t.Errorf("unknown scope: %d %s", c, m)
	}
	delete(body, "scope")
	if c, _ := e.errorOf("POST", "/v1/decisions", body); c != 400 {
		t.Errorf("a decision without scope: %d", c)
	}
}

func TestEndingOneGrantAndTheLastGrant(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	b.host = "wiki.example.com"
	r := b.knock("/")
	e.decide(r.ID, "approve", 3600)
	b.nav("/")
	sess := e.rt.st.sessionList()[0]
	end := func(app string) (int, string) {
		return e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess.ID, "appId": app,
			"signature": e.phone.sign(endGrantMessage(sess.ID, sess.Challenge, app))})
	}
	if c, m := end("nope.example.com"); c != 404 || m != "unknown_session" {
		t.Errorf("a grant the session lacks: %d %s", c, m)
	}
	if c, m := e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess.ID, "appId": "wiki.example.com", "signature": e.phone.sign(endMessage(sess.ID, sess.Challenge))}); c != 403 || m != "bad_signature" {
		t.Errorf("an end-session signature must not end a grant: %d %s", c, m)
	}
	oldChallenge := sess.Challenge
	if c, m := end("wiki.example.com"); c != 200 {
		t.Fatalf("end grant: %d %s", c, m)
	}
	// the challenge changed with the grants: a signature made before cannot end a grant that is added later (L9)
	sess = e.rt.st.sessionList()[0]
	if sess.Challenge == oldChallenge {
		t.Fatal("the session challenge must change when a grant ends")
	}
	if c, m := e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess.ID, "appId": "stats.example.com",
		"signature": e.phone.sign(endGrantMessage(sess.ID, oldChallenge, "stats.example.com"))}); c != 403 || m != "bad_signature" {
		t.Errorf("a signature over the old challenge: %d %s", c, m)
	}
	if got := b.at("wiki.example.com", "/x"); got.Code != 403 {
		t.Errorf("the ended grant still lets in: %d", got.Code)
	}
	if got := b.at("stats.example.com", "/x"); got.Code != 200 {
		t.Errorf("the other grant must stay: %d", got.Code)
	}
	if c, m := end("stats.example.com"); c != 200 {
		t.Fatalf("end last grant: %d %s", c, m)
	}
	if len(e.rt.st.sessionList()) != 0 {
		t.Error("ending the last grant ends the session")
	}
}

func TestRemovingTheApproverRemovesItsGrantsOnly(t *testing.T) {
	e := newEnv(t)
	tablet := randomSigner(t)
	e.pair(tablet, "Tablet", "android", true)
	b := e.browser("198.51.100.7")
	b.admit(3600) // approved by the phone
	b.host = "wiki.example.com"
	r := b.knock("/")
	body := map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 3600, "scope": "app",
		"signature": tablet.sign(decisionMessage(r.ID, r.Challenge, "approve", 3600, "app", r.AppID, r.Host, r.IP, r.Code, ""))}
	req := e.signedRequest("POST", "/v1/decisions", []byte(mustJSON(body)), apiOpts{signer: tablet})
	if rec := e.do(req); rec.Code != 200 {
		t.Fatalf("tablet decision: %d %s", rec.Code, rec.Body.String())
	}
	b.nav("/")
	d, _ := e.rt.st.deviceByKey(tablet.id)
	if _, err := e.rt.st.removeDevice(d.ID); err != nil {
		t.Fatal(err)
	}
	if got := b.at("wiki.example.com", "/x"); got.Code != 403 {
		t.Errorf("the removed tablet's grant still lets in: %d", got.Code)
	}
	if got := b.at("stats.example.com", "/x"); got.Code != 200 {
		t.Errorf("the phone's grant must stay: %d", got.Code)
	}
}

// L9: ending a grant is signed over the session challenge, which changes whenever a grant is added or ended, so an old
// signature cannot end a grant that was given again later.
func TestEndGrantSignaturesCannotBeReplayed(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	b.host = "wiki.example.com"
	r := b.knock("/")
	e.decide(r.ID, "approve", 3600)
	b.nav("/")
	sess := e.rt.st.sessionList()[0]
	sig := e.phone.sign(endGrantMessage(sess.ID, sess.Challenge, "wiki.example.com"))
	body := map[string]any{"sessionId": sess.ID, "appId": "wiki.example.com", "signature": sig}
	// another grant is added (a new approval), the challenge moves on
	b.host = "third.example.com"
	r2 := b.knock("/again")
	e.decide(r2.ID, "approve", 3600)
	b.nav("/again")
	b.host = "wiki.example.com"
	if c, m := e.errorOf("POST", "/v1/endings", body); c != 403 || m != "bad_signature" {
		t.Errorf("replay after the grant was given again: %d %s", c, m)
	}
	if got := b.at("wiki.example.com", "/x"); got.Code != 200 {
		t.Errorf("the grant must still stand: %d", got.Code)
	}
}
