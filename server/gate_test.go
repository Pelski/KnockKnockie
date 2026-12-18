package main

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setCookieLines(r reply) []string { return r.H.Values("Set-Cookie") }

func cookieLine(r reply, name string) string {
	for _, l := range setCookieLines(r) {
		if strings.HasPrefix(l, name+"=") {
			return l
		}
	}
	return ""
}

func TestFullFlowApprove(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")

	land := b.nav("/d/abc?x=1")
	if land.Code != 403 || !strings.Contains(land.Body, "Press space to wait") || !strings.Contains(land.Body, "autofocus") {
		t.Fatalf("landing: %d %s", land.Code, land.Body)
	}
	if !strings.Contains(land.Body, "<title>stats.example.com</title>") || !strings.Contains(land.Body, `lang="en"`) {
		t.Fatal("title must be the host and lang en")
	}
	if land.H.Get("X-W") != "1" || land.H.Get("Cache-Control") != "no-store" {
		t.Fatalf("headers: %v", land.H)
	}
	if b.cookies["__Host-wt"] == "" {
		t.Fatal("no ticket cookie")
	}
	p := b.press(land.Body)
	if p.Code != 303 || p.H.Get("Location") != "/d/abc?x=1" {
		t.Fatalf("press: %d %q", p.Code, p.H.Get("Location"))
	}
	r := e.onlyRequest()
	if r.State != "pending" || r.Host != testHost || r.Country != "PL" || len(r.Code) != 2 || r.Path != "/d/abc" {
		t.Fatalf("request: %+v", r)
	}

	wait := b.nav("/d/abc?x=1")
	if wait.Code != 403 || !strings.Contains(wait.Body, `<meta http-equiv="refresh" content="2">`) || strings.Contains(wait.Body, "<form") {
		t.Fatalf("waiting: %d %s", wait.Code, wait.Body)
	}
	if n := strings.Count(wait.Body, `<i class="o">`); n != int(r.Code[0]-'0')+int(r.Code[1]-'0') {
		t.Fatalf("lit dots %d for code %s", n, r.Code)
	}
	if strings.Contains(wait.Body, ">"+r.Code+"<") {
		t.Fatal("the code must be drawn as dots, not printed")
	}

	if code, msg := e.decide(r.ID, "approve", 28800); code != 200 {
		t.Fatalf("decision: %d %s", code, msg)
	}
	ok := b.nav("/d/abc?x=1")
	if ok.Code != 303 || ok.H.Get("Location") != "/d/abc?x=1" {
		t.Fatalf("collect: %d %q", ok.Code, ok.H.Get("Location"))
	}
	sc, tc := cookieLine(ok, "__Secure-w"), cookieLine(ok, "__Host-wt")
	for _, want := range []string{"Domain=example.com", "Path=/", "Max-Age=28800", "Secure", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(sc, want) {
			t.Errorf("session cookie lacks %s: %s", want, sc)
		}
	}
	if !strings.Contains(tc, "Max-Age=0") {
		t.Errorf("ticket not cleared: %s", tc)
	}
	if got := b.send("GET", "/d/abc", map[string]string{"Accept": "application/json"}); got.Code != 200 || got.Body != "" {
		t.Fatalf("session pass: %d", got.Code)
	}
	logs := e.logbuf.String()
	for _, ev := range []string{"request_created", "request_decided", "request_consumed"} {
		if !strings.Contains(logs, ev) {
			t.Errorf("log lacks %s", ev)
		}
	}
	for _, secret := range []string{b.cookies["__Secure-w"], e.phone.pub, testSecret} {
		if secret != "" && strings.Contains(logs, secret) {
			t.Errorf("secret %q.. in the log", secret[:6])
		}
	}
	if st := e.state(); len(st.Sessions) != 1 || st.Sessions[0].RequestID != r.ID {
		t.Fatalf("state sessions: %+v", st.Sessions)
	}
}

func TestApprovalConsumedExactlyOnce(t *testing.T) {
	e := newEnv(t)
	first := e.browser("198.51.100.7")
	r := first.knock("/")
	if code, _ := e.decide(r.ID, "approve", 3600); code != 200 {
		t.Fatal("approve")
	}
	var wins int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		c := e.browser("198.51.100.7")
		c.cookies["__Host-wt"] = first.cookies["__Host-wt"]
		wg.Add(1)
		go func() {
			defer wg.Done()
			if cookieLine(c.nav("/"), "__Secure-w") != "" {
				atomic.AddInt32(&wins, 1)
			}
		}()
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d browsers consumed the approval", wins)
	}
	if n := len(e.rt.st.sessionList()); n != 1 {
		t.Fatalf("%d sessions", n)
	}
}

