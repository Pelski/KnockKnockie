package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (e *env) register(s *signer, provider, token string) {
	e.t.Helper()
	old := e.phone
	e.phone = s
	if c, m := e.errorOf("PUT", "/v1/push", map[string]string{"provider": provider, "token": token}); c != 200 {
		e.t.Fatalf("register: %d %s", c, m)
	}
	e.phone = old
}

const (
	apnsToken1 = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	fcmToken1  = "fcm-token-1:APA91bFakeFakeFakeFake"
)

func TestPushGoesOncePerRequestToEveryApprover(t *testing.T) {
	e := newEnv(t)
	e.startPush()
	e.register(e.phone, "apns", apnsToken1)
	tablet := randomSigner(t)
	e.pair(tablet, "tablet", "android", true)
	e.register(tablet, "fcm", fcmToken1)
	reader := randomSigner(t)
	e.pair(reader, "reader", "android", false)
	e.register(reader, "fcm", "fcm-reader-token-0123456789")
	noPush := randomSigner(t)
	e.pair(noPush, "bare", "ios", true)

	b := e.browser("198.51.100.7")
	land := b.nav("/x")
	b.press(land.Body)
	b.send("POST", actionOf(t, land.Body), nil) // a second press of the same ticket
	b.nav("/x")
	waitFor(t, "both pushes", func() bool { return len(e.apns.all()) == 1 && len(e.fcm.all()) == 1 })
	time.Sleep(50 * time.Millisecond)
	if len(e.apns.all()) != 1 || len(e.fcm.all()) != 1 {
		t.Fatalf("apns %d fcm %d: once per request, only for approvers with a token", len(e.apns.all()), len(e.fcm.all()))
	}
	r := e.onlyRequest()
	m := e.apns.all()[0]
	if m.Target.Reg.Token != apnsToken1 || m.Target.DeviceID != e.device.ID || m.Msg.DeviceID != e.device.ID {
		t.Errorf("target: %+v", m)
	}
	if m.Msg.RequestID != r.ID || m.Msg.Challenge != r.Challenge || m.Msg.Code != r.Code || m.Msg.Host != testHost || m.Msg.IP != "198.51.100.7" ||
		!m.Msg.ExpiresAt.Equal(r.ExpiresAt) || m.Msg.Server != "https://knock.example.com" {
		t.Errorf("message: %+v", m.Msg)
	}
	if m.Msg.Title != "Someone is knocking: stats.example.com" {
		t.Errorf("title: %q", m.Msg.Title)
	}
	if want := "Code " + r.Code + " · Safari, iPhone · 198.51.100.7 (PL)"; m.Msg.Body != want {
		t.Errorf("body: %q, want %q", m.Msg.Body, want)
	}
	if f := e.fcm.all()[0]; f.Target.DeviceID == m.Target.DeviceID || f.Msg.RequestID != r.ID {
		t.Errorf("fcm: %+v", f)
	}
}

func TestPushTextsAreConfigurable(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.PushTitle = "Knock at {host}"
		c.PushBody = "{client} · {where} · {code} · {country}"
	})
	p := e.rt.pusher
	title, body := p.compose(request{Host: "h.example.com", Code: "07", IP: "198.51.100.7", Country: "PL", UserAgent: "curl/8.0"})
	if title != "Knock at h.example.com" || body != "curl · 198.51.100.7 (PL) · 07 · PL" {
		t.Errorf("%q %q", title, body)
	}
	// nothing known about the client or country: no dangling separators
	_, body = p.compose(request{Host: "h", Code: "07", IP: "198.51.100.7"})
	if body != "198.51.100.7 · 07" {
		t.Errorf("empty segments must go: %q", body)
	}
	e2 := newEnv(t)
	_, body = e2.rt.pusher.compose(request{Host: "h", Code: "07", IP: "198.51.100.7"})
	if body != "Code 07 · 198.51.100.7" {
		t.Errorf("default body without client: %q", body)
	}
	// texts cannot inject into each other: placeholders in values stay text
	title, _ = e2.rt.pusher.compose(request{Host: "{code}", Code: "07"})
	if title != "Someone is knocking: {code}" {
		t.Errorf("%q", title)
	}
}

