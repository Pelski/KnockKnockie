package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type hookCall struct {
	body []byte
	h    http.Header
}

// hookSink is a webhook receiver on 127.0.0.1 (plain http to a loopback address is allowed).
type hookSink struct {
	srv    *httptest.Server
	mu     sync.Mutex
	calls  []hookCall
	status func(n int) int
}

func newHookSink(t *testing.T, status func(n int) int) *hookSink {
	s := &hookSink{status: status}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.calls = append(s.calls, hookCall{b, r.Header.Clone()})
		n := len(s.calls)
		s.mu.Unlock()
		code := 200
		if s.status != nil {
			code = s.status(n)
		}
		if code >= 300 && code < 400 {
			w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *hookSink) got() []hookCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]hookCall{}, s.calls...)
}

func (e *env) addHook(url string, events ...string) hookRec {
	e.t.Helper()
	h, _, err := e.rt.st.putHook(hookRec{URL: url, Secret: "test-secret-0123456789", Events: events})
	if err != nil {
		e.t.Fatal(err)
	}
	return h
}

func (e *env) startHooks() {
	ctx, cancel := context.WithCancel(context.Background())
	e.rt.hooks.start(ctx)
	e.t.Cleanup(func() { cancel(); e.rt.hooks.wait() })
}

func verifySignature(t *testing.T, secret string, c hookCall) {
	t.Helper()
	ts := c.h.Get("X-KK-Timestamp")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "." + string(c.body)))
	if want := "v1=" + hex.EncodeToString(mac.Sum(nil)); c.h.Get("X-KK-Signature") != want {
		t.Errorf("signature %q, want %q", c.h.Get("X-KK-Signature"), want)
	}
	if n, err := strconv.ParseInt(ts, 10, 64); err != nil || n == 0 {
		t.Errorf("timestamp %q", ts)
	}
}

func TestWebhookDeliversSignedEvents(t *testing.T) {
	e := newEnv(t)
	sink := newHookSink(t, nil)
	e.addHook(sink.srv.URL+"/in", "request.created", "request.decided", "session.created", "session.ended")
	e.addHook(sink.srv.URL+"/other", "device.removed") // not subscribed to these
	e.startHooks()
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	e.decideScope(r.ID, "approve", 600, scopeApp)
	b.nav("/")
	waitFor(t, "four events", func() bool { return len(sink.got()) >= 3 })
	time.Sleep(100 * time.Millisecond)
	events := map[string]map[string]any{}
	for _, c := range sink.got() {
		verifySignature(t, "test-secret-0123456789", c)
		if c.h.Get("Content-Type") != "application/json" || c.h.Get("X-KK-Event") == "" || c.h.Get("X-KK-Delivery") == "" {
			t.Errorf("headers: %v", c.h)
		}
		var env struct {
			ID, Event, At string
			Data          map[string]any
		}
		if err := json.Unmarshal(c.body, &env); err != nil || env.ID != c.h.Get("X-KK-Delivery") || env.Event != c.h.Get("X-KK-Event") || env.At == "" {
			t.Fatalf("envelope: %s %v", c.body, err)
		}
		events[env.Event] = env.Data
	}
	if len(sink.got()) != 3 {
		t.Errorf("%d deliveries (one per subscribed event, none for the other hook)", len(sink.got()))
	}
	created := events["request.created"]
	if created == nil || created["requestId"] != r.ID || created["challenge"] != r.Challenge || created["code"] != r.Code || created["host"] != testHost ||
		created["app"].(map[string]any)["id"] != testHost || created["ip"] != "198.51.100.7" {
		t.Errorf("request.created: %v", created)
	}
	decided := events["request.decided"]
	if decided == nil || decided["state"] != "approved" || decided["scope"] != "app" || decided["decidedBy"] != e.phone.id {
		t.Errorf("request.decided: %v", decided)
	}
	if events["session.created"] == nil || events["session.created"]["requestId"] != r.ID {
		t.Errorf("session.created: %v", events["session.created"])
	}
}

