package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- M1: a revocation is acknowledged only when it reached the disk ----

func TestRevocationFailsWhenTheDiskDoes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	sess := e.rt.st.sessionList()[0]
	extra := randomSigner(t)
	d := e.pair(extra, "second", "android", true)
	third := e.pair(randomSigner(t), "third", "ios", true)
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)

	os.Chmod(e.dir, 0o500) // nothing can be written
	defer os.Chmod(e.dir, 0o700)

	if code, msg := e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess.ID, "signature": e.phone.sign(endMessage(sess.ID, sess.Challenge))}); code != 500 || msg != errStorage {
		t.Errorf("ending a session on a full disk: %d %s", code, msg)
	}
	ts := e.clk.Now().Unix()
	if code, msg := e.errorOf("POST", "/v1/endings", map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))}); code != 500 || msg != errStorage {
		t.Errorf("ending all on a full disk: %d %s", code, msg)
	}
	if _, err := e.rt.st.removeDevice(d.ID); err == nil {
		t.Error("removing a device on a full disk was acknowledged")
	}
	if _, err := e.rt.st.adminEndAll(); err == nil {
		t.Error("admin end-all on a full disk was acknowledged")
	}
	if _, _, err := e.rt.st.adminEnd(sess.ID); err == nil {
		t.Error("admin end on a full disk was acknowledged")
	}
	if rec := doGet(e.rt.gate, "/healthz"); rec.Code != 503 {
		t.Errorf("healthz with a failing disk: %d", rec.Code)
	}
	// the admin socket says so too
	a := e.rt.admin
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("DELETE", "/devices/"+third.ID, nil)
	a.deviceRemove(rec, req)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "storage_error") {
		t.Errorf("admin device removal on a full disk: %d %s", rec.Code, rec.Body.String())
	}
}

func TestEndAllWithdrawalsSurviveACrash(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	e.decide(r.ID, "approve", 3600)
	e.rt.st.persist(fRequests)
	ts := e.clk.Now().Unix()
	if code, _ := e.errorOf("POST", "/v1/endings", map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))}); code != 200 {
		t.Fatal("end all")
	}
	e.crash() // within the saver's interval: the withdrawal must already be on disk
	if got := b.nav("/"); cookieLine(got, "__Secure-w") != "" {
		t.Fatal("an approval withdrawn by end-all became collectable again after a crash")
	}
}

// ---- M2: no key can fill the nonce cache ----

func TestOneKeyCannotLockOthersOutThroughTheNonceCache(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIRateKey = 3; c.APIRateIP = 100000 })
	hog := randomSigner(t)
	e.pair(hog, "pass-only", "android", false, "api.example.com")
	for i := 0; i < 200; i++ {
		e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{signer: hog, ip: "198.51.100." + itoa(i%250)}))
	}
	e.rt.api.nonce.mu.Lock()
	n := len(e.rt.api.nonce.m)
	e.rt.api.nonce.mu.Unlock()
	if n > 3+1 { // the phone's pairing is not a signed call; at most api_rate_key nonces per key
		t.Fatalf("%d live nonces after a flood from one key, the per-key rate is 3", n)
	}
	if rec := e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{})); rec.Code != 200 {
		t.Fatalf("the owner's phone is locked out: %d", rec.Code)
	}
}

func TestOversizedBodyAnswersAlikeForKnownAndUnknownKeys(t *testing.T) {
	e := newEnv(t)
	big := []byte(strings.Repeat("a", 70<<10))
	known := e.do(e.signedRequest("PUT", "/v1/push", big, apiOpts{}))
	unknown := e.do(e.signedRequest("PUT", "/v1/push", big, apiOpts{signer: randomSigner(t)}))
	if known.Code != 413 || unknown.Code != 413 {
		t.Fatalf("known key %d, unknown key %d: both must say 413", known.Code, unknown.Code)
	}
}

// ---- M3: the state call is cheap, and counting a refusal does not wake the apps ----

