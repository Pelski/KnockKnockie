//go:build e2e

// End-to-end walk over real HTTP against the built binary: a visitor, a scripted phone (the API, signed with the
// public test key from testdata/vectors.json) and an upstream app.
//
// Direct mode (default): the test builds the binary (or uses E2E_BIN), starts it, and plays the proxy itself by
// calling GET /verify with the headers Caddy's forward_auth sends.
//
// Behind a real proxy: start the proxy first (e2e/proxies/run.sh does it for Caddy, Traefik and nginx), then
//
//	E2E_PROXY_URL=http://127.0.0.1:18080 E2E_API_PROXY_URL=http://127.0.0.1:18080 go test -tags e2e -v ./e2e
//
// The proxy must send app.example.test to the upstream the test starts on 127.0.0.1:18083, check every request with
// the gate on 127.0.0.1:18081 (secret below) and publish the API (127.0.0.1:18082) as knock.example.test. The test
// starts the gate and the upstream itself, on those addresses (E2E_GATE_ADDR, E2E_API_ADDR, E2E_UPSTREAM_ADDR
// override them).
package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	secret     = "e2e-proxy-secret-0123456789abcdef-0123"
	hookSecret = "e2e-webhook-secret"
	appHost    = "app.example.test"
	apiHost    = "knock.example.test"
	// the console (the web UI) is published as a host of its own, behind the gate, when a proxy is used
	consoleHost = "console.example.test"
	// a second protected site whose upstream routes by the raw prefix of the path, as an Express mount or a Koa, Fastify,
	// chi or Django router does: it does not resolve ".." or "//" before it chooses a handler
	rawHost = "raw.example.test"
)

// e2eRules is the policy of the e2e system: the old include/exclude/trusted_networks setup as rules, plus paths.
const e2eRules = `[
 {"id":"home","match":["*"],"from":["203.0.113.0/24"],"action":"allow"},
 {"id":"open","match":["open.example.test"],"action":"allow"},
 {"id":"public","match":["app.example.test/public"],"action":"allow"},
 {"id":"private","match":["app.example.test/private"],"action":"block"},
 {"id":"rawhealth","match":["raw.example.test/healthz"],"action":"allow"}
]`

const e2eApps = `[
 {"id":"docs","name":"Docs","match":["app.example.test/docs"]},
 {"id":"wiki","name":"Wiki","match":["wiki.example.test"]},
 {"id":"sso","name":"Sign-in","match":["id.example.test"],"shared":true}
]`

var b64 = base64.RawURLEncoding

func getenv(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// ---- the phone ----

type signer struct {
	priv *ecdsa.PrivateKey
	pub  string
	id   string
}

func newSigner(d *big.Int) *signer {
	c := elliptic.P256()
	x, y := c.ScalarBaseMult(d.FillBytes(make([]byte, 32)))
	raw := elliptic.Marshal(c, x, y)
	sum := sha256.Sum256(raw)
	return &signer{priv: &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: c, X: x, Y: y}, D: d}, pub: b64.EncodeToString(raw), id: hex.EncodeToString(sum[:])[:16]}
}

func vectorSigner(t *testing.T) *signer {
	data, err := os.ReadFile("../testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		PrivateKey string `json:"privateKey"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	d, _ := hex.DecodeString(v.PrivateKey)
	return newSigner(new(big.Int).SetBytes(d))
}

func randomSigner(t *testing.T) *signer {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return newSigner(k.D)
}

func (s *signer) sign(msg string) string {
	h := sha256.Sum256([]byte(msg))
	r, ss, err := ecdsa.Sign(rand.Reader, s.priv, h[:])
	if err != nil {
		panic(err)
	}
	return b64.EncodeToString(append(r.FillBytes(make([]byte, 32)), ss.FillBytes(make([]byte, 32))...))
}

func (s *signer) pass(host string) string {
	ts := time.Now().Unix()
	return fmt.Sprintf("v1.%s.%d.%s", s.id, ts, s.sign(fmt.Sprintf("kk-pass-v1\n%s\n%d\n%s", s.id, ts, host)))
}

// ---- the system under test ----

type system struct {
	t          *testing.T
	bin, dir   string
	gateAddr   string // where the proxy (or the test) asks the gate
	gateListen string // where the gate itself listens: behind a recording forwarder at gateAddr when a proxy is used
	spy        *gateSpy
	apiAddr    string
	adminAddr  string // the console listener
	upAddr     string
	rawAddr    string // the non-resolving upstream
	rawUp      *upstream
	proxyURL   string // empty: direct mode
	apiProxy   string // proxy URL that publishes the API host; empty: the API listener itself
	env        []string
	cmd        *exec.Cmd
	out        *lockedBuf
	upstream   *upstream
	hook       *hookServer
	hookAdded  bool
	httpc      *http.Client
	phone      *signer
	apiClient  *http.Client
}

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

type upstream struct {
	srv  *http.Server
	mu   sync.Mutex
	hits []hit
}

type hit struct {
	host, uri string
	header    http.Header
}

func (u *upstream) count() int { u.mu.Lock(); defer u.mu.Unlock(); return len(u.hits) }

type hookServer struct {
	srv  *http.Server
	mu   sync.Mutex
	got  []hookCall
	addr string
}

type hookCall struct {
	body       []byte
	sig, ts    string
	event, did string
}

func (h *hookServer) calls() []hookCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]hookCall{}, h.got...)
}

func build(t *testing.T) string {
	if b := os.Getenv("E2E_BIN"); b != "" {
		return b
	}
	out := filepath.Join(t.TempDir(), "knockknockie")
	args := []string{"build", "-o", out}
	if ld := os.Getenv("E2E_LDFLAGS"); ld != "" {
		args = append(args, "-ldflags", ld)
	} else if runtime.GOOS == "darwin" {
		args = append(args, "-ldflags", "-linkmode=external") // old Go toolchains on new macOS need the system linker
	}
	cmd := exec.Command("go", append(args, "..")...)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, b)
	}
	if runtime.GOOS == "darwin" {
		exec.Command("codesign", "-s", "-", "-f", out).Run() // the external linker's output is not always signed validly
	}
	return out
}