func TestDenyAndBlock(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	if code, _ := e.decide(r.ID, "deny", 0); code != 200 {
		t.Fatal("deny")
	}
	got := b.nav("/")
	if got.Code != 403 || strings.Contains(got.Body, "autofocus") || strings.Contains(got.Body, "<form") ||
		!strings.Contains(got.Body, "Not this time.") || !strings.Contains(got.Body, `http-equiv="refresh" content="12"`) || cookieLine(got, "__Secure-w") != "" {
		t.Fatalf("after deny: %d %s", got.Code, got.Body)
	}
	// the same address cannot ask again for deny_block
	other := e.browser("198.51.100.7")
	land := other.nav("/")
	other.press(land.Body)
	if n := len(e.rt.st.reqs); n != 1 {
		t.Fatalf("a refused address created another request: %d", n)
	}
	e.clk.Advance(31 * time.Minute)
	land = b.nav("/")
	b.press(land.Body)
	if n := len(e.rt.st.reqs); n != 2 {
		t.Fatalf("after the block: %d requests", n)
	}
	if st := e.state(); st.Entries[len(st.Entries)-1].Kind != "denied" && !containsKind(st.Entries, "denied") {
		t.Fatalf("entries: %+v", st.Entries)
	}
}

func containsKind(es []entryView, kind string) bool {
	for _, e := range es {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

func TestExpiry(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	e.clk.Advance(121 * time.Second)
	if code, msg := e.decide(r.ID, "approve", 3600); code != 410 || msg != "expired" {
		t.Fatalf("late decision: %d %s", code, msg)
	}
	if got := b.nav("/"); got.Code != 403 || !strings.Contains(got.Body, "autofocus") {
		t.Fatalf("after expiry the visitor must see the landing page: %d", got.Code)
	}
	if st := e.state(); !containsKind(st.Entries, "expired") || len(st.Pending) != 0 {
		t.Fatalf("state: %+v", st)
	}
}

func TestApprovalMustBeCollectedInTime(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	e.decide(r.ID, "approve", 3600)
	e.clk.Advance(11 * time.Minute)
	if got := b.nav("/"); cookieLine(got, "__Secure-w") != "" {
		t.Fatal("an approval nobody collected for collect_ttl must not become a session")
	}
}

func TestSessionExpiresAndEnds(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	if got := b.send("GET", "/x", nil); got.Code != 200 {
		t.Fatal("session should pass")
	}
	e.clk.Advance(3601 * time.Second)
	if got := b.send("GET", "/x", nil); got.Code != 403 {
		t.Fatalf("expired session passed: %d", got.Code)
	}

	b2 := e.browser("198.51.100.8")
	b2.admit(3600)
	sess := e.rt.st.sessionList()
	if len(sess) != 1 {
		t.Fatalf("%d sessions", len(sess))
	}
	code, msg := e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess[0].ID, "signature": e.phone.sign(endMessage(sess[0].ID, sess[0].Challenge))})
	if code != 200 {
		t.Fatalf("ending: %d %s", code, msg)
	}
	if got := b2.send("GET", "/x", nil); got.Code != 403 {
		t.Fatalf("ended session passed: %d", got.Code)
	}
}

func TestEndAllWithdrawsApprovalsAndExpiresPending(t *testing.T) {
	e := newEnv(t)
	in := e.browser("198.51.100.7")
	in.admit(3600)
	approved := e.browser("198.51.100.8")
	ra := approved.knock("/")
	e.decide(ra.ID, "approve", 3600)
	pending := e.browser("198.51.100.9")
	rp := pending.knock("/")

	ts := e.clk.Now().Unix()
	code, msg := e.errorOf("POST", "/v1/endings", map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))})
	if code != 200 {
		t.Fatalf("end all: %d %s", code, msg)
	}
	if got := in.send("GET", "/x", nil); got.Code != 403 {
		t.Fatal("session survived end all")
	}
	if got := approved.nav("/"); cookieLine(got, "__Secure-w") != "" {
		t.Fatal("an approval nobody had collected survived end all")
	}
	if c, m := e.decide(rp.ID, "approve", 3600); c != 410 {
		t.Fatalf("a pending request survived end all: %d %s", c, m)
	}
}