func TestStateWithFullTablesDoesNotHoldTheLock(t *testing.T) {
	e := newEnv(t)
	st := e.rt.st
	ua := func(i int) string {
		return "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) " + strings.Repeat("AppleWebKit/605.1.15 ", 14) + itoa(i) // distinct: no cache help
	}
	st.mu.Lock()
	for i := 0; i < e.cfg.MaxRequests; i++ {
		id := newUUID()
		st.reqs[id] = &request{ID: id, Host: testHost, IP: "198.51.100.7", UserAgent: ua(i), State: "denied", CreatedAt: e.clk.Now(), DecidedAt: e.clk.Now().Add(-time.Duration(i) * time.Second), TicketHash: id}
	}
	for i := 0; i < e.cfg.MaxEntries; i++ {
		id := newUUID()
		st.attempts[id] = &attempt{ID: id, Kind: "other", Host: testHost, IP: "198.51.100.7", UserAgent: ua(5000 + i), Count: 1, LastAt: e.clk.Now().Add(-time.Duration(i) * time.Second)}
	}
	st.mu.Unlock()

	dev := mustDevice(t, e, e.phone)
	stop := make(chan struct{})
	done := make(chan time.Duration, 1)
	go func() {
		var longest time.Duration
		for {
			select {
			case <-stop:
				done <- longest
				return
			default:
			}
			start := time.Now()
			st.recordAttempt("other", clientInfo{Host: testHost, IP: "203.0.113.1", Path: "/"})
			if d := time.Since(start); d > longest {
				longest = d
			}
			time.Sleep(time.Millisecond)
		}
	}()
	start := time.Now()
	var v stateView
	for i := 0; i < 3; i++ {
		v = st.stateOf(dev)
	}
	took := time.Since(start) / 3
	close(stop)
	longest := <-done
	if len(v.Entries) != maxStateItems {
		t.Fatalf("%d entries", len(v.Entries))
	}
	t.Logf("stateOf with %d requests and %d entries: %v each; the gate waited at most %v for the lock", e.cfg.MaxRequests, e.cfg.MaxEntries, took, longest)
	if longest > 100*time.Millisecond {
		t.Fatalf("a gate request waited %v while views were built", longest)
	}
}

func TestUserAgentCacheIsBounded(t *testing.T) {
	for i := 0; i < 5*uaCacheSize; i++ {
		clientOf("Mozilla/5.0 (iPhone) Safari/" + itoa(i))
	}
	uaCache.Lock()
	n := len(uaCache.m)
	uaCache.Unlock()
	if n > uaCacheSize {
		t.Fatalf("%d cached user agents", n)
	}
	if c := clientOf("Mozilla/5.0 (iPhone) Safari/1"); c.Browser == nil || *c.Browser != "Safari" {
		t.Fatal("cached or not, the answer is the same")
	}
}

func TestCountingARefusalDoesNotWakeTheApps(t *testing.T) {
	e := newEnv(t)
	sub := e.rt.st.hub.subscribe("dev", 3, 10)
	in := clientInfo{Host: testHost, IP: "198.51.100.7", Path: "/x"}
	e.rt.st.recordAttempt("other", in)
	if len(sub.ch) != 1 {
		t.Fatal("a new line in the history is news")
	}
	<-sub.ch
	for i := 0; i < 200; i++ {
		e.rt.st.recordAttempt("other", in)
	}
	if len(sub.ch) != 0 {
		t.Fatal("a client hammering one URL woke every open app on each request")
	}
	if a := e.state().Entries; len(a) != 1 || a[0].Count != 201 {
		t.Fatalf("entries: %+v", a)
	}
}

// ---- M4: the defaults fail closed ----

