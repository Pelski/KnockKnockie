package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// keyCall calls the integration API as a bearer key.
func (e *env) keyCall(token, method, path string, in any, out any) int {
	e.t.Helper()
	return e.keyCallFrom(token, "198.51.100.201", method, path, in, out)
}

func (e *env) keyCallFrom(token, ip, method, path string, in any, out any) int {
	e.t.Helper()
	var rd *bytes.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = ip + ":50000"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	e.rt.api.ServeHTTP(rec, req)
	if out != nil && rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			e.t.Fatalf("answer %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code
}

func (e *env) newKey(name string, scopes ...string) (id, token string) {
	e.t.Helper()
	k, tok, err := e.rt.st.createKey(name, scopes)
	if err != nil {
		e.t.Fatal(err)
	}
	return k.ID, tok
}

func TestBearerAuthenticationIsUniform(t *testing.T) {
	e := newEnv(t)
	id, tok := e.newKey("reader", scopeRead)
	secret := tok[len("kk_"+id+"_"):]
	var out struct{ Error string }
	var first string
	for name, token := range map[string]string{
		"none":          "",
		"garbage":       "hello",
		"wrong secret":  "kk_" + id + "_" + strings.Repeat("A", 43),
		"unknown id":    "kk_" + strings.Repeat("0", 12) + "_" + secret,
		"short":         "kk_" + id,
		"upper id":      "kk_" + strings.ToUpper(id) + "_" + secret,
		"extra segment": tok + "_x",
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/v1/state", nil)
		req.RemoteAddr = "198.51.100." + itoa(10+len(name)) + ":1"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		e.rt.api.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if first == "" {
			first = rec.Body.String()
		} else if rec.Body.String() != first {
			t.Errorf("%s: a different body %q", name, rec.Body.String())
		}
	}
	if c := e.keyCall(tok, "GET", "/api/v1/state", nil, &out); c != 200 {
		t.Fatalf("the right key: %d", c)
	}
	// a removed key is the same 401
	if _, err := e.rt.st.removeKey(id); err != nil {
		t.Fatal(err)
	}
	if c := e.keyCall(tok, "GET", "/api/v1/state", nil, &out); c != 401 || out.Error != "unauthorized" {
		t.Errorf("removed key: %d %s", c, out.Error)
	}
	// basic or a second Authorization header is no bearer
	req := httptest.NewRequest("GET", "/api/v1/state", nil)
	req.RemoteAddr = "198.51.100.230:1"
	req.Header.Add("Authorization", "Basic "+tok)
	rec := httptest.NewRecorder()
	e.rt.api.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Errorf("basic: %d", rec.Code)
	}
}

func TestFailedBearerAttemptsAreLimitedPerAddress(t *testing.T) {
	e := newEnv(t)
	got429 := false
	for i := 0; i < e.cfg.PairAttempts+3; i++ {
		if c := e.keyCallFrom("kk_"+strings.Repeat("0", 12)+"_"+strings.Repeat("A", 43), "198.51.100.77", "GET", "/api/v1/state", nil, nil); c == 429 {
			got429 = true
		}
	}
	if !got429 {
		t.Error("guessing keys from one address must be limited")
	}
	_, tok := e.newKey("k", scopeRead)
	if c := e.keyCallFrom(tok, "198.51.100.78", "GET", "/api/v1/state", nil, nil); c != 200 {
		t.Errorf("another address is not affected: %d", c)
	}
}

