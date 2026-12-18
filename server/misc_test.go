package main

import (
	"math/rand"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientOf(t *testing.T) {
	for _, tc := range []struct {
		ua                      string
		browser, system, device string
		label                   string
	}{
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Mobile/15E148 Safari/604.1", "Safari", "iOS 17", "iPhone", "Safari, iPhone"},
		{"Mozilla/5.0 (iPad; CPU OS 16_6 like Mac OS X) AppleWebKit/605.1.15 CriOS/120.0 Mobile/15E148 Safari/604.1", "Chrome", "iOS 16", "iPad", "Chrome, iPad"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.4 Safari/605.1.15", "Safari", "macOS", "Mac", "Safari, Mac"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0", "Edge", "Windows", "", "Edge, Windows"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:121.0) Gecko/20100101 Firefox/121.0", "Firefox", "Linux", "", "Firefox, Linux"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36", "Chrome", "Android 14", "Android phone", "Chrome, Android phone"},
		{"Mozilla/5.0 (Linux; Android 13; SM-X700) AppleWebKit/537.36 Chrome/120.0.0.0 Safari/537.36", "Chrome", "Android 13", "Android tablet", "Chrome, Android tablet"},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 Chrome/120.0 Safari/537.36", "Chrome", "ChromeOS", "", "Chrome, ChromeOS"},
		{"curl/8.4.0", "curl", "", "", "curl"},
		{"python-requests/2.31.0", "python-requests", "", "", "python-requests"},
		{"Go-http-client/2.0", "Go-http-client", "", "", "Go-http-client"},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "Googlebot", "", "", "Googlebot"},
		{"Mozilla/5.0 (compatible; zgrab/0.x)", "zgrab", "", "", "zgrab"},
		{"", "", "", "", ""},
		{"   ", "", "", "", ""},
		{"something else entirely", "", "", "", ""},
	} {
		c := clientOf(tc.ua)
		got := [3]string{}
		for i, p := range []*string{c.Browser, c.System, c.Device} {
			if p != nil {
				got[i] = *p
			}
		}
		if got != [3]string{tc.browser, tc.system, tc.device} || c.label() != tc.label {
			t.Errorf("%q: %v %q, want %v %q", tc.ua, got, c.label(), [3]string{tc.browser, tc.system, tc.device}, tc.label)
		}
	}
}

// Only names from the lists come out, never text from the header; a long header is cut before any pattern runs.
func TestClientOfNeverEchoesTheHeader(t *testing.T) {
	c := clientOf("<script>alert(1)</script> Mozilla/5.0 (iPhone; CPU iPhone OS 17_4) Safari/604.1")
	if c.Browser == nil || *c.Browser != "Safari" || strings.ContainsAny(c.label(), "<>") {
		t.Fatalf("%+v", c)
	}
	start := time.Now()
	clientOf(strings.Repeat("Mozilla/5.0 ", 1<<16) + "curl/8")
	clientOf(strings.Repeat("a", 1<<20))
	if time.Since(start) > time.Second {
		t.Fatal("the user agent parser is slow on hostile input")
	}
	if c := clientOf(strings.Repeat("x", 600) + "curl/8"); c.Browser != nil {
		t.Fatal("text beyond the cut was parsed")
	}
	// the bot name is the only text taken from the header: letters, digits, _ and - only
	if c := clientOf("Mozilla/5.0 (compatible; Evil-Bot/1.0)"); c.Browser == nil || *c.Browser != "Evil-Bot" {
		t.Fatalf("%+v", c)
	}
}

func TestLogsNeverContainSecrets(t *testing.T) {
	e := newEnv(t)
	e.startPush()
	e.register(e.phone, "apns", apnsToken1)
	e.apns.err = errDeadToken
	b := e.browser("198.51.100.7")
	b.admit(3600)
	// refused calls of every kind
	req := e.signedRequest("GET", "/v1/state", nil, apiOpts{ts: 1})
	auth := req.Header.Get("X-KK-Auth")
	e.do(req)
	tok, _, _ := e.rt.st.newPairing("x", true, nil)
	s := randomSigner(t)
	e.rawPair("WRONGWRONGWRONGWRONGWRONG", "x", "ios", s, "WRONGWRONGWRONGWRONGWRONG", "198.51.100.77")
	proof := s.sign(pairMessage(s.id, tok))
	e.rawPair(tok, "x", "ios", s, tok, "198.51.100.78")
	b.send("GET", "/x", map[string]string{"X-KK-Pass": "v1.abc.123.sig"})
	waitFor(t, "push logs", func() bool { return strings.Contains(e.logbuf.String(), "push_token_forgotten") })
	e.rt.st.persist(fDevices)
	logs := e.logbuf.String()
	secrets := map[string]string{
		"session cookie": b.cookies["__Secure-w"], "auth header": auth, "pairing token": tok, "pairing proof": proof, "proxy secret": testSecret,
		"push token": apnsToken1, "private key": loadVectors(t).PrivateKey, "signature": strings.Split(auth, ".")[4],
	}
	for name, v := range secrets {
		if v != "" && strings.Contains(logs, v) {
			t.Errorf("%s in the log", name)
		}
	}
	if strings.Contains(logs, "Cookie") || strings.Contains(strings.ToLower(logs), "set-cookie") {
		t.Error("cookie headers in the log")
	}
	// every line is one JSON object with a timestamp and an event
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if !strings.HasPrefix(line, `{"event":`) && !strings.Contains(line, `"event"`) || !strings.Contains(line, `"ts"`) || !strings.HasSuffix(line, "}") {
			t.Fatalf("not a JSON log line: %s", line)
		}
	}
}

