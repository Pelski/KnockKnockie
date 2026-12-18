package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testSecret = "0123456789abcdef0123456789abcdef-secret"
	testDomain = "example.com"
	testHost   = "stats.example.com"
	testIP     = "198.51.100.7"
	testStart  = 1765740000
)

type vectorFile struct {
	Description string `json:"description"`
	PublicKey   string `json:"publicKey"`
	KeyID       string `json:"keyId"`
	PrivateKey  string `json:"privateKey"`
	Cases       []struct {
		Name      string         `json:"name"`
		Kind      string         `json:"kind"`
		Parts     map[string]any `json:"parts"`
		Message   string         `json:"message"`
		Signature string         `json:"signature"`
		Header    string         `json:"header"`
	} `json:"cases"`
	HighS map[string]string `json:"highS"`
	Dots  []struct {
		RequestID string  `json:"requestId"`
		Code      string  `json:"code"`
		Cells     [][]int `json:"cells"`
	} `json:"dots"`
}

func loadVectors(t testing.TB) vectorFile {
	t.Helper()
	data, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// signer is a phone's key.
type signer struct {
	priv *ecdsa.PrivateKey
	pub  string
	id   string
}

func newSigner(d *big.Int) *signer {
	c := elliptic.P256()
	x, y := c.ScalarBaseMult(d.FillBytes(make([]byte, 32)))
	priv := &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: c, X: x, Y: y}, D: d}
	raw := elliptic.Marshal(c, x, y)
	return &signer{priv: priv, pub: b64.EncodeToString(raw), id: keyIDOf(raw)}
}

func vectorSigner(t testing.TB) *signer {
	d, _ := hex.DecodeString(loadVectors(t).PrivateKey)
	return newSigner(new(big.Int).SetBytes(d))
}

func randomSigner(t testing.TB) *signer {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return newSigner(k.D)
}

func (s *signer) sign(msg string) string { return s.signForm(msg, false, false) }

// signForm signs; force pins the form of s: high (s > n/2) or low.
func (s *signer) signForm(msg string, force, high bool) string {
	h := sha256.Sum256([]byte(msg))
	r, ss, err := ecdsa.Sign(rand.Reader, s.priv, h[:])
	if err != nil {
		panic(err)
	}
	if force {
		n := elliptic.P256().Params().N
		if (ss.Cmp(new(big.Int).Rsh(n, 1)) > 0) != high {
			ss = new(big.Int).Sub(n, ss)
		}
	}
	return b64.EncodeToString(append(r.FillBytes(make([]byte, 32)), ss.FillBytes(make([]byte, 32))...))
}

func (s *signer) pass(host string, ts int64) string {
	return "v1." + s.id + "." + strconv.FormatInt(ts, 10) + "." + s.sign(passMessage(s.id, ts, host))
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fakeProvider records what it is asked to send and can be told to fail.
type fakeProvider struct {
	mu   sync.Mutex
	sent []fakeSend
	err  error
}

type fakeSend struct {
	Target pushTarget
	Msg    pushMessage
}

func (f *fakeProvider) send(_ context.Context, tgt pushTarget, m pushMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, fakeSend{tgt, m})
	return nil
}

func (f *fakeProvider) all() []fakeSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeSend{}, f.sent...)
}

// env is a whole server without sockets: the gate and the API are called directly.
type env struct {
	t      *testing.T
	clk    *clock
	dir    string
	cfg    *config
	rt     *runtime
	logbuf *syncBuf
	phone  *signer // paired approver
	apns   *fakeProvider
	fcm    *fakeProvider
	device device
}

func testEnvVars(dir string) map[string]string {
	return map[string]string{
		"KNOCKKNOCKIE_PROXY_SECRET": testSecret, "KNOCKKNOCKIE_COOKIE_DOMAIN": testDomain,
		"KNOCKKNOCKIE_STATE_DIR": dir, "KNOCKKNOCKIE_API_ADMIN": "true", "KNOCKKNOCKIE_PUBLIC_URL": "https://knock.example.com", "KNOCKKNOCKIE_COUNTRY_HEADER": "X-KK-Country",
	}
}