func TestGateListenerFailsClosed(t *testing.T) {
	check := func(env map[string]string) (errs, warns []string) {
		_, errs, warns = loadConfig("", minimalEnv(env))
		return
	}
	for _, listen := range []string{":8080", "0.0.0.0:8080", "[::]:8080", "gate.internal:8080", "192.0.2.5:8080"} {
		if errs, _ := check(map[string]string{"KNOCKKNOCKIE_LISTEN": listen}); !hasProblem(errs, "proxy_secret is not set") {
			t.Errorf("listen %s without a secret must be refused: %v", listen, errs)
		}
	}
	for _, listen := range []string{"127.0.0.1:8080", "[::1]:8080", "localhost:8080", "127.0.0.2:80"} {
		if errs, _ := check(map[string]string{"KNOCKKNOCKIE_LISTEN": listen}); len(errs) != 0 {
			t.Errorf("a loopback listener needs no secret: %s %v", listen, errs)
		}
	}
	if errs, _ := check(nil); len(errs) != 0 {
		t.Errorf("the default (loopback) must start: %v", errs)
	}
	// with the secret anything goes; the explicit opt-out works and is loud
	if errs, _ := check(map[string]string{"KNOCKKNOCKIE_LISTEN": ":8080", "KNOCKKNOCKIE_PROXY_SECRET": strings.Repeat("s", 32)}); len(errs) != 0 {
		t.Errorf("secret set: %v", errs)
	}
	errs, warns := check(map[string]string{"KNOCKKNOCKIE_LISTEN": ":8080", "KNOCKKNOCKIE_ALLOW_OPEN_GATE": "true"})
	if len(errs) != 0 || !hasProblem(warns, "allow_open_gate is on") {
		t.Errorf("opt-out: %v %v", errs, warns)
	}
	if errs, _ := check(map[string]string{"KNOCKKNOCKIE_LISTEN": ":8080", "KNOCKKNOCKIE_ALLOW_OPEN_GATE": "maybe"}); !hasProblem(errs, "allow_open_gate") {
		t.Errorf("a bad boolean: %v", errs)
	}
	// the forged-header risk of a public API listener
	if _, warns := check(map[string]string{"KNOCKKNOCKIE_API_LISTEN": ":8081", "KNOCKKNOCKIE_API_CLIENT_IP_HEADER": "X-Forwarded-For"}); !hasProblem(warns, "forge the header") {
		t.Errorf("api_client_ip_header on a public listener must warn: %v", warns)
	}
	if _, warns := check(map[string]string{"KNOCKKNOCKIE_API_CLIENT_IP_HEADER": "X-Forwarded-For"}); hasProblem(warns, "forge the header") {
		t.Errorf("no warning on loopback: %v", warns)
	}
	// serve refuses to start
	var out, errb strings.Builder
	if code := runCLI([]string{"serve"}, minimalEnv(map[string]string{"KNOCKKNOCKIE_LISTEN": ":8080", "KNOCKKNOCKIE_STATE_DIR": shortTempDir(t)}), &out, &errb, false); code != 1 || !strings.Contains(errb.String(), "proxy_secret is not set") {
		t.Fatalf("serve: %d %s", code, errb.String())
	}
}

// ---- L1: the visitor's query cannot change the gate's mode ----

func TestVisitorQueryCannotSwitchTheMode(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	// Caddy keeps the visitor's query on the auth request; the mode lives in the path
	req := httptest.NewRequest("GET", "/verify?mode=status", nil)
	b.describe(req, "GET", "/?mode=status")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	e.rt.gate.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "autofocus") || len(e.rt.st.attempts) == 0 {
		t.Fatalf("a query parameter switched the gate to status mode: %d", rec.Code)
	}
}

// ---- L2: no country unless the operator names a header ----

func TestNoCountryWithoutAConfiguredHeader(t *testing.T) {
	e := newEnv(t, func(c *config) { c.CountryHeader = "" })
	d, _ := e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-KK-Country": "ZZ"})
	if d.country != "" {
		t.Fatalf("the visitor chose the country: %q", d.country)
	}
}

// ---- L3: removing a device takes back what it approved ----

func TestRemovingAnApproverEndsItsSessionsAndApprovals(t *testing.T) {
	e := newEnv(t)
	second := randomSigner(t)
	d2 := e.pair(second, "tablet", "android", true)

	in := e.browser("198.51.100.7")
	in.admit(3600) // by the phone
	by2 := e.browser("198.51.100.8")
	r2 := by2.knock("/")
	e.phone = second
	if code, m := e.decide(r2.ID, "approve", 3600); code != 200 {
		t.Fatalf("approve by the tablet: %d %s", code, m)
	}
	by2.nav("/") // collected: a session approved by the tablet
	r3 := e.browser("198.51.100.9").knock("/")
	if code, _ := e.decide(r3.ID, "approve", 3600); code != 200 { // approved by the tablet, not yet collected
		t.Fatal("approve 3")
	}
	if len(e.rt.st.sessionList()) != 2 {
		t.Fatal("two sessions expected")
	}
	if found, err := e.rt.st.removeDevice(d2.ID); !found || err != nil {
		t.Fatalf("remove: %v %v", found, err)
	}
	if got := by2.send("GET", "/x", nil); got.Code != 403 {
		t.Fatal("the removed tablet's session still works")
	}
	if got := in.send("GET", "/x", nil); got.Code != 200 {
		t.Fatal("the phone's session must survive the removal of another device")
	}
	if !e.rt.st.reqByID(r3.ID).Withdrawn {
		t.Fatal("an approval by the removed device can still be collected")
	}
	e.crash()
	if len(e.rt.st.sessionList()) != 1 {
		t.Fatal("the revocation did not reach the disk")
	}
}

