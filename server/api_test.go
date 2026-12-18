package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthMatrix(t *testing.T) {
	e := newEnv(t)
	other := randomSigner(t) // a key that is not paired
	now := e.clk.Now().Unix()
	for _, tc := range []struct {
		name string
		o    apiOpts
		want int
	}{
		{"valid", apiOpts{}, 200},
		{"stale by 61 s", apiOpts{ts: now - 61}, 401},
		{"stale by 60 s", apiOpts{ts: now - 60}, 200},
		{"future by 61 s", apiOpts{ts: now + 61}, 401},
		{"future by 60 s", apiOpts{ts: now + 60}, 200},
		{"unknown key", apiOpts{signer: other}, 401},
		{"no header", apiOpts{header: func(string) string { return "" }}, 401},
		{"wrong version", apiOpts{header: func(a string) string { return "v2" + a[2:] }}, 401},
		{"too few parts", apiOpts{header: func(a string) string { return a[:strings.LastIndex(a, ".")] }}, 401},
		{"too many parts", apiOpts{header: func(a string) string { return a + ".x" }}, 401},
		{"short nonce", apiOpts{nonce: "abc"}, 401},
		{"bad signature", apiOpts{header: func(a string) string { return a[:len(a)-4] + "AAAA" }}, 401},
		{"key id of another key", apiOpts{header: func(a string) string { return strings.Replace(a, e.phone.id, other.id, 1) }}, 401},
		{"non-numeric time", apiOpts{header: func(a string) string { p := strings.Split(a, "."); p[2] = "now"; return strings.Join(p, ".") }}, 401},
		{"upper-case key id", apiOpts{header: func(a string) string { return strings.Replace(a, e.phone.id, strings.ToUpper(e.phone.id), 1) }}, 401},
	} {
		rec := e.do(e.signedRequest("GET", "/v1/state", nil, tc.o))
		if rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, rec.Code, rec.Body.String(), tc.want)
		}
		if rec.Code == 401 && strings.TrimSpace(rec.Body.String()) != `{"error":"unauthorized"}` {
			t.Errorf("%s: the refusal must be bare, got %s", tc.name, rec.Body.String())
		}
	}
}

func TestRefusalsLeakNothing(t *testing.T) {
	e := newEnv(t)
	other := randomSigner(t)
	reasons := map[string]bool{}
	for _, rec := range []*httptest.ResponseRecorder{
		e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{signer: other})),
		e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ts: 1})),
		e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{header: func(a string) string { return a[:len(a)-4] + "AAAA" }})),
	} {
		reasons[rec.Body.String()+rec.Header().Get("Content-Type")] = true
	}
	if len(reasons) != 1 {
		t.Fatalf("unknown key, stale and bad signature must look alike: %v", reasons)
	}
}

func TestSignatureCoversMethodPathQueryAndBody(t *testing.T) {
	e := newEnv(t)
	body := []byte(`{"provider":"fcm","token":"` + strings.Repeat("a", 30) + `"}`)
	// sign for one request, send another
	req := e.signedRequest("PUT", "/v1/push", body, apiOpts{})
	for name, mut := range map[string]func(*http.Request){
		"other method": func(r *http.Request) { r.Method = "DELETE" },
		"query added":  func(r *http.Request) { r.RequestURI = "/v1/push?x=1"; r.URL.RawQuery = "x=1" },
		"other body": func(r *http.Request) {
			r.Body = httptestBody(`{"provider":"fcm","token":"` + strings.Repeat("b", 30) + `"}`)
			r.ContentLength = int64(len(body))
		},
	} {
		r2 := req.Clone(req.Context())
		r2.Body = httptestBody(string(body))
		mut(r2)
		if rec := e.do(r2); rec.Code != 401 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	// the path is covered too
	st := e.signedRequest("GET", "/v1/state", nil, apiOpts{})
	st.URL.Path, st.RequestURI = "/v1/events", "/v1/events"
	if rec := e.do(st); rec.Code != 401 {
		t.Errorf("other path: %d", rec.Code)
	}
	// and the right one works exactly once
	r3 := req.Clone(req.Context())
	r3.Body = httptestBody(string(body))
	if rec := e.do(r3); rec.Code != 200 {
		t.Fatalf("the untouched request: %d %s", rec.Code, rec.Body.String())
	}
}

func httptestBody(s string) *nopCloser { return &nopCloser{bytes.NewReader([]byte(s))} }

type nopCloser struct{ *bytes.Reader }

func (nopCloser) Close() error { return nil }

func TestReplayIsRefused(t *testing.T) {
	e := newEnv(t)
	o := apiOpts{nonce: "AAAAAAAAAAAAAAAAAAAAAA"}
	if rec := e.do(e.signedRequest("GET", "/v1/state", nil, o)); rec.Code != 200 {
		t.Fatalf("first: %d", rec.Code)
	}
	if rec := e.do(e.signedRequest("GET", "/v1/state", nil, o)); rec.Code != 401 {
		t.Fatalf("same nonce again: %d", rec.Code)
	}
	// the very same bytes, replayed
	req := e.signedRequest("GET", "/v1/state", nil, apiOpts{})
	e.do(req.Clone(req.Context()))
	if rec := e.do(req.Clone(req.Context())); rec.Code != 401 {
		t.Fatalf("captured request replayed: %d", rec.Code)
	}
	// a nonce is forgotten once the window is over (the timestamp would be stale by then anyway)
	e.clk.Advance(3 * time.Minute)
	if rec := e.do(e.signedRequest("GET", "/v1/state", nil, o)); rec.Code != 200 {
		t.Fatalf("after the window: %d", rec.Code)
	}
	// a nonce is per key
	other := randomSigner(t)
	e.pair(other, "second", "android", true)
	if rec := e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{signer: other, nonce: "AAAAAAAAAAAAAAAAAAAAAA"})); rec.Code != 200 {
		t.Fatalf("same nonce, other key: %d", rec.Code)
	}
}

