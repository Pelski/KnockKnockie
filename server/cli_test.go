package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"knockknockie/internal/qr"
)

// cliEnv is a running server (gate on a real port, admin socket) plus the environment a CLI would be run with.
type cliEnv struct {
	*env
	vars map[string]string
}

func newCLIEnv(t *testing.T) *cliEnv {
	t.Helper()
	e := newEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv, err := e.rt.admin.listen(ctx, e.cfg.socketPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gs := httptest.NewUnstartedServer(e.rt.gate)
	gs.Listener.Close()
	gs.Listener = ln
	gs.Start()
	t.Cleanup(gs.Close)
	vars := testEnvVars(e.dir)
	vars["KNOCKKNOCKIE_LISTEN"] = ln.Addr().String()
	return &cliEnv{e, vars}
}

func (c *cliEnv) run(args ...string) (int, string, string) {
	var out, errb strings.Builder
	code := runCLI(args, envOf(c.vars), &out, &errb, false)
	return code, out.String(), errb.String()
}

func TestAdminSocketIsPrivate(t *testing.T) {
	c := newCLIEnv(t)
	st, err := os.Stat(c.cfg.socketPath())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket mode %v", st.Mode())
	}
	// not reachable over the network listeners
	for _, h := range []http.Handler{c.rt.gate, c.rt.api} {
		for _, p := range []string{"/pair", "/devices", "/sessions", "/health", "/admin"} {
			if rec := doGet(h, p); rec.Code != 404 {
				t.Errorf("%s answered on a public listener: %d", p, rec.Code)
			}
		}
	}
}

func TestCLIPairPrintsLinkQRAndCode(t *testing.T) {
	c := newCLIEnv(t)
	var out, errb strings.Builder
	code := runCLI([]string{"pair", "--name", "Alice's phone", "--pass-host", "api.example.com", "--pass-host", "ci.example.com", "--qr", "--no-wait"}, envOf(c.vars), &out, &errb, false)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	text := out.String()
	var link string
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "knockie://pair?") {
			link = strings.TrimSpace(l)
		}
	}
	if link == "" {
		t.Fatalf("no link in:\n%s", text)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "knockie" || u.Host != "pair" || u.Query().Get("u") != "https://knock.example.com" || len(u.Query().Get("t")) != 26 {
		t.Fatalf("link %q: %v", link, err)
	}
	token := u.Query().Get("t")
	if !strings.Contains(text, groupToken(token)) || !strings.Contains(text, "https://knock.example.com") {
		t.Fatalf("typed code and server missing:\n%s", text)
	}
	if !strings.Contains(text, "\u2580") {
		t.Fatal("no QR code drawn")
	}
	// the QR encodes exactly the link
	m, err := qr.Encode(link)
	if err != nil || !strings.Contains(text, qr.Terminal(m)) {
		t.Fatal("the QR code does not encode the link")
	}
	// the printed token pairs a device with the options asked for
	s := randomSigner(t)
	if rec := c.rawPair(token, "ignored", "android", s, token, "198.51.100.60"); rec.Code != 200 {
		t.Fatalf("pairing with the printed token: %d %s", rec.Code, rec.Body.String())
	}
	d := mustDevice(t, c.env, s)
	if d.Name != "Alice's phone" || len(d.PassHosts) != 2 || !d.Approve {
		t.Fatalf("device: %+v", d)
	}
	// the typed code (grouped, any case) pairs too
	_, out2, _ := c.run("pair", "--no-approve", "--no-wait")
	var typed string
	for _, l := range strings.Split(out2, "\n") {
		if strings.Contains(l, "Code ") {
			typed = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "Code"))
		}
	}
	s2 := randomSigner(t)
	if rec := c.rawPair(strings.ToLower(typed), "x", "ios", s2, strings.ToLower(typed), "198.51.100.61"); rec.Code != 200 {
		t.Fatalf("typed code %q: %d", typed, rec.Code)
	}
	if mustDevice(t, c.env, s2).Approve {
		t.Fatal("--no-approve ignored")
	}
}

