package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsAreSeededFromTheConfigurationAndWrittenOnce(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Rules = []rule{{ID: "open", Match: []string{"open.example.com"}, Action: "allow"}}
		c.set["rules"] = true
		c.PageTitle = "Seeded"
	})
	etag, doc, fixed := e.rt.st.set.current()
	if len(doc.Rules) != 1 || doc.Page.Title != "Seeded" || etag == "" {
		t.Fatalf("seed: %+v", doc)
	}
	if len(fixed) != 1 || fixed[0] != "rules" {
		t.Fatalf("only what the configuration sets is fixed: %v", fixed)
	}
	data, err := os.ReadFile(filepath.Join(e.dir, "settings.json"))
	if err != nil || !strings.Contains(string(data), `"Seeded"`) {
		t.Fatalf("settings.json: %v %s", err, data)
	}
	if st, _ := os.Stat(filepath.Join(e.dir, "settings.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("settings.json mode %o", st.Mode().Perm())
	}
}

func TestSettingsChangeAtRuntimeAndSurviveARestart(t *testing.T) {
	e := newEnv(t)
	e.setDoc(func(d *settingsDoc) {
		d.Limits.IPLimit = 2
		d.Page.Title = "Changed"
		d.DefaultAction = "block"
		d.BlockStatus = 404
	})
	b := e.browser("198.51.100.7")
	if got := b.at(testHost, "/x"); got.Code != 404 {
		t.Errorf("default_action block at runtime: %d", got.Code)
	}
	e.crash()
	if _, doc, _ := e.rt.st.set.current(); doc.Page.Title != "Changed" || doc.Limits.IPLimit != 2 || doc.DefaultAction != "block" {
		t.Errorf("after a restart: %+v", doc)
	}
	if e.rt.st.eff().Limits.IPLimit != 2 {
		t.Error("the live limits follow the document")
	}
}

func TestFixedSettingsCannotBeChangedAndTheConfigWins(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Rules = []rule{{ID: "open", Match: []string{"open.example.com"}, Action: "allow"}}
		c.set["rules"] = true
		c.set["pending_ttl"] = true
	})
	etag, doc, fixed := e.rt.st.set.current()
	if len(fixed) != 2 {
		t.Fatalf("fixed: %v", fixed)
	}
	doc.Rules = nil
	if details, err := e.rt.st.set.put(etag, doc); err != errFixed || len(details) == 0 || !strings.Contains(details[0], "rules") {
		t.Fatalf("changing a fixed setting: %v %v", err, details)
	}
	_, doc, _ = e.rt.st.set.current()
	doc.Limits.PendingTTL = "99s"
	if _, err := e.rt.st.set.put(etag, doc); err != errFixed {
		t.Fatalf("pending_ttl: %v", err)
	}
	_, doc, _ = e.rt.st.set.current()
	doc.Push.Title = "x {host}"
	if _, err := e.rt.st.set.put(etag, doc); err != nil {
		t.Fatalf("an unfixed setting changes: %v", err)
	}
	// a stale stored value cannot override the configuration after a restart: the configuration wins
	e.cfg.Rules = []rule{{ID: "other", Match: []string{"other.example.com"}, Action: "allow"}}
	e.crash()
	if _, doc, _ := e.rt.st.set.current(); len(doc.Rules) != 1 || doc.Rules[0].ID != "other" {
		t.Errorf("the config file's rules win: %+v", doc.Rules)
	}
	if e.rt.st.eff().Policy.evaluate("other.example.com", "/", "203.0.113.1").Action != "allow" {
		t.Error("the live policy follows the configuration")
	}
}