// ---- L4: errors in the log carry no URL ----

func TestWebhookErrorsDoNotLogTheURL(t *testing.T) {
	e := newEnv(t)
	h, _, err := e.rt.st.putHook(hookRec{URL: "http://127.0.0.1:1/hook/capability-token-123", Secret: "0123456789abcdef", Events: []string{"request.created"}})
	if err != nil {
		t.Fatal(err)
	}
	e.rt.hooks.after = func(time.Duration, func()) {} // no retries: the failure is final here
	e.rt.hooks.outstanding.Add(1)
	e.rt.hooks.run(hookJob{hookID: h.ID, id: "d1", event: "request.created", body: []byte("{}"), first: e.clk.Now()})
	logs := e.logbuf.String()
	if strings.Contains(logs, "capability-token-123") || strings.Contains(logs, "/hook/") {
		t.Fatalf("the webhook URL is in the log: %s", logs)
	}
	got := e.rt.hooks.deliveries(h.ID)
	if len(got) != 1 || got[0].OK || strings.Contains(got[0].Error, "capability-token-123") {
		t.Fatalf("delivery log: %+v", got)
	}
}

// ---- L5: visitor-chosen text stays small and plain ----

func TestVisitorTextCannotSmuggleControlsOrLongNames(t *testing.T) {
	if c := clientOf("Mozilla/5.0 (compatible; " + strings.Repeat("A", 100) + "bot/1.0)"); c.Browser == nil || len(*c.Browser) > 32 {
		t.Fatalf("a crawler name is capped: %+v", c)
	}
	if got := cleanText("a\u202eb\u200bc\u0085d\x1b[31m", 50); strings.ContainsAny(got, "\u202e\u200b\u0085\x1b") {
		t.Fatalf("bidi, zero-width or control characters kept: %q", got)
	}
	for _, name := range []string{"phone\u202e", "ph\x1b[31mone", "ph\u0085one", "ph\u200bone", "<b>"} {
		if validDeviceName(name) {
			t.Errorf("device name %q accepted", name)
		}
	}
	if !validDeviceName("Anna's iPhone 15") || !validDeviceName("Telefon Zosi") {
		t.Error("plain names must pass")
	}
}

// ---- L6: a full history keeps recording; the log of bad requests is bounded ----

func TestAFullHistoryKeepsRecording(t *testing.T) {
	e := newEnv(t, func(c *config) { c.MaxEntries = 16 })
	for i := 0; i < 16; i++ {
		e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "198.51.100." + itoa(i+1), Path: "/"})
		e.clk.Advance(time.Second)
	}
	e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "203.0.113.200", Path: "/new"})
	found := false
	for _, a := range e.rt.st.attempts {
		if a.IP == "203.0.113.200" {
			found = true
		}
		if a.IP == "198.51.100.1" {
			t.Error("the oldest entry should have made room")
		}
	}
	if !found || len(e.rt.st.attempts) > 16 {
		t.Fatalf("a new client was not recorded in a full table (%d entries)", len(e.rt.st.attempts))
	}
}

func TestBadRequestLogIsBounded(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 300; i++ {
		req := httptest.NewRequest("GET", "/verify", nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("X-Forwarded-Host", "not a host")
		e.rt.gate.ServeHTTP(httptest.NewRecorder(), req)
	}
	if n := strings.Count(e.logbuf.String(), "gate_bad_request"); n != 20 {
		t.Fatalf("%d lines for a flood of 300, want 20 a minute", n)
	}
}

// ---- L7: cookie names that cannot work are errors ----

func TestCookieNamesThatCannotWorkAreErrors(t *testing.T) {
	bad := func(env map[string]string, want string) {
		t.Helper()
		if _, errs, _ := loadConfig("", minimalEnv(env)); !hasProblem(errs, want) {
			t.Errorf("%v: wanted %q in %v", env, want, errs)
		}
	}
	bad(map[string]string{"KNOCKKNOCKIE_SESSION_COOKIE": "__Host-w"}, "session_cookie")
	bad(map[string]string{"KNOCKKNOCKIE_TICKET_COOKIE": "wt"}, "ticket_cookie")
	bad(map[string]string{"KNOCKKNOCKIE_TICKET_COOKIE": "__Secure-wt"}, "ticket_cookie")
	if _, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_SESSION_COOKIE": "__Secure-door", "KNOCKKNOCKIE_TICKET_COOKIE": "__Host-ticket"})); len(errs) != 0 {
		t.Errorf("good names: %v", errs)
	}
}