func TestNonceCacheIsBounded(t *testing.T) {
	clk := &clock{t: time.Unix(testStart, 0)}
	c := newNonceCache(clk.Now, time.Minute, 3)
	for i := 0; i < 3; i++ {
		if fresh, full := c.add("k" + itoa(i)); !fresh || full {
			t.Fatal("room for three")
		}
	}
	if fresh, full := c.add("k9"); fresh || !full {
		t.Fatal("a full cache must say so, not forget")
	}
	clk.Advance(2 * time.Minute)
	if fresh, full := c.add("k9"); !fresh || full {
		t.Fatal("expired entries make room")
	}
}

func TestRoutingAndMethods(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/", 404}, {"GET", "/v1", 404}, {"GET", "/v1/state/", 404}, {"GET", "/healthz", 404}, {"GET", "/verify", 404},
		{"POST", "/v1/state", 405}, {"GET", "/v1/pair", 405}, {"GET", "/v1/decisions", 405}, {"PATCH", "/v1/push", 405}, {"GET", "/v1/device", 405},
	} {
		rec := e.do(httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s %s: CORS header set", tc.method, tc.path)
		}
	}
	rec := e.do(httptest.NewRequest("OPTIONS", "/v1/state", nil))
	if rec.Code != 405 || rec.Header().Get("Access-Control-Allow-Methods") != "" {
		t.Fatalf("preflight must not be answered: %d", rec.Code)
	}
	rec = e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{}))
	for h, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "Content-Type": "application/json"} {
		if rec.Header().Get(h) != want {
			t.Errorf("%s: %q", h, rec.Header().Get(h))
		}
	}
}

func TestBodyRules(t *testing.T) {
	e := newEnv(t)
	good := map[string]any{"provider": "fcm", "token": strings.Repeat("a", 30)}
	if code, _ := e.errorOf("PUT", "/v1/push", good); code != 200 {
		t.Fatal("baseline")
	}
	// larger than 64 KiB
	big := []byte(`{"provider":"fcm","token":"` + strings.Repeat("a", 70<<10) + `"}`)
	if rec := e.do(e.signedRequest("PUT", "/v1/push", big, apiOpts{})); rec.Code != 413 {
		t.Errorf("oversized body: %d", rec.Code)
	}
	for name, body := range map[string]string{
		"unknown field": `{"provider":"fcm","token":"` + strings.Repeat("a", 30) + `","extra":1}`,
		"trailing data": `{"provider":"fcm","token":"` + strings.Repeat("a", 30) + `"} {}`,
		"not an object": `[]`,
		"truncated":     `{"provider":"fcm"`,
		"wrong type":    `{"provider":1,"token":"x"}`,
		"null":          `null`,
		"empty":         ``,
	} {
		if rec := e.do(e.signedRequest("PUT", "/v1/push", []byte(body), apiOpts{})); rec.Code != 400 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "application/jsonx"} {
		b, _ := json.Marshal(good)
		if rec := e.do(e.signedRequest("PUT", "/v1/push", b, apiOpts{ctype: ct})); rec.Code != 415 {
			t.Errorf("content type %s: %d", ct, rec.Code)
		}
	}
	b, _ := json.Marshal(good)
	if rec := e.do(e.signedRequest("PUT", "/v1/push", b, apiOpts{ctype: "application/json; charset=utf-8"})); rec.Code != 200 {
		t.Errorf("charset parameter: %d", rec.Code)
	}
	// the body must be signed: a body on DELETE /v1/push is refused
	if rec := e.do(e.signedRequest("DELETE", "/v1/push", []byte(`{}`), apiOpts{})); rec.Code != 400 {
		t.Errorf("DELETE with a body: %d", rec.Code)
	}
}

func TestRateLimits(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIRateIP = 5; c.APIRateKey = 100 })
	ip := "198.51.100.50"
	var last int
	for i := 0; i < 8; i++ {
		last = e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ip: ip})).Code
		if i < 5 && last != 200 {
			t.Fatalf("call %d: %d", i, last)
		}
	}
	if last != 429 {
		t.Fatalf("over the per-address limit: %d", last)
	}
	rec := e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ip: ip}))
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 needs Retry-After")
	}
	// another address is not affected; so is the same /64
	if code := e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ip: "198.51.100.51"})).Code; code != 200 {
		t.Fatalf("other address: %d", code)
	}
	e.clk.Advance(61 * time.Second)
	if code := e.do(e.signedRequest("GET", "/v1/state", nil, apiOpts{ip: ip})).Code; code != 200 {
		t.Fatalf("next window: %d", code)
	}

	e2 := newEnv(t, func(c *config) { c.APIRateIP = 1000; c.APIRateKey = 3 })
	codes := make([]int, 5)
	for i := range codes {
		codes[i] = e2.do(e2.signedRequest("GET", "/v1/state", nil, apiOpts{ip: "198.51.100." + itoa(60+i)})).Code
	}
	if codes[2] != 200 || codes[3] != 429 {
		t.Fatalf("per-key limit across addresses: %v", codes)
	}

	// IPv6 /64 shares a budget
	e3 := newEnv(t, func(c *config) { c.APIRateIP = 2 })
	var got []int
	for _, ip := range []string{"2001:db8:5:5::1", "2001:db8:5:5::2", "2001:db8:5:5::3"} {
		got = append(got, e3.do(e3.signedRequest("GET", "/v1/state", nil, apiOpts{ip: ip})).Code)
	}
	if got[0] != 200 || got[2] != 429 {
		t.Fatalf("/64 budget: %v", got)
	}
}

