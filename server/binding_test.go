package main

import (
	"strings"
	"testing"
	"time"
)

// thief is another browser that has copied b's cookies.
func (b *browser) thief(ip string) *browser {
	t := b.e.browser(ip)
	for k, v := range b.cookies {
		t.cookies[k] = v
	}
	return t
}

func passes(b *browser) bool {
	return b.send("GET", "/", map[string]string{"Accept": "application/json"}).Code == 200
}

func sessionCount(e *env) int { return len(e.state().Sessions) }

func TestBoundSessionUsedElsewhereEnds(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionBind = bindAddress })
	b := e.browser("198.51.100.7")
	b.admit(3600)
	if !passes(b) {
		t.Fatal("the owner's own browser must pass")
	}
	st := e.state()
	if st.SessionBind != bindAddress || len(st.Sessions) != 1 || st.Sessions[0].Bind != bindAddress || st.Sessions[0].BindIP != "198.51.100.7" {
		t.Fatalf("state: bind %q sessions %+v", st.SessionBind, st.Sessions)
	}
	if passes(b.thief("203.0.113.9")) {
		t.Fatal("a copied cookie from another address must not pass")
	}
	if sessionCount(e) != 0 {
		t.Fatal("the session must end when its cookie turns up elsewhere")
	}
	if passes(b) {
		t.Fatal("an ended session lets nobody in, the original browser included")
	}
	if !strings.Contains(e.logbuf.String(), `"reason":"address changed"`) {
		t.Fatalf("log lacks the reason: %s", e.logbuf.String())
	}
}

func TestBoundSessionRefuseModeKeepsTheSession(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionBind = bindAddress; c.SessionMismatch = mismatchRefuse })
	b := e.browser("198.51.100.7")
	b.admit(3600)
	thief := b.thief("203.0.113.9")
	if passes(thief) {
		t.Fatal("refused elsewhere")
	}
	// the thief's knock makes a new session of its own, never a grant on the owner's session
	r := thief.knock("/")
	if r.SessionRef != "" {
		t.Fatalf("a knock from elsewhere must not add to the bound session: %q", r.SessionRef)
	}
	if !passes(b) || sessionCount(e) != 1 {
		t.Fatal("refuse mode keeps the session working where it was let in")
	}
}

func TestBindNetworkAndAddressScopes(t *testing.T) {
	cases := []struct {
		bind, home, other string
		ok                bool
	}{
		{bindNetwork, "198.51.100.7", "198.51.100.200", true},
		{bindNetwork, "198.51.100.7", "198.51.101.7", false},
		{bindAddress, "198.51.100.7", "198.51.100.8", false},
		{bindAddress, "2001:db8:1:2::10", "2001:db8:1:2:aaaa::99", true}, // a privacy address in the same /64
		{bindAddress, "2001:db8:1:2::10", "2001:db8:1:3::10", false},
		{bindNetwork, "198.51.100.7", "::ffff:198.51.100.9", true}, // IPv4-mapped is IPv4
		{bindNetwork, "198.51.100.7", "unknown", false},
	}
	for _, tc := range cases {
		t.Run(tc.bind+" "+tc.other, func(t *testing.T) {
			e := newEnv(t, func(c *config) { c.SessionBind = tc.bind; c.SessionMismatch = mismatchRefuse })
			b := e.browser(tc.home)
			b.admit(3600)
			if got := passes(b.thief(tc.other)); got != tc.ok {
				t.Fatalf("from %s: passes %v, want %v", tc.other, got, tc.ok)
			}
		})
	}
}

// decideBind signs a v2 decision that binds the session.
func (e *env) decideBind(id string, ttl int64, bind string) (int, string) {
	e.t.Helper()
	r := e.rt.st.reqByID(id)
	return e.errorOf("POST", "/v1/decisions", map[string]any{
		"requestId": id, "decision": "approve", "ttlSeconds": ttl, "scope": scopeApp, "bind": bind,
		"signature": e.phone.sign(decisionMessage(r.ID, r.Challenge, "approve", ttl, scopeApp, r.AppID, r.Host, r.IP, r.Code, bind)),
	})
}