func TestPushFailureIsLoggedAndDeadTokensForgotten(t *testing.T) {
	e := newEnv(t)
	e.startPush()
	e.register(e.phone, "apns", apnsToken1)
	e.apns.err = errors.New("apns answered 500")
	b := e.browser("198.51.100.7")
	b.knock("/")
	waitFor(t, "failure log", func() bool { return strings.Contains(e.logbuf.String(), "push_failed") })
	if d, _ := e.rt.st.deviceByKey(e.phone.id); d.Push == nil {
		t.Fatal("a transient failure must not forget the token")
	}
	if strings.Contains(e.logbuf.String(), apnsToken1) {
		t.Fatal("a push token in the log")
	}
	// the visitor was not affected
	if e.onlyRequest().State != "pending" {
		t.Fatal("request lost")
	}

	e.apns.mu.Lock()
	e.apns.err = errDeadToken
	e.apns.mu.Unlock()
	b2 := e.browser("198.51.100.8")
	b2.knock("/")
	waitFor(t, "token forgotten", func() bool { d, _ := e.rt.st.deviceByKey(e.phone.id); return d.Push == nil })
	if !strings.Contains(e.logbuf.String(), "push_token_forgotten") {
		t.Fatal("forgetting a token must be logged")
	}
	// a token the device registered meanwhile is not dropped by a late report about the old one
	e.register(e.phone, "apns", strings.Repeat("ab", 32))
	e.rt.st.dropPush(e.device.ID, apnsToken1)
	if d, _ := e.rt.st.deviceByKey(e.phone.id); d.Push == nil {
		t.Fatal("dropped a newer token")
	}
}

func TestPushNeverSentForAnExpiredRequest(t *testing.T) {
	e := newEnv(t)
	e.register(e.phone, "apns", apnsToken1)
	e.rt.pusher.deliver(context.Background(), request{ID: "x", ExpiresAt: e.clk.Now().Add(-time.Second), Host: "h"})
	if len(e.apns.all()) != 0 {
		t.Fatal("pushed a request nobody can answer")
	}
}

func TestPushQueueNeverBlocksTheGate(t *testing.T) {
	e := newEnv(t) // workers not started: the queue fills
	for i := 0; i < pushQueue+10; i++ {
		e.rt.pusher.notify(request{ID: itoa(i)})
	}
	if !strings.Contains(e.logbuf.String(), "push_dropped") {
		t.Fatal("overflow must be logged")
	}
	e2 := newEnv(t)
	e2.rt.pusher.providers = nil
	e2.rt.pusher.notify(request{ID: "x"})
	if len(e2.rt.pusher.q) != 0 {
		t.Fatal("nothing configured: nothing queued")
	}
}

// ---- APNs ----

func testP8(t *testing.T) (*ecdsa.PrivateKey, string) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	return k, string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

type apnsServer struct {
	*httptest.Server
	mu      sync.Mutex
	calls   []*http.Request
	bodies  [][]byte
	proto   []int
	respond func(n int, r *http.Request) (int, string)
}

func newAPNsServer(t *testing.T) *apnsServer {
	a := &apnsServer{respond: func(int, *http.Request) (int, string) { return 200, "" }}
	a.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.calls = append(a.calls, r)
		a.bodies = append(a.bodies, b)
		a.proto = append(a.proto, r.ProtoMajor)
		n := len(a.calls)
		a.mu.Unlock()
		code, body := a.respond(n, r)
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	a.EnableHTTP2 = true
	a.StartTLS()
	t.Cleanup(a.Close)
	return a
}

func testAPNs(t *testing.T, srv *apnsServer, key string, now func() time.Time) *apns {
	a, err := newAPNs(&config{APNsKey: key, APNsKeyID: "KEY1234567", APNsTeamID: "TEAM123456", APNsBundleID: "org.example.knockie", APNsEnvironment: "production"})
	if err != nil {
		t.Fatal(err)
	}
	a.client = srv.Client()
	a.production, a.sandbox = srv.URL, srv.URL+"/sandbox-marker"
	a.now = now
	return a
}

func sampleMessage(now time.Time) pushMessage {
	return pushMessage{
		RequestID: "0b0f6c1e-5a55-4c7e-9d0a-3f1f2a6f9b11", Challenge: "q83vEjRWeJCrze8SNFZ4kA", Code: "47", Host: "stats.example.com", IP: "198.51.100.7",
		Country: "PL", DeviceID: "dev-1", ExpiresAt: now.Add(2 * time.Minute), CreatedAt: now, Title: "Someone is knocking: stats.example.com",
		Body: "Code 47 · Safari, iPhone · 198.51.100.7 (PL)", Server: "https://knock.example.com",
	}
}