func TestCLIPairWithoutTerminalOmitsTheQR(t *testing.T) {
	c := newCLIEnv(t)
	_, out, _ := c.run("pair", "--no-wait")
	if strings.Contains(out, "\u2580") || !strings.Contains(out, "knockie://pair?") {
		t.Fatalf("no tty, no QR:\n%s", out)
	}
	var o, e strings.Builder
	runCLI([]string{"pair", "--no-wait"}, envOf(c.vars), &o, &e, true)
	if !strings.Contains(o.String(), "\u2580") {
		t.Fatal("a terminal gets the QR")
	}
	o.Reset()
	runCLI([]string{"pair", "--no-qr", "--no-wait"}, envOf(c.vars), &o, &e, true)
	if strings.Contains(o.String(), "\u2580") {
		t.Fatal("--no-qr ignored")
	}
}

func TestCLIPairNeedsAURL(t *testing.T) {
	c := newCLIEnv(t)
	delete(c.vars, "KNOCKKNOCKIE_PUBLIC_URL")
	c.cfg.PublicURL = ""
	if code, _, errb := c.run("pair", "--no-wait"); code == 0 || !strings.Contains(errb, "public_url") {
		t.Fatalf("pair without public_url: %d %s", code, errb)
	}
	code, out, _ := c.run("pair", "--no-wait", "--url", "https://other.example.com/")
	if code != 0 || !strings.Contains(out, "u=https%3A%2F%2Fother.example.com&") {
		t.Fatalf("--url: %d %s", code, out)
	}
	if code, _, _ := c.run("pair", "--no-wait", "--url", "javascript:alert(1)"); code == 0 {
		t.Fatal("a non-http URL in a pairing link")
	}
	if code, _, errb := c.run("pair", "--no-wait", "--url", "https://x.example.com", "--pass-host", "bad host"); code == 0 || !strings.Contains(errb, "bad host") {
		t.Fatalf("bad pass host: %d %s", code, errb)
	}
	if code, _, _ := c.run("pair", "extra"); code != 2 {
		t.Fatal("stray arguments")
	}
}

func TestCLIDevices(t *testing.T) {
	c := newCLIEnv(t)
	if code, out, _ := c.run("devices"); code != 0 || !strings.Contains(out, "iPhone") || !strings.Contains(out, fingerprint(c.phone.id)) || !strings.Contains(out, "true") {
		t.Fatalf("devices: %d\n%s", code, out)
	}
	other := randomSigner(t)
	d := c.pair(other, "reader", "android", false, "api.example.com")
	_, out, _ := c.run("devices")
	if !strings.Contains(out, "reader") || !strings.Contains(out, "api.example.com") {
		t.Fatalf("devices:\n%s", out)
	}
	// remove by unambiguous prefix
	if code, _, errb := c.run("devices", "remove", "nonexistent"); code != 1 || !strings.Contains(errb, "unknown_device") {
		t.Fatalf("remove unknown: %d %s", code, errb)
	}
	if code, _, errb := c.run("devices", "remove"); code != 2 {
		t.Fatalf("remove without id: %d %s", code, errb)
	}
	if code, out, errb := c.run("devices", "remove", d.ID[:8]); code != 0 || !strings.Contains(out, d.ID) {
		t.Fatalf("remove: %d %s %s", code, out, errb)
	}
	if _, ok := c.rt.st.deviceByKey(other.id); ok {
		t.Fatal("device remains")
	}
	// the removed device is locked out at once
	c.phone = other
	if code, _ := c.errorOf("GET", "/v1/state", nil); code != 401 {
		t.Fatalf("removed device: %d", code)
	}
	c.phone = vectorSigner(t)
	c.run("devices", "remove", c.device.ID)
	if _, out, _ := c.run("devices"); !strings.Contains(out, "no devices") {
		t.Fatalf("empty list:\n%s", out)
	}
}