func TestScopesAreEnforced(t *testing.T) {
	e := newEnv(t)
	_, read := e.newKey("read", scopeRead)
	_, relay := e.newKey("relay", scopeRelay)
	_, approve := e.newKey("approve", scopeApprove)
	_, admin := e.newKey("admin", scopeAdmin)
	for _, tc := range []struct {
		name, token, method, path string
		body                      any
		want                      int
	}{
		{"read state", read, "GET", "/api/v1/state", nil, 200},
		{"admin reads state (includes read)", admin, "GET", "/api/v1/state", nil, 200},
		{"relay cannot read", relay, "GET", "/api/v1/state", nil, 403},
		{"approve cannot read", approve, "GET", "/api/v1/state", nil, 403},
		{"read cannot read settings", read, "GET", "/api/v1/settings", nil, 403},
		{"relay cannot admin", relay, "GET", "/api/v1/keys", nil, 403},
		{"admin lists keys", admin, "GET", "/api/v1/keys", nil, 200},
		{"admin cannot decide", admin, "POST", "/api/v1/decisions", map[string]any{"requestId": "00000000-0000-4000-8000-000000000000", "decision": "approve", "ttlSeconds": 60, "scope": "app"}, 403},
		{"read cannot decide", read, "POST", "/api/v1/decisions", map[string]any{"requestId": "00000000-0000-4000-8000-000000000000", "decision": "approve", "ttlSeconds": 60, "scope": "app"}, 403},
		{"read cannot end", read, "POST", "/api/v1/endings", map[string]any{"all": true}, 403},
		{"admin cannot end", admin, "POST", "/api/v1/endings", map[string]any{"all": true}, 403},
		{"read cannot add webhooks", read, "POST", "/api/v1/webhooks", map[string]any{"url": "https://x.example.com/h", "events": []string{"request.created"}}, 403},
		{"unknown path", admin, "GET", "/api/v1/nothing", nil, 404},
		{"wrong method", read, "DELETE", "/api/v1/state", nil, 405},
	} {
		if got := e.keyCall(tc.token, tc.method, tc.path, tc.body, nil); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestReadKeySeesStateWithoutSecrets(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("reader", scopeRead)
	e.browser("198.51.100.7").knock("/")
	var raw map[string]json.RawMessage
	if c := e.keyCall(tok, "GET", "/api/v1/state", nil, &raw); c != 200 {
		t.Fatal(c)
	}
	if _, has := raw["device"]; has {
		t.Error("an integration key has no device")
	}
	var v keyStateView
	b, _ := json.Marshal(raw)
	json.Unmarshal(b, &v)
	if len(v.Pending) != 1 || v.Pending[0].App.ID != testHost || len(v.Devices) != 1 || v.Devices[0].KeyID != e.phone.id || !v.Devices[0].Approve {
		t.Fatalf("state: %+v", v)
	}
	if strings.Contains(string(b), e.phone.pub) || strings.Contains(string(b), "publicKey") {
		t.Error("device public keys are not in the state")
	}
}

func TestRelayKeyForwardsOnlyWhatADeviceSigned(t *testing.T) {
	e := newEnv(t)
	_, relay := e.newKey("relay", scopeRelay)
	r := e.browser("198.51.100.7").knock("/")
	body := func(sig string) map[string]any {
		return map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app", "keyId": e.phone.id, "signature": sig}
	}
	good := e.phone.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, ""))
	var out errBody
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, &out); c != 403 || out.Error != "signature_required" {
		t.Errorf("no keyId, no signature: %d %s", c, out.Error)
	}
	nosig := body("")
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", nosig, &out); c != 403 || out.Error != "signature_required" {
		t.Errorf("no signature: %d %s", c, out.Error)
	}
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", body(strings.Repeat("A", 86)), &out); c != 403 || out.Error != "bad_signature" {
		t.Errorf("forged: %d %s", c, out.Error)
	}
	other := randomSigner(t)
	obody := body(other.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, "")))
	obody["keyId"] = other.id
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", obody, &out); c != 403 || out.Error != "not_approver" {
		t.Errorf("unknown device: %d %s", c, out.Error)
	}
	reader := randomSigner(t)
	e.pair(reader, "Reader", "ios", false)
	rbody := body(reader.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, "")))
	rbody["keyId"] = reader.id
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", rbody, &out); c != 403 || out.Error != "not_approver" {
		t.Errorf("non-approving device: %d %s", c, out.Error)
	}
	var ok struct{ Request requestView }
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", body(good), &ok); c != 200 || ok.Request.State != "approved" {
		t.Fatalf("good relay: %d %+v", c, ok)
	}
	if ok.Request.DecidedBy == nil || *ok.Request.DecidedBy != e.phone.id {
		t.Errorf("decided by the device, not the relay: %v", ok.Request.DecidedBy)
	}
	// a replay of the same signature is the same already_decided as for the device itself
	if c := e.keyCall(relay, "POST", "/api/v1/decisions", body(good), &out); c != 409 {
		t.Errorf("replay: %d", c)
	}
}