func TestAPNsRequestAndPayload(t *testing.T) {
	key, p8 := testP8(t)
	srv := newAPNsServer(t)
	now := time.Unix(testStart, 0)
	a := testAPNs(t, srv, p8, func() time.Time { return now })
	m := sampleMessage(now)
	if err := a.send(context.Background(), pushTarget{DeviceID: "dev-1", Reg: pushReg{Provider: "apns", Token: apnsToken1}}, m); err != nil {
		t.Fatal(err)
	}
	r := srv.calls[0]
	if srv.proto[0] != 2 {
		t.Errorf("APNs needs HTTP/2, got HTTP/%d", srv.proto[0])
	}
	if r.Method != "POST" || r.URL.Path != "/3/device/"+apnsToken1 {
		t.Errorf("request line: %s %s", r.Method, r.URL.Path)
	}
	for h, want := range map[string]string{
		"Apns-Topic": "org.example.knockie", "Apns-Push-Type": "alert", "Apns-Priority": "10",
		"Apns-Expiration": itoa(int(m.ExpiresAt.Unix())), "Apns-Collapse-Id": m.RequestID, "Content-Type": "application/json",
	} {
		if r.Header.Get(h) != want {
			t.Errorf("%s: %q, want %q", h, r.Header.Get(h), want)
		}
	}
	// the provider token: ES256, kid, iss, iat
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "bearer ") {
		t.Fatalf("authorization: %q", auth)
	}
	parts := strings.Split(strings.TrimPrefix(auth, "bearer "), ".")
	if len(parts) != 3 {
		t.Fatalf("jwt: %q", auth)
	}
	var hdr map[string]string
	var claims map[string]any
	hb, _ := b64.DecodeString(parts[0])
	cb, _ := b64.DecodeString(parts[1])
	json.Unmarshal(hb, &hdr)
	json.Unmarshal(cb, &claims)
	if hdr["alg"] != "ES256" || hdr["kid"] != "KEY1234567" || claims["iss"] != "TEAM123456" || int64(claims["iat"].(float64)) != now.Unix() {
		t.Errorf("jwt header %v claims %v", hdr, claims)
	}
	sig, _ := b64.DecodeString(parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Error("the provider token is not a valid raw ES256 signature")
	}
	// payload
	var p struct {
		Aps struct {
			Alert    map[string]string `json:"alert"`
			Sound    string            `json:"sound"`
			Category string            `json:"category"`
			Thread   string            `json:"thread-id"`
		} `json:"aps"`
		Knock map[string]string `json:"knock"`
	}
	if err := json.Unmarshal(srv.bodies[0], &p); err != nil {
		t.Fatal(err)
	}
	if p.Aps.Alert["title"] != m.Title || p.Aps.Alert["body"] != m.Body || p.Aps.Category != "knock" || p.Aps.Sound != "default" || p.Aps.Thread != m.Host {
		t.Errorf("aps: %+v", p.Aps)
	}
	want := map[string]string{"requestId": m.RequestID, "challenge": m.Challenge, "code": "47", "host": m.Host, "ip": m.IP, "expiresAt": "2025-12-14T19:22:00Z", "deviceId": "dev-1", "server": "https://knock.example.com"}
	for k, v := range want {
		if p.Knock[k] != v {
			t.Errorf("knock.%s = %q, want %q", k, p.Knock[k], v)
		}
	}
}

func TestAPNsTokenIsCachedAndRefreshed(t *testing.T) {
	_, p8 := testP8(t)
	srv := newAPNsServer(t)
	now := time.Unix(testStart, 0)
	a := testAPNs(t, srv, p8, func() time.Time { return now })
	tgt := pushTarget{Reg: pushReg{Provider: "apns", Token: apnsToken1}}
	send := func() string {
		if err := a.send(context.Background(), tgt, sampleMessage(now)); err != nil {
			t.Fatal(err)
		}
		return srv.calls[len(srv.calls)-1].Header.Get("Authorization")
	}
	first := send()
	now = now.Add(49 * time.Minute)
	if second := send(); second != first {
		t.Fatal("the provider token must be reused within 50 minutes: Apple limits how often it may change")
	}
	now = now.Add(2 * time.Minute) // 51 minutes after the first
	if third := send(); third == first {
		t.Fatal("the provider token must be renewed before Apple's hour is up")
	}
}