func TestLimiterTablesAreBounded(t *testing.T) {
	clk := &clock{t: time.Unix(testStart, 0)}
	l := newWindowLimiter(clk.Now, 5, time.Minute, 100)
	for i := 0; i < 10000; i++ {
		l.allow("k" + itoa(i))
	}
	if l.size() > 100 {
		t.Fatalf("%d keys, cap is 100", l.size())
	}
}

func TestClientAddressOfTheAPI(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIClientIPHeader = "X-Forwarded-For" })
	req := httptest.NewRequest("GET", "/v1/state", nil)
	req.RemoteAddr = "192.0.2.5:4000"
	req.Header.Set("X-Forwarded-For", "203.0.113.1, 198.51.100.9")
	if ip := e.rt.api.clientIP(req); ip != "198.51.100.9" {
		t.Fatalf("behind a proxy: %s", ip)
	}
	e2 := newEnv(t)
	req.Header.Set("X-Forwarded-For", "203.0.113.1")
	if ip := e2.rt.api.clientIP(req); ip != "192.0.2.5" {
		t.Fatalf("without a configured header the peer counts: %s", ip)
	}
}

// ---- pairing ----

func TestPairingFlow(t *testing.T) {
	e := newEnv(t)
	s := randomSigner(t)
	token, expires, _ := e.rt.st.newPairing("Kitchen tablet", false, []string{"api.example.com"})
	if len(token) != 26 || !expires.Equal(e.clk.Now().Add(10*time.Minute)) {
		t.Fatalf("token %q expires %v", token, expires)
	}
	rec := e.rawPair(token, "Pixel", "android", s, token, "198.51.100.30")
	var out struct {
		DeviceID, KeyID, ServerName string
		Approve                     bool
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || out.KeyID != s.id || out.Approve || out.ServerName != "KnockKnockie" || len(out.DeviceID) != 36 {
		t.Fatalf("pair: %d %s", rec.Code, rec.Body.String())
	}
	d, _ := e.rt.st.deviceByKey(s.id)
	if d.Name != "Kitchen tablet" || d.Platform != "android" || d.Approve || len(d.PassHosts) != 1 {
		t.Fatalf("device: %+v", d)
	}
	// one use
	if rec := e.rawPair(token, "Again", "android", randomSigner(t), token, "198.51.100.30"); rec.Code != 403 {
		t.Fatalf("token reuse: %d", rec.Code)
	}
	// the device can call, and as a non-approver sees nothing about visitors
	e.phone = s
	st := e.state()
	if st.Device.Approve || st.Device.Name != "Kitchen tablet" || len(st.Device.PassHosts) != 1 || len(st.Pending)+len(st.Sessions)+len(st.Entries) != 0 {
		t.Fatalf("state of a non-approver: %+v", st)
	}
}

func TestPairingRefusals(t *testing.T) {
	e := newEnv(t)
	newTok := func() string { t, _, _ := e.rt.st.newPairing("x", true, nil); return t }
	s := randomSigner(t)
	tok := newTok()
	n := 0
	for name, tc := range map[string]struct {
		body   string
		status int
	}{
		"wrong token":           {mustJSON(map[string]string{"token": "AAAAAAAAAAAAAAAAAAAAAAAAAA", "name": "x", "platform": "ios", "publicKey": s.pub, "proof": s.sign(pairMessage(s.id, "AAAAAAAAAAAAAAAAAAAAAAAAAA"))}), 403},
		"proof for other key":   {mustJSON(map[string]string{"token": tok, "name": "x", "platform": "ios", "publicKey": s.pub, "proof": randomSigner(t).sign(pairMessage(s.id, tok))}), 403},
		"proof for other token": {mustJSON(map[string]string{"token": tok, "name": "x", "platform": "ios", "publicKey": s.pub, "proof": s.sign(pairMessage(s.id, "other"))}), 403},
		"bad platform":          {mustJSON(map[string]string{"token": tok, "name": "x", "platform": "windows", "publicKey": s.pub, "proof": s.sign(pairMessage(s.id, tok))}), 403},
		"bad public key":        {mustJSON(map[string]string{"token": tok, "name": "x", "platform": "ios", "publicKey": "AAAA", "proof": s.sign(pairMessage(s.id, tok))}), 403},
		"not on the curve":      {mustJSON(map[string]string{"token": tok, "name": "x", "platform": "ios", "publicKey": b64.EncodeToString(append([]byte{4}, make([]byte, 64)...)), "proof": s.sign(pairMessage(s.id, tok))}), 403},
		"unknown field":         {`{"token":"x","name":"x","platform":"ios","publicKey":"x","proof":"x","admin":true}`, 400},
		"not json":              {`token=x`, 400},
	} {
		n++
		ip := "198.51.100." + itoa(100+n) // each refusal from its own address: the limit is per address
		if rec := e.post("/v1/pair", []byte(tc.body), ip); rec.Code != tc.status {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), tc.status)
		}
	}
	// none of those burned the token
	if rec := e.rawPair(tok, "x", "ios", s, tok, "198.51.100.99"); rec.Code != 200 {
		t.Fatalf("the token must survive failed attempts: %d", rec.Code)
	}
	// the typed form of a token works (lower case, groups, look-alikes) when the proof covers what was sent
	typed := newTok()
	sent := strings.ToLower(groupToken(typed))
	if rec := e.rawPair(sent, "typed", "ios", randomSigner(t), sent, "198.51.100.32"); rec.Code != 200 {
		t.Fatalf("typed token: %d %s", rec.Code, rec.Body.String())
	}
	// an expired token
	old := newTok()
	e.clk.Advance(11 * time.Minute)
	if rec := e.rawPair(old, "late", "ios", randomSigner(t), old, "198.51.100.33"); rec.Code != 403 {
		t.Fatalf("expired token: %d", rec.Code)
	}
	// the same key twice
	t2 := newTok()
	if rec := e.rawPair(t2, "dup", "ios", e.phone, t2, "198.51.100.34"); rec.Code != 409 {
		t.Fatalf("already paired: %d", rec.Code)
	}
	// the tokens are random and 128 bits
	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		x := newPairToken()
		if len(x) != 26 || seen[x] || normPairToken(x) != x || x[0] > '7' {
			t.Fatalf("token %q", x)
		}
		seen[x] = true
	}
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestPairingAttemptsAreLimitedPerAddress(t *testing.T) {
	e := newEnv(t)
	tok, _, _ := e.rt.st.newPairing("x", true, nil)
	s := randomSigner(t)
	ip := "198.51.100.40"
	for i := 0; i < 5; i++ {
		if rec := e.rawPair("BBBBBBBBBBBBBBBBBBBBBBBBBB", "x", "ios", s, "BBBBBBBBBBBBBBBBBBBBBBBBBB", ip); rec.Code != 403 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	// the sixth is blocked, even with the right token
	if rec := e.rawPair(tok, "x", "ios", s, tok, ip); rec.Code != 429 {
		t.Fatalf("sixth attempt: %d", rec.Code)
	}
	// another address is fine, and so is the same one an hour later
	if rec := e.rawPair(tok, "x", "ios", s, tok, "198.51.100.41"); rec.Code != 200 {
		t.Fatalf("other address: %d", rec.Code)
	}
	e.clk.Advance(61 * time.Minute)
	tok2, _, _ := e.rt.st.newPairing("y", true, nil)
	if rec := e.rawPair(tok2, "y", "ios", randomSigner(t), tok2, ip); rec.Code != 200 {
		t.Fatalf("after the hour: %d", rec.Code)
	}
	// successes do not count against the limit
	for i := 0; i < 8; i++ {
		tk, _, _ := e.rt.st.newPairing("z", true, nil)
		if rec := e.rawPair(tk, "z", "android", randomSigner(t), tk, "198.51.100.42"); rec.Code != 200 {
			t.Fatalf("success %d: %d", i, rec.Code)
		}
	}
}

func TestPairingLimits(t *testing.T) {
	e := newEnv(t, func(c *config) { c.MaxDevices = 2 })
	tk, _, _ := e.rt.st.newPairing("x", true, nil)
	if rec := e.rawPair(tk, "x", "ios", randomSigner(t), tk, "198.51.100.43"); rec.Code != 200 {
		t.Fatal("second device")
	}
	tk, _, _ = e.rt.st.newPairing("x", true, nil)
	if rec := e.rawPair(tk, "x", "ios", randomSigner(t), tk, "198.51.100.44"); rec.Code != 409 {
		t.Fatalf("over max_devices: %d", rec.Code)
	}
	// outstanding tokens are bounded
	for i := 0; i < maxPairings; i++ {
		e.rt.st.newPairing("x", true, nil)
	}
	if _, _, code := e.rt.st.newPairing("x", true, nil); code != errTooManyPairs {
		t.Fatalf("pairing tokens unbounded: %q", code)
	}
	e.clk.Advance(11 * time.Minute)
	if _, _, code := e.rt.st.newPairing("x", true, nil); code != "" {
		t.Fatal("expired tokens must make room")
	}
}

func TestPairingNames(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct{ owner, device, want string }{
		{"", "Pixel 8", "Pixel 8"},
		{"Kitchen", "Pixel 8", "Kitchen"}, // the owner's choice wins
		{"", "<script>alert(1)</script>", "Phone"},
		{"", "", "Phone"},
		{"", strings.Repeat("x", 100), "Phone"},
		{"", "a\nb", "Phone"},
	} {
		tk, _, _ := e.rt.st.newPairing(tc.owner, true, nil)
		s := randomSigner(t)
		if rec := e.rawPair(tk, tc.device, "ios", s, tk, "198.51.100.45"); rec.Code != 200 {
			t.Fatalf("pair %q: %d", tc.device, rec.Code)
		}
		if d, _ := e.rt.st.deviceByKey(s.id); d.Name != tc.want {
			t.Errorf("owner %q device %q became %q, want %q", tc.owner, tc.device, d.Name, tc.want)
		}
	}
}

// ---- state, decisions, endings ----

func TestStateShape(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/page?x=1")
	var raw map[string]any
	e.call("GET", "/v1/state", nil, &raw)
	for _, k := range []string{"serverName", "device", "pending", "sessions", "entries"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("state lacks %s", k)
		}
	}
	pending := raw["pending"].([]any)
	if len(pending) != 1 {
		t.Fatalf("pending: %v", pending)
	}
	pr := pending[0].(map[string]any)
	for _, k := range []string{"id", "challenge", "code", "state", "host", "path", "ip", "country", "userAgent", "client", "createdAt", "expiresAt", "decidedAt", "decidedBy"} {
		if _, ok := pr[k]; !ok {
			t.Errorf("request lacks %s", k)
		}
	}
	if pr["state"] != "pending" || pr["decidedAt"] != nil || pr["decidedBy"] != nil || pr["id"] != r.ID || pr["path"] != "/page" || pr["ip"] != "198.51.100.7" || pr["country"] != "PL" {
		t.Errorf("request: %v", pr)
	}
	if pr["createdAt"] != "2025-12-14T19:20:00Z" || pr["expiresAt"] != "2025-12-14T19:22:00Z" {
		t.Errorf("times must be RFC 3339 UTC without fractions: %v %v", pr["createdAt"], pr["expiresAt"])
	}
	cl := pr["client"].(map[string]any)
	if cl["browser"] != "Safari" || cl["system"] != "iOS 17" || cl["device"] != "iPhone" {
		t.Errorf("client: %v", cl)
	}
	if code, _ := e.decide(r.ID, "approve", 3600); code != 200 {
		t.Fatal("approve")
	}
	b.nav("/")
	var st stateView
	e.call("GET", "/v1/state", nil, &st)
	if len(st.Pending) != 0 || len(st.Sessions) != 1 || len(st.Entries) == 0 {
		t.Fatalf("state: %+v", st)
	}
	s := st.Sessions[0]
	if s.Host != testHost || s.IP != "198.51.100.7" || s.LastIP != "198.51.100.7" || s.RequestID != r.ID || s.Challenge == "" || s.Client.Browser == nil {
		t.Errorf("session: %+v", s)
	}
	var approved *entryView
	for i := range st.Entries {
		if st.Entries[i].Kind == "approved" {
			approved = &st.Entries[i]
		}
	}
	if approved == nil || approved.Count != 1 || approved.ID != r.ID || approved.Host != testHost {
		t.Errorf("entries: %+v", st.Entries)
	}
}