func TestApproveKeyDecidesAndItsApprovalsAreRevokedWithIt(t *testing.T) {
	e := newEnv(t)
	id, tok := e.newKey("home-automation", scopeApprove, scopeRead)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	var out errBody
	if c := e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app", "signature": "x"}, &out); c != 400 {
		t.Errorf("an approve key sends no signature: %d", c)
	}
	var ok struct{ Request requestView }
	if c := e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, &ok); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	if ok.Request.DecidedBy == nil || *ok.Request.DecidedBy != "key:"+id {
		t.Errorf("decidedBy: %v", ok.Request.DecidedBy)
	}
	if got := b.nav("/"); got.Code != 303 {
		t.Fatal(got.Code)
	}
	sess := e.rt.st.sessionList()[0]
	if sess.Grants[0].ApprovedBy != "key:"+id {
		t.Errorf("approvedBy: %v", sess.Grants)
	}
	if got := b.at(testHost, "/x"); got.Code != 200 {
		t.Fatal(got.Code)
	}
	// end it with the same key (no timestamp needed for all)
	var sessions struct{ Sessions []sessionView }
	if c := e.keyCall(tok, "POST", "/api/v1/endings", map[string]any{"sessionId": sess.ID}, &sessions); c != 200 || len(sessions.Sessions) != 0 {
		t.Errorf("end: %d %+v", c, sessions)
	}
	// removing the key takes back what it approved
	b2 := e.browser("198.51.100.8")
	r2 := b2.knock("/")
	e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r2.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, nil)
	b2.nav("/")
	r3 := e.browser("198.51.100.9").knock("/")
	e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r3.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, nil) // not collected
	if found, err := e.rt.st.removeKey(id); !found || err != nil {
		t.Fatal(found, err)
	}
	if got := b2.at(testHost, "/x"); got.Code != 403 {
		t.Errorf("a removed key's session still lets in: %d", got.Code)
	}
	if rq := e.rt.st.reqByID(r3.ID); !rq.Withdrawn {
		t.Error("the removed key's uncollected approval must be withdrawn")
	}
	if c := e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r3.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, nil); c != 401 {
		t.Errorf("a removed key: %d", c)
	}
}

func TestKeyScopesNeverIncludeMoreThanGranted(t *testing.T) {
	e := newEnv(t)
	if _, _, err := e.rt.st.createKey("x", []string{"root"}); err == nil {
		t.Error("an unknown scope")
	}
	if _, _, err := e.rt.st.createKey("x", nil); err == nil {
		t.Error("no scope")
	}
	if _, _, err := e.rt.st.createKey("", []string{"read"}); err == nil {
		t.Error("no name")
	}
	k := &apiKey{Scopes: []string{scopeAdmin}}
	if !k.has(scopeRead) || !k.has(scopeAdmin) || k.has(scopeRelay) || k.has(scopeApprove) {
		t.Error("admin includes read and nothing else")
	}
	for i := 0; i < maxKeys; i++ {
		if _, _, err := e.rt.st.createKey("k"+itoa(i), []string{"read"}); err != nil {
			if i < maxKeys {
				t.Fatalf("key %d: %v", i, err)
			}
		}
	}
	if _, _, err := e.rt.st.createKey("one too many", []string{"read"}); err == nil {
		t.Error("keys are bounded")
	}
}