func TestAPNsAnswers(t *testing.T) {
	_, p8 := testP8(t)
	srv := newAPNsServer(t)
	now := time.Unix(testStart, 0)
	a := testAPNs(t, srv, p8, func() time.Time { return now })
	tgt := pushTarget{Reg: pushReg{Provider: "apns", Token: apnsToken1}}
	for name, tc := range map[string]struct {
		code int
		body string
		dead bool
		fail bool
	}{
		"gone":            {410, `{"reason":"Unregistered"}`, true, true},
		"bad token":       {400, `{"reason":"BadDeviceToken"}`, true, true},
		"wrong topic":     {400, `{"reason":"DeviceTokenNotForTopic"}`, true, true},
		"throttled":       {429, `{"reason":"TooManyRequests"}`, false, true},
		"server error":    {503, `{"reason":"ServiceUnavailable"}`, false, true},
		"payload too big": {413, `{"reason":"PayloadTooLarge"}`, false, true},
		"fine":            {200, ``, false, false},
	} {
		srv.respond = func(int, *http.Request) (int, string) { return tc.code, tc.body }
		err := a.send(context.Background(), tgt, sampleMessage(now))
		if (err != nil) != tc.fail || errors.Is(err, errDeadToken) != tc.dead {
			t.Errorf("%s: %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), apnsToken1) {
			t.Errorf("%s: the token is in the error", name)
		}
	}
	// ExpiredProviderToken: mint a new one and try once more
	srv.mu.Lock()
	srv.calls = nil
	srv.mu.Unlock()
	srv.respond = func(n int, r *http.Request) (int, string) {
		if n == 1 {
			return 403, `{"reason":"ExpiredProviderToken"}`
		}
		return 200, ""
	}
	now = now.Add(time.Minute)
	if err := a.send(context.Background(), tgt, sampleMessage(now)); err != nil {
		t.Fatalf("retry after ExpiredProviderToken: %v", err)
	}
	if len(srv.calls) != 2 || srv.calls[0].Header.Get("Authorization") == srv.calls[1].Header.Get("Authorization") {
		t.Fatal("the retry must carry a fresh token")
	}
	// but not forever
	srv.respond = func(int, *http.Request) (int, string) { return 403, `{"reason":"InvalidProviderToken"}` }
	if err := a.send(context.Background(), tgt, sampleMessage(now)); err == nil {
		t.Fatal("a refused provider token is an error")
	}
}

func TestAPNsEnvironment(t *testing.T) {
	_, p8 := testP8(t)
	srv := newAPNsServer(t)
	now := time.Unix(testStart, 0)
	a := testAPNs(t, srv, p8, func() time.Time { return now })
	a.sandbox = srv.URL + "/sandbox-marker"
	for env, want := range map[string]string{"sandbox": "/sandbox-marker/3/device/", "production": "/3/device/", "": "/3/device/"} {
		a.send(context.Background(), pushTarget{Reg: pushReg{Provider: "apns", Token: apnsToken1, Environment: env}}, sampleMessage(now))
		if got := srv.calls[len(srv.calls)-1].URL.Path; got != want+apnsToken1 {
			t.Errorf("environment %q: %s", env, got)
		}
	}
	a.defaultEnv = "sandbox"
	a.send(context.Background(), pushTarget{Reg: pushReg{Provider: "apns", Token: apnsToken1}}, sampleMessage(now))
	if got := srv.calls[len(srv.calls)-1].URL.Path; !strings.HasPrefix(got, "/sandbox-marker") {
		t.Errorf("the configured default environment: %s", got)
	}
	if _, err := parseP8("nonsense"); err == nil {
		t.Error("garbage accepted as a key")
	}
	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	der, _ := x509.MarshalPKCS8PrivateKey(rk)
	if _, err := parseP8(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))); err == nil {
		t.Error("an RSA key is not an APNs key")
	}
}

// ---- FCM ----

func testServiceAccount(t *testing.T, tokenURI string) (*rsa.PrivateKey, string) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	b, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "demo-project", "client_email": "push@demo-project.iam.gserviceaccount.com", "private_key": pemKey, "token_uri": tokenURI})
	return k, string(b)
}

type fcmServers struct {
	oauth, api *httptest.Server
	mu         sync.Mutex
	oauthCalls int
	sends      []map[string]any
	sendAuth   []string
	sendPath   []string
	sendStatus int
	sendBody   string
	tokenLife  int
	assertions []string
}