func TestRefusalHeadersAndConfiguredStatus(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.RefusalStatus = 404
		c.MarkerHeader, c.MarkerValue = "X-Gate", "yes"
	})
	b := e.browser("198.51.100.7")
	r := b.nav("/")
	if r.Code != 404 || r.H.Get("X-Gate") != "yes" || r.H.Get("X-W") != "" {
		t.Fatalf("custom status and marker: %d %v", r.Code, r.H)
	}
	bare := b.send("GET", "/api", map[string]string{"Accept": "application/json"})
	if bare.Code != 404 || !isBare(bare) {
		t.Fatalf("bare refusal: %d %q", bare.Code, bare.Body)
	}
	for _, h := range []string{"Cache-Control", "X-Robots-Tag", "Referrer-Policy", "X-Content-Type-Options", "X-Frame-Options"} {
		if bare.H.Get(h) == "" {
			t.Errorf("refusal lacks %s", h)
		}
	}
}

func TestNeverUnauthorized(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	for _, r := range []reply{b.nav("/"), b.send("GET", "/api", nil), b.send("POST", "/x", nil), b.send("HEAD", "/", nil)} {
		if r.Code == 401 || r.Code == 407 {
			t.Fatalf("refused with %d: stored passwords would be deleted", r.Code)
		}
	}
}

func TestTicketAndSessionCookieNamesAndPrefix(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.SessionCookie, c.TicketCookie, c.ReservedPrefix = "__Secure-door", "__Host-ticket", "/_k/"
	})
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	if b.cookies["__Host-ticket"] == "" || !strings.Contains(land.Body, `action="/_k/`) {
		t.Fatalf("custom names not used: %v %s", b.cookies, land.Body)
	}
	b.press(land.Body)
	r := e.onlyRequest()
	e.decide(r.ID, "approve", 600)
	got := b.nav("/")
	if cookieLine(got, "__Secure-door") == "" {
		t.Fatal("custom session cookie name not used")
	}
}

func TestPageStyleHashAndEscaping(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.host = "a-b.example.com"
	land := b.nav("/")
	styles := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(land.Body, -1)
	if len(styles) != 1 {
		t.Fatalf("landing page has %d style elements", len(styles))
	}
	csp := land.H.Get("Content-Security-Policy")
	if !strings.Contains(csp, cspHash(styles[0][1])) || strings.Contains(csp, "unsafe") || !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("csp does not match the style: %s", csp)
	}
	scripts := regexp.MustCompile(`(?s)<script>(.*?)</script>`).FindAllStringSubmatch(land.Body, -1)
	if len(scripts) != 1 || !strings.Contains(csp, "script-src "+cspHash(scripts[0][1])) {
		t.Fatalf("landing page needs exactly its hashed press script: %d scripts, csp %s", len(scripts), csp)
	}
	if strings.Contains(land.Body, "style=") || strings.Contains(land.Body, "onclick") || strings.Contains(land.Body, "<script src") {
		t.Fatal("pages must not contain inline style or handler attributes, or external scripts")
	}
	// the waiting page has a second, clock-locked style with its own hash
	b.press(land.Body)
	wait := b.nav("/")
	ws := regexp.MustCompile(`(?s)<style>(.*?)</style>`).FindAllStringSubmatch(wait.Body, -1)
	if len(ws) != 2 {
		t.Fatalf("waiting page has %d style elements", len(ws))
	}
	wcsp := wait.H.Get("Content-Security-Policy")
	for _, s := range ws {
		if !strings.Contains(wcsp, cspHash(s[1])) {
			t.Fatalf("csp lacks the hash of a style: %s", wcsp)
		}
	}
}

func TestWaitingPageIsLockedToTheClock(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.knock("/")
	first := b.nav("/").Body
	again := b.nav("/").Body
	if first != again {
		t.Fatal("the same instant must render the same page")
	}
	e.clk.Advance(2 * time.Second)
	next := b.nav("/").Body
	delay := regexp.MustCompile(`\.w\{animation-delay:-([0-9.]+)s\}`)
	d1, d2 := delay.FindStringSubmatch(first), delay.FindStringSubmatch(next)
	if d1 == nil || d2 == nil {
		t.Fatal("no breathing delay")
	}
	// start 1765740000 s is a multiple of 5 s: elapsed in the breath is 0 s, then 2 s
	if d1[1] != "0.000" || d2[1] != "2.000" {
		t.Fatalf("delays %s then %s, want 0.000 then 2.000", d1[1], d2[1])
	}
	// every waiting line has its own delay, all inside the cycle
	if n := strings.Count(next, "animation-delay:-"); n != 1+len(defaultWaiting()) {
		t.Fatalf("%d animation delays", n)
	}
}

