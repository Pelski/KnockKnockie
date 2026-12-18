package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// adminKey makes an admin key and calls /api/v1 with it, on the app API listener (api_admin is on in the tests).
func (e *env) adminCall(token, method, path string, in, out any) int {
	e.t.Helper()
	return e.keyCall(token, method, path, in, out)
}

func TestViewsCarryTheMoreData(t *testing.T) {
	e := newEnv(t)
	e.setDoc(func(d *settingsDoc) {
		d.Rules = []rule{{ID: "r-block", Match: []string{testHost + "/private"}, Action: actionBlock}}
	})
	b := e.browser("198.51.100.30")
	b.admit(3600)
	// the session lets requests through: it counts them and remembers the last one
	for _, uri := range []string{"/a", "/b/c?x=1"} {
		if r := b.send("GET", uri, nil); r.Code != 200 {
			t.Fatalf("%s: %d", uri, r.Code)
		}
	}
	b.nav("/private/x") // blocked

	var st map[string]any
	if code := e.call("GET", "/v1/state", nil, &st); code != 200 {
		t.Fatalf("state: %d", code)
	}
	sess := st["sessions"].([]any)[0].(map[string]any)
	if sess["lastHost"] != testHost || sess["lastPath"] != "/b/c" || sess["requests"].(float64) < 2 {
		t.Errorf("session: %v", sess)
	}
	if sess["approvedBy"] != "iPhone" {
		t.Errorf("approvedBy is the NAME of the approving device: %v", sess["approvedBy"])
	}
	g := sess["grants"].([]any)[0].(map[string]any)
	if g["approvedByName"] != "iPhone" || g["approvedBy"] != e.device.KeyID {
		t.Errorf("grant: %v", g)
	}

	byOutcome := map[string]map[string]any{}
	for _, x := range st["entries"].([]any) {
		en := x.(map[string]any)
		byOutcome[en["outcome"].(string)] = en
	}
	li := byOutcome["let_in"]
	if li == nil || li["kind"] != "approved" || li["decidedBy"] != "iPhone" || li["ttlSeconds"].(float64) != 3600 || li["scope"] != "app" || li["requestId"] != li["id"] || li["decidedAt"] == nil {
		t.Errorf("let_in entry: %v", li)
	}
	if byOutcome["blocked"] == nil || byOutcome["blocked"]["kind"] != "other" || byOutcome["blocked"]["decidedBy"] != nil {
		t.Errorf("blocked entry: %v", byOutcome["blocked"])
	}
	if byOutcome["refused"] == nil {
		t.Errorf("a landing page that was shown is a refusal: %v", byOutcome)
	}
	// the same data, from the integration API
	_, tok := e.newKey("watch", scopeRead)
	var ks map[string]any
	if code := e.keyCall(tok, "GET", "/api/v1/state", nil, &ks); code != 200 || ks["sessions"].([]any)[0].(map[string]any)["lastPath"] != "/b/c" {
		t.Errorf("api state: %d %v", code, ks)
	}
}

func TestPendingKnocksSayHowOftenAndWhetherLetInBefore(t *testing.T) {
	e := newEnv(t)
	known := e.browser("198.51.100.31")
	known.admit(3600)
	again := e.browser("198.51.100.31")
	again.knock("/")
	stranger := e.browser("198.51.100.32")
	stranger.knock("/")

	var st struct {
		Pending []struct {
			IP                  string `json:"ip"`
			AttemptsFromAddress *int   `json:"attemptsFromAddress"`
			LetInBefore         *bool  `json:"letInBefore"`
		} `json:"pending"`
	}
	if code := e.call("GET", "/v1/state", nil, &st); code != 200 || len(st.Pending) != 2 {
		t.Fatalf("state: %d %+v", code, st)
	}
	for _, p := range st.Pending {
		if p.AttemptsFromAddress == nil || p.LetInBefore == nil {
			t.Fatalf("a pending knock carries both: %+v", p)
		}
		switch p.IP {
		case "198.51.100.31":
			if *p.AttemptsFromAddress != 2 || !*p.LetInBefore {
				t.Errorf("known address: %d %v", *p.AttemptsFromAddress, *p.LetInBefore)
			}
		case "198.51.100.32":
			if *p.AttemptsFromAddress != 1 || *p.LetInBefore {
				t.Errorf("stranger: %d %v", *p.AttemptsFromAddress, *p.LetInBefore)
			}
		}
	}
	// a day later the knocks no longer count as "lately"
	e.clk.Advance(25 * time.Hour)
	stranger2 := e.browser("198.51.100.32")
	stranger2.knock("/")
	e.call("GET", "/v1/state", nil, &st)
	for _, p := range st.Pending {
		if p.IP == "198.51.100.32" && *p.AttemptsFromAddress != 1 {
			t.Errorf("only the last 24 hours count, got %d", *p.AttemptsFromAddress)
		}
	}
}

func TestNetworkOf(t *testing.T) {
	for in, want := range map[string]string{
		"198.51.100.7":            "198.51.100.7/32",
		"2001:db8:1:2:3:4:5:6":    "2001:db8:1:2::/64",
		"2001:db8:ffff:ffff::abc": "2001:db8:ffff:ffff::/64",
		"not an address":          "",
	} {
		if got := networkOf(in); got != want {
			t.Errorf("networkOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestConsoleSessionTellsTheAddressAndNetwork(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": tok}})
	var out map[string]any
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out["address"] != "198.51.100.50" || out["network"] != "198.51.100.50/32" {
		t.Errorf("v4: %v", out)
	}
	rec = e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": tok}, headers: map[string]string{"X-Forwarded-For": "2001:db8:7:8:1:2:3:4"}})
	json.Unmarshal(rec.Body.Bytes(), &out)
	if out["network"] != "2001:db8:7:8::/64" {
		t.Errorf("v6: %v", out)
	}
}