func listen(t *testing.T, addr string, h http.Handler) *http.Server {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen %s: %v", addr, err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return srv
}

func newSystem(t *testing.T) *system { return newSystemWith(t, true) }

// newSystemWith starts without the rules in the environment when rules is false (the settings are then all runtime).
func newSystemWith(t *testing.T, rules bool) *system {
	s := &system{t: t, bin: build(t), out: &lockedBuf{}, phone: vectorSigner(t)}
	s.dir, _ = os.MkdirTemp("/tmp", "kke2e")
	t.Cleanup(func() { os.RemoveAll(s.dir) })
	s.gateAddr = getenv("E2E_GATE_ADDR", "127.0.0.1:18081")
	s.apiAddr = getenv("E2E_API_ADDR", "127.0.0.1:18082")
	s.adminAddr = getenv("E2E_ADMIN_ADDR", "127.0.0.1:18084")
	s.upAddr = getenv("E2E_UPSTREAM_ADDR", "127.0.0.1:18083")
	s.rawAddr = getenv("E2E_RAW_UPSTREAM_ADDR", "127.0.0.1:18086")
	s.proxyURL = os.Getenv("E2E_PROXY_URL")
	s.gateListen = s.gateAddr
	if s.proxyURL != "" {
		// behind a real proxy, a recording forwarder stands where the proxy expects the gate, so the test can see exactly
		// what the proxy handed to it for every request
		s.gateListen = getenv("E2E_GATE_BACKEND", "127.0.0.1:18085")
		s.spy = newGateSpy(t, s.gateAddr, s.gateListen)
	}
	s.apiProxy = os.Getenv("E2E_API_PROXY_URL")

	up := &upstream{}
	up.srv = listen(t, s.upAddr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.mu.Lock()
		up.hits = append(up.hits, hit{r.Host, r.RequestURI, r.Header.Clone()})
		up.mu.Unlock()
		io.WriteString(w, "upstream: "+r.Host+" "+r.RequestURI)
	}))
	s.upstream = up

	// The raw upstream chooses its handler by the raw prefix of the request target and never cleans it: /healthz... goes
	// to the public handler, EVERYTHING else (including /graphql/../healthz) to a privileged catch-all.
	rawUp := &upstream{}
	rawUp.srv = listen(t, s.rawAddr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawUp.mu.Lock()
		rawUp.hits = append(rawUp.hits, hit{r.Host, r.RequestURI, r.Header.Clone()})
		rawUp.mu.Unlock()
		handler := "PRIVILEGED"
		if strings.HasPrefix(r.RequestURI, "/healthz") {
			handler = "health"
		}
		io.WriteString(w, "upstream: "+r.Host+" "+r.RequestURI+" [handler="+handler+"]")
	}))
	s.rawUp = rawUp

	hs := &hookServer{}
	hl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs.addr = hl.Addr().String()
	hs.srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		hs.mu.Lock()
		hs.got = append(hs.got, hookCall{b, r.Header.Get("X-KK-Signature"), r.Header.Get("X-KK-Timestamp"), r.Header.Get("X-KK-Event"), r.Header.Get("X-KK-Delivery")})
		hs.mu.Unlock()
	})}
	go hs.srv.Serve(hl)
	t.Cleanup(func() { hs.srv.Close() })
	s.hook = hs

	s.env = append(os.Environ(),
		"KNOCKKNOCKIE_LISTEN="+s.gateListen, "KNOCKKNOCKIE_API_LISTEN="+s.apiAddr, "KNOCKKNOCKIE_COOKIE_DOMAIN=example.test",
		"KNOCKKNOCKIE_PROXY_SECRET="+secret, "KNOCKKNOCKIE_STATE_DIR="+s.dir, "KNOCKKNOCKIE_PUBLIC_URL=http://"+apiHost,
		"KNOCKKNOCKIE_ADMIN_LISTEN="+s.adminAddr, "KNOCKKNOCKIE_BLOCK_STATUS=404", "KNOCKKNOCKIE_IP_LIMIT=50", "KNOCKKNOCKIE_MINUTE_LIMIT=100", "KNOCKKNOCKIE_HOUR_LIMIT=1000",
		"KNOCKKNOCKIE_DENY_BLOCK=3s", "KNOCKKNOCKIE_PENDING_TTL=60s", "KNOCKKNOCKIE_API_ADMIN=true", "KNOCKKNOCKIE_API_RATE_IP=100000", "KNOCKKNOCKIE_API_RATE_KEY=300", "KNOCKKNOCKIE_SERVER_NAME=E2E",
	)
	if rules {
		s.env = append(s.env, "KNOCKKNOCKIE_RULES="+e2eRules, "KNOCKKNOCKIE_APPS="+e2eApps)
	}
	if s.apiProxy != "" {
		s.env = append(s.env, "KNOCKKNOCKIE_API_CLIENT_IP_HEADER=X-Forwarded-For")
	}
	s.httpc = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s.apiClient = s.httpc
	return s
}