func newFCMServers(t *testing.T) *fcmServers {
	f := &fcmServers{sendStatus: 200, tokenLife: 3600}
	f.oauth = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		f.mu.Lock()
		f.oauthCalls++
		n := f.oauthCalls
		f.assertions = append(f.assertions, r.PostForm.Get("assertion"))
		if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			w.WriteHeader(400)
		}
		life := f.tokenLife
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"access_token": "ya29.token-" + itoa(n), "expires_in": life, "token_type": "Bearer"})
	}))
	f.api = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		f.mu.Lock()
		f.sends = append(f.sends, m)
		f.sendAuth = append(f.sendAuth, r.Header.Get("Authorization"))
		f.sendPath = append(f.sendPath, r.URL.Path)
		code, body := f.sendStatus, f.sendBody
		f.mu.Unlock()
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	t.Cleanup(func() { f.oauth.Close(); f.api.Close() })
	return f
}

func testFCM(t *testing.T, f *fcmServers, now func() time.Time) (*fcm, *rsa.PrivateKey) {
	k, sa := testServiceAccount(t, f.oauth.URL+"/token")
	g, err := newFCM(&config{FCMServiceAccount: sa})
	if err != nil {
		t.Fatal(err)
	}
	g.api, g.now = f.api.URL, now
	// one client that trusts both test servers
	pool := x509.NewCertPool()
	pool.AddCert(f.oauth.Certificate())
	pool.AddCert(f.api.Certificate())
	tr := f.oauth.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.RootCAs = pool
	g.client = &http.Client{Transport: tr, Timeout: 5 * time.Second}
	return g, k
}

func TestFCMOAuthAndMessage(t *testing.T) {
	f := newFCMServers(t)
	now := time.Unix(testStart, 0)
	g, key := testFCM(t, f, func() time.Time { return now })
	m := sampleMessage(now)
	if err := g.send(context.Background(), pushTarget{Reg: pushReg{Provider: "fcm", Token: fcmToken1}}, m); err != nil {
		t.Fatal(err)
	}
	// the assertion: RS256 over header.claims with the service account's key
	parts := strings.Split(f.assertions[0], ".")
	if len(parts) != 3 {
		t.Fatalf("assertion: %q", f.assertions[0])
	}
	var hdr, claims map[string]any
	hb, _ := b64.DecodeString(parts[0])
	cb, _ := b64.DecodeString(parts[1])
	json.Unmarshal(hb, &hdr)
	json.Unmarshal(cb, &claims)
	if hdr["alg"] != "RS256" || claims["iss"] != "push@demo-project.iam.gserviceaccount.com" || claims["scope"] != fcmScope ||
		claims["aud"] != f.oauth.URL+"/token" || int64(claims["exp"].(float64))-int64(claims["iat"].(float64)) != 3600 {
		t.Errorf("assertion header %v claims %v", hdr, claims)
	}
	sig, _ := b64.DecodeString(parts[2])
	h := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, 5 /* crypto.SHA256 */, h[:], sig); err != nil {
		t.Errorf("assertion signature: %v", err)
	}
	// the message
	if f.sendPath[0] != "/v1/projects/demo-project/messages:send" || f.sendAuth[0] != "Bearer ya29.token-1" {
		t.Errorf("send: %s %s", f.sendPath[0], f.sendAuth[0])
	}
	msg := f.sends[0]["message"].(map[string]any)
	if _, has := msg["notification"]; has {
		t.Error("the Android app builds the notification itself: the message must be data-only")
	}
	data := msg["data"].(map[string]any)
	want := map[string]string{"requestId": m.RequestID, "challenge": m.Challenge, "code": "47", "host": m.Host, "ip": m.IP, "expiresAt": "2025-12-14T19:22:00Z",
		"deviceId": "dev-1", "title": m.Title, "body": m.Body, "server": "https://knock.example.com"}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("data.%s = %v, want %s", k, data[k], v)
		}
	}
	for k, v := range data {
		if _, ok := v.(string); !ok {
			t.Errorf("data.%s is not a string: FCM data is a flat string map", k)
		}
	}
	an := msg["android"].(map[string]any)
	if msg["token"] != fcmToken1 || an["priority"] != "HIGH" || an["ttl"] != "120s" || an["collapse_key"] != m.RequestID {
		t.Errorf("message: %v", msg)
	}
}