// ---- first run ----

func firstRunEnv(t *testing.T, mod ...func(*config)) *env {
	t.Helper()
	all := append([]func(*config){func(c *config) { c.ConsoleURL = "https://console.example.com" }}, mod...)
	return newEnv(t, all...)
}

func (e *env) setupPost(token string, o uiOpts) *httptest.ResponseRecorder {
	e.t.Helper()
	o.body = map[string]string{"token": token}
	return e.uiDo("POST", "/ui/setup", o)
}

func TestSetupTokenMakesTheFirstAdminKeyOnce(t *testing.T) {
	e := firstRunEnv(t)
	token, ok := e.rt.setup.issue()
	if !ok || len(token) < 43 {
		t.Fatalf("a token of 256 bits is expected: %q %v", token, ok)
	}
	if bad := e.setupPost("not-the-token", uiOpts{https: true}); bad.Code != 403 || !strings.Contains(bad.Body.String(), "setup_unavailable") {
		t.Fatalf("wrong token: %d %s", bad.Code, bad.Body.String())
	}
	rec := e.setupPost(token, uiOpts{https: true})
	if rec.Code != 200 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Key    string   `json:"key"`
		CSRF   string   `json:"csrf"`
		Scopes []string `json:"scopes"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if k, found := e.rt.st.authKey(out.Key); !found || !k.hasExact(scopeAdmin) || out.CSRF == "" {
		t.Fatalf("the key must be a working admin key: %+v", out)
	}
	if len(rec.Result().Cookies()) == 0 {
		t.Error("setup signs in")
	}
	if again := e.setupPost(token, uiOpts{https: true}); again.Code != 403 {
		t.Errorf("a token is good once: %d", again.Code)
	}
	// the key is shown once: nothing the server stores or lists reveals it
	for _, k := range e.rt.st.listKeys() {
		b, _ := json.Marshal(k)
		// kk_<id>_<secret>: the secret is base64url and may itself contain "_", so split only twice
		if strings.Contains(string(b), out.Key) || strings.Contains(string(b), strings.SplitN(out.Key, "_", 3)[2]) {
			t.Errorf("key listing leaks the secret: %s", b)
		}
	}
}

func TestSetupTokenIsRefusedOnceAnAdminKeyExists(t *testing.T) {
	e := firstRunEnv(t)
	token, _ := e.rt.setup.issue()
	e.newKey("cli", scopeAdmin)
	if e.rt.setup.open() {
		t.Error("the window closes when an admin key exists")
	}
	if rec := e.setupPost(token, uiOpts{https: true}); rec.Code != 403 {
		t.Errorf("an admin key exists: %d", rec.Code)
	}
	if _, ok := e.rt.setup.issue(); ok {
		t.Error("no new token once an admin key exists")
	}
	var buf bytes.Buffer
	e.rt.setup.announce(&buf)
	if buf.Len() != 0 {
		t.Errorf("nothing is announced when there is an admin key: %q", buf.String())
	}
	// a read-only key does not count
	e2 := firstRunEnv(t)
	e2.newKey("reader", scopeRead)
	if _, ok := e2.rt.setup.issue(); !ok {
		t.Error("a key without admin does not close the window")
	}
}

func TestSetupTokenExpiresAfterThirtyMinutes(t *testing.T) {
	e := firstRunEnv(t)
	token, _ := e.rt.setup.issue()
	e.clk.Advance(29 * time.Minute)
	if !e.rt.setup.open() {
		t.Fatal("still open at 29 minutes")
	}
	e.clk.Advance(2 * time.Minute)
	if e.rt.setup.open() {
		t.Error("closed after 30 minutes")
	}
	if rec := e.setupPost(token, uiOpts{https: true}); rec.Code != 403 {
		t.Errorf("expired: %d", rec.Code)
	}
}

func TestSetupIsRateLimitedAndNeedsHTTPSAndTheConsoleListener(t *testing.T) {
	e := firstRunEnv(t)
	token, _ := e.rt.setup.issue()
	var last int
	for i := 0; i < 50 && last != 429; i++ {
		last = e.setupPost("guess", uiOpts{https: true}).Code
	}
	if last != 429 {
		t.Error("guessing is rate limited like sign-in")
	}
	if rec := e.setupPost(token, uiOpts{https: true}); rec.Code != 200 {
		t.Errorf("a valid token is never refused: %d", rec.Code)
	}
	// plain http from a proxy is refused (the key would cross the wire in clear)
	e2 := firstRunEnv(t)
	t2, _ := e2.rt.setup.issue()
	if rec := e2.uiDo("POST", "/ui/setup", uiOpts{body: map[string]string{"token": t2}, headers: map[string]string{"X-Forwarded-For": "198.51.100.9"}}); rec.Code != 403 {
		t.Errorf("plain http through a proxy: %d", rec.Code)
	}
	// the app API listener does not have the route at all
	req := httptest.NewRequest("POST", "/ui/setup", strings.NewReader(`{"token":"`+t2+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.9:1"
	rec := httptest.NewRecorder()
	e2.rt.api.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Errorf("api listener: %d", rec.Code)
	}
	if !e2.rt.setup.open() {
		t.Error("none of that used the token up")
	}
}