func TestKeysAreStoredHashedAndNeverShownAgain(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("admin", scopeAdmin)
	var created struct {
		ID, Name string
		Scopes   []string
		Key      string
	}
	if c := e.keyCall(admin, "POST", "/api/v1/keys", map[string]any{"name": "ci", "scopes": []string{"read", "relay"}}, &created); c != 201 || !strings.HasPrefix(created.Key, "kk_"+created.ID+"_") {
		t.Fatalf("create: %d %+v", c, created)
	}
	secret := created.Key[len("kk_"+created.ID+"_"):]
	var list struct{ Keys []map[string]any }
	e.keyCall(admin, "GET", "/api/v1/keys", nil, &list)
	raw, _ := json.Marshal(list)
	if strings.Contains(string(raw), secret) || strings.Contains(string(raw), "secretHash") || len(list.Keys) != 2 {
		t.Errorf("the list must not show secrets: %s", raw)
	}
	e.rt.st.persist(fKeys)
	data := readFile(t, e.dir, "keys.json")
	if strings.Contains(data, secret) || !strings.Contains(data, sha256hex(secret)) {
		t.Error("only a hash of the secret is stored")
	}
	if strings.Contains(e.logbuf.String(), secret) {
		t.Error("the secret is in the log")
	}
	// keys survive a restart
	e.crash()
	if c := e.keyCall(created.Key, "GET", "/api/v1/state", nil, nil); c != 200 {
		t.Errorf("after a restart: %d", c)
	}
	if c := e.keyCall(admin, "DELETE", "/api/v1/keys/"+created.ID, nil, nil); c != 200 {
		t.Errorf("delete: %d", c)
	}
	if c := e.keyCall(admin, "DELETE", "/api/v1/keys/"+created.ID, nil, nil); c != 404 {
		t.Errorf("delete twice: %d", c)
	}
	e.crash()
	if c := e.keyCall(created.Key, "GET", "/api/v1/state", nil, nil); c != 401 {
		t.Errorf("a removed key must stay removed after a restart: %d", c)
	}
}

func TestIntegrationAPIPerKeyRateLimit(t *testing.T) {
	e := newEnv(t, func(c *config) { c.APIRateKey = 5 })
	_, tok := e.newKey("k", scopeRead)
	limited := 0
	for i := 0; i < 10; i++ {
		if e.keyCall(tok, "GET", "/api/v1/state", nil, nil) == 429 {
			limited++
		}
	}
	if limited == 0 {
		t.Error("a key is limited per minute")
	}
}

func TestSettingsThroughTheAPI(t *testing.T) {
	e := newEnv(t, func(c *config) { c.PageTitle = "Seed"; c.set["page_title"] = true })
	_, admin := e.newKey("admin", scopeAdmin)
	var got struct {
		ETag     string
		Settings settingsDoc
		Fixed    []string
	}
	if c := e.keyCall(admin, "GET", "/api/v1/settings", nil, &got); c != 200 || got.ETag == "" || got.Settings.Page.Title != "Seed" || len(got.Fixed) != 1 || got.Fixed[0] != "page.title" {
		t.Fatalf("get: %d %+v", c, got)
	}
	doc := got.Settings
	doc.Limits.IPLimit = 4
	var out struct {
		Error   string
		Details []string
	}
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": "stale", "settings": doc}, &out); c != 412 || out.Error != "etag_mismatch" {
		t.Errorf("stale: %d %s", c, out.Error)
	}
	fixed := doc
	fixed.Page.Title = "Other"
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": got.ETag, "settings": fixed}, &out); c != 422 || out.Error != "fixed" || len(out.Details) == 0 {
		t.Errorf("fixed: %d %+v", c, out)
	}
	bad := doc
	bad.DefaultAction = "maybe"
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": got.ETag, "settings": bad}, &out); c != 400 || out.Error != "invalid" || !strings.Contains(strings.Join(out.Details, ""), "defaultAction") {
		t.Errorf("invalid: %d %+v", c, out)
	}
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": got.ETag, "settings": doc, "extra": 1}, &out); c != 400 {
		t.Errorf("unknown top-level field: %d", c)
	}
	var after struct {
		ETag     string
		Settings settingsDoc
	}
	if c := e.keyCall(admin, "PUT", "/api/v1/settings", map[string]any{"etag": got.ETag, "settings": doc}, &after); c != 200 || after.Settings.Limits.IPLimit != 4 || after.ETag == got.ETag {
		t.Fatalf("put: %d %+v", c, after)
	}
	if e.rt.st.eff().Limits.IPLimit != 4 {
		t.Error("applied live")
	}
}