func TestAuthFailureLogIsBounded(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIRateIP = 100000 })
	for i := 0; i < 500; i++ {
		e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ts: 1, ip: testAddr(i % 250)}))
	}
	if n := strings.Count(e.logbuf.String(), "api_unauthorized"); n != 20 {
		t.Fatalf("%d auth failure lines for a flood of 500, want 20 a minute", n)
	}
	e.clk.Advance(time.Minute)
	e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ts: 1}))
	if n := strings.Count(e.logbuf.String(), "api_unauthorized"); n != 21 {
		t.Fatalf("the next minute logs again: %d", n)
	}
}

// Hostile input must never panic or grow memory without bound.
func TestHostileInputs(t *testing.T) {
	e := newEnv(t)
	rnd := rand.New(rand.NewSource(1))
	junk := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rnd.Intn(256))
		}
		return string(b)
	}
	for i := 0; i < 300; i++ {
		req := httptest.NewRequest("GET", "/verify", nil)
		req.Header.Set(secretHdr, testSecret)
		for _, h := range []string{"X-Forwarded-Host", "X-Forwarded-Uri", "X-Forwarded-For", "X-KK-Host", "X-KK-Uri", "X-Original-URL", "X-KK-Method", "User-Agent", "X-KK-Pass", "X-KK-Country", "Cookie"} {
			if rnd.Intn(2) == 0 {
				req.Header.Set(h, strings.Map(func(r rune) rune {
					if r == '\r' || r == '\n' || r == 0 {
						return 'x'
					}
					return r
				}, junk(rnd.Intn(300))))
			}
		}
		if rnd.Intn(2) == 0 {
			req.Header.Set("X-Forwarded-Host", testHost)
		}
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		if rec.Code == 200 || rec.Code == 500 {
			t.Fatalf("hostile request got %d", rec.Code)
		}
	}
	for i := 0; i < 300; i++ {
		req := httptest.NewRequest("POST", "/v1/pair", strings.NewReader(junk(rnd.Intn(500))))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100." + itoa(i%250) + ":1"
		e.do(req)
		req = httptest.NewRequest("GET", "/v1/state", nil)
		req.Header.Set("X-KK-Auth", "v1."+junk(rnd.Intn(80)))
		e.do(req)
	}
	// a flood of distinct addresses does not grow the tables beyond their caps
	for i := 0; i < 20000; i++ {
		e.rt.api.byIP.allow("k" + itoa(i))
		e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "198." + itoa(i/65000) + "." + itoa(i/250%250) + "." + itoa(i%250)})
	}
	if e.rt.api.byIP.size() > maxLimiterKey || len(e.rt.st.attempts) > e.cfg.MaxEntries {
		t.Fatalf("tables grew: %d %d", e.rt.api.byIP.size(), len(e.rt.st.attempts))
	}
}

func TestConcurrentUse(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Limits.IPLimit = 100
		c.Limits.MinuteLimit = 1000
		c.Limits.HourLimit = 1000
		c.APIRateIP = 100000
		c.APIRateKey = 100000
	})
	e.startPush()
	e.register(e.phone, "apns", apnsToken1)
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					e.rt.st.sweep()
					e.rt.st.saveIfNeeded()
					e.state()
				}
			}
		}()
	}
	var visitors sync.WaitGroup
	for i := 0; i < 20; i++ {
		visitors.Add(1)
		go func(i int) {
			defer visitors.Done()
			b := e.browser(testAddr(i))
			land := b.nav("/")
			b.press(land.Body)
			b.nav("/")
		}(i)
	}
	visitors.Wait()
	for _, r := range e.state().Pending {
		e.decide(r.ID, "approve", 600)
	}
	close(stop)
	wg.Wait()
	if n := len(e.state().Pending); n != 0 {
		t.Fatalf("%d still pending", n)
	}
}

func TestVisitorTextIsCleaned(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.ua = "Mozilla\x01/5.0\x7f (iPhone) Safari/604.1\u0085"
	r := b.knock("/a\x01b\x1fc")
	if strings.ContainsAny(r.Path+r.UserAgent, "\x01\x1f\x7f\u0085") {
		t.Fatalf("control characters kept: %q %q", r.Path, r.UserAgent)
	}
	for in, want := range map[string]string{"fe80::1%eth0": "unknown", "198.51.100.7%x": "unknown", "198.51.100.7": "198.51.100.7"} {
		if got := normIP(in); got != want {
			t.Errorf("normIP(%q) = %q, want %q", in, got, want)
		}
	}
	_, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_API_LISTEN": "127.0.0.1:8080"}))
	if !hasProblem(errs, "must differ") {
		t.Error("the same address for both listeners")
	}
}