func TestWebhookRetriesWithBackoffAndGivesUp(t *testing.T) {
	e := newEnv(t)
	sink := newHookSink(t, func(n int) int { return 500 })
	h := e.addHook(sink.srv.URL, "request.created")
	var delays []time.Duration
	var run func()
	e.rt.hooks.after = func(d time.Duration, f func()) { delays = append(delays, d); run = f }
	e.rt.hooks.outstanding.Add(1)
	job := hookJob{hookID: h.ID, id: "d1", event: "request.created", body: []byte(`{"id":"d1"}`), first: e.clk.Now()}
	e.rt.hooks.run(job)
	for i := 0; i < len(hookRetryDelays); i++ {
		f := run
		run = nil
		if f == nil {
			t.Fatalf("no retry scheduled after attempt %d", i+1)
		}
		// the retry puts the job back on the queue; run it as a worker would
		select {
		case <-e.rt.hooks.q:
		default:
		}
		f()
		j := <-e.rt.hooks.q
		e.clk.t = e.clk.t.Add(delays[len(delays)-1])
		e.rt.hooks.run(j)
	}
	if run != nil {
		t.Error("no retry after the last delay")
	}
	if len(delays) != len(hookRetryDelays) {
		t.Fatalf("delays %v", delays)
	}
	for i, d := range delays {
		if d != hookRetryDelays[i] {
			t.Errorf("delay %d: %v", i, d)
		}
	}
	if len(sink.got()) != 1+len(hookRetryDelays) {
		t.Errorf("%d attempts", len(sink.got()))
	}
	if e.rt.hooks.outstanding.Load() != 0 {
		t.Error("a finished job is no longer outstanding")
	}
	ds := e.rt.hooks.deliveries(h.ID)
	if len(ds) != hookLogKeep-14 || ds[0].Attempt != 6 || ds[0].OK || ds[0].Status != 500 {
		t.Errorf("delivery log: %+v", ds)
	}
	// each attempt is signed afresh over its own timestamp, with the same delivery id
	for _, c := range sink.got() {
		verifySignature(t, "test-secret-0123456789", c)
		if c.h.Get("X-KK-Delivery") != "d1" {
			t.Errorf("delivery id %q", c.h.Get("X-KK-Delivery"))
		}
	}
}

func TestWebhookStopsRetryingAfterTenMinutes(t *testing.T) {
	e := newEnv(t)
	sink := newHookSink(t, func(n int) int { return 503 })
	h := e.addHook(sink.srv.URL, "request.created")
	scheduled := 0
	e.rt.hooks.after = func(time.Duration, func()) { scheduled++ }
	e.rt.hooks.outstanding.Add(1)
	e.rt.hooks.run(hookJob{hookID: h.ID, id: "d", event: "request.created", body: []byte("{}"), attempt: 2, first: e.clk.Now().Add(-9*time.Minute - 59*time.Second)})
	if scheduled != 0 {
		t.Error("the 10 minute window is over")
	}
}

func TestWebhookSuccessAndRemovedHooksStopRetries(t *testing.T) {
	e := newEnv(t)
	sink := newHookSink(t, func(n int) int {
		if n == 1 {
			return 500
		}
		return 204
	})
	h := e.addHook(sink.srv.URL, "request.created")
	scheduled := 0
	var next func()
	e.rt.hooks.after = func(_ time.Duration, f func()) { scheduled++; next = f }
	e.rt.hooks.outstanding.Add(1)
	e.rt.hooks.run(hookJob{hookID: h.ID, id: "d", event: "request.created", body: []byte("{}"), first: e.clk.Now()})
	if scheduled != 1 {
		t.Fatal("a failure is retried")
	}
	next()
	j := <-e.rt.hooks.q
	e.rt.hooks.run(j)
	if scheduled != 1 || len(sink.got()) != 2 || e.rt.hooks.outstanding.Load() != 0 {
		t.Errorf("a 2xx ends it: %d %d", scheduled, len(sink.got()))
	}
	// removed between attempts: nothing more is sent
	sink2 := newHookSink(t, func(n int) int { return 500 })
	h2 := e.addHook(sink2.srv.URL, "request.created")
	e.rt.hooks.outstanding.Add(1)
	e.rt.hooks.run(hookJob{hookID: h2.ID, id: "d2", event: "request.created", body: []byte("{}"), first: e.clk.Now()})
	e.rt.st.removeHook(h2.ID)
	next()
	j = <-e.rt.hooks.q
	e.rt.hooks.run(j)
	if len(sink2.got()) != 1 {
		t.Errorf("a removed webhook got %d calls", len(sink2.got()))
	}
}

