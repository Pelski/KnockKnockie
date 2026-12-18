package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func minimalEnv(extra map[string]string) func(string) string {
	m := map[string]string{"KNOCKKNOCKIE_COOKIE_DOMAIN": "example.com"}
	for k, v := range extra {
		m[k] = v
	}
	return envOf(m)
}

func hasProblem(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func TestDefaults(t *testing.T) {
	c, errs, warns := loadConfig("", minimalEnv(nil))
	if len(errs) != 0 {
		t.Fatalf("minimal configuration: %v", errs)
	}
	if c.Listen != "127.0.0.1:8080" || c.APIListen != "127.0.0.1:8081" || c.CountryHeader != "" || c.AllowOpenGate || c.RefusalStatus != 403 || c.MarkerHeader != "X-W" || c.MarkerValue != "1" ||
		c.SessionCookie != "__Secure-w" || c.TicketCookie != "__Host-wt" || c.ReservedPrefix != "/_w/" || c.PassHeader != "X-KK-Pass" ||
		c.ClientIPHeader != "X-Forwarded-For" || c.ClientIPHops != 1 || c.OutsideDomain != "refuse" || c.PageLang != "en" ||
		c.PageLanding != "Press space to wait" || c.ServerName != "KnockKnockie" {
		t.Fatalf("defaults: %+v", c)
	}
	l := c.Limits
	if l.PendingTTL != 120*time.Second || l.CollectTTL != 10*time.Minute || l.TicketTTL != 15*time.Minute || l.IPLimit != 3 || l.IPWindow != 10*time.Minute ||
		l.MinuteLimit != 6 || l.HourLimit != 40 || l.DenyBlock != 30*time.Minute || l.MinSession != 5*time.Minute || l.MaxSession != 30*24*time.Hour {
		t.Fatalf("limits: %+v", l)
	}
	if c.EntriesRetention != 14*24*time.Hour || c.SSEPerDevice != 3 || c.PairAttempts != 5 || c.PairTTL != 10*time.Minute || c.PairWindow != time.Hour {
		t.Fatalf("others: %+v", c)
	}
	if len(c.PageWaiting) < 3 {
		t.Fatal("a handful of quiet waiting lines by default")
	}
	if !hasProblem(warns, "proxy_secret") || !hasProblem(warns, "public_url") || !hasProblem(warns, "no push provider") {
		t.Fatalf("warnings: %v", warns)
	}
}

func TestPrecedence(t *testing.T) {
	dir := shortTempDir(t)
	secretFile := writeFile(t, dir, "s", strings.Repeat("e", 40)+"\n")
	jsonSecretFile := writeFile(t, dir, "j", strings.Repeat("j", 40))
	cfgPath := writeFile(t, dir, "c.json", `{
		"cookie_domain": "file.example.com", "listen": ":1111", "server_name": "From file", "ip_limit": 7, "pending_ttl": "30s",
		"page_title": "Filetitle", "proxy_secret_file": "`+jsonSecretFile+`"
	}`)
	for _, tc := range []struct {
		name string
		env  map[string]string
		get  func(*config) any
		want any
	}{
		{"default", nil, func(c *config) any { return c.APIListen }, "127.0.0.1:8081"},
		{"file beats default", nil, func(c *config) any { return c.Listen }, ":1111"},
		{"env beats file", map[string]string{"KNOCKKNOCKIE_LISTEN": ":2222"}, func(c *config) any { return c.Listen }, ":2222"},
		{"int from file", nil, func(c *config) any { return c.Limits.IPLimit }, 7},
		{"int from env", map[string]string{"KNOCKKNOCKIE_IP_LIMIT": "9"}, func(c *config) any { return c.Limits.IPLimit }, 9},
		{"duration from file", nil, func(c *config) any { return c.Limits.PendingTTL }, 30 * time.Second},
		{"duration in days from env", map[string]string{"KNOCKKNOCKIE_MAX_SESSION": "7d"}, func(c *config) any { return c.Limits.MaxSession }, 7 * 24 * time.Hour},
		{"json secret file", nil, func(c *config) any { return c.ProxySecret }, strings.Repeat("j", 40)},
		{"env secret file beats json secret file", map[string]string{"KNOCKKNOCKIE_PROXY_SECRET_FILE": secretFile}, func(c *config) any { return c.ProxySecret }, strings.Repeat("e", 40)},
		{"env secret beats env secret file", map[string]string{"KNOCKKNOCKIE_PROXY_SECRET_FILE": secretFile, "KNOCKKNOCKIE_PROXY_SECRET": strings.Repeat("v", 40)}, func(c *config) any { return c.ProxySecret }, strings.Repeat("v", 40)},
		{"lines from env", map[string]string{"KNOCKKNOCKIE_PAGE_LINES_WAITING": "One, with a comma|Two"}, func(c *config) any { return c.PageWaiting }, []string{"One, with a comma", "Two"}},
		{"cookie domain from file, case folded", map[string]string{"KNOCKKNOCKIE_COOKIE_DOMAIN": ".Env.Example.COM"}, func(c *config) any { return c.CookieDomain }, "env.example.com"},
	} {
		c, errs, _ := loadConfig(cfgPath, envOf(tc.env))
		if len(errs) != 0 {
			t.Errorf("%s: %v", tc.name, errs)
			continue
		}
		if got := tc.get(c); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestEveryProblemIsReported(t *testing.T) {
	dir := shortTempDir(t)
	cfgPath := writeFile(t, dir, "c.json", `{"cookie_domain":"nodots","refusal_status":401,"typo_option":1,"ip_limit":"three","default_action":"maybe",
		"page_color_accent":"red","page_font":"x;}body{display:none","min_session":"2d","max_session":"1h","apns_key_id":"K","client_ip_hops":0}`)
	_, errs, _ := loadConfig(cfgPath, minimalEnv(map[string]string{"KNOCKKNOCKIE_PROXY_SECRET": "short", "KNOCKKNOCKIE_COOKIE_DOMAIN": ""}))
	for _, want := range []string{"cookie_domain", "refusal_status must be a 4xx", "unknown option \"typo_option\"", "ip_limit", "default_action", "page_color_accent",
		"page_font", "min_session exceeds", "APNs needs all", "proxy_secret must be at least 32", "client_ip_hops"} {
		if !hasProblem(errs, want) {
			t.Errorf("no complaint about %q in:\n  %s", want, strings.Join(errs, "\n  "))
		}
	}
	if len(errs) < 10 {
		t.Errorf("only %d problems found", len(errs))
	}
}

func TestValidationRules(t *testing.T) {
	bad := func(name string, env map[string]string, want string) {
		t.Helper()
		_, errs, _ := loadConfig("", minimalEnv(env))
		if !hasProblem(errs, want) {
			t.Errorf("%s: wanted a complaint about %q, got %v", name, want, errs)
		}
	}
	bad("401", map[string]string{"KNOCKKNOCKIE_REFUSAL_STATUS": "401"}, "refusal_status")
	bad("407", map[string]string{"KNOCKKNOCKIE_REFUSAL_STATUS": "407"}, "refusal_status")
	bad("200", map[string]string{"KNOCKKNOCKIE_REFUSAL_STATUS": "200"}, "refusal_status")
	bad("duration", map[string]string{"KNOCKKNOCKIE_PENDING_TTL": "soon"}, "pending_ttl")
	bad("negative duration", map[string]string{"KNOCKKNOCKIE_PENDING_TTL": "-5s"}, "pending_ttl")
	bad("zero limit", map[string]string{"KNOCKKNOCKIE_IP_LIMIT": "0"}, "ip_limit")
	bad("same cookie names", map[string]string{"KNOCKKNOCKIE_SESSION_COOKIE": "a", "KNOCKKNOCKIE_TICKET_COOKIE": "a"}, "must differ")
	bad("cookie name", map[string]string{"KNOCKKNOCKIE_SESSION_COOKIE": "a b"}, "session_cookie")
	bad("prefix", map[string]string{"KNOCKKNOCKIE_RESERVED_PREFIX": "_w"}, "reserved_prefix")
	bad("header", map[string]string{"KNOCKKNOCKIE_MARKER_HEADER": "X W"}, "marker_header")
	bad("outside", map[string]string{"KNOCKKNOCKIE_OUTSIDE_DOMAIN": "maybe"}, "outside_domain")
	bad("cidr", map[string]string{"KNOCKKNOCKIE_RULES": `[{"id":"a","match":["x.example.com"],"from":["198.51.100.0/33"],"action":"allow"}]`}, "not a CIDR")
	bad("pattern", map[string]string{"KNOCKKNOCKIE_RULES": `[{"id":"a","match":["a..b"],"action":"allow"}]`}, "rules[0].match[0]")
	bad("public url", map[string]string{"KNOCKKNOCKIE_PUBLIC_URL": "ftp://x"}, "public_url")
	bad("lang", map[string]string{"KNOCKKNOCKIE_PAGE_LANG": "en<"}, "page_lang")
	bad("accent", map[string]string{"KNOCKKNOCKIE_PAGE_COLOR_ACCENT": "#12"}, "page_color_accent")
	bad("background", map[string]string{"KNOCKKNOCKIE_PAGE_COLOR_BACKGROUND": "javascript:1"}, "page_color_background")
	bad("font", map[string]string{"KNOCKKNOCKIE_PAGE_FONT": "a</style><script>"}, "page_font")
	bad("apns key", map[string]string{"KNOCKKNOCKIE_APNS_KEY": "x", "KNOCKKNOCKIE_APNS_KEY_ID": "a", "KNOCKKNOCKIE_APNS_TEAM_ID": "b", "KNOCKKNOCKIE_APNS_BUNDLE_ID": "c"}, "apns_key")
	bad("fcm", map[string]string{"KNOCKKNOCKIE_FCM_SERVICE_ACCOUNT": "{}"}, "fcm_service_account")
	bad("secret file missing", map[string]string{"KNOCKKNOCKIE_PROXY_SECRET_FILE": "/nonexistent/secret"}, "PROXY_SECRET_FILE")
	bad("huge tables", map[string]string{"KNOCKKNOCKIE_MAX_REQUESTS": "99999999"}, "bounded")
	if _, errs, _ := loadConfig("/nonexistent/config.json", minimalEnv(nil)); !hasProblem(errs, "config file") {
		t.Error("a missing config file must be an error")
	}
	// good values
	c, errs, _ := loadConfig("", minimalEnv(map[string]string{
		"KNOCKKNOCKIE_REFUSAL_STATUS": "404", "KNOCKKNOCKIE_PROXY_SECRET": strings.Repeat("s", 32),
		"KNOCKKNOCKIE_RULES": `[{"id":"home","match":["*"],"from":["198.51.100.0/24","2001:db8::/32","203.0.113.9"],"action":"allow"}]`,
	}))
	if len(errs) != 0 || c.RefusalStatus != 404 || len(c.Rules) != 1 {
		t.Fatalf("good values: %v %+v", errs, c.Rules)
	}
	p, _ := compilePolicy(c.Rules, nil, "challenge")
	for ip, want := range map[string]string{"203.0.113.9": "allow", "203.0.113.10": "challenge", "2001:db8:1::1": "allow", "198.51.100.200": "allow"} {
		if got := p.evaluate("a.example.com", "/", ip).Action; got != want {
			t.Errorf("%s: %s", ip, got)
		}
	}
}

func TestJSONFileProblems(t *testing.T) {
	dir := shortTempDir(t)
	for name, content := range map[string]string{
		"not json":   "{",
		"array":      "[]",
		"wrong type": `{"listen": 8080}`,
		"trailing":   `{} {}`,
		"list type":  `{"rules": "a.example.com"}`,
	} {
		_, errs, _ := loadConfig(writeFile(t, dir, "x.json", content), minimalEnv(nil))
		if len(errs) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEveryOptionIsDocumentedAndEveryFieldHasAnOption(t *testing.T) {
	c := &config{}
	fields := map[string]bool{}
	for _, o := range c.options() {
		if o.doc == "" || o.key == "" {
			t.Errorf("option %q lacks a description", o.key)
		}
		if strings.ToLower(o.key) != o.key || strings.ContainsAny(o.key, " -") {
			t.Errorf("option key %q must be lower snake case", o.key)
		}
		if fields[o.key] {
			t.Errorf("duplicate option %q", o.key)
		}
		fields[o.key] = true
	}
	// every exported scalar field of config is reachable through an option (derived fields are unexported)
	count := 0
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		for i := 0; i < v.NumField(); i++ {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			if f.Type.Kind() == reflect.Struct {
				walk(v.Field(i))
				continue
			}
			count++
		}
	}
	walk(reflect.ValueOf(c).Elem())
	if count != len(c.options()) {
		t.Errorf("config has %d settable fields but %d options", count, len(c.options()))
	}
}

func TestLogoValidation(t *testing.T) {
	dir := shortTempDir(t)
	svg := writeFile(t, dir, "l.svg", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><circle r="4"/></svg>`)
	c, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LOGO_FILE": svg}))
	if len(errs) != 0 || c.logo == nil {
		t.Fatalf("svg: %v", errs)
	}
	png := writeFile(t, dir, "l.png", string(defaultLogo))
	if _, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LOGO_FILE": png})); len(errs) != 0 {
		t.Fatalf("png: %v", errs)
	}
	for name, content := range map[string]string{"gif": "GIF89a....", "html": "<html><script>alert(1)</script>", "empty": "", "big": "<svg>" + strings.Repeat("x", maxLogoBytes)} {
		p := writeFile(t, dir, "bad", content)
		if _, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LOGO_FILE": p})); !hasProblem(errs, "page_logo_file") {
			t.Errorf("%s accepted as a logo", name)
		}
	}
	if _, errs, _ := loadConfig("", minimalEnv(map[string]string{"KNOCKKNOCKIE_PAGE_LOGO_FILE": "/nonexistent.png"})); !hasProblem(errs, "page_logo_file") {
		t.Error("missing logo file")
	}
}

func TestDurationParsing(t *testing.T) {
	for in, want := range map[string]time.Duration{"90s": 90 * time.Second, "2h": 2 * time.Hour, "14d": 14 * 24 * time.Hour, "1h30m": 90 * time.Minute} {
		if got, err := parseDuration(in); err != nil || got != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "d", "-1d", "0d", "1.5d", "abc", "99999d"} {
		if _, err := parseDuration(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

// ---- customisation of the pages ----

func TestPageCustomisation(t *testing.T) {
	dir := shortTempDir(t)
	svg := writeFile(t, dir, "l.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`)
	e := newEnv(t, func(c *config) {
		c.PageTitle = "Door of {host}"
		c.PageLang = "pl-PL"
		c.PageAccent, c.PageBackground, c.PageText = "#ff8800", "#101820", "#aabbcc"
		c.PageFont = `"Iosevka", ui-monospace, monospace`
		c.PageLanding = "Wciśnij spację żeby czekać"
		c.PageWaiting = []string{"Jedno", "Drugie <b>", "Trzecie"}
		c.PageLineSeconds = 4
		c.PageLogoFile = svg
		c.validate()
	})
	b := e.browser("198.51.100.7")
	land := b.nav("/")
	for _, want := range []string{`<html lang="pl-PL">`, "<title>Door of stats.example.com</title>", "Wciśnij spację żeby czekać", "data:image/svg+xml;base64,",
		"background:#101820", "color:#aabbcc", `font:10px/1.8 "Iosevka", ui-monospace, monospace`} {
		if !strings.Contains(land.Body, want) {
			t.Errorf("landing lacks %q", want)
		}
	}
	if strings.Contains(land.Body, "image/png") {
		t.Error("the default logo is still used")
	}
	// the CSP hash follows the final style
	style := regexpStyle(land.Body)
	if !strings.Contains(land.H.Get("Content-Security-Policy"), cspHash(style)) {
		t.Fatal("CSP does not cover the customised style")
	}
	b.press(land.Body)
	wait := b.nav("/")
	if !strings.Contains(wait.Body, "Drugie &lt;b&gt;") || strings.Contains(wait.Body, "<b>") {
		t.Error("waiting lines must be escaped")
	}
	if n := strings.Count(wait.Body, `class="l"`); n != 3 {
		t.Errorf("%d waiting lines", n)
	}
	// the cycle follows the configured seconds: 3 lines of 4 s
	if !strings.Contains(wait.Body, "animation:s 12000ms linear infinite") {
		t.Error("the line cycle must be lines × seconds")
	}
	// a single line does not animate at all
	e2 := newEnv(t, func(c *config) { c.PageWaiting = []string{"Only"} })
	b2 := e2.browser("198.51.100.7")
	b2.knock("/")
	w2 := b2.nav("/")
	if strings.Contains(w2.Body, "@keyframes s") || !strings.Contains(w2.Body, ".l{opacity:1}") {
		t.Error("one line must simply be shown")
	}
}

func regexpStyle(body string) string {
	i := strings.Index(body, "<style>")
	j := strings.Index(body, "</style>")
	return body[i+len("<style>") : j]
}

// The built-in mark is the product logo as a small SVG with no background (it sits on the page's own background); it
// is inlined into every page.
func TestDefaultLogoIsASmallSVGWithoutBackground(t *testing.T) {
	if logoMime(defaultLogo) != "image/svg+xml" || len(defaultLogo) > 4<<10 {
		t.Fatalf("default logo: %s, %d bytes", logoMime(defaultLogo), len(defaultLogo))
	}
	s := string(defaultLogo)
	for _, want := range []string{"#0A7AFF", "#0062E0", "#3D9BFF", "#070B18", "#FFF4DC"} { // frame, door gradient, doorway, eyes
		if !strings.Contains(s, want) {
			t.Errorf("the mark lacks %s", want)
		}
	}
	if strings.Contains(s, "<script") || strings.Contains(s, "href=") || strings.Contains(s, "<image") {
		t.Error("the mark is plain vector art")
	}
	e := newEnv(t)
	land := e.browser("198.51.100.7").nav("/")
	if !strings.Contains(land.Body, "data:image/svg+xml;base64,") || strings.Contains(land.Body, "image/png") {
		t.Error("the pages show the built-in mark inline")
	}
}

func TestConfigOptionsOutput(t *testing.T) {
	var out, errb strings.Builder
	if code := runCLI([]string{"config", "options"}, envOf(nil), &out, &errb, false); code != 0 {
		t.Fatal(errb.String())
	}
	for _, want := range []string{"KNOCKKNOCKIE_COOKIE_DOMAIN", "KNOCKKNOCKIE_PROXY_SECRET", "KNOCKKNOCKIE_REFUSAL_STATUS", "403", "X-KK-Pass"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("options lack %s", want)
		}
	}
}