// ---- L8: the state directory is private ----

func TestStateDirectoryIsMadePrivate(t *testing.T) {
	dir := shortTempDir(t)
	os.Chmod(dir, 0o755)
	os.WriteFile(filepath.Join(dir, ".tmp-123"), []byte("x"), 0o600)
	lock, _, err := openStateDir(dir, newLogger(io.Discard, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(dir, ".tmp-123")); err == nil {
		t.Fatal("the leftover of an interrupted write stays")
	}
}

// ---- L10: two knocks never share a code ----

func TestPendingCodesAreUnique(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Limits.MinuteLimit = 1000; c.Limits.HourLimit = 1000; c.MaxRequests = 500 })
	seen := map[string]bool{}
	for i := 0; i < 90; i++ {
		out, r := e.rt.st.press("nonce-"+itoa(i), clientInfo{Host: testHost, IP: testAddr(i), Path: "/", AppID: testHost, AppName: testHost}, "")
		if out != pressCreated {
			t.Fatalf("press %d: %v", i, out)
		}
		if seen[r.Code] {
			t.Fatalf("code %s is shown by two pending requests", r.Code)
		}
		seen[r.Code] = true
	}
}

// ---- L12: typos and the small things ----

func TestUnknownEnvironmentVariablesAreReported(t *testing.T) {
	old := environ
	defer func() { environ = old }()
	environ = func() []string {
		return []string{"KNOCKKNOCKIE_COOKIE_DOMAIN=example.com", "KNOCKKNOCKIE_COOKIE_DOMIAN=x", "KNOCKKNOCKIE_PROXY_SECRET_FILE=/x", "KNOCKKNOCKIE_CONFIG=/c", "KNOCKKNOCKIE_APNS_KEY_FILE=/y", "KNOCKKNOCKIE_LISTEN_FILE=/z", "PATH=/bin"}
	}
	got := unknownEnv(&config{})
	if len(got) != 2 || got[0] != "KNOCKKNOCKIE_COOKIE_DOMIAN" || got[1] != "KNOCKKNOCKIE_LISTEN_FILE" {
		t.Fatalf("unknown: %v", got)
	}
	var out, errb strings.Builder
	runCLI([]string{"config", "check"}, minimalEnv(nil), &out, &errb, false)
	if !strings.Contains(out.String(), "KNOCKKNOCKIE_COOKIE_DOMIAN is not an option") {
		t.Fatalf("config check:\n%s", out.String())
	}
}

func TestAPIHopsAreSeparate(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIClientIPHeader = "X-Forwarded-For"; c.ClientIPHops = 1; c.APIClientIPHops = 2 })
	req := httptest.NewRequest("GET", "/v1/state", nil)
	req.Header.Set("X-Forwarded-For", "198.51.100.9, 192.0.2.1")
	if ip := e.rt.api.clientIP(req); ip != "198.51.100.9" {
		t.Fatalf("api hops: %s", ip)
	}
}

// ---- pairing: who enrolled ----

func TestPairingReportsWhoEnrolled(t *testing.T) {
	e := newEnv(t)
	tok, _, _ := e.rt.st.newPairing("", false, []string{"api.example.com"})
	id := pairingID(tok)
	if state, _ := e.rt.st.pairStatus(id); state != "pending" {
		t.Fatalf("state %s", state)
	}
	s := randomSigner(t)
	if rec := e.rawPair(tok, "Pixel 8", "android", s, tok, "198.51.100.50"); rec.Code != 200 {
		t.Fatal("pair")
	}
	state, d := e.rt.st.pairStatus(id)
	if state != "paired" || d.Name != "Pixel 8" || d.Platform != "android" || d.KeyID != s.id || d.Approve {
		t.Fatalf("status: %s %+v", state, d)
	}
	// the token is used up even though the record stays for the CLI
	if rec := e.rawPair(tok, "Again", "android", randomSigner(t), tok, "198.51.100.51"); rec.Code != 403 {
		t.Fatalf("reuse: %d", rec.Code)
	}
	e.clk.Advance(11 * time.Minute)
	e.rt.st.sweep()
	if state, _ := e.rt.st.pairStatus(id); state != "expired" {
		t.Fatalf("after expiry: %s", state)
	}
	if state, _ := e.rt.st.pairStatus("nonexistent0000000"); state != "expired" {
		t.Fatal("unknown id")
	}
}