func TestRedirectParameter(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct{ uri, want string }{
		{"/a/b?c=d", "/a/b?c=d"},
		{"//evil.example/x", "/"},
		{"/\\evil", "/"},
		{"/ok\r\nSet-Cookie: x=y", "/"},
		{"http://evil.example/", "/"},
		{"/_w/abc", "/"},
	} {
		b := e.browser("198.51.100.7")
		land := b.nav(tc.uri)
		p := b.press(land.Body)
		if p.Code != 303 || p.H.Get("Location") != tc.want {
			t.Errorf("%q: %d %q, want %q", tc.uri, p.Code, p.H.Get("Location"), tc.want)
		}
		e.clk.Advance(time.Hour) // stay clear of the address limits
		e.rt.st.sweep()
	}
}

func TestPressLimits(t *testing.T) {
	e := newEnv(t)
	press := func(ip string) int {
		b := e.browser(ip)
		before := len(e.rt.st.reqs)
		b.press(b.nav("/").Body)
		return len(e.rt.st.reqs) - before
	}
	// one pending request per address
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	b.press(land.Body)
	if press("198.51.100.7") != 0 {
		t.Fatal("a second request while one is pending")
	}
	// the same ticket never makes two requests
	if p := b.send("POST", actionOf(t, land.Body), nil); len(e.rt.st.reqs) != 1 {
		t.Fatalf("replaying the press created a request: %d", p.Code)
	}
	// ip_limit per window: 3 in 10 min, even when each finished
	for i := 0; i < 2; i++ {
		e.clk.Advance(121 * time.Second)
		e.rt.st.sweep()
		if press("198.51.100.7") != 1 {
			t.Fatalf("request %d should be created", i+2)
		}
	}
	e.clk.Advance(121 * time.Second)
	e.rt.st.sweep()
	if press("198.51.100.7") != 0 {
		t.Fatal("fourth request in the window")
	}
	// IPv6: the whole /64 shares one budget
	e.clk.Advance(time.Hour)
	e.rt.st.sweep()
	if press("2001:db8:1:2::1") != 1 || press("2001:db8:1:2::ffff") != 0 {
		t.Fatal("addresses of one /64 must share the limit")
	}
	if press("2001:db8:1:3::1") != 1 {
		t.Fatal("another /64 is another client")
	}
}

func actionOf(t *testing.T, body string) string {
	m := actionRe.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no form in %s", body)
	}
	return strings.ReplaceAll(m[1], "&amp;", "&")
}

func TestGlobalRequestLimits(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Limits.MinuteLimit = 2; c.Limits.HourLimit = 3 })
	n := 0
	for i := 0; i < 5; i++ {
		b := e.browser(testAddr(100 + i))
		before := len(e.rt.st.reqs)
		b.press(b.nav("/").Body)
		n += len(e.rt.st.reqs) - before
	}
	if n != 2 {
		t.Fatalf("%d requests in a minute, limit is 2", n)
	}
	e.clk.Advance(2 * time.Minute)
	b := e.browser("198.51.100.99")
	before := len(e.rt.st.reqs)
	b.press(b.nav("/").Body)
	if len(e.rt.st.reqs)-before != 1 {
		t.Fatal("the next minute has room (hour limit 3, 2 used)")
	}
	e.clk.Advance(2 * time.Minute)
	b = e.browser("198.51.100.98")
	before = len(e.rt.st.reqs)
	b.press(b.nav("/").Body)
	if len(e.rt.st.reqs)-before != 0 {
		t.Fatal("hour limit exceeded")
	}
}