func TestSettingsEtagAndValidation(t *testing.T) {
	e := newEnv(t)
	etag, doc, _ := e.rt.st.set.current()
	before, _ := os.ReadFile(filepath.Join(e.dir, "settings.json"))
	if _, err := e.rt.st.set.put("stale", doc); err != errEtag {
		t.Fatalf("stale etag: %v", err)
	}
	bad := doc
	bad.Limits.MinSession, bad.Limits.MaxSession = "2h", "1h"
	bad.Page.Accent = "red"
	bad.Rules = []rule{{ID: "x", Match: []string{"a.example.com/../b"}, Action: "allow"}}
	details, err := e.rt.st.set.put(etag, bad)
	if err != errValid {
		t.Fatalf("invalid: %v", err)
	}
	joined := strings.Join(details, "\n")
	for _, want := range []string{"limits.minSession", "page.accent", "rules[0].match[0]"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no complaint about %s in:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "min_session") || strings.Contains(joined, "page_color_accent") {
		t.Errorf("the messages must use the settings' names:\n%s", joined)
	}
	if after, _ := os.ReadFile(filepath.Join(e.dir, "settings.json")); string(after) != string(before) {
		t.Error("a rejected document must not touch the file")
	}
	if e2, _, _ := e.rt.st.set.current(); e2 != etag {
		t.Error("a rejected document must not change the live settings")
	}
	// a durations that cannot be read
	bad = doc
	bad.Limits.PendingTTL = "soon"
	if details, err := e.rt.st.set.put(etag, bad); err != errValid || !strings.Contains(strings.Join(details, ""), "limits.pendingTtl") {
		t.Errorf("duration: %v %v", err, details)
	}
	// size caps
	bad = doc
	for i := 0; i <= maxRules; i++ {
		bad.Rules = append(bad.Rules, rule{ID: "r" + itoa(i), Match: []string{"a.example.com"}, Action: "allow"})
	}
	if _, err := e.rt.st.set.put(etag, bad); err != errValid {
		t.Error("too many rules")
	}
	// the logo is bounded and must be an image
	bad = doc
	bad.Page.Logo = base64.StdEncoding.EncodeToString([]byte("not an image"))
	if _, err := e.rt.st.set.put(etag, bad); err != errValid {
		t.Error("a logo that is not a PNG or SVG")
	}
	bad.Page.Logo = base64.StdEncoding.EncodeToString(defaultLogo)
	if _, err := e.rt.st.set.put(etag, bad); err != nil {
		t.Errorf("a PNG logo: %v", err)
	}
}

// M4: a damaged or invalid settings.json must not silently turn into the configuration's settings (a runtime block rule
// gone, a default of allow in force): the server refuses to start, with a message that says what to do.
func TestDamagedSettingsFileRefusesToStartUnlessResetIsAsked(t *testing.T) {
	e := newEnv(t)
	e.setDoc(func(d *settingsDoc) {
		d.DefaultAction = "allow"
		d.Rules = []rule{{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"}}
	})
	e.rt.lock.Close()
	path := filepath.Join(e.dir, "settings.json")
	for name, content := range map[string]string{
		"not json":       "{not json",
		"unknown field":  `{"version":1,"settings":{"nope":1}}`,
		"other version":  `{"version":7,"settings":{}}`,
		"invalid values": mustSettingsFile(t, e, func(d *settingsDoc) { d.Limits.MinSession, d.Limits.MaxSession = "2h", "1h" }),
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
		if err == nil || !strings.Contains(err.Error(), "reset_settings") || !strings.Contains(err.Error(), "settings.json") {
			t.Fatalf("%s: the server must refuse to start and say how to go on: %v", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("%s: the file must be left as it is", name)
		}
	}
	// the operator asks for the reset: the file is kept aside, the configuration's settings are used, health says so
	e.cfg.ResetSettings = true
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	if _, doc, _ := rt.st.set.current(); doc.DefaultAction != "challenge" || len(doc.Rules) != 0 {
		t.Errorf("the seed: %+v", doc)
	}
	if m, _ := filepath.Glob(path + ".corrupt-*"); len(m) != 1 {
		t.Errorf("the damaged file is kept aside: %v", m)
	}
	if d := rt.st.degradedList(); len(d) != 1 || !strings.Contains(d[0], "settings.json") {
		t.Errorf("degraded: %v", d)
	}
}

func mustSettingsFile(t *testing.T, e *env, f func(*settingsDoc)) string {
	var sf settingsFile
	sf.Version = settingsVersion
	sf.Settings = e.cfg.settingsDoc()
	f(&sf.Settings)
	b, err := json.Marshal(sf)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// L7: when keys.json is damaged no key works, and what the old keys approved is taken back (nobody could revoke it).
func TestDamagedKeysFileRevokesWhatKeysApproved(t *testing.T) {
	e := newEnv(t)
	id, tok := e.newKey("home", scopeApprove)
	b := e.browser("198.51.100.7")
	r := b.knock("/")
	if c := e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, nil); c != 200 {
		t.Fatalf("approve: %d", c)
	}
	b.nav("/")
	b2 := e.browser("198.51.100.8")
	r2 := b2.knock("/")
	e.keyCall(tok, "POST", "/api/v1/decisions", map[string]any{"requestId": r2.ID, "decision": "approve", "ttlSeconds": 600, "scope": "app"}, nil) // not collected
	if got := b.at(testHost, "/x"); got.Code != 200 {
		t.Fatal(got.Code)
	}
	e.rt.st.persist(fKeys | fSessions | fRequests)
	e.rt.lock.Close()
	os.WriteFile(filepath.Join(e.dir, "keys.json"), []byte("{broken"), 0o600)
	e.crash()
	if got := b.at(testHost, "/x"); got.Code != 403 {
		t.Errorf("a session approved by a key that is gone still lets in: %d", got.Code)
	}
	if rq := e.rt.st.reqByID(r2.ID); !rq.Withdrawn {
		t.Error("an uncollected approval by a lost key must be withdrawn")
	}
	if c := e.keyCall(tok, "GET", "/api/v1/state", nil, nil); c != 401 {
		t.Errorf("the old key: %d (%s)", c, id)
	}
	if d := e.rt.st.degradedList(); len(d) != 1 || !strings.Contains(d[0], "keys.json") {
		t.Errorf("degraded: %v", d)
	}
}

func TestRemovedOptionsAreMigrationErrors(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"KNOCKKNOCKIE_INCLUDE": "a.example.com"}, "use rules instead"},
		{map[string]string{"KNOCKKNOCKIE_EXCLUDE": "a.example.com"}, `"action":"allow"`},
		{map[string]string{"KNOCKKNOCKIE_TRUSTED_NETWORKS": "198.51.100.0/24"}, `"from":`},
		{map[string]string{"KNOCKKNOCKIE_WEBHOOK_URL": "https://x.example.com"}, "webhooks add"},
		{map[string]string{"KNOCKKNOCKIE_WEBHOOK_SECRET": "0123456789abcdef"}, "webhooks"},
	} {
		_, errs, _ := loadConfig("", minimalEnv(tc.env))
		if !hasProblem(errs, "was removed") || !hasProblem(errs, tc.want) {
			t.Errorf("%v: %v", tc.env, errs)
		}
	}
	dir := shortTempDir(t)
	path := writeFile(t, dir, "c.json", `{"include":["a.example.com"],"trusted_networks":["198.51.100.0/24"],"webhook_url":"https://x.example.com"}`)
	_, errs, _ := loadConfig(path, minimalEnv(nil))
	for _, k := range []string{`"include" was removed`, `"trusted_networks" was removed`, `"webhook_url" was removed`} {
		if !hasProblem(errs, k) {
			t.Errorf("no migration error for %s in %v", k, errs)
		}
	}
}