func TestSetupLinkIsAnnouncedOnceWithoutTheCommandLine(t *testing.T) {
	e := firstRunEnv(t)
	var buf bytes.Buffer
	e.rt.setup.announce(&buf)
	out := buf.String()
	m := strings.Index(out, "https://console.example.com/setup#")
	if m < 0 || !strings.Contains(out, "30 minutes") || !strings.Contains(out, "keys create") {
		t.Fatalf("stderr line: %q", out)
	}
	token := strings.Fields(out[m:])[0]
	token = token[strings.Index(token, "#")+1:]
	if !strings.Contains(e.logbuf.String(), "setup_link_issued") || strings.Contains(e.logbuf.String(), token) || strings.Contains(e.logbuf.String(), "/setup#") {
		t.Errorf("the log says a link was issued and never carries it: %s", e.logbuf.String())
	}
	if !e.rt.setup.take(token) {
		t.Error("the announced token works")
	}
	// the console host is unknown: the path alone
	e2 := newEnv(t)
	buf.Reset()
	e2.rt.setup.announce(&buf)
	if !strings.Contains(buf.String(), "  /setup#") {
		t.Errorf("path alone: %q", buf.String())
	}
}

func TestGateLetsOnlyTheSetupPageThroughWhileTheWindowIsOpen(t *testing.T) {
	e := firstRunEnv(t)
	token, _ := e.rt.setup.issue()
	b := e.browser("198.51.100.40")
	b.host = "console.example.com"
	for _, c := range []struct {
		method, uri string
		want        int
	}{
		{"GET", "/setup", 200}, {"GET", "/ui/app.js", 200}, {"GET", "/ui/app.css", 200}, {"GET", "/ui/mark.svg", 200}, {"GET", "/ui/favicon-dark.svg", 200}, {"GET", "/ui/logo.png", 403}, {"GET", "/ui/session", 200},
		{"POST", "/ui/setup", 200},
		{"GET", "/", 403}, {"GET", "/guide", 403}, {"GET", "/rules", 403}, {"GET", "/overview", 403}, {"GET", "/guide/signin", 403}, {"GET", "/api/v1/state", 403}, {"POST", "/ui/login", 403}, {"GET", "/setup/", 403}, {"GET", "/setup?x=1", 200}, {"GET", "/setup/x", 403},
		{"GET", "/ui/%61pp.js", 403}, {"GET", "//setup", 403}, {"POST", "/setup", 403}, {"GET", "/ui/setup", 403}, {"PUT", "/ui/setup", 403},
	} {
		if got := b.send(c.method, c.uri, nil); got.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.uri, got.Code, c.want)
		}
	}
	other := e.browser("198.51.100.40")
	if got := other.send("GET", "/setup", nil); got.Code != 403 {
		t.Errorf("another host: %d", got.Code)
	}
	// the window closes with the token's use
	if rec := e.setupPost(token, uiOpts{https: true}); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if got := b.send("GET", "/setup", nil); got.Code != 403 {
		t.Errorf("window closed: %d", got.Code)
	}
	// a block rule still wins over the window
	e3 := firstRunEnv(t)
	e3.setDoc(func(d *settingsDoc) {
		d.Rules = []rule{{ID: "r-b", Match: []string{"console.example.com"}, Action: actionBlock}}
	})
	e3.rt.setup.issue()
	b3 := e3.browser("198.51.100.40")
	b3.host = "console.example.com"
	if got := b3.send("GET", "/setup", nil); got.Code == 200 {
		t.Errorf("block beats the setup window: %d", got.Code)
	}
	// and a server without console_url never opens it
	e2 := newEnv(t)
	e2.rt.setup.issue()
	b2 := e2.browser("198.51.100.40")
	b2.host = "console.example.com"
	if got := b2.send("GET", "/setup", nil); got.Code != 403 {
		t.Errorf("no console_url: %d", got.Code)
	}
}

// ---- the setup guide's data ----

func TestStatusShowsWhetherTheProxyAsksTheGate(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	var st map[string]any
	if code := e.adminCall(tok, "GET", "/api/v1/status", nil, &st); code != 200 {
		t.Fatalf("status: %d", code)
	}
	gate := st["gate"].(map[string]any)
	if gate["seenAt"] != nil || gate["secretSet"] != true {
		t.Errorf("before: %v", gate)
	}
	// a request with a wrong secret is not "the proxy asking"
	req := httptest.NewRequest("GET", "/verify", nil)
	req.Header.Set(secretHdr, "wrong")
	req.Header.Set("X-Forwarded-Host", testHost)
	e.rt.gate.ServeHTTP(httptest.NewRecorder(), req)
	e.adminCall(tok, "GET", "/api/v1/status", nil, &st)
	if st["gate"].(map[string]any)["seenAt"] != nil {
		t.Error("the wrong secret must not count")
	}
	e.browser("198.51.100.41").nav("/")
	e.adminCall(tok, "GET", "/api/v1/status", nil, &st)
	gate = st["gate"].(map[string]any)
	if gate["seenAt"] == nil || gate["host"] != testHost || gate["calls"].(float64) != 1 {
		t.Errorf("after: %v", gate)
	}
	dv := st["devices"].(map[string]any)
	if dv["total"].(float64) != 1 || dv["approvers"].(float64) != 1 {
		t.Errorf("devices: %v", dv)
	}
	// admin only
	_, rtok := e.newKey("reader", scopeRead)
	if code := e.keyCall(rtok, "GET", "/api/v1/status", nil, nil); code != 403 {
		t.Errorf("status needs admin: %d", code)
	}
}