func TestPassMatrix(t *testing.T) {
	e := newEnv(t)
	cli := randomSigner(t)
	e.pair(cli, "ci", "android", false, "api.example.com")
	now := e.clk.Now().Unix()
	b := e.browser("203.0.113.5")
	b.host = "api.example.com"
	for _, tc := range []struct {
		name string
		hdr  string
		want int
	}{
		{"valid", cli.pass("api.example.com", now), 200},
		{"past edge", cli.pass("api.example.com", now-120), 200},
		{"too old", cli.pass("api.example.com", now-121), 403},
		{"future edge", cli.pass("api.example.com", now+60), 200},
		{"too far ahead", cli.pass("api.example.com", now+61), 403},
		{"other host", cli.pass("other.example.com", now), 403},
		{"phone key not allowed for the host", e.phone.pass("api.example.com", now), 403},
		{"garbage", "v1.zzz", 403},
		{"wrong version", strings.Replace(cli.pass("api.example.com", now), "v1.", "v2.", 1), 403},
		{"bad signature", "v1." + cli.id + "." + itoa(int(now)) + "." + strings.Repeat("A", 86), 403},
	} {
		got := b.send("GET", "/x", map[string]string{"X-KK-Pass": tc.hdr, "Accept": "application/json"})
		if got.Code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got.Code, tc.want)
		}
	}
	// a failed pass is not a press: the page is not shown to it, and it is recorded as a failed pass
	got := b.send("GET", "/", map[string]string{"X-KK-Pass": "v1.zzz", "Sec-Fetch-Mode": "navigate"})
	if strings.Contains(got.Body, "<form") {
		t.Fatal("a failed pass got the landing page")
	}
	if st := e.state(); !containsKind(st.Entries, "pass") {
		t.Fatalf("failed passes must be recorded: %+v", st.Entries)
	}
	// removing the device kills its pass
	e.rt.st.removeDevice(mustDevice(t, e, cli).ID)
	if got := b.send("GET", "/x", map[string]string{"X-KK-Pass": cli.pass("api.example.com", now)}); got.Code != 403 {
		t.Fatal("pass of a removed device still works")
	}
}

func mustDevice(t *testing.T, e *env, s *signer) device {
	d, ok := e.rt.st.deviceByKey(s.id)
	if !ok {
		t.Fatal("no such device")
	}
	return d
}

func TestPassHeaderIsConfigurable(t *testing.T) {
	e := newEnv(t, func(c *config) { c.PassHeader = "X-Door-Pass" })
	cli := randomSigner(t)
	e.pair(cli, "ci", "android", false, testHost)
	b := e.browser("203.0.113.5")
	if got := b.send("GET", "/", map[string]string{"X-Door-Pass": cli.pass(testHost, e.clk.Now().Unix())}); got.Code != 200 {
		t.Fatalf("custom pass header: %d", got.Code)
	}
	if got := b.send("GET", "/", map[string]string{"X-KK-Pass": cli.pass(testHost, e.clk.Now().Unix())}); got.Code == 200 {
		t.Fatal("the default pass header must not work when another name is configured")
	}
}