func TestApprovalBindsItsOwnSession(t *testing.T) {
	e := newEnv(t) // the settings bind nothing
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	if code, msg := e.decideBind(r.ID, 3600, bindAddress); code != 200 {
		t.Fatalf("decision: %d %s", code, msg)
	}
	if v, _ := e.rt.st.requestByID(r.ID); v.Bind != bindAddress {
		t.Fatalf("request view bind %q", v.Bind)
	}
	if got := b.nav("/"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	st := e.state()
	if st.SessionBind != bindOff || st.Sessions[0].Bind != bindAddress || st.Sessions[0].BindIP != "198.51.100.7" {
		t.Fatalf("state %q %+v", st.SessionBind, st.Sessions)
	}
	if passes(b.thief("203.0.113.9")) || sessionCount(e) != 0 {
		t.Fatal("the approval's own binding must hold like the settings' one")
	}

	// an unbound session that gets a bound grant later is bound as a whole, to the new knock's address
	e2 := newEnv(t)
	home := e2.browser("198.51.100.7")
	home.admit(3600)
	home.host = "grafana." + testDomain
	r2 := home.knock("/")
	if r2.SessionRef == "" {
		t.Fatal("the second knock should add to the existing session")
	}
	if code, msg := e2.decideBind(r2.ID, 3600, bindAddress); code != 200 {
		t.Fatalf("decision: %d %s", code, msg)
	}
	if got := home.nav("/"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	if s := e2.state().Sessions; len(s) != 1 || s[0].Bind != bindAddress || len(s[0].Grants) != 2 {
		t.Fatalf("sessions %+v", s)
	}
}

func TestBoundApprovalCollectedOnlyWhereItKnocked(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionBind = bindAddress })
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	if code, _ := e.decide(r.ID, "approve", 3600); code != 200 {
		t.Fatal("decide")
	}
	thief := b.thief("203.0.113.9") // the ticket cookie, before collection
	if got := thief.nav("/"); got.Code == 303 || thief.cookies["__Secure-w"] != "" {
		t.Fatalf("a ticket carried elsewhere must not collect: %d", got.Code)
	}
	if got := b.nav("/"); got.Code == 303 {
		t.Fatal("end mode withdraws the approval once its ticket showed up elsewhere")
	}
	if rr := e.rt.st.reqByID(r.ID); !rr.Withdrawn || rr.Consumed {
		t.Fatalf("request %+v", rr)
	}
}

func TestBindCountryAndBrowser(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionBindCountry = true; c.SessionMismatch = mismatchRefuse })
	b := e.browser("198.51.100.7")
	b.admit(3600)
	abroad := b.thief("198.51.100.7")
	abroad.country = "DE"
	if passes(abroad) {
		t.Fatal("country binding: another country must not pass")
	}
	lower := b.thief("198.51.100.7")
	lower.country = "pl"
	if !passes(lower) {
		t.Fatal("country codes compare without case")
	}

	e2 := newEnv(t, func(c *config) { c.SessionBindBrowser = true })
	b2 := e2.browser("198.51.100.7")
	b2.admit(3600)
	other := b2.thief("198.51.100.7")
	other.ua = "curl/8.0"
	if passes(other) || sessionCount(e2) != 0 {
		t.Fatal("browser binding: another User-Agent must not pass, and ends the session")
	}
	if !strings.Contains(e2.logbuf.String(), `"reason":"browser changed"`) {
		t.Fatal("log lacks the reason")
	}
}

