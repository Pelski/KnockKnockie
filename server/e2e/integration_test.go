//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var keyRe = regexp.MustCompile(`kk_[0-9a-f]{12}_[A-Za-z0-9_-]{43}`)

// newKey makes a key with the CLI and returns its token.
func (s *system) newKey(name string, scopes ...string) string {
	s.t.Helper()
	args := []string{"keys", "create", "--name", name}
	for _, sc := range scopes {
		args = append(args, "--scope", sc)
	}
	out, err := s.cli(args...)
	if err != nil {
		s.t.Fatalf("keys create: %v\n%s", err, out)
	}
	k := keyRe.FindString(out)
	if k == "" {
		s.t.Fatalf("no key in:\n%s", out)
	}
	return k
}

// bearer calls the integration API with a key, where the API is published (the proxy or the listener).
func (s *system) bearer(token, method, path string, in any) (int, map[string]any) {
	s.t.Helper()
	u, host := s.apiURL(path)
	var rd io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, u, rd)
	if host != "" {
		req.Host = host
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res := do(s.t, s.apiClient, req)
	var out map[string]any
	json.Unmarshal([]byte(res.Body), &out)
	return res.Code, out
}

func keyID(token string) string { return strings.Split(strings.TrimPrefix(token, "kk_"), "_")[0] }

// knock presses for uri as the visitor and returns the pending request (the phone is not asked: a key decides).
func (s *system) knock(v *visitor, uri string) map[string]any {
	s.t.Helper()
	land := v.nav(uri)
	if land.Code != 403 {
		s.t.Fatalf("landing: %d", land.Code)
	}
	if p := v.press(land.Body); p.Code != 303 {
		s.t.Fatalf("press: %d", p.Code)
	}
	return s.pendingFor(v.host)
}