func TestEntriesNewestFirstAndCapped(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 250; i++ {
		e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: testAddr(i), Path: "/"})
		e.clk.Advance(time.Second)
	}
	st := e.state()
	if len(st.Entries) != maxStateItems {
		t.Fatalf("%d entries", len(st.Entries))
	}
	for i := 1; i < len(st.Entries); i++ {
		if st.Entries[i-1].At < st.Entries[i].At {
			t.Fatalf("not newest first at %d", i)
		}
	}
}

func TestDecisionStatuses(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	sign := func(decision string, ttl int64) string {
		return e.phone.sign(decisionMessage(r.ID, r.Challenge, decision, ttl, "app", r.AppID, r.Host, r.IP, r.Code, ""))
	}
	post := func(m map[string]any) (int, string) { return e.errorOf("POST", "/v1/decisions", m) }

	if c, m := post(map[string]any{"requestId": "00000000-0000-4000-8000-000000000000", "decision": "approve", "ttlSeconds": 60, "scope": "app", "signature": sign("approve", 60)}); c != 404 || m != "unknown_request" {
		t.Errorf("unknown: %d %s", c, m)
	}
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 60, "scope": "app", "signature": strings.Repeat("A", 86)}); c != 403 || m != "bad_signature" {
		t.Errorf("bad signature: %d %s", c, m)
	}
	// the signature covers the decision and the ttl
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "deny", "ttlSeconds": 60, "scope": "app", "signature": sign("approve", 60)}); c != 403 || m != "bad_signature" {
		t.Errorf("decision swapped: %d %s", c, m)
	}
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 61, "scope": "app", "signature": sign("approve", 60)}); c != 403 || m != "bad_signature" {
		t.Errorf("ttl swapped: %d %s", c, m)
	}
	// and what the owner saw: a signature over another code or host or address is no signature
	for name, msg := range map[string]string{
		"other code":      decisionMessage(r.ID, r.Challenge, "approve", 60, "app", r.AppID, r.Host, r.IP, "99", ""),
		"other host":      decisionMessage(r.ID, r.Challenge, "approve", 60, "app", r.AppID, "evil.example.com", r.IP, r.Code, ""),
		"other ip":        decisionMessage(r.ID, r.Challenge, "approve", 60, "app", r.AppID, r.Host, "203.0.113.1", r.Code, ""),
		"other challenge": decisionMessage(r.ID, "AAAAAAAAAAAAAAAAAAAAAA", "approve", 60, "app", r.AppID, r.Host, r.IP, r.Code, ""),
	} {
		if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 60, "scope": "app", "signature": e.phone.sign(msg)}); c != 403 || m != "bad_signature" {
			t.Errorf("%s: %d %s", name, c, m)
		}
	}
	for name, body := range map[string]map[string]any{
		"negative ttl":  {"requestId": r.ID, "decision": "approve", "ttlSeconds": -1, "signature": "x"},
		"huge ttl":      {"requestId": r.ID, "decision": "approve", "ttlSeconds": 999999999999, "scope": "app", "signature": "x"},
		"bad decision":  {"requestId": r.ID, "decision": "maybe", "ttlSeconds": 1, "scope": "app", "signature": "x"},
		"bad id":        {"requestId": "../etc", "decision": "approve", "ttlSeconds": 1, "scope": "app", "signature": "x"},
		"missing field": {"requestId": r.ID, "decision": "approve"},
	} {
		if c, m := post(body); c != 400 && !(name == "missing field" && c == 403) {
			t.Errorf("%s: %d %s", name, c, m)
		}
	}
	// the good one, then again
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 3600, "scope": "app", "signature": sign("approve", 3600)}); c != 200 {
		t.Fatalf("good decision: %d %s", c, m)
	}
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 3600, "scope": "app", "signature": sign("approve", 3600)}); c != 409 || m != "already_decided" {
		t.Errorf("twice: %d %s", c, m)
	}
	if c, m := post(map[string]any{"requestId": r.ID, "decision": "deny", "ttlSeconds": 0, "scope": "app", "signature": sign("deny", 0)}); c != 409 || m != "already_decided" {
		t.Errorf("changing one's mind: %d %s", c, m)
	}
	var out struct{ Request requestView }
	b2 := e.browser("198.51.100.8")
	r2 := b2.knock("/")
	e.call("POST", "/v1/decisions", map[string]any{"requestId": r2.ID, "decision": "deny", "ttlSeconds": 0, "scope": "app",
		"signature": e.phone.sign(decisionMessage(r2.ID, r2.Challenge, "deny", 0, "app", r2.AppID, r2.Host, r2.IP, r2.Code, ""))}, &out)
	if out.Request.State != "denied" || out.Request.DecidedBy == nil || *out.Request.DecidedBy != e.phone.id || out.Request.DecidedAt == nil {
		t.Errorf("answer: %+v", out.Request)
	}
}