func TestOnlyVerifyPageAndHealthz(t *testing.T) {
	e := newEnv(t)
	do := func(method, path string, secret bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if secret {
			req.Header.Set(secretHdr, testSecret)
		}
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		return rec
	}
	for _, p := range []string{"/", "/admin", "/metrics", "/v1/state", "/verify/", "/healthz/x"} {
		if rec := do("GET", p, true); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Errorf("GET %s: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := do("GET", "/healthz", false); rec.Code != 200 || rec.Body.String() != "ok" {
		t.Fatalf("healthz: %d", rec.Code)
	}
	if rec := do("POST", "/healthz", false); rec.Code != 404 {
		t.Fatalf("POST healthz: %d", rec.Code)
	}
	for _, p := range []string{"/verify", "/page"} {
		if rec := do("GET", p, false); rec.Code != 404 || rec.Body.Len() != 0 {
			t.Errorf("%s without the secret: %d", p, rec.Code)
		}
	}
	// /page answers any method: the proxy forwards the visitor's own, and a refused PUT is a refusal, not a 404
	for _, m := range []string{"DELETE", "PUT", "PATCH", "OPTIONS", "HEAD"} {
		req := httptest.NewRequest(m, "/page", nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("X-Original-URL", "https://"+testHost+"/")
		req.Header.Set("X-Forwarded-For", testIP)
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		if rec.Code != 403 || rec.Header().Get("X-W") != "1" {
			t.Errorf("%s /page: %d %v", m, rec.Code, rec.Header())
		}
	}
	// any method may be asked for a verdict
	for _, m := range []string{"GET", "POST", "PUT", "HEAD", "DELETE"} {
		if rec := do(m, "/verify", true); rec.Code == 404 {
			t.Errorf("%s /verify: %d", m, rec.Code)
		}
	}
}

func TestWithoutSecretAnyoneMayAsk(t *testing.T) {
	e := newEnv(t, func(c *config) { c.ProxySecret = "" })
	e.rt.gate.secretSum = [32]byte{}
	req := httptest.NewRequest("GET", "/verify", nil)
	req.Header.Set("X-Forwarded-Host", testHost)
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	rec := httptest.NewRecorder()
	e.rt.gate.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("no secret configured: %d", rec.Code)
	}
}

func TestPressNeedsTicketAndCSRF(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	act := actionOf(t, land.Body)

	// no ticket at all
	nb := e.browser("198.51.100.7")
	if p := nb.send("POST", act, nil); p.Code != 303 || len(e.rt.st.reqs) != 0 {
		t.Fatalf("press without ticket: %d, %d requests", p.Code, len(e.rt.st.reqs))
	}
	// wrong csrf
	bad := strings.Replace(act, "/_w/", "/_w/x", 1)
	if p := b.send("POST", bad, nil); p.Code != 303 || len(e.rt.st.reqs) != 0 {
		t.Fatalf("press with wrong csrf: %d", p.Code)
	}
	// a ticket for another host is void
	other := e.browser("198.51.100.7")
	other.host = "other.example.com"
	other.cookies["__Host-wt"] = b.cookies["__Host-wt"]
	if p := other.send("POST", act, nil); len(e.rt.st.reqs) != 0 {
		t.Fatalf("ticket crossed hosts: %d", p.Code)
	}
	// a ticket from the future of another run (bad MAC) is void
	forged := e.browser("198.51.100.7")
	forged.cookies["__Host-wt"] = b.cookies["__Host-wt"][:len(b.cookies["__Host-wt"])-2] + "AA"
	forged.send("POST", act, nil)
	if len(e.rt.st.reqs) != 0 {
		t.Fatal("forged ticket accepted")
	}
	// an expired ticket is void
	e.clk.Advance(16 * time.Minute)
	b.send("POST", act, nil)
	if len(e.rt.st.reqs) != 0 {
		t.Fatal("expired ticket accepted")
	}
	// a press that is a GET is no press
	b2 := e.browser("198.51.100.8")
	l2 := b2.nav("/")
	b2.send("GET", actionOf(t, l2.Body), map[string]string{"Sec-Fetch-Mode": "navigate"})
	if len(e.rt.st.reqs) != 0 {
		t.Fatal("a GET pressed")
	}
}

func TestNonPageRequestsGetABareRefusal(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	for name, hdr := range map[string]map[string]string{
		"fetch":     {"Sec-Fetch-Mode": "cors", "Accept": "application/json"},
		"image":     {"Sec-Fetch-Dest": "image", "Sec-Fetch-Mode": "no-cors"},
		"json":      {"Accept": "application/json"},
		"no accept": {},
		"iframe":    {"Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "navigate"},
	} {
		got := b.send("GET", "/x", hdr)
		if got.Code != 403 || !isBare(got) || b.cookies["__Host-wt"] != "" {
			t.Errorf("%s: %d %q", name, got.Code, got.Body)
		}
	}
	if got := b.send("POST", "/x", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "navigate"}); !isBare(got) {
		t.Errorf("POST outside the press prefix got a page")
	}
}

func TestHostsOutsideTheCookieDomain(t *testing.T) {
	e := newEnv(t)
	for _, h := range []string{"example.org", "evilexample.com", "example.com.evil.net", "", "bad host"} {
		b := e.browser("198.51.100.7")
		b.host = h
		got := b.nav("/")
		if got.Code != 403 || !isBare(got) {
			t.Errorf("host %q: %d %q", h, got.Code, got.Body)
		}
	}
	// the cookie domain itself is gated
	b := e.browser("198.51.100.7")
	b.host = "example.com"
	if got := b.nav("/"); got.Code != 403 || !strings.Contains(got.Body, "autofocus") {
		t.Fatalf("apex host: %d", got.Code)
	}
	allow := newEnv(t, func(c *config) { c.OutsideDomain = "allow" })
	ab := allow.browser("198.51.100.7")
	ab.host = "example.org"
	if got := ab.nav("/"); got.Code != 200 {
		t.Fatalf("outside_domain=allow: %d", got.Code)
	}
}

func TestRules(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.DefaultAction = "allow"
		c.Rules = []rule{
			{ID: "home", Match: []string{"*"}, From: []string{"203.0.113.0/24", "2001:db8:ffff::/48"}, Action: "allow"},
			{ID: "open", Match: []string{"open.example.com", "*.public.example.com"}, Action: "allow"},
			{ID: "gated", Match: []string{"*.example.com"}, Action: "challenge"},
		}
	})
	code := func(host, ip string) int {
		b := e.browser(ip)
		b.host = host
		return b.send("GET", "/x", map[string]string{"Accept": "application/json"}).Code
	}
	for _, tc := range []struct {
		host, ip string
		want     int
	}{
		{"stats.example.com", "198.51.100.7", 403}, // included
		{"open.example.com", "198.51.100.7", 200},  // excluded
		{"a.public.example.com", "198.51.100.7", 200},
		{"a.b.public.example.com", "198.51.100.7", 200},
		{"public.example.com", "198.51.100.7", 403}, // *.public.example.com needs a label
		{"example.com", "198.51.100.7", 200},        // not included: *. needs a label
		{"stats.example.com", "203.0.113.77", 200},  // trusted network
		{"stats.example.com", "198.51.100.1", 403},
		{"stats.example.com", "2001:db8:ffff:5::1", 200},
		{"stats.example.com", "unknown", 403},
	} {
		if got := code(tc.host, tc.ip); got != tc.want {
			t.Errorf("%s from %s: %d, want %d", tc.host, tc.ip, got, tc.want)
		}
	}
}