func TestSnippetsCarryTheServersValuesButNeverTheSecret(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	var sn map[string]any
	if code := e.adminCall(tok, "GET", "/api/v1/setup/snippets", nil, &sn); code != 200 {
		t.Fatalf("snippets: %d", code)
	}
	all, _ := json.Marshal(sn)
	if strings.Contains(string(all), testSecret) {
		t.Error("the proxy secret must never be returned")
	}
	for _, k := range []string{"caddy", "traefik", "nginx"} {
		s := sn[k].(string)
		if !strings.Contains(s, "app."+testDomain) || !strings.Contains(s, e.cfg.ReservedPrefix[:1]) || !strings.Contains(s, sn["gate"].(string)) {
			t.Errorf("%s lacks the server's own values:\n%s", k, s)
		}
	}
	if !strings.Contains(sn["caddy"].(string), "{$KK_PROXY_SECRET}") || !strings.Contains(sn["traefik"].(string), `env "KK_PROXY_SECRET"`) {
		t.Error("the secret is read from the environment")
	}
	if !strings.Contains(sn["nginx"].(string), "location "+e.cfg.ReservedPrefix) {
		t.Error("nginx: the reserved prefix of this server")
	}
	if got := gateAddress(":8080"); got != "knockknockie:8080" {
		t.Errorf("wildcard listen: %s", got)
	}
	if got := gateAddress("127.0.0.1:8080"); got != "127.0.0.1:8080" {
		t.Errorf("listen: %s", got)
	}
}

// ---- push credentials in the console ----

func (e *env) push(token, method, path string, in any) (int, map[string]any) {
	e.t.Helper()
	var out map[string]any
	code := e.keyCall(token, method, path, in, &out)
	return code, out
}

func TestPushCredentialsAreSetInTheConsoleAndNeverReturned(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	if code, out := e.push(tok, "GET", "/api/v1/push", nil); code != 200 || out["apns"].(map[string]any)["configured"] != false {
		t.Fatalf("start: %d %v", code, out)
	}
	_, p8 := testP8(t)
	_, sa := testServiceAccount(t, "https://oauth2.googleapis.com/token")
	in := map[string]string{"key": p8, "keyId": "KEY1234567", "teamId": "TEAM123456", "bundleId": "org.example.knockie", "environment": "sandbox"}
	code, out := e.push(tok, "PUT", "/api/v1/push/apns", in)
	if code != 200 {
		t.Fatalf("apns: %d %v", code, out)
	}
	if code, out = e.push(tok, "PUT", "/api/v1/push/fcm", map[string]string{"serviceAccount": sa}); code != 200 {
		t.Fatalf("fcm: %d %v", code, out)
	}
	_, out = e.push(tok, "GET", "/api/v1/push", nil)
	a, f := out["apns"].(map[string]any), out["fcm"].(map[string]any)
	if a["configured"] != true || a["source"] != "console" || a["fixed"] != false || a["keyId"] != "KEY1234567" || a["environment"] != "sandbox" || f["projectId"] != "demo-project" {
		t.Errorf("status: %v", out)
	}
	// nothing secret comes back, from this call or any other
	for _, path := range []string{"/api/v1/push", "/api/v1/meta", "/api/v1/status", "/api/v1/settings"} {
		var raw bytes.Buffer
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.RemoteAddr = "198.51.100.201:1"
		rec := httptest.NewRecorder()
		e.rt.api.ServeHTTP(rec, req)
		raw.Write(rec.Body.Bytes())
		for _, secret := range []string{"PRIVATE KEY", "BEGIN", strings.TrimSpace(strings.Split(p8, "\n")[1]), "private_key"} {
			if strings.Contains(raw.String(), secret) {
				t.Errorf("%s leaks %q", path, secret)
			}
		}
	}
	// stored in the state directory, private, and used by the pusher
	info, err := os.Stat(filepath.Join(e.cfg.StateDir, "push.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("push.json: %v %v", info, err)
	}
	if got := e.rt.pusher.providerNames(); len(got) != 2 {
		t.Errorf("providers: %v", got)
	}
	// it survives a restart
	e.restart()
	if got := e.rt.pusher.providerNames(); len(got) != 2 {
		t.Errorf("after restart: %v", got)
	}
	// replaced and removed
	in["keyId"] = "KEY7654321"
	if code, _ = e.push(tok, "PUT", "/api/v1/push/apns", in); code != 200 {
		t.Fatal(code)
	}
	if _, out = e.push(tok, "GET", "/api/v1/push", nil); out["apns"].(map[string]any)["keyId"] != "KEY7654321" {
		t.Errorf("replace: %v", out)
	}
	if code, _ = e.push(tok, "DELETE", "/api/v1/push/apns", nil); code != 200 {
		t.Fatal(code)
	}
	if code, _ = e.push(tok, "DELETE", "/api/v1/push/fcm", nil); code != 200 {
		t.Fatal(code)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.StateDir, "push.json")); !os.IsNotExist(err) {
		t.Error("with nothing left the file is gone")
	}
	if got := e.rt.pusher.providerNames(); len(got) != 0 {
		t.Errorf("providers after removal: %v", got)
	}
}