func TestFCMTokenIsCached(t *testing.T) {
	f := newFCMServers(t)
	now := time.Unix(testStart, 0)
	g, _ := testFCM(t, f, func() time.Time { return now })
	tgt := pushTarget{Reg: pushReg{Provider: "fcm", Token: fcmToken1}}
	for i := 0; i < 3; i++ {
		if err := g.send(context.Background(), tgt, sampleMessage(now)); err != nil {
			t.Fatal(err)
		}
	}
	if f.oauthCalls != 1 {
		t.Fatalf("%d token exchanges for three pushes", f.oauthCalls)
	}
	now = now.Add(59 * time.Minute) // inside the last minute of its life: renew
	g.send(context.Background(), tgt, sampleMessage(now))
	if f.oauthCalls != 2 || f.sendAuth[len(f.sendAuth)-1] != "Bearer ya29.token-2" {
		t.Fatalf("token not renewed before it ran out: %d exchanges, %s", f.oauthCalls, f.sendAuth[len(f.sendAuth)-1])
	}
	// a token that FCM refuses is replaced next time
	f.mu.Lock()
	f.sendStatus = 401
	f.mu.Unlock()
	if err := g.send(context.Background(), tgt, sampleMessage(now)); err == nil {
		t.Fatal("401 must be an error")
	}
	f.mu.Lock()
	f.sendStatus = 200
	f.mu.Unlock()
	g.send(context.Background(), tgt, sampleMessage(now))
	if f.oauthCalls != 3 {
		t.Fatalf("a refused access token must be renewed: %d exchanges", f.oauthCalls)
	}
}

func TestFCMAnswers(t *testing.T) {
	f := newFCMServers(t)
	now := time.Unix(testStart, 0)
	g, _ := testFCM(t, f, func() time.Time { return now })
	tgt := pushTarget{Reg: pushReg{Provider: "fcm", Token: fcmToken1}}
	for name, tc := range map[string]struct {
		code int
		body string
		dead bool
		fail bool
	}{
		"not found":         {404, `{"error":{"status":"NOT_FOUND"}}`, true, true},
		"unregistered":      {400, `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`, true, true},
		"invalid token":     {400, `{"error":{"message":"The registration token is not a valid FCM registration token"}}`, true, true},
		"other bad request": {400, `{"error":{"message":"Invalid JSON payload"}}`, false, true},
		"quota":             {429, `{}`, false, true},
		"server":            {500, `{}`, false, true},
		"fine":              {200, `{"name":"x"}`, false, false},
	} {
		f.mu.Lock()
		f.sendStatus, f.sendBody = tc.code, tc.body
		f.mu.Unlock()
		err := g.send(context.Background(), tgt, sampleMessage(now))
		if (err != nil) != tc.fail || errors.Is(err, errDeadToken) != tc.dead {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a broken OAuth endpoint
	f.oauth.Close()
	g2, _ := testFCM(t, &fcmServers{oauth: httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })), api: f.api}, func() time.Time { return now })
	if err := g2.send(context.Background(), tgt, sampleMessage(now)); err == nil {
		t.Fatal("OAuth failure must be an error")
	}
}

func TestServiceAccountValidation(t *testing.T) {
	_, ok := testServiceAccount(t, "https://oauth2.googleapis.com/token")
	if _, err := parseServiceAccount(ok); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]string{
		"not json":       "nope",
		"empty":          "{}",
		"http token uri": strings.Replace(ok, "https://oauth2", "http://oauth2", 1),
		"bad key":        strings.Replace(ok, "BEGIN PRIVATE KEY", "BEGIN PUBLIC KEY", 1),
		"bad project":    strings.Replace(ok, "demo-project\"", "demo/project\"", 1),
	} {
		if _, err := parseServiceAccount(s); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// the project id ends up in a URL path: it must not be able to change it
	_ = url.PathEscape
}

func TestProvidersFromConfig(t *testing.T) {
	_, p8 := testP8(t)
	_, sa := testServiceAccount(t, "https://oauth2.googleapis.com/token")
	provs, err := buildProviders(&config{APNsKey: p8, APNsKeyID: "K", APNsTeamID: "T", APNsBundleID: "b", APNsEnvironment: "production", FCMServiceAccount: sa})
	if err != nil || provs["apns"] == nil || provs["fcm"] == nil {
		t.Fatalf("%v %v", provs, err)
	}
	provs, err = buildProviders(&config{})
	if err != nil || len(provs) != 0 {
		t.Fatal("nothing configured, nothing built")
	}
}