func TestCLISessions(t *testing.T) {
	c := newCLIEnv(t)
	if _, out, _ := c.run("sessions"); !strings.Contains(out, "no open sessions") {
		t.Fatalf("empty:\n%s", out)
	}
	a, b := c.browser("198.51.100.7"), c.browser("198.51.100.8")
	a.admit(3600)
	b.admit(3600)
	_, out, _ := c.run("sessions")
	sess := c.rt.st.sessionList()
	if !strings.Contains(out, sess[0].ID) || !strings.Contains(out, sess[1].ID) || !strings.Contains(out, "198.51.100.7 (PL)") || !strings.Contains(out, "Safari, iPhone") {
		t.Fatalf("sessions:\n%s", out)
	}
	if code, _, errb := c.run("sessions", "end", sess[0].ID[:8]); code != 0 {
		t.Fatalf("end: %d %s", code, errb)
	}
	if len(c.rt.st.sessionList()) != 1 {
		t.Fatal("session not ended")
	}
	if code, _, errb := c.run("sessions", "end", "ffffffff"); code != 1 || !strings.Contains(errb, "unknown_session") {
		t.Fatalf("end unknown: %d %s", code, errb)
	}
	for _, args := range [][]string{{"sessions", "end"}, {"sessions", "end", "x", "--all"}, {"sessions", "--all"}} {
		if code, _, _ := c.run(args...); code != 2 {
			t.Errorf("%v: %d, want a usage error", args, code)
		}
	}
	if code, out, _ := c.run("sessions", "end", "--all"); code != 0 || !strings.Contains(out, "ended 1 session") {
		t.Fatalf("end all: %d %s", code, out)
	}
	if got := b.send("GET", "/x", nil); got.Code != 403 {
		t.Fatal("a session survived `sessions end --all`")
	}
	// end --all also expires pending requests
	p := c.browser("198.51.100.9").knock("/")
	c.run("sessions", "end", "--all")
	if code, _ := c.decide(p.ID, "approve", 600); code != 410 {
		t.Fatalf("pending request after end --all: %d", code)
	}
}

func TestCLIHealth(t *testing.T) {
	c := newCLIEnv(t)
	if code, out, errb := c.run("health"); code != 0 || !strings.HasPrefix(out, "ok") {
		t.Fatalf("health: %d %s %s", code, out, errb)
	}
	// the gate listener is down
	c.vars["KNOCKKNOCKIE_LISTEN"] = "127.0.0.1:1"
	if code, _, errb := c.run("health"); code != 1 || !strings.Contains(errb, "gate listener") {
		t.Fatalf("gate down: %d %s", code, errb)
	}
	// no server at all
	c2 := map[string]string{"KNOCKKNOCKIE_COOKIE_DOMAIN": "example.com", "KNOCKKNOCKIE_STATE_DIR": shortTempDir(t)}
	var out, errb strings.Builder
	if code := runCLI([]string{"health"}, envOf(c2), &out, &errb, false); code != 1 || !strings.Contains(errb.String(), "cannot reach") {
		t.Fatalf("no server: %d %s", code, errb.String())
	}
	if code := runCLI([]string{"devices"}, envOf(c2), &out, &errb, false); code != 1 {
		t.Fatalf("devices without a server: %d", code)
	}
}

func TestCLIVersionAndUsage(t *testing.T) {
	var out, errb strings.Builder
	if code := runCLI([]string{"version"}, envOf(nil), &out, &errb, false); code != 0 || !strings.Contains(out.String(), "knockknockie") {
		t.Fatalf("version: %d %s", code, out.String())
	}
	out.Reset()
	if code := runCLI(nil, envOf(nil), &out, &errb, false); code != 2 || !strings.Contains(out.String(), "pair") {
		t.Fatal("usage")
	}
	if code := runCLI([]string{"frobnicate"}, envOf(nil), &out, &errb, false); code != 2 || !strings.Contains(errb.String(), "unknown command") {
		t.Fatal("unknown command")
	}
	if code := runCLI([]string{"help"}, envOf(nil), &out, &errb, false); code != 0 {
		t.Fatal("help")
	}
	if code := runCLI([]string{"config"}, envOf(nil), &out, &errb, false); code != 2 {
		t.Fatal("config without subcommand")
	}
}