func TestPushCredentialsAreValidatedBeforeTheyAreKept(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	_, p8 := testP8(t)
	code, out := e.push(tok, "PUT", "/api/v1/push/apns", map[string]string{"key": "nope", "keyId": "short", "teamId": "", "bundleId": "not a bundle", "environment": "moon"})
	if code != 400 || out["error"] != "invalid" {
		t.Fatalf("%d %v", code, out)
	}
	details, _ := json.Marshal(out["details"])
	for _, f := range []string{"key:", "keyId:", "teamId:", "bundleId:", "environment:"} {
		if !strings.Contains(string(details), f) {
			t.Errorf("no complaint about %s in %s", f, details)
		}
	}
	if code, out = e.push(tok, "PUT", "/api/v1/push/fcm", map[string]string{"serviceAccount": `{"project_id":"x"}`}); code != 400 {
		t.Errorf("fcm: %d %v", code, out)
	}
	if code, _ = e.push(tok, "PUT", "/api/v1/push/apns", map[string]any{"key": p8, "keyId": "KEY1234567", "teamId": "TEAM123456", "bundleId": "org.example.knockie", "surprise": 1}); code != 400 {
		t.Errorf("unknown fields are refused: %d", code)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.StateDir, "push.json")); !os.IsNotExist(err) {
		t.Error("nothing invalid is stored")
	}
	_, rtok := e.newKey("reader", scopeRead)
	if code, _ = e.push(rtok, "PUT", "/api/v1/push/apns", map[string]string{"key": p8}); code != 403 {
		t.Errorf("admin only: %d", code)
	}
}

func TestPushCredentialsFromTheConfigurationWinAndAreFixed(t *testing.T) {
	_, p8 := testP8(t)
	e := newEnv(t, func(c *config) {
		c.APNsKey, c.APNsKeyID, c.APNsTeamID, c.APNsBundleID, c.APNsEnvironment = p8, "KEY1234567", "TEAM123456", "org.example.knockie", "production"
	})
	_, tok := e.newKey("console", scopeAdmin)
	_, out := e.push(tok, "GET", "/api/v1/push", nil)
	a := out["apns"].(map[string]any)
	if a["configured"] != true || a["fixed"] != true || a["source"] != "config" || a["keyId"] != "KEY1234567" {
		t.Errorf("status: %v", a)
	}
	for _, c := range []struct{ method, path string }{{"PUT", "/api/v1/push/apns"}, {"DELETE", "/api/v1/push/apns"}} {
		code, out := e.push(tok, c.method, c.path, map[string]string{"key": p8, "keyId": "KEY1234567", "teamId": "TEAM123456", "bundleId": "org.example.knockie"})
		if code != 422 || out["error"] != "fixed" {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, out)
		}
	}
	// FCM is not set by the configuration, so it can still be set in the console
	_, sa := testServiceAccount(t, "https://oauth2.googleapis.com/token")
	if code, _ := e.push(tok, "PUT", "/api/v1/push/fcm", map[string]string{"serviceAccount": sa}); code != 200 {
		t.Errorf("fcm: %d", code)
	}
}