func TestPolicyTesterUsesTheGatesCode(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.BlockStatus = 451
		c.Rules = []rule{
			{ID: "home", Match: []string{"*"}, From: []string{"203.0.113.0/24"}, Action: "allow"},
			{ID: "public", Match: []string{"stats.example.com/public"}, Action: "allow"},
			{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"},
		}
		c.Apps = []app{{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}}}
	})
	_, admin := e.newKey("admin", scopeAdmin)
	b := e.browser("198.51.100.7")
	for _, tc := range []struct {
		url, ip string
		code    int
	}{
		{"https://stats.example.com/public/x", "198.51.100.7", 200},
		{"https://stats.example.com/admin?x=1", "198.51.100.7", 451},
		{"https://stats.example.com/public/%2e%2e/admin", "198.51.100.7", 451},
		{"stats.example.com/grafana/d/1", "198.51.100.7", 403},
		{"https://stats.example.com/admin", "203.0.113.5", 200},
		{"https://stats.example.com:8443/a%2fb", "198.51.100.7", 451},
	} {
		var out struct {
			Host, Path, NormalizedPath string
			Ambiguous                  bool
			Action                     string
			RuleID                     *string
			App                        appRef
		}
		if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": tc.url, "ip": tc.ip}, &out); c != 200 {
			t.Fatalf("%s: %d", tc.url, c)
		}
		b.ip = tc.ip
		host, path, _ := splitTestURL(tc.url)
		b.host = host
		real := b.send("GET", path, map[string]string{"Accept": "application/json"})
		if real.Code != tc.code {
			t.Errorf("%s from %s: the gate said %d, want %d", tc.url, tc.ip, real.Code, tc.code)
		}
		wantAction := map[int]string{200: "allow", 403: "challenge", 451: "block"}[real.Code]
		if out.Action != wantAction {
			t.Errorf("%s from %s: the tester said %s, the gate %d", tc.url, tc.ip, out.Action, real.Code)
		}
		if tc.url == "stats.example.com/grafana/d/1" && out.App.ID != "grafana" {
			t.Errorf("app: %+v", out.App)
		}
		if strings.Contains(tc.url, "%2e") && !out.Ambiguous {
			t.Errorf("not reported as ambiguous: %+v", out)
		}
	}
	if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": "", "ip": "1.2.3.4"}, nil); c != 400 {
		t.Errorf("empty url: %d", c)
	}
	if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": "stats.example.com", "ip": "nope"}, nil); c != 400 {
		t.Errorf("bad ip: %d", c)
	}
}

func TestDevicesAndPairingsThroughTheAPI(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("admin", scopeAdmin)
	s := randomSigner(t)
	body := map[string]any{"name": "Pasted phone", "platform": "android", "publicKey": s.pub, "approve": true, "passHosts": []string{"api.example.com"}}
	var d deviceRow
	if c := e.keyCall(admin, "POST", "/api/v1/devices", body, &d); c != 201 || d.KeyID != s.id || !d.Approve || d.Platform != "android" {
		t.Fatalf("add: %d %+v", c, d)
	}
	if c := e.keyCall(admin, "POST", "/api/v1/devices", body, nil); c != 409 {
		t.Errorf("the same key twice: %d", c)
	}
	// the device is a real approver: its signature decides
	r := e.browser("198.51.100.7").knock("/")
	req := e.signedRequest("POST", "/v1/decisions", []byte(mustJSON(map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app",
		"signature": s.sign(decisionMessage(r.ID, r.Challenge, "approve", 600, "app", r.AppID, r.Host, r.IP, r.Code, ""))})), apiOpts{signer: s})
	if rec := e.do(req); rec.Code != 200 {
		t.Errorf("a device added by public key decides: %d %s", rec.Code, rec.Body.String())
	}
	for name, b := range map[string]map[string]any{
		"bad key":      {"name": "x", "publicKey": "AAAA"},
		"no name":      {"name": "", "publicKey": randomSigner(t).pub},
		"bad platform": {"name": "x", "platform": "palm", "publicKey": randomSigner(t).pub},
		"bad host":     {"name": "x", "publicKey": randomSigner(t).pub, "passHosts": []string{"a b"}},
	} {
		if c := e.keyCall(admin, "POST", "/api/v1/devices", b, nil); c != 400 {
			t.Errorf("%s: %d", name, c)
		}
	}
	var list struct{ Devices []deviceRow }
	e.keyCall(admin, "GET", "/api/v1/devices", nil, &list)
	if len(list.Devices) != 2 || strings.Contains(mustJSON(list), "publicKey") {
		t.Errorf("list: %+v", list)
	}
	if c := e.keyCall(admin, "DELETE", "/api/v1/devices/"+d.ID, nil, nil); c != 200 {
		t.Errorf("delete: %d", c)
	}
	if c := e.keyCall(admin, "DELETE", "/api/v1/devices/"+d.ID, nil, nil); c != 404 {
		t.Errorf("delete twice: %d", c)
	}
	var p struct {
		ID, Link, Code, URL, ExpiresAt string
	}
	if c := e.keyCall(admin, "POST", "/api/v1/pairings", map[string]any{"name": "New phone"}, &p); c != 201 || !strings.HasPrefix(p.Link, "knockie://pair?") || p.ID == "" || p.Code == "" {
		t.Fatalf("pairing: %d %+v", c, p)
	}
	var st struct{ State string }
	if c := e.keyCall(admin, "GET", "/api/v1/pairings/"+p.ID, nil, &st); c != 200 || st.State != "pending" {
		t.Errorf("pairing state: %d %+v", c, st)
	}
}