func TestCLIConfigCheck(t *testing.T) {
	dir := shortTempDir(t)
	good := map[string]string{"KNOCKKNOCKIE_COOKIE_DOMAIN": "example.com", "KNOCKKNOCKIE_PROXY_SECRET": strings.Repeat("s", 40), "KNOCKKNOCKIE_PUBLIC_URL": "https://knock.example.com",
		"KNOCKKNOCKIE_STATE_DIR": dir}
	var out, errb strings.Builder
	if code := runCLI([]string{"config", "check"}, envOf(good), &out, &errb, false); code != 0 || !strings.Contains(out.String(), "ok: ") {
		t.Fatalf("good config: %d\n%s", code, out.String())
	}
	out.Reset()
	bad := map[string]string{"KNOCKKNOCKIE_REFUSAL_STATUS": "401", "KNOCKKNOCKIE_PROXY_SECRET": "short"}
	if code := runCLI([]string{"config", "check"}, envOf(bad), &out, &errb, false); code != 1 {
		t.Fatalf("bad config accepted: %d", code)
	}
	for _, want := range []string{"ERROR", "cookie_domain is required", "refusal_status", "proxy_secret must be at least 32", "will not start"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("check output lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	long := map[string]string{"KNOCKKNOCKIE_COOKIE_DOMAIN": "example.com", "KNOCKKNOCKIE_STATE_DIR": "/" + strings.Repeat("d", 120)}
	if code := runCLI([]string{"config", "check"}, envOf(long), &out, &errb, false); code != 1 || !strings.Contains(out.String(), "socket path") {
		t.Fatalf("a socket path that cannot work: %d\n%s", code, out.String())
	}
	// serve refuses a bad configuration with the same reasons
	errb.Reset()
	if code := runCLI([]string{"serve"}, envOf(bad), &out, &errb, false); code != 1 || !strings.Contains(errb.String(), "configuration error") {
		t.Fatalf("serve with a bad configuration: %d %s", code, errb.String())
	}
	// the file named by KNOCKKNOCKIE_CONFIG or --config
	file := writeFile(t, dir, "c.json", `{"cookie_domain":"example.com","server_name":"Mine"}`)
	out.Reset()
	if code := runCLI([]string{"config", "check", "--config", file}, envOf(map[string]string{}), &out, &errb, false); code != 0 || !strings.Contains(out.String(), file) {
		t.Fatalf("--config: %d %s", code, out.String())
	}
	out.Reset()
	if code := runCLI([]string{"config", "check"}, envOf(map[string]string{"KNOCKKNOCKIE_CONFIG": file}), &out, &errb, false); code != 0 || !strings.Contains(out.String(), file) {
		t.Fatalf("KNOCKKNOCKIE_CONFIG: %d %s", code, out.String())
	}
}

func TestAdminListenerRefusesASecondServer(t *testing.T) {
	c := newCLIEnv(t)
	if _, err := c.rt.admin.listen(context.Background(), c.cfg.socketPath()); err == nil {
		t.Fatal("a live socket was taken over")
	}
	if _, err := c.rt.admin.listen(context.Background(), "/"+strings.Repeat("x", 120)); err == nil {
		t.Fatal("a too long socket path")
	}
}

func TestCLIKeysWebhooksRulesAndSettings(t *testing.T) {
	c := newCLIEnv(t)
	// keys: the first admin key comes from the CLI; the key is on stdout, the notice on stderr
	if code, out, _ := c.run("keys"); code != 0 || !strings.Contains(out, "no keys") {
		t.Fatalf("keys: %d %s", code, out)
	}
	code, out, errb := c.run("keys", "create", "--name", "console", "--scope", "admin")
	key := strings.TrimSpace(out)
	if code != 0 || !strings.HasPrefix(key, "kk_") || !strings.Contains(errb, "only time") {
		t.Fatalf("create: %d %q %q", code, out, errb)
	}
	if code, _, _ := c.run("keys", "create", "--name", "x", "--scope", "root"); code != 1 {
		t.Error("an unknown scope")
	}
	if code, _, _ := c.run("keys", "create", "--name", "both", "--scope", "read,relay"); code != 0 {
		t.Error("comma separated scopes")
	}
	if code, out, _ := c.run("keys"); code != 0 || !strings.Contains(out, "console") || !strings.Contains(out, "read,relay") || strings.Contains(out, key) {
		t.Fatalf("list: %d %s", code, out)
	}
	if code, _, _ := c.run("keys", "create", "--scope", "read"); code != 2 {
		t.Error("a key needs a name")
	}
	if c.keyCall(key, "GET", "/api/v1/keys", nil, nil) != 200 {
		t.Error("the key made by the CLI works")
	}
	id := strings.Split(strings.TrimPrefix(key, "kk_"), "_")[0]
	if code, _, e := c.run("keys", "remove", id); code != 0 {
		t.Fatalf("remove: %s", e)
	}
	if code, _, _ := c.run("keys", "remove", id); code != 1 {
		t.Error("removing twice")
	}

	// webhooks
	sink := newHookSink(t, nil)
	code, out, errb = c.run("webhooks", "add", "--url", sink.srv.URL+"/in", "--event", "request.created")
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(out), "whsec_") || !strings.Contains(errb, "added") || strings.Contains(errb, "whsec_") {
		t.Fatalf("add: the secret alone on stdout, the notice on stderr: %d %q %q", code, out, errb)
	}
	secretFile := writeFile(t, c.dir, "hook-secret", "my-own-secret-0123456789\n")
	if code, out, errb := c.run("webhooks", "add", "--url", sink.srv.URL+"/two", "--event", "session.ended", "--secret-file", secretFile); code != 0 || out != "" || !strings.Contains(errb, "added") {
		t.Fatalf("add with a secret file: %d %q %q", code, out, errb)
	}
	if code, _, _ := c.run("webhooks", "add", "--url", sink.srv.URL+"/three", "--secret", "x"); code != 2 {
		t.Error("the secret must not be accepted on the command line")
	}
	if code, out, _ := c.run("webhooks", "add", "--url", "https://169.254.169.254/x"); code != 1 {
		t.Errorf("metadata url: %d %s", code, out)
	}
	code, out, _ = c.run("webhooks")
	if code != 0 || !strings.Contains(out, sink.srv.URL) || strings.Contains(out, "whsec_") {
		t.Fatalf("list: %d %s", code, out)
	}
	hid := e0(c.rt.st.listHooks()).ID
	if code, out, _ := c.run("webhooks", "test", hid); code != 0 || !strings.Contains(out, "accepted") {
		t.Fatalf("test: %d %s", code, out)
	}
	if code, _, _ := c.run("webhooks", "remove", hid); code != 0 {
		t.Error("remove")
	}

	// rules and the tester
	c.setDoc(func(d *settingsDoc) {
		d.Rules = []rule{{ID: "home", Match: []string{"*"}, From: []string{"203.0.113.0/24"}, Action: "allow"}, {ID: "adm", Match: []string{"stats.example.com/admin"}, Action: "block"}}
		d.Apps = []app{{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}}}
	})
	if code, out, _ := c.run("rules"); code != 0 || !strings.Contains(out, "home") || !strings.Contains(out, "block") || !strings.Contains(out, "app grafana") {
		t.Fatalf("rules: %d %s", code, out)
	}
	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/admin/x", "--ip", "198.51.100.1")
	if code != 0 || !strings.HasPrefix(out, "block (rule adm)") {
		t.Fatalf("rules test: %d %s", code, out)
	}
	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/a%2fb", "--ip", "203.0.113.5")
	if code != 0 || !strings.HasPrefix(out, "allow (rule home)") || !strings.Contains(out, "ambiguous") {
		t.Fatalf("an ambiguous path from home: the host-wide home rule covers every path: %d %s", code, out)
	}
	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/admin%2fx", "--ip", "198.51.100.1")
	if code != 0 || strings.HasPrefix(out, "allow") {
		t.Fatalf("an ambiguous path from elsewhere: %d %s", code, out)
	}

	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/café", "--ip", "198.51.100.1")
	if code != 0 || !strings.Contains(out, "as typed (raw): ") || !strings.Contains(out, "as a browser sends it (/caf%C3%A9): ") || !strings.Contains(out, "ambiguous") {
		t.Fatalf("both readings: %d %s", code, out)
	}
	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/grafana/../x", "--ip", "198.51.100.1")
	if code != 0 || !strings.Contains(out, "uncertain") {
		t.Fatalf("uncertain: %d %s", code, out)
	}
	code, out, _ = c.run("rules", "test", "--url", "https://stats.example.com/a%2fb", "--ip", "203.0.113.5")
	if code != 0 || !strings.Contains(out, "without a path part") {
		t.Fatalf("host-wide: %d %s", code, out)
	}

	// settings get / put round trip, and an invalid document is refused with the reasons
	code, doc, _ := c.run("settings", "get")
	if code != 0 || !strings.Contains(doc, `"rules"`) {
		t.Fatalf("get: %d %s", code, doc)
	}
	file := writeFile(t, c.dir, "s.json", strings.Replace(doc, `"defaultAction": "challenge"`, `"defaultAction": "block"`, 1))
	if code, _, e := c.run("settings", "put", file); code != 0 {
		t.Fatalf("put: %s", e)
	}
	if c.rt.st.eff().DefaultAction != "block" {
		t.Error("the document was not applied")
	}
	bad := writeFile(t, c.dir, "bad.json", strings.Replace(doc, `"blockStatus": 403`, `"blockStatus": 200`, 1))
	if code, _, e := c.run("settings", "put", bad); code != 1 || !strings.Contains(e, "blockStatus") {
		t.Errorf("invalid put: %d %s", code, e)
	}
	notDoc := writeFile(t, c.dir, "n.json", `{"nope":1}`)
	if code, _, _ := c.run("settings", "put", notDoc); code != 1 {
		t.Error("an unknown field")
	}
}