// An approval answers with the duration actually given: the asked one held to min_session..max_session. A deny gives none.
func TestDecisionAnswersEffectiveTTL(t *testing.T) {
	e := newEnv(t)
	lim := e.cfg.Limits
	minS, maxS := int64(lim.MinSession/time.Second), int64(lim.MaxSession/time.Second)
	decide := func(ip, decision string, ttl int64) map[string]any {
		r := e.browser(ip).knock("/")
		var out map[string]any
		if c := e.call("POST", "/v1/decisions", map[string]any{"requestId": r.ID, "decision": decision, "ttlSeconds": ttl, "scope": "app",
			"signature": e.phone.sign(decisionMessage(r.ID, r.Challenge, decision, ttl, "app", r.AppID, r.Host, r.IP, r.Code, ""))}, &out); c != 200 {
			t.Fatalf("%s %d: %d", decision, ttl, c)
		}
		return out
	}
	for _, tc := range []struct {
		ip        string
		asked, in int64
	}{
		{"198.51.100.1", 1, minS},
		{"198.51.100.2", minS - 1, minS},
		{"198.51.100.3", 3600, 3600},
		{"198.51.100.4", maxS + 1, maxS},
		{"198.51.100.5", 366 * 24 * 3600, maxS},
	} {
		out := decide(tc.ip, "approve", tc.asked)
		if got, ok := out["ttlSeconds"].(float64); !ok || int64(got) != tc.in {
			t.Errorf("asked %d: ttlSeconds %v, want %d", tc.asked, out["ttlSeconds"], tc.in)
		}
		if rq, _ := out["request"].(map[string]any); rq["state"] != "approved" {
			t.Errorf("asked %d: request %v", tc.asked, out["request"])
		}
	}
	if out := decide("198.51.100.6", "deny", 0); out["ttlSeconds"] != nil {
		t.Errorf("a deny gives no duration: %v", out["ttlSeconds"])
	}
}