func TestWebhookNeverFollowsRedirects(t *testing.T) {
	e := newEnv(t)
	target := newHookSink(t, nil)
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.srv.URL+"/landed", http.StatusTemporaryRedirect)
	}))
	defer redir.Close()
	h := e.addHook(redir.URL, "request.created")
	d := e.rt.hooks.attempt(h, hookJob{id: "d", event: "request.created", body: []byte("{}"), attempt: 1})
	if d.OK || d.Status != 307 {
		t.Errorf("a redirect is a failure, not followed: %+v", d)
	}
	if len(target.got()) != 0 {
		t.Error("the redirect target was contacted")
	}
}

func TestWebhookAddressGuard(t *testing.T) {
	for _, bad := range []string{
		"https://169.254.169.254/latest/meta-data", "http://169.254.169.254/", "https://[fe80::1]/x", "https://100.100.100.200/",
		"https://[fd00:ec2::254]/", "https://[::ffff:169.254.169.254]/", "https://0.0.0.0/", "http://198.51.100.9/x", "http://[2001:db8::1]/x",
		"ftp://x.example.com/", "https://user:pass@x.example.com/", "https://x.example.com/#frag", "", "https://", "https://x.example.com/a b",
		"https://" + strings.Repeat("a", 600) + ".example.com/",
	} {
		if err := validateHookURL(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, ok := range []string{"https://hooks.example.com/x?y=1", "http://127.0.0.1:8123/in", "http://[fd12::1]/x", "http://n8n.internal/in", "http://localhost:5678/hook"} {
		if err := validateHookURL(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	// private IPv4 ranges are allowed for plain http (built from bytes: no private address is written in the tests)
	for _, a := range [][4]byte{{10, 0, 0, 5}, {172, 16, 3, 4}, {192, 168, 1, 5}, {127, 0, 0, 1}} {
		if !privateOrLoopback(netip.AddrFrom4(a)) || blockedHookIP(netip.AddrFrom4(a)) {
			t.Errorf("%v must be reachable over plain http", a)
		}
	}
	if privateOrLoopback(netip.AddrFrom4([4]byte{203, 0, 113, 5})) {
		t.Error("a public address is not private")
	}
	// the connection itself refuses (checked on the address connected to, so a name that resolves there is no way round)
	for name, tc := range map[string]struct {
		plain bool
		url   string
	}{
		"https metadata":      {false, "https://169.254.169.254/"},
		"http metadata":       {true, "http://169.254.169.254/"},
		"mapped metadata":     {false, "https://[::ffff:169.254.169.254]/"},
		"alibaba":             {false, "https://100.100.100.200/"},
		"http to a public ip": {true, "http://203.0.113.5/"},
	} {
		resp, err := newHookClient(tc.plain).Get(tc.url)
		if err == nil {
			resp.Body.Close()
			t.Errorf("%s: connected", name)
			continue
		}
		if !strings.Contains(err.Error(), errHookAddr.Error()) && !strings.Contains(err.Error(), errHookPlain.Error()) {
			t.Errorf("%s: refused for another reason: %v", name, err)
		}
	}
	// a name that resolves to loopback works over plain http (private services are the point), not over a hostname to metadata
	sink := newHookSink(t, nil)
	u := strings.Replace(sink.srv.URL, "127.0.0.1", "localhost", 1)
	resp, err := newHookClient(true).Get(u)
	if err != nil {
		t.Fatalf("localhost: %v", err)
	}
	resp.Body.Close()
}

func TestWebhookSecretsAreNeverShownAgainOrLogged(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("admin", scopeAdmin)
	sink := newHookSink(t, nil)
	var created struct {
		ID, URL, Secret string
		Events          []string
	}
	url := sink.srv.URL + "/capability-abc123"
	if c := e.keyCall(admin, "POST", "/api/v1/webhooks", map[string]any{"url": url, "events": []string{"request.created", "session.ended"}}, &created); c != 201 || !strings.HasPrefix(created.Secret, "whsec_") {
		t.Fatalf("create: %d %+v", c, created)
	}
	var list struct{ Webhooks []map[string]any }
	e.keyCall(admin, "GET", "/api/v1/webhooks", nil, &list)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), created.Secret) || !strings.Contains(string(raw), `"hasSecret":true`) {
		t.Errorf("the list must say hasSecret and nothing more: %s", raw)
	}
	var put map[string]any
	if c := e.keyCall(admin, "PUT", "/api/v1/webhooks/"+created.ID, map[string]any{"events": []string{"request.decided"}}, &put); c != 200 || strings.Contains(mustJSON(put), created.Secret) || put["secret"] != nil {
		t.Errorf("update: %d %v", c, put)
	}
	// replacing the secret with a chosen one: shown only in the request
	var put2 map[string]any
	e.keyCall(admin, "PUT", "/api/v1/webhooks/"+created.ID, map[string]any{"secret": "my-own-secret-0123456789"}, &put2)
	if strings.Contains(mustJSON(put2), "my-own-secret") {
		t.Error("a secret is never returned by an update")
	}
	var test delivery
	if c := e.keyCall(admin, "POST", "/api/v1/webhooks/"+created.ID+"/test", nil, &test); c != 200 || !test.OK || test.Event != "webhook.test" {
		t.Fatalf("test delivery: %d %+v", c, test)
	}
	if calls := sink.got(); len(calls) != 1 {
		t.Fatalf("calls: %d", len(calls))
	} else {
		verifySignature(t, "my-own-secret-0123456789", calls[0])
	}
	var dl struct{ Deliveries []delivery }
	e.keyCall(admin, "GET", "/api/v1/webhooks/"+created.ID+"/deliveries", nil, &dl)
	if len(dl.Deliveries) != 1 || strings.Contains(mustJSON(dl), "capability-abc123") {
		t.Errorf("deliveries: %+v", dl)
	}
	e.rt.st.persist(fHooks)
	logs := e.logbuf.String()
	if strings.Contains(logs, created.Secret) || strings.Contains(logs, "my-own-secret") || strings.Contains(logs, "capability-abc123") {
		t.Errorf("a secret or URL is in the log:\n%s", logs)
	}
	// validation
	for name, body := range map[string]map[string]any{
		"no events":    {"url": "https://x.example.com/h", "events": []string{}},
		"bad event":    {"url": "https://x.example.com/h", "events": []string{"everything"}},
		"metadata":     {"url": "https://169.254.169.254/", "events": []string{"request.created"}},
		"short secret": {"url": "https://x.example.com/h", "events": []string{"request.created"}, "secret": "x"},
	} {
		if c := e.keyCall(admin, "POST", "/api/v1/webhooks", body, nil); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}
	if c := e.keyCall(admin, "DELETE", "/api/v1/webhooks/"+created.ID, nil, nil); c != 200 {
		t.Errorf("delete: %d", c)
	}
	if c := e.keyCall(admin, "POST", "/api/v1/webhooks/"+created.ID+"/test", nil, nil); c != 404 {
		t.Errorf("test of a removed webhook: %d", c)
	}
	for i := 0; i < maxHooks; i++ {
		if _, code, _ := e.rt.st.putHook(hookRec{URL: "https://x.example.com/" + itoa(i), Secret: "0123456789abcdef", Events: []string{"request.created"}}); code != "" {
			t.Fatalf("hook %d: %s", i, code)
		}
	}
	if _, code, _ := e.rt.st.putHook(hookRec{URL: "https://x.example.com/z", Secret: "0123456789abcdef", Events: []string{"request.created"}}); code != "too_many" {
		t.Error("webhooks are bounded")
	}
}

func TestWebhookQueueIsBounded(t *testing.T) {
	e := newEnv(t)
	e.addHook("https://hooks.example.com/x", "request.created") // never delivered: no workers run
	for i := 0; i < hookQueue+50; i++ {
		e.rt.hooks.emit("request.created", map[string]any{"n": i})
	}
	if n := len(e.rt.hooks.q); n != hookQueue {
		t.Errorf("queue %d", n)
	}
	if !strings.Contains(e.logbuf.String(), "webhook_dropped") {
		t.Error("overflow must be logged")
	}
}

func TestWebhooksSurviveARestart(t *testing.T) {
	e := newEnv(t)
	h := e.addHook("https://hooks.example.com/x", "request.created")
	e.crash()
	got, ok := e.rt.st.hookByID(h.ID)
	if !ok || got.Secret != h.Secret || len(e.rt.st.hookSnapshot()) != 1 {
		t.Errorf("after a restart: %+v", got)
	}
}
