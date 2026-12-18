package main

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

func regexpFind(s, re string) string {
	if m := regexp.MustCompile(re).FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

type signinAnswer struct {
	Providers []struct {
		ID, Name string
		Facts    []string
		Extra    *signinExtra
		Paths    []signinPath
		Snippets map[string]string
	}
}

// Every provider's snippets put the gate before the sign-in check, in each proxy's own way, and carry what the guide
// promises: facts, paths that are exact paths, and the typed sign-in host only as text.
func TestSigninSnippetsPutTheGateBeforeTheProvider(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	var a signinAnswer
	if code := e.adminCall(tok, "GET", "/api/v1/setup/signin?host=id.example.com", nil, &a); code != 200 {
		t.Fatalf("signin: %d", code)
	}
	ids := []string{}
	for _, p := range a.Providers {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "authentik,authelia,keycloak,zitadel,pocketid,other" {
		t.Fatalf("providers: %v", ids)
	}
	for _, p := range a.Providers {
		if len(p.Facts) < 3 || len(p.Paths) == 0 {
			t.Errorf("%s: %d facts, %d paths", p.ID, len(p.Facts), len(p.Paths))
		}
		for _, pa := range p.Paths {
			if !strings.HasPrefix(pa.Path, "/") || strings.ContainsAny(pa.Path, " ?#*") || pa.Label == "" {
				t.Errorf("%s: path %+v", p.ID, pa)
			}
			if strings.Contains(pa.Path, "{realm}") && (p.Extra == nil || p.Extra.Key != "realm") || strings.Contains(pa.Path, "{slug}") && (p.Extra == nil || p.Extra.Key != "slug") {
				t.Errorf("%s: a placeholder without its input: %s", p.ID, pa.Path)
			}
		}
		c, tr, ng := p.Snippets["caddy"], p.Snippets["traefik"], p.Snippets["nginx"]
		if i, j := strings.Index(c, "import gate"), strings.Index(c, "forward_auth"); i < 0 || j < i || !strings.Contains(c, "route {") {
			t.Errorf("%s caddy: the gate must come first inside a route:\n%s", p.ID, c)
		}
		mws := regexpFind(tr, `middlewares: \[([^\]]+)\]`)
		if !strings.HasPrefix(mws, "kk-secret, kk-gate, kk-strip, ") || strings.Count(mws, ",") != 3 {
			t.Errorf("%s traefik middlewares: %q", p.ID, mws)
		}
		last := strings.TrimSpace(mws[strings.LastIndex(mws, ",")+1:])
		if !strings.Contains(tr, "    "+last+":\n      forwardAuth:") {
			t.Errorf("%s traefik: the provider's middleware %q is not defined:\n%s", p.ID, last, tr)
		}
		outer := ng[:strings.Index(ng, "listen 127.0.0.1:8081")]
		inner := ng[strings.Index(ng, "listen 127.0.0.1:8081"):]
		if !strings.Contains(outer, "auth_request /_kk_verify;") || strings.Contains(outer, "auth_request /_sso") || !strings.Contains(inner, "auth_request /_sso;") || strings.Contains(inner, "_kk_verify;") {
			t.Errorf("%s nginx: the gate's hop must be the outer one:\n%s", p.ID, ng)
		}
		for _, s := range []string{c, tr, ng} {
			if strings.Contains(s, "@SITE@") || strings.Contains(s, "@GATE@") || strings.Contains(s, "@SIGNIN@") || strings.Contains(s, "@PREFIX@") {
				t.Errorf("%s: an unfilled placeholder:\n%s", p.ID, s)
			}
			if strings.Contains(s, testSecret) {
				t.Errorf("%s: the secret", p.ID)
			}
		}
	}
	if !strings.Contains(a.Providers[1].Snippets["nginx"], "https://id.example.com/?rd=") {
		t.Error("authelia's sign-in host is the one typed")
	}
	if a.Providers[2].Extra == nil || a.Providers[2].Extra.Default != "master" {
		t.Errorf("keycloak asks for a realm: %+v", a.Providers[2].Extra)
	}
	// a typed host only ever goes into text: anything that is not a host falls back to a safe default
	var b signinAnswer
	if code := e.adminCall(tok, "GET", "/api/v1/setup/signin?host=x%0A%7D%20evil", nil, &b); code != 200 {
		t.Fatalf("signin: %d", code)
	}
	raw, _ := json.Marshal(b)
	if strings.Contains(string(raw), "evil") || !strings.Contains(b.Providers[1].Snippets["nginx"], "https://auth."+testDomain+"/?rd=") {
		t.Errorf("an invalid host must fall back: %s", raw)
	}
}

func TestSnippetsCarryTheCDNChanges(t *testing.T) {
	e := newEnv(t)
	_, tok := e.newKey("console", scopeAdmin)
	var sn struct{ CDN map[string]string }
	if code := e.adminCall(tok, "GET", "/api/v1/setup/snippets", nil, &sn); code != 200 {
		t.Fatalf("snippets: %d", code)
	}
	if !strings.Contains(sn.CDN["env"], "KNOCKKNOCKIE_CLIENT_IP_HEADER=CF-Connecting-IP") || !strings.Contains(sn.CDN["env"], "KNOCKKNOCKIE_COUNTRY_HEADER=CF-IPCountry") {
		t.Errorf("env: %q", sn.CDN["env"])
	}
	for _, k := range []string{"caddy", "traefik", "nginx"} {
		if !strings.Contains(sn.CDN[k], "private, no-store") {
			t.Errorf("%s: the cache header: %q", k, sn.CDN[k])
		}
	}
	// the option names are real ones
	have := map[string]bool{}
	for _, o := range (&config{}).options() {
		have[o.env()] = true
	}
	for _, v := range []string{"KNOCKKNOCKIE_CLIENT_IP_HEADER", "KNOCKKNOCKIE_CLIENT_IP_HOPS", "KNOCKKNOCKIE_COUNTRY_HEADER"} {
		if !have[v] {
			t.Errorf("%s is not an option", v)
		}
	}
}