func shortTempDir(t testing.TB) string {
	t.Helper()
	d, err := os.MkdirTemp("/tmp", "kk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func newEnv(t *testing.T, mod ...func(*config)) *env {
	t.Helper()
	e := &env{t: t, clk: &clock{t: time.Unix(testStart, 0)}, logbuf: &syncBuf{}, dir: shortTempDir(t)}
	vars := testEnvVars(e.dir)
	cfg, errs, _ := loadConfig("", func(k string) string { return vars[k] })
	if len(errs) > 0 {
		t.Fatalf("test config: %v", errs)
	}
	for _, m := range mod {
		m(cfg)
	}
	e.cfg = cfg
	log := newLogger(e.logbuf, e.clk.Now)
	rt, err := newRuntime(cfg, log, e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rt.close)
	e.rt = rt
	e.apns, e.fcm = &fakeProvider{}, &fakeProvider{}
	rt.pusher.providers = map[string]provider{"apns": e.apns, "fcm": e.fcm}
	e.phone = vectorSigner(t)
	e.device = e.pair(e.phone, "iPhone", "ios", true)
	return e
}

// startPush runs the push workers; tests that look at pushes call it.
func (e *env) startPush() {
	ctx, cancel := context.WithCancel(context.Background())
	e.rt.pusher.start(ctx)
	e.t.Cleanup(func() { cancel(); e.rt.pusher.wait() })
}

// pair pairs a signer as a device through the real pairing call.
func (e *env) pair(s *signer, name, platform string, approve bool, passHosts ...string) device {
	e.t.Helper()
	token, _, code := e.rt.st.newPairing(name, approve, passHosts)
	if code != "" {
		e.t.Fatal(code)
	}
	rec := e.rawPair(token, name, platform, s, token, "198.51.100.200")
	if rec.Code != 200 {
		e.t.Fatalf("pair: %d %s", rec.Code, rec.Body.String())
	}
	d, ok := e.rt.st.deviceByKey(s.id)
	if !ok {
		e.t.Fatal("paired device missing")
	}
	return d
}

// rawPair posts a pairing request; signedToken is what the proof covers.
func (e *env) rawPair(token, name, platform string, s *signer, signedToken, ip string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"token": token, "name": name, "platform": platform, "publicKey": s.pub,
		"proof": s.sign(pairMessage(s.id, signedToken))})
	return e.post("/v1/pair", body, ip)
}

func (e *env) post(path string, body []byte, ip string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = ip + ":50000"
	rec := httptest.NewRecorder()
	e.rt.api.ServeHTTP(rec, req)
	return rec
}

// apiReq builds a signed API request.
type apiOpts struct {
	nonce  string
	ts     int64
	ip     string
	ctype  string
	header func(string) string // rewrites the X-KK-Auth value
	signer *signer
}

func (e *env) signedRequest(method, path string, body []byte, o apiOpts) *http.Request {
	if o.signer == nil {
		o.signer = e.phone
	}
	if o.nonce == "" {
		o.nonce = b64.EncodeToString(randBytes(16))
	}
	if o.ts == 0 {
		o.ts = e.clk.Now().Unix()
	}
	if o.ip == "" {
		o.ip = "198.51.100.200"
	}
	if o.ctype == "" {
		o.ctype = "application/json"
	}
	sum := sha256.Sum256(body)
	msg := apiMessage(o.signer.id, o.ts, o.nonce, method, path, hex.EncodeToString(sum[:]))
	auth := "v1." + o.signer.id + "." + strconv.FormatInt(o.ts, 10) + "." + o.nonce + "." + o.signer.sign(msg)
	if o.header != nil {
		auth = o.header(auth)
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = o.ip + ":50000"
	req.Header.Set("X-KK-Auth", auth)
	if body != nil {
		req.Header.Set("Content-Type", o.ctype)
	}
	return req
}

func (e *env) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.rt.api.ServeHTTP(rec, req)
	return rec
}