func TestIdleSessionEnds(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionIdle = "1h" })
	b := e.browser("198.51.100.7")
	b.admit(8 * 3600)
	e.clk.Advance(50 * time.Minute)
	if !passes(b) {
		t.Fatal("used within the idle limit")
	}
	e.clk.Advance(50 * time.Minute) // 50 min after the last use: still fine
	if !passes(b) {
		t.Fatal("the idle limit counts from the last use")
	}
	e.clk.Advance(61 * time.Minute)
	if passes(b) || sessionCount(e) != 0 {
		t.Fatal("idle for over an hour: the session ends")
	}

	// the sweep ends idle sessions nobody tries to use
	e2 := newEnv(t, func(c *config) { c.SessionIdle = "1h" })
	e2.browser("198.51.100.7").admit(8 * 3600)
	e2.clk.Advance(2 * time.Hour)
	e2.rt.st.sweep()
	if sessionCount(e2) != 0 || !strings.Contains(e2.logbuf.String(), `"reason":"idle"`) {
		t.Fatal("the sweep ends idle sessions")
	}
}

func TestBindDecisionValidation(t *testing.T) {
	e := newEnv(t)
	r := e.browser("198.51.100.7").knock("/")
	sig := func(decision string, ttl int64, bind string) string {
		return e.phone.sign(decisionMessage(r.ID, r.Challenge, decision, ttl, scopeApp, r.AppID, r.Host, r.IP, r.Code, bind))
	}
	post := func(body map[string]any) (int, string) { return e.errorOf("POST", "/v1/decisions", body) }
	base := func(decision string, ttl int64, bind, s string) map[string]any {
		return map[string]any{"requestId": r.ID, "decision": decision, "ttlSeconds": ttl, "scope": scopeApp, "bind": bind, "signature": s}
	}
	if c, m := post(base("deny", 0, bindAddress, sig("deny", 0, bindAddress))); c != 400 || m != "bad_request" {
		t.Fatalf("a deny cannot bind: %d %s", c, m)
	}
	if c, m := post(base("approve", 60, "off", sig("approve", 60, "off"))); c != 400 {
		t.Fatalf("off is not a binding to ask for: %d %s", c, m)
	}
	// the binding is signed: a v1 signature with a bind field, or a v2 one over another binding, is refused
	if c, m := post(base("approve", 60, bindAddress, sig("approve", 60, ""))); c != 403 || m != "bad_signature" {
		t.Fatalf("v1 signature with bind: %d %s", c, m)
	}
	if c, m := post(base("approve", 60, bindAddress, sig("approve", 60, bindNetwork))); c != 403 || m != "bad_signature" {
		t.Fatalf("signature over another binding: %d %s", c, m)
	}
	// a v2 signature without the field is a v1 message that was not signed
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 60, "scope": scopeApp, "signature": sig("approve", 60, bindAddress)}); c != 403 || m != "bad_signature" {
		t.Fatalf("stripped bind: %d %s", c, m)
	}
}

func TestSessionSettingsValidation(t *testing.T) {
	for _, bad := range []map[string]string{
		{"KNOCKKNOCKIE_SESSION_BIND": "everything"},
		{"KNOCKKNOCKIE_SESSION_MISMATCH": "warn"},
		{"KNOCKKNOCKIE_SESSION_IDLE": "5m"},
		{"KNOCKKNOCKIE_SESSION_IDLE": "soon"},
	} {
		vars := testEnvVars(shortTempDir(t))
		for k, v := range bad {
			vars[k] = v
		}
		if _, errs, _ := loadConfig("", func(k string) string { return vars[k] }); len(errs) == 0 {
			t.Errorf("%v: want a validation error", bad)
		}
	}
	for _, ok := range []string{"off", "0", "15m", "12h", "3d"} {
		if _, good := parseIdle(ok); !good {
			t.Errorf("idle %q should be accepted", ok)
		}
	}
}

// A settings.json written before the session bindings existed loads, with the configuration's bindings.
func TestSettingsWithoutSessionsLoad(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SessionBind = bindNetwork })
	etag, doc, _ := e.rt.st.set.current()
	doc.Sessions = sessionsDoc{}
	if errs, err := e.rt.st.set.put(etag, doc); err != nil {
		t.Fatalf("an older client's document must keep the bindings: %v %v", errs, err)
	}
	if got := e.rt.st.eff().Guard.Bind; got != bindNetwork {
		t.Fatalf("bind %q after a document without sessions", got)
	}
}