func TestOnlyApproversDecide(t *testing.T) {
	e := newEnv(t)
	reader := randomSigner(t)
	e.pair(reader, "reader", "android", false)
	r := e.browser("198.51.100.7").knock("/")
	e.phone = reader
	for name, c := range map[string]struct {
		path string
		body map[string]any
	}{
		"decision": {"/v1/decisions", map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app",
			"signature": reader.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, ""))}},
		"ending":     {"/v1/endings", map[string]any{"sessionId": "11111111-1111-4111-8111-111111111111", "signature": "x"}},
		"ending all": {"/v1/endings", map[string]any{"all": true, "timestamp": e.clk.Now().Unix(), "signature": reader.sign(endAllMessage(e.clk.Now().Unix()))}},
	} {
		if code, msg := e.errorOf("POST", c.path, c.body); code != 403 || msg != "not_approver" {
			t.Errorf("%s: %d %s", name, code, msg)
		}
	}
	if e.onlyRequest().State != "pending" {
		t.Fatal("a reader changed a request")
	}
}

func TestSessionTTLIsClamped(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		asked int64
		want  time.Duration
	}{{0, 5 * time.Minute}, {60, 5 * time.Minute}, {3600, time.Hour}, {99 * 24 * 3600, 30 * 24 * time.Hour}} {
		b := e.browser(testAddr(int(tc.asked % 200)))
		r := b.knock("/")
		if code, m := e.decide(r.ID, "approve", tc.asked); code != 200 {
			t.Fatalf("ttl %d: %d %s", tc.asked, code, m)
		}
		got := b.nav("/")
		if cookieLine(got, "__Secure-w") == "" || !strings.Contains(cookieLine(got, "__Secure-w"), "Max-Age="+itoa(int(tc.want/time.Second))) {
			t.Errorf("asked %d: %s", tc.asked, cookieLine(got, "__Secure-w"))
		}
		e.clk.Advance(time.Hour)
		e.rt.st.sweep()
	}
}