func TestHostPatterns(t *testing.T) {
	for _, tc := range []struct {
		pat, host string
		want      bool
	}{
		{"a.example.com", "a.example.com", true},
		{"a.example.com", "b.example.com", false},
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "a.b.example.com", true},
		{"*.example.com", "example.com", false},
		{"*.example.com", "badexample.com", false},
		{"stats.*.example.com", "stats.eu.example.com", true},
		{"stats.*.example.com", "stats.eu.west.example.com", false},
		{"stats.*.example.com", "stats.example.com", false},
		{"*", "anything.at.all", true},
		{"*.*.example.com", "a.b.example.com", true},
		{"*.*.example.com", "a.example.com", false},
	} {
		if got := hostMatches(tc.pat, tc.host); got != tc.want {
			t.Errorf("%q vs %q: %v, want %v", tc.pat, tc.host, got, tc.want)
		}
	}
}

func TestStaleStatsAreBounded(t *testing.T) {
	e := newEnv(t, func(c *config) { c.MaxEntries = 5 })
	for i := 0; i < 50; i++ {
		b := e.browser(testAddr(i))
		b.send("GET", "/x", nil)
	}
	if n := len(e.rt.st.attempts); n > 5 {
		t.Fatalf("%d attempt aggregates, cap is 5", n)
	}
	b := e.browser("198.51.100.7")
	for i := 0; i < 10; i++ {
		b.send("GET", "/x", nil)
	}
}

func TestSessionLastSeenAndSweep(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(600)
	e.clk.Advance(5 * time.Minute)
	b.ip = "198.51.100.77"
	if got := b.send("GET", "/x", nil); got.Code != 200 {
		t.Fatal("session should pass from a new address")
	}
	s := e.state().Sessions
	if len(s) != 1 || s[0].LastIP != "198.51.100.77" || s[0].IP != "198.51.100.7" {
		t.Fatalf("session: %+v", s)
	}
	e.clk.Advance(6 * time.Minute)
	e.rt.st.sweep()
	if len(e.rt.st.sessionList()) != 0 {
		t.Fatal("expired session not swept")
	}
}

func TestGateCallsOnNewOncePerRequest(t *testing.T) {
	e := newEnv(t)
	var n int32
	e.rt.gate.onNew = func(r request) {
		if r.Challenge == "" || r.Code == "" {
			t.Error("incomplete request in onNew")
		}
		atomic.AddInt32(&n, 1)
	}
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	b.press(land.Body)
	b.send("POST", actionOf(t, land.Body), nil) // the same press again
	b.nav("/")
	if n != 1 {
		t.Fatalf("onNew called %d times", n)
	}
}