func (s *system) start() {
	s.t.Helper()
	s.cmd = exec.Command(s.bin, "serve")
	s.cmd.Env = s.env
	s.cmd.Stdout, s.cmd.Stderr = s.out, s.out
	if err := s.cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(s.stop)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get("http://" + s.gateListen + "/healthz"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				s.addWebhook()
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Fatalf("server did not start:\n%s", s.out.String())
}

// addWebhook registers the receiver once, through the CLI (webhooks live in the state directory, so a restart keeps it).
func (s *system) addWebhook() {
	if s.hookAdded {
		return
	}
	secretFile := filepath.Join(s.dir, "..", filepath.Base(s.dir)+"-hook-secret")
	os.WriteFile(secretFile, []byte(hookSecret+"\n"), 0o600)
	s.t.Cleanup(func() { os.Remove(secretFile) })
	out, err := s.cli("webhooks", "add", "--url", "http://"+s.hook.addr+"/hook", "--secret-file", secretFile,
		"--event", "request.created", "--event", "request.decided", "--event", "session.created", "--event", "session.ended")
	if err != nil {
		s.t.Fatalf("webhooks add: %v\n%s", err, out)
	}
	s.hookAdded = true
}

func (s *system) stop() {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	s.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { s.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		s.cmd.Process.Kill()
		<-done
	}
	s.cmd = nil
}

func (s *system) cli(args ...string) (string, error) {
	cmd := exec.Command(s.bin, args...)
	cmd.Env = s.env
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

// ---- the visitor ----

type visitor struct {
	s       *system
	cookies map[string]string
	ua      string
	host    string // the site the visitor asks for (default: the protected app)
	ip      string // the address the proxy reports (default: 198.51.100.7)
	country string // the country header, when the gate is configured to read one
}

type result struct {
	Code     int
	Header   http.Header
	Body     string
	Upstream bool // the upstream app answered
}

func (s *system) visitor() *visitor {
	return &visitor{s: s, host: appHost, cookies: map[string]string{}, ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_4 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 Safari/604.1"}
}

func (v *visitor) cookieHeader() string {
	var cs []string
	for k, val := range v.cookies {
		cs = append(cs, k+"="+val)
	}
	return strings.Join(cs, "; ")
}

// send makes a request to the protected app as the proxy would see it from a browser.
func (v *visitor) send(method, uri string, extra map[string]string, body io.Reader) result {
	v.s.t.Helper()
	s := v.s
	hdr := map[string]string{"User-Agent": v.ua}
	if v.country != "" {
		hdr["X-KK-Country"] = v.country
	}
	if c := v.cookieHeader(); c != "" {
		hdr["Cookie"] = c
	}
	for k, val := range extra {
		hdr[k] = val
	}
	var res result
	if s.proxyURL != "" {
		req, _ := http.NewRequest(method, s.proxyURL+uri, body)
		req.Host = v.host
		for k, val := range hdr {
			req.Header.Set(k, val)
		}
		res = do(s.t, s.httpc, req)
	} else {
		// play Caddy's forward_auth: ask the gate, relay a refusal, pass an approval to the upstream
		verify := "http://" + s.gateAddr + "/verify"
		if i := strings.Index(uri, "?"); i >= 0 {
			verify += uri[i:] // Caddy's forward_auth keeps the visitor's query on the auth request
		}
		greq, _ := http.NewRequest("GET", verify, nil)
		for k, val := range hdr {
			greq.Header.Set(k, val)
		}
		greq.Header.Set("X-KK-Proxy-Secret", secret)
		greq.Header.Set("X-Forwarded-Method", method)
		greq.Header.Set("X-Forwarded-Host", v.host)
		greq.Header.Set("X-Forwarded-Uri", uri)
		ip := v.ip
		if ip == "" {
			ip = "198.51.100.7"
		}
		greq.Header.Set("X-Forwarded-For", ip)
		res = do(s.t, s.httpc, greq)
		if res.Code/100 == 2 {
			target := s.upAddr
			if v.host == rawHost {
				target = s.rawAddr
			}
			ureq, _ := http.NewRequest(method, "http://"+target+uri, nil)
			ureq.Host = v.host
			res = do(s.t, s.httpc, ureq)
		}
	}
	res.Upstream = strings.HasPrefix(res.Body, "upstream: ")
	return res
}

func (v *visitor) nav(uri string) result {
	r := v.send("GET", uri, map[string]string{"Accept": "text/html,*/*", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, nil)
	v.absorb(r)
	return r
}

// nav2 is nav with extra request headers.
func (v *visitor) nav2(uri string, extra map[string]string) result {
	h := map[string]string{"Accept": "text/html,*/*", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}
	for k, val := range extra {
		h[k] = val
	}
	r := v.send("GET", uri, h, nil)
	v.absorb(r)
	return r
}

func (v *visitor) absorb(r result) {
	for _, l := range r.Header.Values("Set-Cookie") {
		c := (&http.Response{Header: http.Header{"Set-Cookie": {l}}}).Cookies()
		if len(c) == 0 {
			continue
		}
		if c[0].MaxAge < 0 || c[0].Value == "" {
			delete(v.cookies, c[0].Name)
		} else {
			v.cookies[c[0].Name] = c[0].Value
		}
	}
}

func do(t *testing.T, c *http.Client, req *http.Request) result {
	t.Helper()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return result{Code: resp.StatusCode, Header: resp.Header, Body: string(b)}
}

// locPath is the Location header without scheme and host: the gate sends absolute redirects when the proxy says
// which origin the visitor used (Traefik resolves a relative one against the gate's own address).
func locPath(h http.Header) string {
	l := h.Get("Location")
	if m := regexp.MustCompile(`^https?://[a-z.]+\.example\.test(:\d+)?(/.*)$`).FindStringSubmatch(l); m != nil {
		return m[2]
	}
	if strings.Contains(l, "://") {
		return "WRONG ORIGIN " + l
	}
	return l
}

var actionRe = regexp.MustCompile(`action="([^"]+)"`)

func (v *visitor) press(landing string) result {
	m := actionRe.FindStringSubmatch(landing)
	if m == nil {
		v.s.t.Fatalf("no form on the landing page:\n%s", landing)
	}
	r := v.send("POST", html.UnescapeString(m[1]), map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "http://" + v.host}, strings.NewReader(""))
	v.absorb(r)
	return r
}

// ---- the API ----

func (s *system) apiURL(path string) (string, string) {
	if s.apiProxy != "" {
		return s.apiProxy + path, apiHost
	}
	return "http://" + s.apiAddr + path, ""
}

func (s *system) signedAPI(who *signer, method, path string, in any) (int, map[string]any) {
	s.t.Helper()
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	req := s.signedReq(who, method, path, body)
	res := do(s.t, s.apiClient, req)
	var out map[string]any
	json.Unmarshal([]byte(res.Body), &out)
	return res.Code, out
}

func (s *system) signedReq(who *signer, method, path string, body []byte) *http.Request {
	u, host := s.apiURL(path)
	ts := time.Now().Unix()
	nonce := b64.EncodeToString(randBytes(16))
	sum := sha256.Sum256(body)
	msg := fmt.Sprintf("kk-api-v1\n%s\n%d\n%s\n%s\n%s\n%s", who.id, ts, nonce, method, path, hex.EncodeToString(sum[:]))
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, _ := http.NewRequest(method, u, rd)
	if host != "" {
		req.Host = host
	}
	req.Header.Set("X-KK-Auth", fmt.Sprintf("v1.%s.%d.%s.%s", who.id, ts, nonce, who.sign(msg)))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// pair runs `knockknockie pair` (which waits for the enrolment, so the CLI is part of the walk), pairs who with the
// printed token over the API, and checks that the CLI says who enrolled.
func (s *system) pair(who *signer, platform string, flags ...string) {
	s.t.Helper()
	cmd := exec.Command(s.bin, append([]string{"pair", "--no-qr"}, flags...)...)
	cmd.Env = s.env
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		s.t.Fatal(err)
	}
	var out bytes.Buffer
	lines := make(chan string, 100)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	var token string
	re := regexp.MustCompile(`knockie://pair\?u=([^&\s]+)&t=([0-9A-Z]{26})`)
	deadline := time.After(10 * time.Second)
	for token == "" {
		select {
		case l, ok := <-lines:
			if !ok {
				s.t.Fatalf("pair ended without a link:\n%s", out.String())
			}
			out.WriteString(l + "\n")
			if m := re.FindStringSubmatch(l); m != nil {
				if u, _ := url.QueryUnescape(m[1]); u != "http://"+apiHost {
					s.t.Fatalf("link carries %q", u)
				}
				token = m[2]
			}
		case <-deadline:
			cmd.Process.Kill()
			s.t.Fatalf("no pairing link:\n%s", out.String())
		}
	}
	body, _ := json.Marshal(map[string]string{"token": token, "name": "e2e " + platform, "platform": platform, "publicKey": who.pub,
		"proof": who.sign(fmt.Sprintf("kk-pair-v1\n%s\n%s", who.id, token))})
	u, host := s.apiURL("/v1/pair")
	req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Content-Type", "application/json")
	res := do(s.t, s.apiClient, req)
	if res.Code != 200 {
		cmd.Process.Kill()
		s.t.Fatalf("pairing: %d %s", res.Code, res.Body)
	}
	done := make(chan error, 1)
	go func() {
		for l := range lines {
			out.WriteString(l + "\n")
		}
		done <- cmd.Wait()
	}()
	select {
	case err := <-done:
		if err != nil {
			s.t.Fatalf("pair: %v\n%s", err, out.String())
		}
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		s.t.Fatalf("pair did not notice the enrolment:\n%s", out.String())
	}
	fp := who.id[:8] + " " + who.id[8:]
	if !strings.Contains(out.String(), "Paired:") || !strings.Contains(out.String(), "e2e "+platform) && !strings.Contains(out.String(), "ci") || !strings.Contains(out.String(), fp) {
		s.t.Fatalf("the CLI must say who enrolled, with the key fingerprint %s:\n%s", fp, out.String())
	}
	if !strings.Contains(out.String(), "Code") {
		s.t.Fatalf("the typed code is missing:\n%s", out.String())
	}
}

// decideReq decides a request as the phone shows it (the app and everything else are taken from the request itself);
// a non-empty code replaces the code that is signed, to try a decision over something else.
func (s *system) decideReq(req map[string]any, code, decision string, ttl int64) (int, map[string]any) {
	if code == "" {
		code = str(req, "code")
	}
	app, _ := req["app"].(map[string]any)
	return s.decideScope(str(req, "id"), str(req, "challenge"), code, str(app, "id"), str(req, "host"), str(req, "ip"), decision, ttl, "app")
}

// decideScope signs what the phone shows: the request, its scope and the app (the host unless an app is configured).
func (s *system) decideScope(requestID, challenge, code, appID, host, ip, decision string, ttl int64, scope string) (int, map[string]any) {
	msg := fmt.Sprintf("kk-decision-v1\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s\n%s", requestID, challenge, decision, ttl, scope, appID, host, ip, code)
	return s.signedAPI(s.phone, "POST", "/v1/decisions", map[string]any{"requestId": requestID, "decision": decision, "ttlSeconds": ttl, "scope": scope, "signature": s.phone.sign(msg)})
}

func (s *system) pending() []map[string]any {
	_, st := s.signedAPI(s.phone, "GET", "/v1/state", nil)
	var out []map[string]any
	if l, ok := st["pending"].([]any); ok {
		for _, p := range l {
			out = append(out, p.(map[string]any))
		}
	}
	return out
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }

// ---- the walk ----

func TestWalk(t *testing.T) {
	s := newSystem(t)
	s.start()

	// --- the stranger sees a page, and nothing gets through ---
	v := s.visitor()
	land := v.nav("/home/a?x=1")
	if land.Code != 403 || land.Upstream || !strings.Contains(land.Body, "autofocus") || !strings.Contains(land.Body, "Press space to wait") {
		t.Fatalf("landing: %d %q", land.Code, land.Body)
	}
	if land.Header.Get("X-W") != "1" || land.Header.Get("Cache-Control") != "no-store" || !strings.Contains(land.Header.Get("Content-Security-Policy"), "style-src 'sha256-") {
		t.Fatalf("landing headers: %v", land.Header)
	}
	if strings.Count(strings.ToLower(land.Body), "<script") != 1 || strings.Contains(strings.ToLower(land.Body), "<script src") ||
		!strings.Contains(land.Header.Get("Content-Security-Policy"), "script-src 'sha256-") || strings.Contains(land.Body, "knock") {
		t.Fatal("the page must carry only its hashed press script and must not say what it is")
	}
	if v.cookies["__Host-wt"] == "" {
		t.Fatal("no ticket cookie")
	}
	if bare := s.visitor().send("GET", "/api/data", map[string]string{"Accept": "application/json"}, nil); bare.Code != 403 || bare.Upstream || bare.Body != "Forbidden\n" || bare.Header.Get("Content-Type") != "text/plain; charset=utf-8" || bare.Header.Get("X-W") != "1" {
		t.Fatalf("bare refusal: %d %q %v", bare.Code, bare.Body, bare.Header)
	}
	if s.upstream.count() != 0 {
		t.Fatal("the upstream was reached without approval")
	}

	// --- spoofing the proxy's headers does not open the gate ---
	for name, h := range map[string]map[string]string{
		"X-Forwarded-For":   {"X-Forwarded-For": "203.0.113.5"},
		"X-KK-Ip":           {"X-KK-Ip": "203.0.113.5"},
		"X-Real-IP":         {"X-Real-IP": "203.0.113.5"},
		"X-KK-Host":         {"X-KK-Host": "elsewhere.example.org"},
		"X-KK-Method":       {"X-KK-Method": "OPTIONS"},
		"X-KK-Proxy-Secret": {"X-KK-Proxy-Secret": "guess"},
		"X-KK-Pass":         {"X-KK-Pass": "v1.0000000000000000.1.AAAA"},
	} {
		h["Accept"] = "application/json"
		if r := s.visitor().send("GET", "/spoof", h, nil); r.Code == 200 || r.Upstream {
			t.Errorf("spoofing %s got through: %d %q", name, r.Code, r.Body)
		}
	}
	if s.upstream.count() != 0 {
		t.Fatal("a spoofed header reached the upstream")
	}

	// Every way of describing the request that the proxy does not set itself is removed on its way to the gate: a
	// visitor's X-KK-Host and X-Original-URL naming an excluded host would be a disagreement (a bare refusal) if they
	// arrived; the landing page shows that they did not.
	if s.proxyURL != "" {
		sp := s.visitor().nav2("/", map[string]string{
			"X-KK-Host": "open.example.test", "X-KK-Method": "POST", "X-KK-Uri": "/other", "X-KK-Ip": "203.0.113.5",
			"X-Original-URL": "https://open.example.test/", "X-Original-Method": "POST",
		})
		if sp.Code != 403 || !strings.Contains(sp.Body, "autofocus") {
			t.Fatalf("a header the proxy should have removed reached the gate: %d %q", sp.Code, sp.Body)
		}
	}

	// the visitor's query cannot switch the gate's mode, and its country header is not believed
	if q := s.visitor().nav("/?mode=status"); q.Code != 403 || !strings.Contains(q.Body, "autofocus") {
		t.Fatalf("a query parameter changed the gate's behaviour: %d", q.Code)
	}
	spoof := s.visitor()
	spoof.ua = "Mozilla/5.0 spoof Safari/604.1"
	spoof.send("GET", "/", map[string]string{"X-KK-Country": "ZZ", "Accept": "text/html", "Sec-Fetch-Mode": "navigate"}, nil)

	// --- the stranger asks ---
	p := v.press(land.Body)
	if p.Code != 303 || locPath(p.Header) != "/home/a?x=1" {
		t.Fatalf("press: %d %v", p.Code, p.Header)
	}
	wait := v.nav("/home/a?x=1")
	if wait.Code != 403 || !strings.Contains(wait.Body, `http-equiv="refresh"`) || strings.Contains(wait.Body, "<form") || strings.Count(wait.Body, `<div class="g">`) != 2 {
		t.Fatalf("waiting: %d %s", wait.Code, wait.Body)
	}

	// --- the owner's phone pairs, hears about it (push) and sees it (API, event stream) ---
	s.pair(s.phone, "ios")
	var pend []map[string]any
	for i := 0; i < 50 && len(pend) == 0; i++ {
		pend = s.pending()
		time.Sleep(20 * time.Millisecond)
	}
	if len(pend) != 1 {
		t.Fatalf("pending: %v\n%s", pend, s.out.String())
	}
	req := pend[0]
	if str(req, "host") != appHost || str(req, "state") != "pending" || str(req, "path") != "/home/a" || len(str(req, "code")) != 2 {
		t.Fatalf("request: %v", req)
	}
	if req["country"] != nil {
		t.Fatalf("the visitor chose the country: %v", req["country"])
	}
	if cl, _ := req["client"].(map[string]any); cl["browser"] != "Safari" || cl["device"] != "iPhone" {
		t.Fatalf("client: %v", req["client"])
	}
	hookCall := s.waitHook("request.created", str(req, "id"))
	verifyHookSignature(t, hookCall)
	var env struct {
		ID, Event string
		Data      map[string]any
	}
	if err := json.Unmarshal(hookCall.body, &env); err != nil || env.ID != hookCall.did || env.Data["code"] != req["code"] || env.Data["challenge"] != req["challenge"] {
		t.Fatalf("webhook body: %s %v", hookCall.body, err)
	}

	// an event stream sees the decision happen
	events := s.openEvents()
	defer events.close()
	events.expect(": connected")

	// --- the phone approves; the signature covers what it shows ---
	// any code but the real one (which is random and may itself be "00")
	wrongCode := "00"
	if str(req, "code") == wrongCode {
		wrongCode = "01"
	}
	if code, out := s.decideReq(req, wrongCode, "approve", 3600); code != 403 {
		t.Fatalf("a decision over another code was accepted: %d %v", code, out)
	}
	code, out := s.decideReq(req, "", "approve", 3600)
	if code != 200 {
		t.Fatalf("decision: %d %v", code, out)
	}
	events.expect("event: change")
	if code, _ := s.decideReq(req, "", "approve", 3600); code != 409 {
		t.Fatalf("deciding twice: %d", code)
	}

	// --- the stranger is let in, exactly once ---
	let := v.nav("/home/a?x=1")
	if let.Code != 303 || locPath(let.Header) != "/home/a?x=1" || v.cookies["__Secure-w"] == "" {
		t.Fatalf("collect: %d %v", let.Code, let.Header)
	}
	var sc string
	for _, l := range let.Header.Values("Set-Cookie") {
		if strings.HasPrefix(l, "__Secure-w=") {
			sc = l
		}
	}
	for _, want := range []string{"Domain=example.test", "Path=/", "Max-Age=3600", "Secure", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(sc, want) {
			t.Errorf("session cookie lacks %s: %s", want, sc)
		}
	}
	in := v.nav("/home/a?x=1")
	if in.Code != 200 || !in.Upstream || in.Body != "upstream: "+appHost+" /home/a?x=1" {
		t.Fatalf("with a session: %d %q", in.Code, in.Body)
	}
	if r := v.send("GET", "/api/data", map[string]string{"Accept": "application/json"}, nil); r.Code != 200 || !r.Upstream {
		t.Fatalf("session for a fetch: %d", r.Code)
	}
	if r := v.send("POST", "/submit", nil, strings.NewReader("a=b")); r.Code != 200 || !r.Upstream {
		t.Fatalf("session for a POST: %d", r.Code)
	}
	other := s.visitor()
	other.cookies["__Secure-w"] = v.cookies["__Secure-w"] + "x"
	if r := other.nav("/"); r.Upstream {
		t.Fatal("a wrong session cookie got in")
	}
	// the protected app never sees the proxy's secret or the signed pass
	s.upstream.mu.Lock()
	for _, h := range s.upstream.hits {
		for _, name := range []string{"X-Kk-Proxy-Secret", "X-Kk-Pass"} {
			if h.header.Get(name) != "" {
				t.Errorf("the upstream received %s", name)
			}
		}
	}
	s.upstream.mu.Unlock()

	// the phone sees the session and the history
	_, st := s.signedAPI(s.phone, "GET", "/v1/state", nil)
	sessions, _ := st["sessions"].([]any)
	entries, _ := st["entries"].([]any)
	if len(sessions) != 1 || len(entries) == 0 || str(st, "serverName") != "E2E" {
		t.Fatalf("state: %v", st)
	}
	sess := sessions[0].(map[string]any)

	// --- the phone ends the session ---
	endMsg := fmt.Sprintf("kk-end-v1\n%s\n%s", str(sess, "id"), str(sess, "challenge"))
	if code, out := s.signedAPI(s.phone, "POST", "/v1/endings", map[string]any{"sessionId": str(sess, "id"), "signature": s.phone.sign(endMsg)}); code != 200 {
		t.Fatalf("ending: %d %v", code, out)
	}
	if r := v.send("GET", "/home/a", map[string]string{"Accept": "application/json"}, nil); r.Code != 403 || r.Upstream {
		t.Fatalf("after ending: %d", r.Code)
	}

	// --- a refusal blocks the address for a while ---
	v2 := s.visitor()
	l2 := v2.nav("/")
	v2.press(l2.Body)
	var p2 []map[string]any
	for i := 0; i < 50 && len(p2) == 0; i++ {
		p2 = s.pending()
		time.Sleep(20 * time.Millisecond)
	}
	if len(p2) != 1 {
		t.Fatalf("second request: %v", p2)
	}
	if code, _ := s.decideReq(p2[0], "", "deny", 0); code != 200 {
		t.Fatal("deny")
	}
	if r := v2.nav("/"); r.Code != 403 || r.Upstream || strings.Contains(r.Body, "autofocus") || !strings.Contains(r.Body, "Not this time.") {
		t.Fatalf("after a refusal the visitor sees the refused page: %d", r.Code)
	}
	// the same address, with no ticket of its own, is shown the landing page and cannot ask again
	v2b := s.visitor()
	l3 := v2b.nav("/")
	v2b.press(l3.Body)
	if n := len(s.pending()); n != 0 {
		t.Fatal("a refused address asked again at once")
	}
	time.Sleep(3200 * time.Millisecond)
	l4 := v2b.nav("/")
	v2b.press(l4.Body)
	if n := len(s.pending()); n != 1 {
		t.Fatalf("after the block ran out: %d pending", n)
	}
	// end everything: the pending request is expired
	ts := time.Now().Unix()
	if code, _ := s.signedAPI(s.phone, "POST", "/v1/endings", map[string]any{"all": true, "timestamp": ts, "signature": s.phone.sign(fmt.Sprintf("kk-end-all-v1\n%d", ts))}); code != 200 {
		t.Fatal("end all")
	}
	if n := len(s.pending()); n != 0 {
		t.Fatal("end all left a request pending")
	}

	// --- clients with a pass go through without a browser ---
	cli := randomSigner(t)
	s.pair(cli, "android", "--no-approve", "--name", "ci", "--pass-host", appHost)
	if r := s.visitor().send("GET", "/api/data", map[string]string{"X-KK-Pass": cli.pass(appHost), "Accept": "application/json"}, nil); r.Code != 200 || !r.Upstream {
		t.Fatalf("pass: %d %q", r.Code, r.Body)
	}
	s.upstream.mu.Lock()
	if last := s.upstream.hits[len(s.upstream.hits)-1]; last.header.Get("X-Kk-Pass") != "" || last.header.Get("X-Kk-Proxy-Secret") != "" {
		t.Errorf("a pass or the secret reached the upstream: %v", last.header)
	}
	s.upstream.mu.Unlock()
	if r := s.visitor().send("GET", "/api/data", map[string]string{"X-KK-Pass": cli.pass("other.example.test")}, nil); r.Upstream {
		t.Fatal("a pass for another host got in")
	}
	if r := s.visitor().send("GET", "/", map[string]string{"X-KK-Pass": s.phone.pass(appHost)}, nil); r.Upstream {
		t.Fatal("a pass of a key that may not pass this host got in")
	}
	// a pass-only device sees no visitors
	if _, st := s.signedAPI(cli, "GET", "/v1/state", nil); len(st["pending"].([]any))+len(st["sessions"].([]any))+len(st["entries"].([]any)) != 0 {
		t.Fatalf("a non-approver sees visitors: %v", st)
	}

	// --- the home rule lets the trusted network through (direct mode can claim an address; behind a proxy it cannot be forged) ---
	if s.proxyURL == "" {
		g, _ := http.NewRequest("GET", "http://"+s.gateAddr+"/verify", nil)
		g.Header.Set("X-KK-Proxy-Secret", secret)
		g.Header.Set("X-Forwarded-Host", appHost)
		g.Header.Set("X-Forwarded-For", "203.0.113.77")
		if r := do(t, s.httpc, g); r.Code != 200 {
			t.Fatalf("trusted network: %d", r.Code)
		}
		g.Header.Del("X-KK-Proxy-Secret")
		if r := do(t, s.httpc, g); r.Code != 404 {
			t.Fatalf("without the secret: %d", r.Code)
		}
	}

	// --- the operator's tools ---
	if out, err := s.cli("devices"); err != nil || !strings.Contains(out, "e2e ios") || !strings.Contains(out, "ci") {
		t.Fatalf("devices: %v\n%s", err, out)
	}
	if out, err := s.cli("health"); err != nil || !strings.HasPrefix(out, "ok") {
		t.Fatalf("health: %v\n%s", err, out)
	}
	if out, err := s.cli("config", "check"); err != nil || !strings.Contains(out, "ok:") {
		t.Fatalf("config check: %v\n%s", err, out)
	}

	// --- a session survives a restart ---
	v3 := s.visitor()
	l5 := v3.nav("/")
	v3.press(l5.Body)
	var p3 []map[string]any
	for i := 0; i < 50 && len(p3) == 0; i++ {
		p3 = s.pending()
		time.Sleep(20 * time.Millisecond)
	}
	if len(p3) != 1 {
		t.Fatalf("third request: %d pending", len(p3))
	}
	if code, _ := s.decideReq(p3[0], "", "approve", 600); code != 200 {
		t.Fatal("approve 3")
	}
	v3.nav("/")
	if r := v3.nav("/"); !r.Upstream {
		t.Fatalf("v3 not let in: %d", r.Code)
	}
	s.stop()
	s.start()
	if r := v3.nav("/restart"); !r.Upstream {
		t.Fatalf("session lost across a restart: %d\n%s", r.Code, s.out.String())
	}
	if code, _ := s.signedAPI(s.phone, "GET", "/v1/state", nil); code != 200 {
		t.Fatal("the phone must stay paired across a restart")
	}

	// --- nothing secret in the log ---
	logs := s.out.String()
	for name, secretValue := range map[string]string{"proxy secret": secret, "webhook secret": hookSecret, "session cookie": v3.cookies["__Secure-w"], "ticket": v.cookies["__Host-wt"]} {
		if secretValue != "" && strings.Contains(logs, secretValue) {
			t.Errorf("%s in the log", name)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		if isSetupBanner(line) {
			continue // the first-run link is meant for a person, on stderr; it is in the log as an event too
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil || m["event"] == nil {
			t.Errorf("not a JSON log line: %s", line)
		}
	}
}

// ---- event stream ----

type eventStream struct {
	t      *testing.T
	body   io.Closer
	lines  chan string
	cancel context.CancelFunc
}

func (s *system) openEvents() *eventStream {
	s.t.Helper()
	return s.openStream(s.signedReq(s.phone, "GET", "/v1/events", nil))
}

// openKeyEvents opens the event stream of the integration API as a bearer key.
func (s *system) openKeyEvents(token string) *eventStream {
	s.t.Helper()
	u, host := s.apiURL("/api/v1/events")
	req, _ := http.NewRequest("GET", u, nil)
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return s.openStream(req)
}

func (s *system) openStream(req *http.Request) *eventStream {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req = req.WithContext(ctx)
	c := &http.Client{}
	resp, err := c.Do(req)
	if err != nil {
		cancel()
		s.t.Fatal(err)
	}
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		s.t.Fatalf("events: %d %v", resp.StatusCode, resp.Header)
	}
	es := &eventStream{t: s.t, body: resp.Body, lines: make(chan string, 100), cancel: cancel}
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			es.lines <- sc.Text()
		}
		close(es.lines)
	}()
	return es
}

func (e *eventStream) expect(prefix string) {
	e.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case l, ok := <-e.lines:
			if !ok {
				e.t.Fatalf("the event stream ended while waiting for %q", prefix)
			}
			if strings.HasPrefix(l, prefix) {
				return
			}
		case <-deadline:
			e.t.Fatalf("no %q on the event stream: a proxy that buffers responses breaks it", prefix)
		}
	}
}