func e0(l []hookRec) hookRec { return l[0] }

func TestCLIHealthIsNonZeroWhenDegradedUnlessAllowed(t *testing.T) {
	c := newCLIEnv(t)
	if code, out, _ := c.run("health"); code != 0 || strings.Contains(out, "degraded") {
		t.Fatalf("healthy: %d %s", code, out)
	}
	c.rt.st.mu.Lock()
	c.rt.st.degraded = append(c.rt.st.degraded, "keys.json was damaged and set aside")
	c.rt.st.mu.Unlock()
	if code, out, _ := c.run("health"); code != 1 || !strings.Contains(out, "degraded: keys.json") {
		t.Errorf("degraded: %d %s", code, out)
	}
	if code, out, _ := c.run("health", "--allow-degraded"); code != 0 || !strings.Contains(out, "degraded: keys.json") {
		t.Errorf("tolerated: %d %s", code, out)
	}
}

func TestCLIExplicitMissingConfigRefused(t *testing.T) {
	c := newCLIEnv(t)
	missing := filepath.Join(c.dir, "nope.json")
	for _, vars := range []map[string]string{c.vars, func() map[string]string {
		m := map[string]string{}
		for k, v := range c.vars {
			m[k] = v
		}
		m["KNOCKKNOCKIE_CONFIG"] = missing
		return m
	}()} {
		args := []string{"sessions", "end", "--all"}
		if len(vars) == len(c.vars) {
			args = append(args, "--config", missing)
		}
		var out, errb strings.Builder
		code := runCLI(args, envOf(vars), &out, &errb, false)
		if code == 0 || !strings.Contains(errb.String(), "nope.json") || strings.Contains(errb.String(), "cannot reach") {
			t.Fatalf("explicit missing config: %d %q", code, errb.String())
		}
	}
	// no file named: defaults (here the test instance's environment) still work
	if code, _, e := c.run("sessions"); code != 0 {
		t.Fatalf("default config: %d %s", code, e)
	}
}