func TestAdminListenIsFailClosed(t *testing.T) {
	_, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_ADMIN_LISTEN": "0.0.0.0:8082", "KNOCKKNOCKIE_PROXY_SECRET": ""}))
	if !hasProblem(errs, "admin_listen") {
		t.Errorf("a public admin listener without proxy_secret: %v", errs)
	}
	_, errs, _ = loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_ADMIN_LISTEN": "0.0.0.0:8082", "KNOCKKNOCKIE_PROXY_SECRET": strings.Repeat("s", 32)}))
	if hasProblem(errs, "admin_listen") {
		t.Errorf("with proxy_secret it is allowed: %v", errs)
	}
	_, errs, _ = loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_ADMIN_LISTEN": "127.0.0.1:8080"}))
	if !hasProblem(errs, "must differ") {
		t.Errorf("the same address as the gate: %v", errs)
	}
	path := writeFile(t, shortTempDir(t), "c.json", `{"admin_listen": ""}`)
	c, errs, _ := loadConfig(path, minimalEnv(nil))
	if len(errs) != 0 || c.AdminListen != "" {
		t.Errorf("an empty admin_listen disables the UI: %v", errs)
	}
}

func TestRulesWithoutAnIdGetOneFromTheirPosition(t *testing.T) {
	path := writeFile(t, shortTempDir(t), "c.json", `{"rules":[{"match":["a.example.com"],"action":"allow"},{"id":"mine","match":["b.example.com"],"action":"block"},{"match":["c.example.com"],"action":"challenge"}]}`)
	c, errs, _ := loadConfig(path, minimalEnv(nil))
	if len(errs) != 0 || len(c.Rules) != 3 || c.Rules[0].ID != "rule-1" || c.Rules[1].ID != "mine" || c.Rules[2].ID != "rule-3" {
		t.Fatalf("%v %+v", errs, c.Rules)
	}
	_, errs, _ = loadConfig(writeFile(t, shortTempDir(t), "d.json", `{"rules":[{"id":"x","match":["a.example.com"],"action":"allow","extra":1}]}`), minimalEnv(nil))
	if !hasProblem(errs, "rules") {
		t.Errorf("an unknown field in a rule: %v", errs)
	}
}