func TestEndings(t *testing.T) {
	e := newEnv(t)
	a, b := e.browser("198.51.100.7"), e.browser("198.51.100.8")
	a.admit(3600)
	b.admit(3600)
	sessions := e.rt.st.sessionList()
	if len(sessions) != 2 {
		t.Fatal("two sessions")
	}
	one := sessions[0]
	end := func(body map[string]any) (int, string) { return e.errorOf("POST", "/v1/endings", body) }
	if c, m := end(map[string]any{"sessionId": one.ID, "signature": strings.Repeat("A", 86)}); c != 403 || m != "bad_signature" {
		t.Errorf("bad signature: %d %s", c, m)
	}
	if c, m := end(map[string]any{"sessionId": "11111111-1111-4111-8111-111111111111", "signature": e.phone.sign(endMessage("11111111-1111-4111-8111-111111111111", "x"))}); c != 404 || m != "unknown_session" {
		t.Errorf("unknown session: %d %s", c, m)
	}
	// the signature covers the challenge: another session's challenge does not do
	if c, m := end(map[string]any{"sessionId": one.ID, "signature": e.phone.sign(endMessage(one.ID, sessions[1].Challenge))}); c != 403 {
		t.Errorf("wrong challenge: %d %s", c, m)
	}
	var out struct{ Sessions []sessionView }
	if c := e.call("POST", "/v1/endings", map[string]any{"sessionId": one.ID, "signature": e.phone.sign(endMessage(one.ID, one.Challenge))}, &out); c != 200 || len(out.Sessions) != 1 {
		t.Fatalf("end one: %d %+v", c, out)
	}
	for name, body := range map[string]map[string]any{
		"both":             {"sessionId": one.ID, "all": true, "timestamp": 1, "signature": "x"},
		"all without time": {"all": true, "signature": "x"},
		"all false":        {"all": false, "timestamp": 1, "signature": "x"},
		"neither":          {"signature": "x"},
		"time alone":       {"timestamp": 1, "signature": "x"},
	} {
		if c, _ := end(body); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}

	// end all: the time window and the strictly increasing counter, per key
	now := e.clk.Now().Unix()
	all := func(ts int64) (int, string) {
		return end(map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))})
	}
	if c, m := all(now - 121); c != 400 || m != "stale" {
		t.Errorf("too old: %d %s", c, m)
	}
	if c, m := all(now + 121); c != 400 || m != "stale" {
		t.Errorf("too new: %d %s", c, m)
	}
	if c, m := end(map[string]any{"all": true, "timestamp": now, "signature": strings.Repeat("A", 86)}); c != 403 || m != "bad_signature" {
		t.Errorf("bad signature: %d %s", c, m)
	}
	if c, m := all(now); c != 200 {
		t.Fatalf("end all: %d %s", c, m)
	}
	if len(e.rt.st.sessionList()) != 0 {
		t.Fatal("sessions survived")
	}
	if c, m := all(now); c != 400 || m != "stale" {
		t.Errorf("same time again: %d %s", c, m)
	}
	if c, m := all(now - 5); c != 400 || m != "stale" {
		t.Errorf("an older time after a newer one: %d %s", c, m)
	}
	if c, m := all(now + 1); c != 200 {
		t.Errorf("a newer time: %d %s", c, m)
	}
	// the counter is per key
	second := randomSigner(t)
	e.pair(second, "tablet", "android", true)
	e.phone = second
	if c, m := end(map[string]any{"all": true, "timestamp": now, "signature": second.sign(endAllMessage(now))}); c != 200 {
		t.Errorf("another key's counter: %d %s", c, m)
	}
}