func TestCLIPairWaitsAndSaysWhoEnrolled(t *testing.T) {
	c := newCLIEnv(t)
	var out syncBuf
	var errb syncBuf
	done := make(chan int, 1)
	go func() {
		done <- runCLI([]string{"pair", "--no-qr", "--name", "Kitchen"}, envOf(c.vars), &out, &errb, false)
	}()
	var token string
	waitFor(t, "the pairing link", func() bool {
		i := strings.Index(out.String(), "&t=")
		if i < 0 || len(out.String()) < i+3+26 {
			return false
		}
		token = out.String()[i+3 : i+3+26]
		return true
	})
	select {
	case code := <-done:
		t.Fatalf("pair returned (%d) before anything enrolled:\n%s", code, out.String())
	case <-time.After(300 * time.Millisecond):
	}
	s := randomSigner(t)
	if rec := c.rawPair(token, "Pixel 8", "android", s, token, "198.51.100.60"); rec.Code != 200 {
		t.Fatalf("pair: %d", rec.Code)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pair did not notice the enrolment")
	}
	text := out.String()
	for _, want := range []string{"Paired:", `"Kitchen"`, "(android)", "Key fingerprint  " + fingerprint(s.id), "Compare it with"} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}
	// and the device list shows fingerprints
	if _, list, _ := c.run("devices"); !strings.Contains(list, fingerprint(s.id)) {
		t.Fatalf("devices:\n%s", list)
	}
}

func TestCLIPairReportsAnExpiredLink(t *testing.T) {
	c := newCLIEnv(t)
	var out, errb syncBuf
	done := make(chan int, 1)
	go func() { done <- runCLI([]string{"pair", "--no-qr"}, envOf(c.vars), &out, &errb, false) }()
	waitFor(t, "the pairing link", func() bool { return strings.Contains(out.String(), "Waiting for the app") })
	c.clk.Advance(11 * time.Minute) // the link runs out
	select {
	case code := <-done:
		if code != 1 || !strings.Contains(out.String(), "expired unused") {
			t.Fatalf("%d\n%s%s", code, out.String(), errb.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pair kept waiting for a link that expired")
	}
}

var _ = http.StatusOK

// One approval opens every gated host under the cookie domain: the session cookie is a domain-wide bearer token
// (documented behaviour, pinned here so a change is deliberate).
func TestApprovalForAllOpensEveryGatedHostUnderTheCookieDomain(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Rules = []rule{{ID: "open", Match: []string{"open.example.com"}, Action: "allow"}} })
	b := e.browser("198.51.100.7")
	b.admitScope(3600, scopeAll) // asked for stats.example.com
	for _, host := range []string{"stats.example.com", "other.example.com", "deep.sub.example.com", "example.com"} {
		b.host = host
		if got := b.send("GET", "/x", map[string]string{"Accept": "application/json"}); got.Code != 200 {
			t.Errorf("the session was not accepted on %s: %d", host, got.Code)
		}
	}
	other := e.browser("198.51.100.99")
	other.cookies["__Secure-w"] = b.cookies["__Secure-w"] // replayed from another address and browser
	if got := other.send("GET", "/x", nil); got.Code != 200 {
		t.Errorf("the cookie is a bearer token, not bound to an address: %d", got.Code)
	}
	b.host = "elsewhere.example.org"
	if got := b.send("GET", "/x", nil); got.Code != 403 {
		t.Errorf("hosts outside the cookie domain are not covered: %d", got.Code)
	}
}

// ---- N1: pair keeps waiting for the whole life of the link ----

func TestCLIPairWaitsLongerThanTheServersTimeouts(t *testing.T) {
	if testing.Short() {
		t.Skip("waits 12 s")
	}
	c := newCLIEnv(t)
	var out, errb syncBuf
	done := make(chan int, 1)
	go func() { done <- runCLI([]string{"pair", "--no-qr"}, envOf(c.vars), &out, &errb, false) }()
	var token string
	waitFor(t, "the pairing link", func() bool {
		i := strings.Index(out.String(), "&t=")
		if i < 0 || len(out.String()) < i+3+26 {
			return false
		}
		token = out.String()[i+3 : i+3+26]
		return true
	})
	// the admin server times short calls out after 10 s; the wait must survive that and the 20 s a single call holds
	select {
	case code := <-done:
		t.Fatalf("pair gave up (%d) before the link expired:\n%s%s", code, out.String(), errb.String())
	case <-time.After(12 * time.Second):
	}
	s := randomSigner(t)
	if rec := c.rawPair(token, "Late phone", "ios", s, token, "198.51.100.60"); rec.Code != 200 {
		t.Fatalf("pair: %d", rec.Code)
	}
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "Key fingerprint  "+fingerprint(s.id)) {
			t.Fatalf("exit %d\n%s%s", code, out.String(), errb.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pair did not notice the enrolment")
	}
}