func TestDamagedPushFileStopsTheStart(t *testing.T) {
	e := newEnv(t)
	e.rt.close()
	if err := os.WriteFile(filepath.Join(e.cfg.StateDir, "push.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now); err == nil || !strings.Contains(err.Error(), "push.json") {
		t.Fatalf("a damaged file must stop the start with a clear error: %v", err)
	}
}

func TestTestNotificationShowsTheProvidersRealAnswer(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	e.register(e.phone, "apns", apnsToken1)
	body := map[string]string{"deviceId": e.device.ID}

	code, out := e.push(tok, "POST", "/api/v1/push/test", body)
	if code != 200 || out["ok"] != true || out["provider"] != "apns" {
		t.Fatalf("%d %v", code, out)
	}
	sent := e.apns.all()
	if len(sent) != 1 || !sent[0].Msg.Test || sent[0].Msg.RequestID != "" || sent[0].Target.Reg.Token != apnsToken1 {
		t.Fatalf("what was sent: %+v", sent)
	}
	e.apns.mu.Lock()
	e.apns.err = errors.New("apns answered 400: BadDeviceToken")
	e.apns.mu.Unlock()
	if code, out = e.push(tok, "POST", "/api/v1/push/test", body); code != 200 || out["ok"] != false || !strings.Contains(out["answer"].(string), "BadDeviceToken") {
		t.Errorf("the provider's own words: %d %v", code, out)
	}
	e.apns.mu.Lock()
	e.apns.err = errDeadToken
	e.apns.mu.Unlock()
	if _, out = e.push(tok, "POST", "/api/v1/push/test", body); out["ok"] != false || !strings.Contains(out["answer"].(string), "no longer valid") {
		t.Errorf("dead token: %v", out)
	}
	if _, found := e.rt.st.pushTargetFor(e.device.ID); found {
		t.Error("a dead registration is forgotten, as for a real knock")
	}
	if code, out = e.push(tok, "POST", "/api/v1/push/test", body); code != 409 || out["error"] != "no_push_registration" {
		t.Errorf("no registration: %d %v", code, out)
	}
	if code, _ = e.push(tok, "POST", "/api/v1/push/test", map[string]string{"deviceId": "nobody"}); code != 409 {
		t.Errorf("unknown device: %d", code)
	}
	// no credentials for the phone's provider: said plainly
	e.register(e.phone, "fcm", fcmToken1)
	e.rt.pusher.setProviders(map[string]provider{})
	if _, out = e.push(tok, "POST", "/api/v1/push/test", body); out["ok"] != false || !strings.Contains(out["answer"].(string), "FCM credentials") {
		t.Errorf("no provider: %v", out)
	}
}

func TestTestNotificationsCarryNothingToApprove(t *testing.T) {
	m := pushMessage{Test: true, Title: "Test", Body: "Hello", RequestID: "must-not-appear", Challenge: "nor-this"}
	b, err := apnsPayload(m)
	if err != nil || strings.Contains(string(b), "knock") || strings.Contains(string(b), "must-not-appear") || strings.Contains(string(b), "nor-this") || strings.Contains(string(b), "category") {
		t.Errorf("apns: %s %v", b, err)
	}
	f := newFCMServers(t)
	now := time.Unix(testStart, 0)
	g, _ := testFCM(t, f, func() time.Time { return now })
	if err := g.send(context.Background(), pushTarget{Reg: pushReg{Provider: "fcm", Token: fcmToken1}}, m); err != nil {
		t.Fatal(err)
	}
	msg := f.sends[0]["message"].(map[string]any)
	if _, has := msg["data"]; has {
		t.Errorf("fcm: a test has no data for the app to act on: %v", msg)
	}
	if n := msg["notification"].(map[string]any); n["title"] != "Test" || n["body"] != "Hello" {
		t.Errorf("fcm notification: %v", n)
	}
	if _, err := http.NewRequest("GET", f.api.URL, nil); err != nil {
		t.Fatal(err)
	}
}

// APNs answers 400 InvalidCollapseId to a collapse id that is present and empty; a test notification has no request to name.
func TestTestNotificationPassesAPNsHeaderChecks(t *testing.T) {
	_, p8 := testP8(t)
	srv := newAPNsServer(t)
	srv.respond = func(_ int, r *http.Request) (int, string) {
		if v, present := r.Header["Apns-Collapse-Id"]; present && (len(v) == 0 || v[0] == "" || len(v[0]) > 64) {
			return 400, `{"reason":"InvalidCollapseId"}`
		}
		return 200, ""
	}
	now := time.Unix(testStart, 0)
	a := testAPNs(t, srv, p8, func() time.Time { return now })
	m := pushMessage{Test: true, DeviceID: "dev-1", Title: "Test notification", Body: "Notifications work.", ExpiresAt: now.Add(time.Minute), CreatedAt: now}
	if err := a.send(context.Background(), pushTarget{DeviceID: "dev-1", Reg: pushReg{Provider: "apns", Token: apnsToken1}}, m); err != nil {
		t.Fatalf("a test notification was refused: %v", err)
	}
}

func TestConsoleServesItsPageAtSetupAndEveryEndpointItCallsExists(t *testing.T) {
	e := newEnv(t)
	rec := e.uiDo("GET", "/setup", uiOpts{https: true})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `<div id="app">`) {
		t.Errorf("/setup: %d", rec.Code)
	}
	if rec := e.uiDo("GET", "/setup/other", uiOpts{https: true}); rec.Code != 404 {
		t.Errorf("only /setup is the page: %d", rec.Code)
	}
	// a typo in the script's paths would only show in a browser: check that every endpoint it names is routed
	js, err := os.ReadFile("ui/app.js")
	if err != nil {
		t.Fatal(err)
	}
	_, tok := e.newKey("console", scopeAdmin)
	seen := map[string]bool{}
	for _, m := range regexp.MustCompile(`'(/(?:api/v1|ui)/[A-Za-z0-9/_-]*)'`).FindAllStringSubmatch(string(js), -1) {
		p := strings.TrimRight(m[1], "/")
		if seen[p] || p == "/ui" || p == "/api/v1" || p == "/api/v1/events" { // the event stream never ends
			continue
		}
		seen[p] = true
		req := httptest.NewRequest("GET", p, nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Host, req.RemoteAddr = "127.0.0.1:8082", "127.0.0.1:40000"
		rec := httptest.NewRecorder()
		e.rt.ui.ServeHTTP(rec, req)
		if rec.Code == 404 {
			t.Errorf("the console script calls %s, which is not routed", p)
		}
	}
	if len(seen) < 15 {
		t.Errorf("found only %d endpoints in the script: the pattern no longer matches how it names them", len(seen))
	}
}

func TestSetupKeepsTheBrowserThroughTheGateForTheConsoleHostOnly(t *testing.T) {
	e := firstRunEnv(t)
	token, _ := e.rt.setup.issue()
	rec := e.setupPost(token, uiOpts{https: true})
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	var out struct{ KeyID string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	var gateCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == e.cfg.SessionCookie {
			gateCookie = c
		}
	}
	if gateCookie == nil || gateCookie.Domain != testDomain || !gateCookie.Secure || !gateCookie.HttpOnly || gateCookie.MaxAge != 3600 {
		t.Fatalf("the gate session cookie: %+v", gateCookie)
	}
	b := e.browser("198.51.100.50")
	b.host = "console.example.com"
	b.cookies[e.cfg.SessionCookie] = gateCookie.Value
	if got := b.send("GET", "/", nil); got.Code != 200 {
		t.Fatalf("the person who set the server up must still reach the console: %d", got.Code)
	}
	b.host = testHost
	if got := b.send("GET", "/", nil); got.Code == 200 {
		t.Error("the setup session lets in the console host and nothing else")
	}
	// it is an ordinary session, recorded as the new key's, and it ends with the key
	sessions := e.rt.st.openSessions()
	if len(sessions) != 1 || sessions[0].Host != "console.example.com" || sessions[0].ApprovedBy == nil || *sessions[0].ApprovedBy != "Console" || sessions[0].Grants[0].ApprovedBy != "key:"+out.KeyID {
		t.Errorf("sessions: %+v", sessions)
	}
	if _, err := e.rt.st.removeKey(out.KeyID); err != nil {
		t.Fatal(err)
	}
	b.host = "console.example.com"
	if got := b.send("GET", "/", nil); got.Code == 200 {
		t.Error("removing the key takes its approvals back")
	}
	// no console_url: no gate session (there is no gate window either)
	e2 := newEnv(t)
	t2, _ := e2.rt.setup.issue()
	rec2 := e2.setupPost(t2, uiOpts{https: true})
	for _, c := range rec2.Result().Cookies() {
		if c.Name == e2.cfg.SessionCookie {
			t.Error("without console_url there is no gate session")
		}
	}
}

// ---- audit round 3 ----

// U1
func TestSetupLinkIsOfferedOnlyOnATrulyFirstStart(t *testing.T) {
	for _, name := range []string{"keys.json", "devices.json", "sessions.json", "settings.json"} {
		dir := t.TempDir()
		if !firstStart(dir) {
			t.Fatal("an empty directory is a first start")
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if firstStart(dir) {
			t.Errorf("%s means the server has run before", name)
		}
	}
	// a restart of a server that has state: no link, no window, only the command-line hint
	e := firstRunEnv(t)
	e.rt.st.mutate(func() { e.rt.st.mark(fDevices, true) })
	e.rt.st.saveIfNeeded()
	e.restart()
	var buf bytes.Buffer
	if _, ok := e.rt.setup.issue(); ok {
		t.Error("not a first start: no token")
	}
	e.rt.setup.announce(&buf)
	if strings.Contains(buf.String(), "/setup#") || !strings.Contains(buf.String(), "keys create") {
		t.Errorf("hint only: %q", buf.String())
	}
	if e.rt.setup.open() || e.rt.setup.take("anything") {
		t.Error("the window never opens")
	}
	b := e.browser("198.51.100.40")
	b.host = "console.example.com"
	if got := b.send("GET", "/setup", nil); got.Code == 200 {
		t.Errorf("the gate passes nothing: %d", got.Code)
	}
	// a server that has an admin key prints nothing at all
	e.newKey("cli", scopeAdmin)
	buf.Reset()
	e.rt.setup.announce(&buf)
	if buf.Len() != 0 {
		t.Errorf("%q", buf.String())
	}
}

func TestSetupLinkOptionTurnsTheLinkOff(t *testing.T) {
	e := firstRunEnv(t, func(c *config) { c.SetupLink = false })
	var buf bytes.Buffer
	e.rt.setup.announce(&buf)
	if strings.Contains(buf.String(), "/setup#") || !strings.Contains(buf.String(), "keys create") || e.rt.setup.open() {
		t.Errorf("off: %q", buf.String())
	}
	if strings.Contains(e.logbuf.String(), "setup_link_issued") {
		t.Error("nothing was issued")
	}
}

// U2
func TestAddressMayBeShared(t *testing.T) {
	v4 := func(a, b, c, d byte) string { return net.IPv4(a, b, c, d).String() }
	for ip, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, v4(172, 18, 0, 1): true, v4(10, 0, 0, 5): true, v4(192, 168, 1, 9): true, v4(100, 64, 0, 1): true,
		v4(100, 127, 255, 1): true, v4(169, 254, 1, 1): true, "fe80::1": true, "fd00::5": true, "0.0.0.0": true,
		"198.51.100.7": false, "203.0.113.9": false, "2001:db8::7": false, v4(100, 128, 0, 1): false,
	} {
		if got := addressMayBeShared(ip, "198.51.100.1:5"); got != want {
			t.Errorf("%s: %v, want %v", ip, got, want)
		}
	}
	if !addressMayBeShared("198.51.100.77", "198.51.100.77:4000") {
		t.Error("the TCP peer itself may be the proxy")
	}
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	login := func(xff string) map[string]any {
		rec := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": tok}, headers: map[string]string{"X-Forwarded-For": xff}})
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if out := login("198.51.100.50"); out["addressShared"] != false {
		t.Errorf("public address: %v", out)
	}
	if out := login(v4(172, 18, 0, 1)); out["addressShared"] != true || out["address"] != v4(172, 18, 0, 1) {
		t.Errorf("container gateway: %v", out)
	}
}

// U3
func TestUploadedServiceAccountMustUseGooglesTokenEndpoint(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	_, evil := testServiceAccount(t, "https://metadata.internal.example:8443/token")
	code, out := e.push(tok, "PUT", "/api/v1/push/fcm", map[string]string{"serviceAccount": evil})
	if code != 400 || !strings.Contains(strings.Join(anyStrings(out["details"]), " "), "token_uri") {
		t.Errorf("%d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.StateDir, "push.json")); !os.IsNotExist(err) {
		t.Error("nothing is stored")
	}
	_, good := testServiceAccount(t, fcmTokenURI)
	if code, out = e.push(tok, "PUT", "/api/v1/push/fcm", map[string]string{"serviceAccount": good}); code != 200 {
		t.Errorf("the real endpoint: %d %v", code, out)
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// U4
func TestMarkedBackgroundReadsDoNotKeepTheConsoleAlive(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	mark := map[string]string{pollHdr: "1"}
	c, _ := e.uiSignIn(admin, true)
	for _, p := range []string{"/api/v1/status", "/api/v1/devices", "/api/v1/settings"} {
		c, _ = e.uiSignIn(admin, true)
		e.clk.t = e.clk.t.Add(10 * time.Minute)
		if rec := e.uiDo("GET", p, uiOpts{https: true, cookie: c, headers: mark}); rec.Code != 200 {
			t.Fatalf("%s: %d", p, rec.Code)
		}
		e.clk.t = e.clk.t.Add(10 * time.Minute)
		if rec := e.uiDo("GET", p, uiOpts{https: true, cookie: c, headers: mark}); rec.Code != 401 {
			t.Errorf("%s: a console left on the setup screen must sign out: %d", p, rec.Code)
		}
	}
	// without the mark, or on another route, or with another method, the call is a person's and keeps it alive
	for _, c2 := range []struct {
		method, path string
		hdr          map[string]string
	}{{"GET", "/api/v1/status", nil}, {"GET", "/api/v1/keys", mark}, {"GET", "/api/v1/meta", mark}} {
		c, _ = e.uiSignIn(admin, true)
		e.clk.t = e.clk.t.Add(10 * time.Minute)
		o := uiOpts{https: true, cookie: c, headers: c2.hdr}
		e.uiDo(c2.method, c2.path, o)
		e.clk.t = e.clk.t.Add(10 * time.Minute)
		if rec := e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: c}); rec.Code != 200 {
			t.Errorf("%s %s keeps the session alive: %d", c2.method, c2.path, rec.Code)
		}
	}
}

// U6
func TestLetInBeforeIgnoresEndedAndRevokedApprovals(t *testing.T) {
	letIn := func(e *env, ip string) bool {
		e.browser(ip).knock("/")
		var st struct {
			Pending []struct {
				IP          string `json:"ip"`
				LetInBefore *bool  `json:"letInBefore"`
			} `json:"pending"`
		}
		e.call("GET", "/v1/state", nil, &st)
		for _, p := range st.Pending {
			if p.IP == ip {
				return *p.LetInBefore
			}
		}
		t.Fatal("no pending knock")
		return false
	}
	// ended by the owner
	e := newEnv(t)
	b := e.browser("198.51.100.61")
	b.admit(3600)
	if !letIn(e, "198.51.100.61") {
		t.Error("a standing approval counts")
	}
	e2 := newEnv(t)
	b2 := e2.browser("198.51.100.62")
	b2.admit(3600)
	e2.rt.st.adminEndAll()
	if letIn(e2, "198.51.100.62") {
		t.Error("an ended session does not count")
	}
	// the approver was removed
	e3 := newEnv(t)
	second := randomSigner(t)
	e3.pair(second, "second", "android", true)
	b3 := e3.browser("198.51.100.63")
	r := b3.knock("/")
	first := e3.phone
	e3.phone = second
	if code, msg := e3.decide(r.ID, "approve", 3600); code != 200 {
		t.Fatal(code, msg)
	}
	e3.phone = first
	b3.nav("/")
	dev, _ := e3.rt.st.deviceByKey(second.id)
	e3.rt.st.removeDevice(dev.ID)
	if letIn(e3, "198.51.100.63") {
		t.Error("an approval whose approver was removed does not count")
	}
	// one that simply ran out still counts: it was let in
	e4 := newEnv(t)
	b4 := e4.browser("198.51.100.64")
	b4.admit(300)
	e4.clk.Advance(10 * time.Minute)
	e4.rt.st.sweep()
	if !letIn(e4, "198.51.100.64") {
		t.Error("an approval that expired by itself was still a visit that was let in")
	}
}

// With many requests on record, each address is still judged by what was let in from it (one pass, not pending x requests).
func TestLetInBeforeWithManyRequestsOnRecord(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 400; i++ {
		e.rt.st.mutate(func() {
			id := fmt.Sprintf("req-%d", i)
			e.rt.st.reqs[id] = &request{ID: id, IP: fmt.Sprintf("2001:db8:%x::1", i+0x100), State: "approved", CreatedAt: e.clk.Now(), ExpiresAt: e.clk.Now().Add(time.Hour)}
		})
	}
	e.browser("2001:db8:105::77").knock("/") // the same /64 as one of them
	e.browser("198.51.100.65").knock("/")
	pending, _, _ := e.rt.st.lists()
	got := map[string]bool{}
	for _, p := range pending {
		got[p.IP] = *p.LetInBefore
	}
	if !got["2001:db8:105::77"] || got["198.51.100.65"] {
		t.Errorf("%v", got)
	}
}

// U7
func TestConsoleURLMustBeInsideTheCookieDomainAndNotTheAPIHost(t *testing.T) {
	load := func(console, public string) []string {
		vars := testEnvVars(t.TempDir())
		vars["KNOCKKNOCKIE_CONSOLE_URL"], vars["KNOCKKNOCKIE_PUBLIC_URL"] = console, public
		_, errs, _ := loadConfig("", func(k string) string { return vars[k] })
		return errs
	}
	if errs := load("https://console.example.com", "https://knock.example.com"); len(errs) != 0 {
		t.Errorf("valid: %v", errs)
	}
	if errs := load("https://console.elsewhere.test", "https://knock.example.com"); len(errs) != 1 || !strings.Contains(errs[0], "cookie_domain") {
		t.Errorf("outside the domain: %v", errs)
	}
	if errs := load("https://knock.example.com", "https://knock.example.com"); len(errs) != 1 || !strings.Contains(errs[0], "same host") {
		t.Errorf("same as the API host: %v", errs)
	}
	if errs := load("https://notexample.com", "https://knock.example.com"); len(errs) != 1 {
		t.Errorf("a look-alike suffix is outside: %v", errs)
	}
}

func TestLastPathNeverHoldsAnythingUnderTheReservedPrefix(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.66")
	b.admit(3600)
	b.send("GET", "/real/page", nil)
	r := b.send("POST", e.cfg.ReservedPrefix+"sometokenvalue0123456789abcdefghijklmnop", nil)
	_ = r
	b.send("GET", e.cfg.ReservedPrefix+"x", nil)
	var st map[string]any
	e.call("GET", "/v1/state", nil, &st)
	sess := st["sessions"].([]any)[0].(map[string]any)
	if sess["lastPath"] != "/real/page" {
		t.Errorf("lastPath: %v", sess["lastPath"])
	}
	raw, _ := json.Marshal(st)
	if strings.Contains(string(raw), "sometokenvalue") {
		t.Error("a press token leaked into the state")
	}
	e.rt.st.saveIfNeeded()
	b2, _ := os.ReadFile(filepath.Join(e.cfg.StateDir, "sessions.json"))
	if strings.Contains(string(b2), "sometokenvalue") {
		t.Error("a press token reached sessions.json")
	}
}