func TestPushRegistration(t *testing.T) {
	e := newEnv(t)
	apnsTok := strings.Repeat("ab", 32)
	fcmTok := "fXYZ_abc-123:APA91b" + strings.Repeat("x", 100)
	if c, m := e.errorOf("PUT", "/v1/push", map[string]string{"provider": "apns", "token": apnsTok, "environment": "sandbox"}); c != 200 {
		t.Fatalf("apns: %d %s", c, m)
	}
	if d, _ := e.rt.st.deviceByKey(e.phone.id); d.Push == nil || d.Push.Provider != "apns" || d.Push.Environment != "sandbox" || d.Push.Token != apnsTok {
		t.Fatalf("stored: %+v", d.Push)
	}
	if c, _ := e.errorOf("PUT", "/v1/push", map[string]string{"provider": "fcm", "token": fcmTok}); c != 200 {
		t.Fatal("fcm")
	}
	if d, _ := e.rt.st.deviceByKey(e.phone.id); d.Push.Provider != "fcm" || d.Push.Environment != "" {
		t.Fatalf("a new registration replaces the old: %+v", d.Push)
	}
	for name, body := range map[string]map[string]string{
		"unknown provider":              {"provider": "gcm", "token": fcmTok},
		"apns token not hex":            {"provider": "apns", "token": strings.Repeat("zz", 32)},
		"apns token short":              {"provider": "apns", "token": "abcd"},
		"fcm token with url characters": {"provider": "fcm", "token": "abc/../" + strings.Repeat("x", 30)},
		"bad environment":               {"provider": "apns", "token": apnsTok, "environment": "staging"},
		"empty":                         {},
	} {
		if c, _ := e.errorOf("PUT", "/v1/push", body); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c, _ := e.errorOf("DELETE", "/v1/push", nil); c != 200 {
		t.Fatal("delete")
	}
	if d, _ := e.rt.st.deviceByKey(e.phone.id); d.Push != nil {
		t.Fatal("push registration survived DELETE")
	}
}

func TestDeviceUnpairsItself(t *testing.T) {
	e := newEnv(t)
	if c, _ := e.errorOf("DELETE", "/v1/device", nil); c != 200 {
		t.Fatal("delete")
	}
	if c, _ := e.errorOf("GET", "/v1/state", nil); c != 401 {
		t.Fatalf("after unpairing: %d", c)
	}
	if _, ok := e.rt.st.deviceByKey(e.phone.id); ok {
		t.Fatal("device remains")
	}
	if len(e.rt.st.listDevices()) != 0 {
		t.Fatal("device list")
	}
}

// ---- events ----

func sseServer(t *testing.T, e *env) *httptest.Server {
	srv := httptest.NewUnstartedServer(e.rt.api)
	srv.Config.BaseContext = nil
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func (e *env) openStream(t *testing.T, srv *httptest.Server, s *signer) (*http.Response, *bufio.Reader) {
	t.Helper()
	req := e.signedRequest("GET", "/v1/events", nil, apiOpts{signer: s})
	hr, _ := http.NewRequest("GET", srv.URL+"/v1/events", nil)
	hr.Header.Set("X-KK-Auth", req.Header.Get("X-KK-Auth"))
	resp, err := http.DefaultClient.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	return resp, bufio.NewReader(resp.Body)
}

func readEvent(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	type res struct {
		s   string
		err error
	}
	ch := make(chan res, 1)
	go func() {
		var b strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				ch <- res{b.String(), err}
				return
			}
			if line == "\n" {
				ch <- res{b.String(), nil}
				return
			}
			b.WriteString(line)
		}
	}()
	select {
	case v := <-ch:
		return v.s
	case <-time.After(5 * time.Second):
		t.Fatal("no event")
		return ""
	}
}

func TestEventStream(t *testing.T) {
	sseKeepaliveOld := sseKeepalive
	sseKeepalive = 150 * time.Millisecond
	defer func() { sseKeepalive = sseKeepaliveOld }()
	e := newEnv(t)
	srv := sseServer(t, e)
	resp, rd := e.openStream(t, srv, e.phone)
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("stream: %d %v", resp.StatusCode, resp.Header)
	}
	if first := readEvent(t, rd); first != ": connected\n" {
		t.Fatalf("first: %q", first)
	}
	// a keepalive comes when nothing happens
	if ev := readEvent(t, rd); ev != ": keepalive\n" {
		t.Fatalf("idle: %q", ev)
	}
	// a change comes once, coalesced
	b := e.browser("198.51.100.7")
	b.knock("/")
	var change string
	for i := 0; i < 5 && !strings.HasPrefix(change, "event: change"); i++ {
		change = readEvent(t, rd)
	}
	if change != "event: change\ndata: {}\n" {
		t.Fatalf("change: %q", change)
	}
	// unpairing ends the stream
	e.rt.st.removeDevice(e.device.ID)
	done := make(chan struct{})
	go func() {
		for {
			if _, err := rd.ReadString('\n'); err != nil {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("the stream of an unpaired device stays open")
	}
}

func TestEventStreamAuthAndCaps(t *testing.T) {
	e := newEnv(t, func(c *config) { c.SSEPerDevice = 2; c.SSETotal = 3 })
	srv := sseServer(t, e)
	// unsigned: refused
	resp, err := http.Get(srv.URL + "/v1/events")
	if err != nil || resp.StatusCode != 401 {
		t.Fatalf("unsigned: %v %v", resp, err)
	}
	resp.Body.Close()
	var open []*http.Response
	defer func() {
		for _, r := range open {
			r.Body.Close()
		}
	}()
	for i := 0; i < 2; i++ {
		r, rd := e.openStream(t, srv, e.phone)
		open = append(open, r)
		if r.StatusCode != 200 {
			t.Fatalf("stream %d: %d", i, r.StatusCode)
		}
		readEvent(t, rd)
	}
	r, _ := e.openStream(t, srv, e.phone)
	if r.StatusCode != 429 {
		t.Fatalf("third stream of one device: %d", r.StatusCode)
	}
	r.Body.Close()
	// another device has its own budget, up to the total
	s2 := randomSigner(t)
	e.pair(s2, "second", "ios", true)
	r2, rd2 := e.openStream(t, srv, s2)
	open = append(open, r2)
	if r2.StatusCode != 200 {
		t.Fatalf("second device: %d", r2.StatusCode)
	}
	readEvent(t, rd2)
	s3 := randomSigner(t)
	e.pair(s3, "third", "ios", true)
	r3, _ := e.openStream(t, srv, s3)
	if r3.StatusCode != 429 {
		t.Fatalf("over the total: %d", r3.StatusCode)
	}
	r3.Body.Close()
	// closing one frees a slot
	open[0].Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for e.rt.st.hub.count() > 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	r4, _ := e.openStream(t, srv, s3)
	if r4.StatusCode != 200 {
		t.Fatalf("after a stream closed: %d", r4.StatusCode)
	}
	r4.Body.Close()
}