// ---- N4: a visitor cannot make the apps re-read more than once per 5 s ----

func TestHistoryOnlyChangesWakeTheAppsAtMostEveryFiveSeconds(t *testing.T) {
	e := newEnv(t)
	st := e.rt.st
	sub := st.hub.subscribe("dev", 3, 10)
	in := func(i int) clientInfo { return clientInfo{Host: testHost, IP: testAddr(i), Path: "/"} }
	st.recordAttempt("other", in(1))
	if len(sub.ch) != 1 {
		t.Fatal("the first new line wakes the apps")
	}
	<-sub.ch
	for i := 2; i < 40; i++ { // many new lines (each from another /64) within the 5 s
		st.recordAttempt("other", in(i))
		e.clk.Advance(100 * time.Millisecond)
	}
	if len(sub.ch) != 0 {
		t.Fatal("new history lines woke the apps again within 5 s")
	}
	st.sweep()
	if len(sub.ch) != 0 {
		t.Fatal("the queued wake came early")
	}
	e.clk.Advance(2 * time.Second) // 5.8 s since the first
	st.sweep()
	if len(sub.ch) != 1 {
		t.Fatal("the queued wake must come at the first sweep after the 5 s")
	}
	<-sub.ch
	st.sweep()
	if len(sub.ch) != 0 {
		t.Fatal("one queued wake, once")
	}
	// decisions, new requests and session changes are not throttled
	b := e.browser(testAddr(100))
	r := b.knock("/")
	if len(sub.ch) != 1 {
		t.Fatal("a new request wakes the apps at once")
	}
	<-sub.ch
	e.decide(r.ID, "approve", 3600)
	if len(sub.ch) != 1 {
		t.Fatal("a decision wakes the apps at once")
	}
	<-sub.ch
	b.nav("/")
	if len(sub.ch) != 1 {
		t.Fatal("a new session wakes the apps at once")
	}
}

// ---- N5: the state directory must be ours ----