func TestIntegrationAPIAndWebhooks(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")
	admin := s.newKey("e2e-admin", "admin")
	read := s.newKey("e2e-read", "read")
	relay := s.newKey("e2e-relay", "read", "relay")
	approve := s.newKey("e2e-approve", "approve")

	// --- authentication is uniform, scopes are enforced ---
	for name, tok := range map[string]string{"none": "", "garbage": "kk_x", "wrong secret": "kk_" + keyID(read) + "_" + strings.Repeat("A", 43)} {
		if code, out := s.bearer(tok, "GET", "/api/v1/state", nil); code != 401 || str(out, "error") != "unauthorized" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}
	// calls without a token (what any web page can make a browser send) do not lock out the valid keys behind the address
	for i := 0; i < 20; i++ {
		s.bearer("", "GET", "/api/v1/state", nil)
		s.bearer("kk_x", "GET", "/api/v1/state", nil)
	}
	if code, st := s.bearer(read, "GET", "/api/v1/state", nil); code != 200 || st["device"] != nil || len(st["devices"].([]any)) != 1 {
		t.Fatalf("state: %d %v", code, st)
	}
	if code, _ := s.bearer(read, "GET", "/api/v1/settings", nil); code != 403 {
		t.Errorf("a read key reads settings: %d", code)
	}
	if code, _ := s.bearer(admin, "POST", "/api/v1/decisions", map[string]any{"requestId": "00000000-0000-4000-8000-000000000000", "decision": "approve", "ttlSeconds": 60, "scope": "app"}); code != 403 {
		t.Errorf("an admin key decides: %d", code)
	}

	// --- the event stream of the integration API tells a read key when something changes ---
	ev := s.openKeyEvents(read)
	ev.expect(": connected")
	if code, _ := s.bearer(approve, "GET", "/api/v1/events", nil); code != 403 {
		t.Errorf("a key without read opened the stream: %d", code)
	}

	// --- an approve key decides by itself; the webhook tells; the visitor is let in; removing the key takes it back ---
	v := s.visitor()
	req := s.knock(v, "/a")
	ev.expect("event: change")
	ev.close()
	created := s.waitHook("request.created", str(req, "id"))
	verifyHookSignature(t, created)
	if code, out := s.bearer(approve, "POST", "/api/v1/decisions", map[string]any{"requestId": str(req, "id"), "decision": "approve", "ttlSeconds": 600, "scope": "app"}); code != 200 {
		t.Fatalf("approve key: %d %v", code, out)
	} else if rq, _ := out["request"].(map[string]any); str(rq, "decidedBy") != "key:"+keyID(approve) {
		t.Errorf("decidedBy: %v", rq)
	}
	if got := v.nav("/a"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	decided := s.waitHook("request.decided", str(req, "id"))
	verifyHookSignature(t, decided)
	if !strings.Contains(string(decided.body), `"state":"approved"`) || !strings.Contains(string(decided.body), "key:"+keyID(approve)) {
		t.Errorf("request.decided: %s", decided.body)
	}
	s.waitHook("session.created", str(req, "id"))
	v.mustPass("/a")
	if code, _ := s.bearer(admin, "DELETE", "/api/v1/keys/"+keyID(approve), nil); code != 200 {
		t.Fatalf("delete key: %d", code)
	}
	v.mustChallenge("/a") // what the key approved is taken back with it
	if code, _ := s.bearer(approve, "GET", "/api/v1/state", nil); code != 401 {
		t.Errorf("a removed key: %d", code)
	}

	// --- a relay key forwards what the phone signed, and only that ---
	v2 := s.visitor()
	req = s.knock(v2, "/b")
	app, _ := req["app"].(map[string]any)
	sig := func(code string) string {
		return s.phone.sign("kk-decision-v1\n" + strings.Join([]string{str(req, "id"), str(req, "challenge"), "approve", "600", "app", str(app, "id"), str(req, "host"), str(req, "ip"), code}, "\n"))
	}
	body := func(signature string) map[string]any {
		b := map[string]any{"requestId": str(req, "id"), "decision": "approve", "ttlSeconds": 600, "scope": "app", "keyId": s.phone.id}
		if signature != "" {
			b["signature"] = signature
		}
		return b
	}
	if code, out := s.bearer(relay, "POST", "/api/v1/decisions", body("")); code != 403 || str(out, "error") != "signature_required" {
		t.Errorf("relay without a signature: %d %v", code, out)
	}
	// a signature over any code but the real one (which is random and may itself be "00")
	wrongCode := "00"
	if str(req, "code") == wrongCode {
		wrongCode = "01"
	}
	if code, out := s.bearer(relay, "POST", "/api/v1/decisions", body(sig(wrongCode))); code != 403 || str(out, "error") != "bad_signature" {
		t.Errorf("relay of a signature over something else: %d %v", code, out)
	}
	if code, out := s.bearer(relay, "POST", "/api/v1/decisions", body(sig(str(req, "code")))); code != 200 {
		t.Fatalf("relay: %d %v", code, out)
	}
	if got := v2.nav("/b"); got.Code != 303 {
		t.Fatalf("collect: %d", got.Code)
	}
	v2.mustPass("/b")

	// --- settings: the rules from the environment are fixed, the rest changes at runtime ---
	code, cur := s.bearer(admin, "GET", "/api/v1/settings", nil)
	if code != 200 {
		t.Fatalf("settings: %d", code)
	}
	fixed, _ := json.Marshal(cur["fixed"])
	if !strings.Contains(string(fixed), `"rules"`) || !strings.Contains(string(fixed), `"apps"`) || strings.Contains(string(fixed), "page.title") {
		t.Fatalf("fixed: %s", fixed)
	}
	doc, _ := cur["settings"].(map[string]any)
	doc["rules"] = []any{}
	if code, out := s.bearer(admin, "PUT", "/api/v1/settings", map[string]any{"etag": cur["etag"], "settings": doc}); code != 422 || str(out, "error") != "fixed" {
		t.Errorf("changing fixed rules: %d %v", code, out)
	}
	_, cur = s.bearer(admin, "GET", "/api/v1/settings", nil)
	doc, _ = cur["settings"].(map[string]any)
	doc["page"].(map[string]any)["title"] = "E2E gate for {host}"
	if code, out := s.bearer(admin, "PUT", "/api/v1/settings", map[string]any{"etag": "stale", "settings": doc}); code != 412 {
		t.Errorf("stale etag: %d %v", code, out)
	}
	code, out := s.bearer(admin, "PUT", "/api/v1/settings", map[string]any{"etag": cur["etag"], "settings": doc})
	if code != 200 {
		t.Fatalf("put: %d %v", code, out)
	}
	if land := s.visitor().nav("/"); !strings.Contains(land.Body, "<title>E2E gate for app.example.test</title>") {
		t.Errorf("the new title is not live:\n%s", land.Body)
	}
	doc["page"].(map[string]any)["accent"] = "red"
	if code, out := s.bearer(admin, "PUT", "/api/v1/settings", map[string]any{"etag": out["etag"], "settings": doc}); code != 400 || str(out, "error") != "invalid" || !strings.Contains(string(mustJSON(out["details"])), "page.accent") {
		t.Errorf("invalid: %d %v", code, out)
	}

	// --- the policy tester answers like the gate ---
	for url, want := range map[string]string{"https://app.example.test/public/x": "allow", "https://app.example.test/private": "block", "https://app.example.test/x": "challenge",
		"https://app.example.test/public/%2e%2e/private": "block", "https://open.example.test/": "allow"} {
		if code, out := s.bearer(admin, "POST", "/api/v1/policy/test", map[string]any{"url": url, "ip": "198.51.100.7"}); code != 200 || str(out, "action") != want {
			t.Errorf("tester %s: %d %v, want %s", url, code, out, want)
		}
	}

	// --- webhooks through the API: test delivery, the signature, no secret in the answers ---
	code, list := s.bearer(admin, "GET", "/api/v1/webhooks", nil)
	whs, _ := list["webhooks"].([]any)
	if code != 200 || len(whs) != 1 || strings.Contains(string(mustJSON(list)), hookSecret) {
		t.Fatalf("webhooks: %d %v", code, list)
	}
	id := str(whs[0].(map[string]any), "id")
	if code, d := s.bearer(admin, "POST", "/api/v1/webhooks/"+id+"/test", nil); code != 200 || d["ok"] != true {
		t.Fatalf("webhook test: %d %v", code, d)
	}
	testCall := s.waitHook("webhook.test", id)
	verifyHookSignature(t, testCall)
	if code, _ := s.bearer(admin, "POST", "/api/v1/webhooks", map[string]any{"url": "https://169.254.169.254/latest", "events": []string{"request.created"}}); code != 400 {
		t.Errorf("a metadata address as a webhook: %d", code)
	}

	// --- keys: listed without secrets ---
	if code, out := s.bearer(admin, "GET", "/api/v1/keys", nil); code != 200 || strings.Contains(string(mustJSON(out)), "secret") {
		t.Errorf("keys: %d %v", code, out)
	}

	// --- no key or secret in the log ---
	logs := s.out.String()
	for _, k := range []string{admin, read, relay, approve} {
		if strings.Contains(logs, k) || strings.Contains(logs, k[len(k)-43:]) {
			t.Errorf("a key is in the log")
		}
	}
	if strings.Contains(logs, hookSecret) {
		t.Errorf("the webhook secret is in the log")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// All settings at runtime: nothing in the environment, everything through the CLI, and it survives a restart.
func TestRuntimeSettingsThroughTheCLI(t *testing.T) {
	s := newSystemWith(t, false)
	s.start()
	v := s.visitor()
	v.mustChallenge("/public/x") // no rules yet: the default action challenges
	out, err := s.cli("settings", "get")
	if err != nil {
		t.Fatalf("settings get: %v\n%s", err, out)
	}
	// the CLI merges stderr into out; the document is the JSON object
	doc := map[string]any{}
	if i := strings.Index(out, "{"); i < 0 || json.NewDecoder(strings.NewReader(out[i:])).Decode(&doc) != nil {
		t.Fatalf("not a document:\n%s", out)
	}
	doc["rules"] = []any{
		map[string]any{"id": "public", "match": []string{"app.example.test/public"}, "action": "allow"},
		map[string]any{"id": "secret", "match": []string{"app.example.test/secret"}, "action": "block"},
	}
	doc["apps"] = []any{map[string]any{"id": "wiki", "name": "Wiki", "match": []string{wikiHost}}}
	file := filepath.Join(s.dir, "..", filepath.Base(s.dir)+"-settings.json")
	os.WriteFile(file, mustJSON(doc), 0o600)
	t.Cleanup(func() { os.Remove(file) })
	if out, err := s.cli("settings", "put", file); err != nil {
		t.Fatalf("settings put: %v\n%s", err, out)
	}
	v.mustPass("/public/x")
	v.mustBlock("/secret")
	if out, err := s.cli("rules", "test", "--url", "https://app.example.test/secret/x", "--ip", "198.51.100.7"); err != nil || !strings.HasPrefix(out, "block (rule secret)") {
		t.Fatalf("rules test: %v\n%s", err, out)
	}
	if out, err := s.cli("rules"); err != nil || !strings.Contains(out, "public") || !strings.Contains(out, "app wiki (Wiki)") {
		t.Fatalf("rules: %v\n%s", err, out)
	}
	// an invalid document is refused and changes nothing
	doc["defaultAction"] = "maybe"
	os.WriteFile(file, mustJSON(doc), 0o600)
	if out, err := s.cli("settings", "put", file); err == nil || !strings.Contains(out, "defaultAction") {
		t.Fatalf("an invalid document was accepted: %v\n%s", err, out)
	}
	v.mustBlock("/secret")
	// restart: the settings are in the state directory
	s.stop()
	s.start()
	v.mustPass("/public/x")
	v.mustBlock("/secret")
	// a wiki approval is named by the app, not the host
	v2 := s.visitor()
	v2.host = wikiHost
	s.pair(s.phone, "ios")
	req := s.admit(v2, "/", "app")
	if app, _ := req["app"].(map[string]any); str(app, "id") != "wiki" || str(app, "name") != "Wiki" {
		t.Errorf("app: %v", req["app"])
	}
}