func (e *eventStream) close() { e.cancel(); e.body.Close() }

// ---- the API as a proxy publishes it ----

func TestAPIEdge(t *testing.T) {
	s := newSystem(t)
	s.start()
	// unsigned and tampered calls
	u, host := s.apiURL("/v1/state")
	req, _ := http.NewRequest("GET", u, nil)
	if host != "" {
		req.Host = host
	}
	if r := do(t, s.apiClient, req); r.Code != 401 || strings.TrimSpace(r.Body) != `{"error":"unauthorized"}` {
		t.Fatalf("unsigned: %d %s", r.Code, r.Body)
	}
	if r := do(t, s.apiClient, s.signedReq(randomSigner(t), "GET", "/v1/state", nil)); r.Code != 401 {
		t.Fatalf("unknown key: %d", r.Code)
	}
	for _, p := range []string{"/", "/verify", "/page", "/healthz", "/v1"} {
		u, host := s.apiURL(p)
		req, _ := http.NewRequest("GET", u, nil)
		if host != "" {
			req.Host = host
		}
		if r := do(t, s.apiClient, req); r.Code != 404 {
			t.Errorf("API listener answers %s: %d", p, r.Code)
		}
	}
	// the gate listener does not serve the API, and wants the secret
	for _, p := range []string{"/v1/state", "/v1/pair"} {
		resp, err := http.Get("http://" + s.gateListen + p)
		if err != nil || resp.StatusCode != 404 {
			t.Errorf("gate listener at %s: %v %v", p, resp, err)
		}
	}
	// pairing: wrong token five times, then even a good one is refused from this address
	s.phone = vectorSigner(t)
	for i := 0; i < 5; i++ {
		body, _ := json.Marshal(map[string]string{"token": strings.Repeat("A", 26), "name": "x", "platform": "ios", "publicKey": s.phone.pub, "proof": s.phone.sign("x")})
		u, host := s.apiURL("/v1/pair")
		req, _ := http.NewRequest("POST", u, bytes.NewReader(body))
		if host != "" {
			req.Host = host
		}
		req.Header.Set("Content-Type", "application/json")
		if r := do(t, s.apiClient, req); r.Code != 403 {
			t.Fatalf("wrong token: %d", r.Code)
		}
	}
	out, _ := s.cli("pair", "--no-qr", "--no-wait")
	token := regexp.MustCompile(`t=([0-9A-Z]{26})`).FindStringSubmatch(out)[1]
	body, _ := json.Marshal(map[string]string{"token": token, "name": "x", "platform": "ios", "publicKey": s.phone.pub, "proof": s.phone.sign(fmt.Sprintf("kk-pair-v1\n%s\n%s", s.phone.id, token))})
	u, host = s.apiURL("/v1/pair")
	req, _ = http.NewRequest("POST", u, bytes.NewReader(body))
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Content-Type", "application/json")
	if r := do(t, s.apiClient, req); r.Code != 429 {
		t.Fatalf("sixth pairing attempt from one address: %d", r.Code)
	}
}