func TestStateDirectoryOwnerAndPriorContents(t *testing.T) {
	log := newLogger(io.Discard, time.Now)
	// not ours: refused, and the mode is left alone
	dir := shortTempDir(t)
	os.Chmod(dir, 0o755)
	if _, _, err := openStateDirAs(dir, log, os.Geteuid()+1); err == nil || !strings.Contains(err.Error(), "not by the user the server runs as") {
		t.Fatalf("a directory of another user: %v", err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o755 {
		t.Fatalf("a directory that is not ours was chmod'ed to %v", st.Mode().Perm())
	}
	// ours, open, holding state: refused, not tightened
	for _, name := range stateFileNames {
		d := shortTempDir(t)
		os.Chmod(d, 0o775)
		os.WriteFile(filepath.Join(d, name), []byte("{}"), 0o600)
		if _, _, err := openStateDir(d, log); err == nil || !strings.Contains(err.Error(), "already holds "+name) {
			t.Fatalf("an open directory holding %s: %v", name, err)
		}
		if st, _ := os.Stat(d); st.Mode().Perm() != 0o775 {
			t.Fatalf("mode changed to %v although the server refused", st.Mode().Perm())
		}
	}
	// ours, private, holding state: fine
	d := shortTempDir(t)
	os.WriteFile(filepath.Join(d, "devices.json"), []byte(`{"version":1,"devices":[]}`), 0o600)
	l, _, err := openStateDir(d, log)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	// ours, open, empty: tightened, and the old mode is logged
	var buf syncBuf
	d2 := shortTempDir(t)
	os.Chmod(d2, 0o750)
	l2, _, err := openStateDir(d2, newLogger(&buf, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	if st, _ := os.Stat(d2); st.Mode().Perm() != 0o700 {
		t.Fatalf("not tightened: %v", st.Mode().Perm())
	}
	if !strings.Contains(buf.String(), `"event":"state_dir_tightened"`) || !strings.Contains(buf.String(), `"was":"750"`) {
		t.Fatalf("the old mode must be logged: %s", buf.String())
	}
}

// ---- N6: a revocation answers storage_error every time until it is durable ----

func TestRetriedRevocationKeepsAnsweringStorageErrorUntilDurable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	sess := e.rt.st.sessionList()[0]
	other := randomSigner(t)
	e.pair(other, "second", "android", true)
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)

	os.Chmod(e.dir, 0o500)
	defer os.Chmod(e.dir, 0o700)
	endBody := map[string]any{"sessionId": sess.ID, "signature": e.phone.sign(endMessage(sess.ID, sess.Challenge))}
	for i := 0; i < 3; i++ { // the retry must not turn into unknown_session
		if code, msg := e.errorOf("POST", "/v1/endings", endBody); code != 500 || msg != errStorage {
			t.Fatalf("attempt %d: %d %s", i, code, msg)
		}
	}
	// the same for end-all (a retry with the same time would otherwise be "stale")
	ts := e.clk.Now().Unix()
	all := map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))}
	for i := 0; i < 2; i++ {
		if code, msg := e.errorOf("POST", "/v1/endings", all); code != 500 || msg != errStorage {
			t.Fatalf("end-all attempt %d: %d %s", i, code, msg)
		}
	}
	// unpairing: the retry must not turn into 401 (both apps would forget the server and the device would come back)
	e.phone = other
	for i := 0; i < 3; i++ {
		if code, msg := e.errorOf("DELETE", "/v1/device", nil); code != 500 || msg != errStorage {
			t.Fatalf("unpair attempt %d: %d %s", i, code, msg)
		}
	}
	// the half-removed device is good for nothing else
	if code, _ := e.errorOf("GET", "/v1/state", nil); code != 401 {
		t.Fatalf("a device whose removal is pending can still use the API: %d", code)
	}
	// the disk comes back: the retry succeeds, and from then on the device is plainly gone
	os.Chmod(e.dir, 0o700)
	if code, msg := e.errorOf("DELETE", "/v1/device", nil); code != 200 {
		t.Fatalf("the retry once the disk works: %d %s", code, msg)
	}
	if code, _ := e.errorOf("DELETE", "/v1/device", nil); code != 401 {
		t.Fatalf("after it is durable the device is unknown: %d", code)
	}
	e.crash()
	if _, ok := e.rt.st.deviceByKey(other.id); ok {
		t.Fatal("the removed device came back after a restart")
	}
	if len(e.rt.st.sessionList()) != 0 {
		t.Fatal("the ended sessions came back after a restart")
	}
}

// ---- refusal_status under nginx, and the nonce bound ----

func TestStatusModeAlwaysAnswers403(t *testing.T) {
	e := newEnv(t, func(c *config) { c.RefusalStatus = 404 })
	b := pageBrowser{e.browser("198.51.100.7")}
	check := func(host, ip string) int {
		req := httptest.NewRequest("GET", "/verify/status", nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("X-Original-URL", "https://"+host+"/")
		req.Header.Set("X-Forwarded-For", ip)
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		return rec.Code
	}
	for name, code := range map[string]int{
		"a stranger":         check(testHost, "198.51.100.7"),
		"outside the domain": check("elsewhere.example.org", "198.51.100.7"),
		"an unusable host":   check("not a host", "198.51.100.7"),
	} {
		if code != 403 {
			t.Errorf("%s: /verify/status answered %d; auth_request understands only 401 and 403", name, code)
		}
	}
	// the page that follows carries the configured status
	if got := b.nav("/"); got.Code != 404 {
		t.Fatalf("/page answers with refusal_status: %d", got.Code)
	}
	if got := e.browser("198.51.100.8").nav("/"); got.Code != 404 {
		t.Fatalf("/verify answers with refusal_status: %d", got.Code)
	}
}

func TestNonceCacheBoundIsCheckedAgainstTheConfiguration(t *testing.T) {
	_, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_MAX_DEVICES": "50", "KNOCKKNOCKIE_API_RATE_KEY": "200"}))
	if !hasProblem(errs, "nonces the API remembers") {
		t.Fatalf("50 devices x 200 calls x 3 do not fit 20000 nonces: %v", errs)
	}
	if _, errs, _ := loadConfig("", minimalEnv(nil)); len(errs) != 0 {
		t.Fatalf("the defaults must fit: %v", errs)
	}
}