// call makes a signed call as the paired phone and decodes the JSON answer into out (when not nil).
func (e *env) call(method, path string, in any, out any) int {
	e.t.Helper()
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	rec := e.do(e.signedRequest(method, path, body, apiOpts{}))
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("answer %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code
}

type errBody struct {
	Error string `json:"error"`
}

func (e *env) errorOf(method, path string, in any) (int, string) {
	var eb errBody
	code := e.call(method, path, in, &eb)
	return code, eb.Error
}

func (e *env) state() stateView {
	e.t.Helper()
	var v stateView
	if code := e.call("GET", "/v1/state", nil, &v); code != 200 {
		e.t.Fatalf("state: %d", code)
	}
	return v
}

// decide signs and sends a decision for a pending request as s (default: the phone).
func (e *env) decide(id, decision string, ttl int64) (int, string) {
	e.t.Helper()
	return e.decideScope(id, decision, ttl, scopeApp)
}

// decideScope is decide with an explicit scope ("app" or "all").
func (e *env) decideScope(id, decision string, ttl int64, scope string) (int, string) {
	e.t.Helper()
	r := e.rt.st.reqByID(id)
	if r == nil {
		e.t.Fatal("no such request")
	}
	return e.errorOf("POST", "/v1/decisions", map[string]any{
		"requestId": id, "decision": decision, "ttlSeconds": ttl, "scope": scope,
		"signature": e.phone.sign(decisionMessage(r.ID, r.Challenge, decision, ttl, scope, r.AppID, r.Host, r.IP, r.Code, "")),
	})
}

func (s *store) reqByID(id string) *request {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.reqs[id]; r != nil {
		c := *r
		return &c
	}
	return nil
}

// onlyRequest returns the single request in the store.
func (e *env) onlyRequest() request {
	e.t.Helper()
	e.rt.st.mu.Lock()
	defer e.rt.st.mu.Unlock()
	if len(e.rt.st.reqs) != 1 {
		e.t.Fatalf("want exactly one request, have %d", len(e.rt.st.reqs))
	}
	for _, r := range e.rt.st.reqs {
		return *r
	}
	return request{}
}

// ---- the browser, as the proxy describes it to the gate ----

type reply struct {
	Code int
	H    http.Header
	Body string
}

type browser struct {
	t       *testing.T
	e       *env
	cookies map[string]string
	ip, ua  string
	host    string
	country string
}

func (e *env) browser(ip string) *browser {
	return &browser{t: e.t, e: e, cookies: map[string]string{}, ip: ip, ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1", host: testHost, country: "PL"}
}

// describe sets the headers Caddy's forward_auth would send.
func (b *browser) describe(req *http.Request, method, uri string) {
	req.Header.Set(secretHdr, testSecret)
	req.Header.Set("X-Forwarded-For", b.ip)
	req.Header.Set("X-Forwarded-Host", b.host)
	req.Header.Set("X-Forwarded-Method", method)
	req.Header.Set("X-Forwarded-Uri", uri)
	req.Header.Set("X-KK-Country", b.country)
	req.Header.Set("User-Agent", b.ua)
}

func (b *browser) cookieHeader(req *http.Request) {
	var cs []string
	for k, v := range b.cookies {
		cs = append(cs, k+"="+v)
	}
	if len(cs) > 0 {
		req.Header.Set("Cookie", strings.Join(cs, "; "))
	}
}

func (b *browser) collect(res *http.Response) reply {
	body, _ := io.ReadAll(res.Body)
	for _, c := range res.Cookies() {
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return reply{Code: res.StatusCode, H: res.Header, Body: string(body)}
}

func (b *browser) send(method, uri string, hdr map[string]string) reply {
	b.t.Helper()
	req := httptest.NewRequest("GET", "/verify", nil)
	b.describe(req, method, uri)
	b.cookieHeader(req)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	b.e.rt.gate.ServeHTTP(rec, req)
	return b.collect(rec.Result())
}

func (b *browser) nav(uri string) reply {
	return b.send("GET", uri, map[string]string{"Sec-Fetch-Mode": "navigate", "Accept": "text/html,*/*"})
}

var actionRe = regexp.MustCompile(`action="([^"]+)"`)

// press submits the form found in a landing page body.
func (b *browser) press(landing string) reply {
	b.t.Helper()
	m := actionRe.FindStringSubmatch(landing)
	if m == nil {
		b.t.Fatalf("no form in page:\n%s", landing)
	}
	return b.send("POST", html.UnescapeString(m[1]), nil)
}

// knock goes through landing and press and returns the pending request.
func (b *browser) knock(uri string) request {
	b.t.Helper()
	land := b.nav(uri)
	if land.Code != 403 {
		b.t.Fatalf("landing: %d", land.Code)
	}
	if p := b.press(land.Body); p.Code != 303 {
		b.t.Fatalf("press: %d", p.Code)
	}
	var found request
	b.e.rt.st.mu.Lock()
	for _, r := range b.e.rt.st.reqs {
		if r.IP == b.ip && r.State == "pending" {
			found = *r
		}
	}
	b.e.rt.st.mu.Unlock()
	if found.ID == "" {
		b.t.Fatal("press created no request")
	}
	return found
}

// admit knocks, has the phone approve, and collects the session cookie.
func (b *browser) admit(ttl int64) { b.admitScope(ttl, scopeApp) }

// admitScope gets this browser an approval with the given scope and collects the session.
func (b *browser) admitScope(ttl int64, scope string) {
	b.t.Helper()
	r := b.knock("/")
	if code, e := b.e.decideScope(r.ID, "approve", ttl, scope); code != 200 {
		b.t.Fatalf("approve: %d %s", code, e)
	}
	if got := b.nav("/"); got.Code != 303 || b.cookies["__Secure-w"] == "" {
		b.t.Fatalf("collect: %d", got.Code)
	}
}

func doGet(h http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func timeUnix(s int64) time.Time { return time.Unix(s, 0) }

// testAddr is the i-th distinct client address (each in its own /64) from the documentation range 2001:db8::/32.
func testAddr(i int) string { return fmt.Sprintf("2001:db8:%x::1", i+1) }

// isBare: a refusal that is no page: its status text as plain text, and a content type a browser shows rather than
// downloads.
func isBare(r reply) bool {
	return r.Body == http.StatusText(r.Code)+"\n" && r.H.Get("Content-Type") == "text/plain; charset=utf-8" &&
		r.H.Get("X-Content-Type-Options") == "nosniff" && r.H.Get("Content-Disposition") == ""
}