func TestAdminSocketServesTheSameAPIWithTheOwnersAuthority(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("GET", "/api/v1/keys", nil)
	rec := httptest.NewRecorder()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		e.rt.admin.integ.serve(w, r, principal{root: true}, strings.TrimPrefix(r.URL.Path, "/api/v1"))
	})
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("socket principal: %d", rec.Code)
	}
	// but it is not an approver: it cannot decide or end
	req = httptest.NewRequest("POST", "/api/v1/decisions", strings.NewReader(`{"requestId":"00000000-0000-4000-8000-000000000000","decision":"approve","ttlSeconds":60,"scope":"app"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Errorf("socket decisions: %d", rec.Code)
	}
}

func readFile(t testing.TB, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPolicyTesterReportsUncertainHostWideAndBothReadings(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Rules = []rule{
			{ID: "home", Match: []string{"*"}, From: []string{"203.0.113.0/24"}, Action: "allow"},
			{ID: "caf", Match: []string{"cafe.example.com/caf%C3%A9"}, Action: "block"},
		}
		c.Apps = []app{{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}}}
	})
	_, admin := e.newKey("admin", scopeAdmin)
	type reading struct {
		Path, NormalizedPath string
		Ambiguous, Uncertain bool
		HostWide             bool
		Action               string
		RuleID               *string
		Notes                []string
	}
	type answer struct {
		reading
		Browser *reading
	}
	test := func(url, ip string) answer {
		var out answer
		if c := e.keyCall(admin, "POST", "/api/v1/policy/test", map[string]any{"url": url, "ip": ip}, &out); c != 200 {
			t.Fatalf("%s: %d", url, c)
		}
		return out
	}
	// uncertain: ambiguous on a host with a path app
	if a := test("https://stats.example.com/x/..%2fgrafana/a", "198.51.100.7"); !a.Ambiguous || !a.Uncertain || a.HostWide || a.Action != "challenge" ||
		!strings.Contains(strings.Join(a.Notes, " "), "refuses the request outright") {
		t.Errorf("uncertain: %+v", a)
	}
	// host-wide: the home rule decided an ambiguous path
	if a := test("https://stats.example.com/a%2fb", "203.0.113.5"); !a.Ambiguous || !a.HostWide || a.Action != "allow" || a.RuleID == nil || *a.RuleID != "home" ||
		!strings.Contains(strings.Join(a.Notes, " "), "without a path part") {
		t.Errorf("host-wide: %+v", a)
	}
	// raw bytes: the typed reading is judged as typed (ambiguous), the browser's reading is shown beside it
	a := test("https://cafe.example.com/café", "198.51.100.7")
	if !a.Ambiguous || a.Path != "/café" || a.Browser == nil || a.Browser.Path != "/caf%C3%A9" || a.Browser.Ambiguous || a.Browser.Action != "block" {
		t.Errorf("both readings: %+v browser=%+v", a, a.Browser)
	}
	if a := test("https://cafe.example.com/caf%C3%A9", "198.51.100.7"); a.Browser != nil || a.Action != "block" {
		t.Errorf("one reading when they do not differ: %+v", a)
	}
	// nothing is encoded silently
	if a := test("https://cafe.example.com/a b", "198.51.100.7"); a.Path != "/a b" || a.Browser == nil || a.Browser.Path != "/a%20b" {
		t.Errorf("a space: %+v", a)
	}
}