// A captured request cannot be replayed.
func TestReplay(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")
	req := s.signedReq(s.phone, "GET", "/v1/state", nil)
	again := req.Clone(context.Background())
	if r := do(t, s.apiClient, req); r.Code != 200 {
		t.Fatalf("first: %d", r.Code)
	}
	if r := do(t, s.apiClient, again); r.Code != 401 {
		t.Fatalf("the same request again: %d", r.Code)
	}
}

// A request may say one host in its request line and another in the Host header. The proxy routes on one of them;
// the gate must decide on that very one. Either the request is refused or the app receives the host the gate let
// through (here an excluded one): never an excluded host in the gate's ears and the protected one at the app.
func TestHostConfusion(t *testing.T) {
	s := newSystem(t)
	if s.proxyURL == "" {
		t.Skip("needs a real proxy: E2E_PROXY_URL")
	}
	s.start()
	u, _ := url.Parse(s.proxyURL)
	for _, tc := range []struct{ name, requestLine, host string }{
		{"absolute request line, other Host header", "GET http://" + appHost + "/h1 HTTP/1.1", "open.example.test"},
		{"origin form, excluded Host", "GET /h2 HTTP/1.1", "open.example.test"},
	} {
		before := s.upstream.count()
		conn, err := net.DialTimeout("tcp", u.Host, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(conn, "%s\r\nHost: %s\r\nAccept: */*\r\nConnection: close\r\n\r\n", tc.requestLine, tc.host)
		conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		raw, _ := io.ReadAll(conn)
		conn.Close()
		status := strings.SplitN(string(raw), "\r\n", 2)[0]
		after := s.upstream.count()
		if after == before {
			if !strings.Contains(status, " 403") && !strings.Contains(status, " 404") && !strings.Contains(status, " 400") {
				t.Errorf("%s: %q, neither refused nor served", tc.name, status)
			}
			continue
		}
		s.upstream.mu.Lock()
		last := s.upstream.hits[len(s.upstream.hits)-1]
		s.upstream.mu.Unlock()
		if last.host != "open.example.test" {
			t.Errorf("%s: the gate let the request through as open.example.test but the protected app received host %q (%s)", tc.name, last.host, status)
		}
	}
}

// waitHook waits for a webhook delivery of the event about the request.
func (s *system) waitHook(event, requestID string) hookCall {
	s.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range s.hook.calls() {
			if c.event == event && strings.Contains(string(c.body), requestID) {
				return c
			}
		}
		time.Sleep(40 * time.Millisecond)
	}
	s.t.Fatalf("no %s webhook for %s; got %d deliveries\n%s", event, requestID, len(s.hook.calls()), s.out.String())
	return hookCall{}
}

func verifyHookSignature(t *testing.T, c hookCall) {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(hookSecret))
	mac.Write([]byte(c.ts + "." + string(c.body)))
	if c.sig != "v1="+hex.EncodeToString(mac.Sum(nil)) {
		t.Fatalf("webhook signature %q does not verify over %q + body", c.sig, c.ts)
	}
	if ts, err := time.ParseDuration(c.ts + "s"); err != nil || time.Since(time.Unix(int64(ts/time.Second), 0)) > time.Minute {
		t.Fatalf("webhook timestamp %q", c.ts)
	}
}

// isSetupBanner recognises the lines of the first-run message the server prints for a person.
func isSetupBanner(line string) bool {
	t := strings.TrimSpace(line)
	return t == "" || strings.HasPrefix(t, "knockknockie: no admin key yet") || strings.HasPrefix(t, "/setup#") || strings.HasPrefix(t, "http") && strings.Contains(t, "/setup#") ||
		strings.HasPrefix(t, "or, on this machine:") || strings.HasPrefix(t, "Or make the key on the command line")
}
