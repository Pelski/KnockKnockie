package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizePathTable(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		norm string // checked when not empty
		amb  bool
	}{
		// unambiguous: the raw path already is its normal form (the case of escape hex digits aside)
		{"", "/", false}, {"/", "/", false}, {"/a", "/a", false}, {"/a/", "/a/", false}, {"/a/b/c", "/a/b/c", false},
		{"/a.b", "/a.b", false}, {"/.hidden", "/.hidden", false}, {"/a/..b", "/a/..b", false}, {"/a/b..", "/a/b..", false}, {"/..", "", true},
		{"/caf%C3%A9", "/caf%C3%A9", false}, {"/caf%c3%a9", "/caf%C3%A9", false}, {"/%E2%82%AC", "/%E2%82%AC", false},
		{"/a%20b", "/a%20b", false}, {"/a%3Fb", "/a%3Fb", false}, {"/a%3fb", "/a%3Fb", false}, {"/100%25", "/100%25", false}, {"/50%25off", "/50%25off", false},
		{"/a+b", "/a+b", false}, {"/a,b=c", "/a,b=c", false}, {"/user@x:1", "/user@x:1", false}, {"/f(x)!$&'", "/f(x)!$&'", false}, {"/~u/_a-b.c", "/~u/_a-b.c", false},
		{"/a%2Ab", "/a%2Ab", false}, {"/a%7Bb%7D", "/a%7Bb%7D", false},
		// N1: dot segments, resolved by some routers and not by others
		{"/graphql/../healthz", "/healthz", true}, {"/admin/api/export/../../../healthz", "/healthz", true}, {"/a/./b", "/a/b", true}, {"/a/b/../c", "/a/c", true},
		{"/a/b/..", "/a/", true}, {"/a/.", "/a/", true}, {"/../a", "/a", true}, {"/a/../../b", "/b", true}, {"/./", "/", true}, {"/.", "/", true},
		{"/%2e%2e/a", "", true}, {"/a/%2e/b", "", true}, {"/.%2e/a", "", true}, {"/%2E./a", "", true}, {"/a/%2e%2e/b", "", true}, {"/%2e", "", true},
		// N2: empty segments and escapes that could have been written plainly
		{"//a", "/a", true}, {"//", "/", true}, {"///x", "/x", true}, {"/a//b", "/a/b", true}, {"/api//healthz", "/api/healthz", true}, {"/a//./b", "/a/b", true},
		{"/a//b/../c", "/a/c", true}, {"/admin//../users", "/users", true}, {"/admin//../api/x", "/api/x", true}, {"/a///../b", "/b", true},
		{"/0//./..", "/", true}, {"/0//0/../..", "/", true}, {"/a//b/../../c", "/c", true}, {"/a//././../b", "/b", true}, {"/a//.//..", "/", true},
		{"/%41bc", "/Abc", true}, {"/%64ocs/x", "/docs/x", true}, {"/a%2db", "/a-b", true}, {"/a%7eb", "/a~b", true}, {"/a%2eb", "/a.b", true},
		{"/a%2Bb", "/a+b", true}, {"/a%3Ab", "/a:b", true}, {"/a%40b", "/a@b", true}, {"/a%24b", "/a$b", true}, {"/a%28b%29", "/a(b)", true},
		// N3: raw bytes that should be escapes
		{"/café", "/caf%C3%A9", true}, {"/żółw", "", true}, {"/a b", "/a%20b", true}, {"/a{b}", "/a%7Bb%7D", true}, {"/a*b", "/a%2Ab", true},
		{"/a\"b", "", true}, {"/a<b>", "", true}, {"/a|b", "", true}, {"/a^b", "", true}, {"/a`b", "", true},
		// encoded separators and odd characters
		{"/a%2fb", "/a%2Fb", true}, {"/a%2Fb", "/a%2Fb", true}, {"/a%5cb", "/a%5Cb", true}, {"/a%5Cb", "/a%5Cb", true},
		{"/a\\b", "", true}, {"/a;b", "", true}, {"/a%3bb", "", true}, {"/a%00b", "", true}, {"/a%0ab", "", true}, {"/a%7fb", "", true},
		// control characters, bad escapes, not a path, not UTF-8
		{"/a\x00b", "", true}, {"/a\tb", "", true}, {"/a\nb", "", true}, {"/a\x7fb", "", true}, {"/a%", "", true}, {"/a%4", "", true}, {"/a%zz", "", true},
		{"a", "", true}, {"*", "", true}, {"http://x/", "", true}, {"/a\xffb", "", true}, {"/" + strings.Repeat("a", 3000), "", true},
		// differentials between parsers: a fragment or query, double encoding, overlong and invalid UTF-8 in escapes
		{"/a/#/../admin", "", true}, {"/healthz#/../admin", "", true}, {"/a?b", "", true}, {"/a#", "", true},
		{"/%252e", "", true}, {"/%252e%252e%252f", "", true}, {"/%2525", "", true}, {"/a%252Fb", "", true},
		{"/%C0%AE%C0%AE/x", "", true}, {"/%c0%ae", "", true}, {"/%E0%80%AF", "", true}, {"/%F0%80%80%AF", "", true}, {"/%FF", "", true}, {"/%80", "", true},
		{"/%ED%A0%80", "", true}, // a lone surrogate
		{"/%25", "/%25", false}, {"/%25zz", "/%25zz", false},
	} {
		norm, amb := normalizePath(tc.raw)
		if amb != tc.amb {
			t.Errorf("%q: ambiguous=%v, want %v", tc.raw, amb, tc.amb)
		}
		if tc.norm != "" && norm != tc.norm {
			t.Errorf("%q: %q, want %q", tc.raw, norm, tc.norm)
		}
		if !amb && upperEscapes(tc.raw) != norm && tc.raw != "" {
			t.Errorf("%q: unambiguous but not equal to its normal form %q", tc.raw, norm)
		}
	}
}

func TestPathPrefixesAreOnSegmentBoundaries(t *testing.T) {
	for _, tc := range []struct {
		path, prefix string
		want         bool
	}{
		{"/grafana", "/grafana", true}, {"/grafana/", "/grafana", true}, {"/grafana/d/1", "/grafana", true}, {"/grafana2", "/grafana", false},
		{"/grafanax/y", "/grafana", false}, {"/", "/grafana", false}, {"/a", "", true}, {"/a", "/", true}, {"/a/b", "/a/b", true}, {"/a", "/a/b", false},
	} {
		if got := pathHasPrefix(tc.path, tc.prefix); got != tc.want {
			t.Errorf("%q under %q: %v", tc.path, tc.prefix, got)
		}
	}
}

func TestParsePattern(t *testing.T) {
	for in, want := range map[string]pattern{
		"example.com":           {host: "example.com"},
		"EXAMPLE.com":           {host: "example.com"},
		"example.com/":          {host: "example.com"},
		"example.com/grafana":   {host: "example.com", path: "/grafana"},
		"example.com/grafana/":  {host: "example.com", path: "/grafana"},
		"example.com/grafana/*": {host: "example.com", path: "/grafana"},
		"*.example.com/a/b":     {host: "*.example.com", path: "/a/b"},
		"*":                     {host: "*"},
		"example.com/a%20b":     {host: "example.com", path: "/a%20b"},
		"example.com/*":         {host: "example.com"},
	} {
		got, err := parsePattern(in)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "example.com/a/../b", "example.com//a", "example.com/a/./b", "example.com/a%2fb", "example.com/a*", "example.com/*/a",
		"example.com/%2e%2e", "bad host/a", "example.com/a;b", "example.com/a\\b", "example.com/%41", strings.Repeat("a", 400)} {
		if _, err := parsePattern(in); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func mustPolicy(t testing.TB, rules []rule, apps []app, def string) *policy {
	t.Helper()
	p, errs := compilePolicy(rules, apps, def)
	if len(errs) != 0 {
		t.Fatalf("policy: %v", errs)
	}
	return p
}

func TestEvaluateRulesAndApps(t *testing.T) {
	p := mustPolicy(t, []rule{
		{ID: "home", Match: []string{"*"}, From: []string{"198.51.100.7/32", "2001:db8:1::/48"}, Action: "allow"},
		{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"},
		{ID: "public", Match: []string{"stats.example.com/public/*", "status.example.com"}, Action: "allow"},
		{ID: "all", Match: []string{"*.example.com"}, Action: "challenge"},
	}, []app{
		{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}},
		{ID: "stats", Name: "Statistics", Match: []string{"stats.example.com"}},
	}, "block")
	for _, tc := range []struct {
		name, host, path, ip string
		action, rule, app    string
	}{
		{"home skips everything", "stats.example.com", "/admin", "198.51.100.7", "allow", "home", "stats"},
		{"home v6", "stats.example.com", "/x", "2001:db8:1:2::9", "allow", "home", "stats"},
		{"block by path", "stats.example.com", "/admin/users", "203.0.113.1", "block", "no-admin", "stats"},
		{"not the sibling path", "stats.example.com", "/administrator", "203.0.113.1", "challenge", "all", "stats"},
		{"public path allowed", "stats.example.com", "/public/a.css", "203.0.113.1", "allow", "public", "stats"},
		{"public host", "status.example.com", "/", "203.0.113.1", "allow", "public", "status.example.com"},
		{"app by path", "stats.example.com", "/grafana/d/1", "203.0.113.1", "challenge", "all", "grafana"},
		{"not the sibling app", "stats.example.com", "/grafana2", "203.0.113.1", "challenge", "all", "stats"},
		{"other host: implicit app", "x.example.com", "/", "203.0.113.1", "challenge", "all", "x.example.com"},
		{"nothing matches: default", "other.test", "/", "203.0.113.1", "block", "", "other.test"},
		{"unknown address does not match from", "stats.example.com", "/x", "unknown", "challenge", "all", "stats"},
		// ambiguous paths: never allow, never the narrower app
		{"ambiguous under an allow path", "stats.example.com", "/public/%2e%2e/admin", "203.0.113.1", "block", "no-admin", "stats"},
		{"ambiguous from home: the host-wide home rule is reached first and covers every path", "stats.example.com", "/public/a%2fb", "198.51.100.7", "allow", "home", "stats"},
		{"ambiguous: a host-wide allow rule covers every path", "status.example.com", "/a%2fb", "203.0.113.1", "allow", "public", "status.example.com"},
		{"ambiguous: the default (block) is the strictest that could apply", "other.test", "/a%2fb", "203.0.113.1", "block", "", "other.test"},
		{"ambiguous in the app's path", "stats.example.com", "/grafana/%2e%2e/x", "203.0.113.1", "block", "no-admin", "stats"},
	} {
		d := p.evaluate(tc.host, tc.path, tc.ip)
		if d.Action != tc.action || d.RuleID != tc.rule || d.App.ID != tc.app {
			t.Errorf("%s: %+v, want action %s rule %q app %s", tc.name, d, tc.action, tc.rule, tc.app)
		}
	}
	// default allow becomes challenge for an ambiguous path
	pd := mustPolicy(t, nil, nil, "allow")
	if d := pd.evaluate("a.example.com", "/x", "203.0.113.1"); d.Action != "allow" {
		t.Errorf("default allow: %+v", d)
	}
	if d := pd.evaluate("a.example.com", "/x%2fy", "203.0.113.1"); d.Action != "challenge" || !d.Ambiguous {
		t.Errorf("an ambiguous path under default allow: %+v", d)
	}
}

func TestPolicyValidation(t *testing.T) {
	_, errs := compilePolicy([]rule{
		{ID: "", Match: []string{"a.example.com"}, Action: "allow"},
		{ID: "dup", Match: []string{"a.example.com"}, Action: "allow"},
		{ID: "dup", Match: []string{"a.example.com"}, Action: "maybe"},
		{ID: "empty", Match: nil, Action: "block"},
		{ID: "net", Match: []string{"a.example.com"}, From: []string{"nope"}, Action: "block"},
		{ID: "pat", Match: []string{"a.example.com/../x"}, Action: "block"},
	}, []app{{ID: "*", Name: "x", Match: []string{"a"}}, {ID: "ok", Name: "", Match: []string{"a"}}}, "sometimes")
	for _, want := range []string{"id must be", "duplicate id dup", "action must be", "needs at least one pattern", "not a CIDR", "normal form", "default_action", "apps[0]: id", "apps[1]: name"} {
		found := false
		for _, e := range errs {
			if strings.Contains(e, want) {
				found = true
			}
		}
		if !found {
			t.Errorf("no complaint %q in %v", want, errs)
		}
	}
	many := make([]rule, maxRules+1)
	for i := range many {
		many[i] = rule{ID: "r" + itoa(i), Match: []string{"a.example.com"}, Action: "allow"}
	}
	if _, errs := compilePolicy(many, nil, "challenge"); len(errs) == 0 {
		t.Error("an unbounded list of rules")
	}
	if _, errs := compilePolicy([]rule{{ID: "x", Match: make([]string, maxPatterns+1), Action: "allow"}}, nil, "challenge"); len(errs) == 0 {
		t.Error("an unbounded list of patterns")
	}
}

// fuzzPolicy has allow rules on hosts and on paths, and apps narrower than their host.
func fuzzPolicy(t testing.TB) *policy {
	return mustPolicy(t, []rule{
		{ID: "home", Match: []string{"*"}, From: []string{"198.51.100.0/24"}, Action: "allow"},
		{ID: "pub", Match: []string{"a.example.com/public", "b.example.com"}, Action: "allow"},
		{ID: "docs", Match: []string{"*.example.com/docs/*"}, Action: "allow"},
		{ID: "secret", Match: []string{"a.example.com/admin"}, Action: "block"},
		{ID: "rest", Match: []string{"*.example.com"}, Action: "challenge"},
	}, []app{
		{ID: "grafana", Name: "Grafana", Match: []string{"a.example.com/grafana"}},
		{ID: "wiki", Name: "Wiki", Match: []string{"a.example.com/wiki/private"}},
	}, "allow")
}

// pctDecodeAll decodes every escape; ok is false for a malformed one.
func pctDecodeAll(s string) (string, bool) {
	var b []byte
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b = append(b, s[i])
			continue
		}
		if i+2 >= len(s) {
			return "", false
		}
		hi, ok1 := unhex(s[i+1])
		lo, ok2 := unhex(s[i+2])
		if !ok1 || !ok2 {
			return "", false
		}
		b = append(b, hi<<4|lo)
		i += 2
	}
	return string(b), true
}

// rfcReader is a second, independent reading of a path: RFC 3986 remove_dot_segments over the decoded path, empty
// segments kept while resolving (as Kestrel, Envoy or a WHATWG URL parser do) and collapsed afterwards.
func rfcReader(raw string) (string, bool) {
	dec, ok := pctDecodeAll(raw)
	if !ok {
		return "", false
	}
	var stack []string
	segs := strings.Split(dec, "/")
	for i, s := range segs {
		if i == 0 {
			continue // the leading empty string before the first "/"
		}
		switch s {
		case ".":
		case "..":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		default:
			stack = append(stack, s)
		}
	}
	var out []string
	for _, s := range stack {
		if s != "" {
			out = append(out, s)
		}
	}
	return "/" + strings.Join(out, "/"), true
}

// pathlessAllow reports whether the allow rule has a pattern for the host without a path part: it covers every path.
func pathlessAllow(p *policy, id, host string) bool {
	for _, r := range p.rules {
		if r.ID != id || r.Action != actionAllow {
			continue
		}
		for _, pt := range r.pats {
			if pt.path == "" && hostMatches(pt.host, host) {
				return true
			}
		}
	}
	return false
}

var fuzzSeeds = []string{"/", "/public", "/public/../admin", "/public/%2e%2e/admin", "/a%2fb", "/admin", "/docs/x", "//docs//x", "/grafana/..;/x",
	"/wiki/private/%2E%2E/x", "/%2e", "/a/%00", "/public%5c..%5cadmin", "/grafana2", "/x\x00y", "/a;b/../admin", "/%25%32%65", "/admin%2f", "\\admin",
	// the payloads of the second audit
	"/_w/../admin/users", "/admin//../users", "/admin//../api/x", "//admin", "/healthz#/../admin", "/public#/../admin", "/%252e%252e%252f", "/%252e",
	"/%C0%AE%C0%AE/admin", "/%c0%af", "/Admin/x", "/ADMIN", "/Grafana/x", "/Public/x", "/grafana/%2e%2e/admin", "/x/..%2fgrafana/a", "/a?b/../admin", "/public/a%00",
	"/%E2%82%AC", "/public/\xc0\xaf",
	// the payloads of the verification audit
	"/graphql/../healthz", "/admin/api/export/../../../healthz", "/api//healthz", "/%64ocs/x", "/caf\xc3\xa9", "/a%2Bb", "/a{b}", "/a b", "/private/x/../../docs/y",
	"/admin/x/../../other", "/public/./x", "/public//x", "/public/a/../x", "/a*b", "/a%2Ab"}

// FuzzNoAmbiguousPathIsAllowedOrNarrowed: whatever the raw path, an ambiguous one is never matched by an allow rule
// through a path (only a rule without a path part, which covers every path, can allow it) and never belongs to an app
// narrower than its host; a path that is not ambiguous is in normal form and reads the same under an independent
// RFC 3986 reading.
func FuzzNoAmbiguousPathIsAllowedOrNarrowed(f *testing.F) {
	for _, seed := range fuzzSeeds {
		f.Add(seed)
	}
	p := fuzzPolicy(f)
	f.Fuzz(func(t *testing.T, raw string) {
		for _, host := range []string{"a.example.com", "b.example.com", "c.example.com", "other.test"} {
			for _, ip := range []string{"198.51.100.9", "203.0.113.9"} {
				d := p.evaluate(host, raw, ip)
				if d.Ambiguous {
					if d.Action == actionAllow && !pathlessAllow(p, d.RuleID, host) {
						t.Fatalf("an ambiguous path %q was allowed on %s from %s by rule %q, which has a path part", raw, host, ip, d.RuleID)
					}
					if d.App.ID != host {
						t.Fatalf("an ambiguous path %q was put in the narrower app %q on %s", raw, d.App.ID, host)
					}
					if host == "a.example.com" && !d.Uncertain {
						t.Fatalf("an ambiguous path %q on a host with narrower apps must be uncertain", raw)
					}
					continue
				}
				// N1-N3: an allowed or narrowed path is byte-identical to its normal form (the case of escape digits aside), so
				// a router that reads the raw path and one that reads the cleaned path see the same path
				if raw != "" && upperEscapes(raw) != d.Path {
					t.Fatalf("%q is judged as %q: the raw path is not its normal form but is not ambiguous", raw, d.Path)
				}
				n, amb := normalizePath(d.Path)
				if amb || n != d.Path {
					t.Fatalf("%q normalised to %q, which is not a fixed point (%q, %v)", raw, d.Path, n, amb)
				}
				if !strings.HasPrefix(d.Path, "/") || strings.Contains(d.Path, "//") || strings.Contains(d.Path, "/./") || strings.Contains(d.Path, "/../") ||
					strings.HasSuffix(d.Path, "/..") || strings.HasSuffix(d.Path, "/.") || strings.ContainsAny(d.Path, "\\;#?\x00") || !utf8.ValidString(d.Path) {
					t.Fatalf("%q normalised to %q, which is not in normal form", raw, d.Path)
				}
				if alt, ok := rfcReader(raw); ok {
					dn, _ := pctDecodeAll(d.Path)
					if strings.TrimSuffix(alt, "/") != strings.TrimSuffix(dn, "/") {
						t.Fatalf("%q: the gate reads %q, an RFC 3986 reader reads %q", raw, dn, alt)
					}
				}
				// an allow decision for a clean path must be one the rules really give for that normal path
				if d.Action == actionAllow {
					d2 := p.evaluate(host, d.Path, ip)
					if d2.Action != actionAllow || d2.Ambiguous {
						t.Fatalf("%q allowed as %q but %q is not", raw, d.Path, d.Path)
					}
				}
			}
		}
	})
}

func TestAmbiguousPathsAreNeverAllowedByAPathRule(t *testing.T) {
	p := fuzzPolicy(t)
	for _, raw := range []string{"/public/%2e%2e/admin", "/public%2f..%2fadmin", "/public\\..\\admin", "/public;/../admin", "/docs/%2e%2e/admin", "/public/%00", "/a%2fb",
		"/grafana/%2e%2e/x", "/public//../admin", "//public", "/public#/../admin", "/public/%252e%252e/admin", "/public/%C0%AE%C0%AE/admin", "/Public/x", "/PUBLIC", "/Docs/x"} {
		if d := p.evaluate("a.example.com", raw, "203.0.113.9"); d.Action == actionAllow {
			t.Errorf("%q on a.example.com was allowed: %+v", raw, d)
		}
	}
	// and the clean readings still work
	if d := p.evaluate("a.example.com", "/public/x", "203.0.113.9"); d.Action != actionAllow {
		t.Errorf("a clean public path: %+v", d)
	}
	if d := p.evaluate("a.example.com", "/public/../admin", "203.0.113.9"); d.Action != actionBlock {
		t.Errorf("a literal dot-dot is resolved: %+v", d)
	}
}

// A rule without a path part covers every path, so it still decides for an ambiguous one when it is reached in order
// (the old trusted_networks and exclude behaviour); a stricter rule that could apply and comes first wins.
func TestHostWideRulesStillDecideForAmbiguousPaths(t *testing.T) {
	p := mustPolicy(t, []rule{
		{ID: "home", Match: []string{"*"}, From: []string{"198.51.100.0/24"}, Action: "allow"},
		{ID: "no-admin", Match: []string{"a.example.com/admin"}, Action: "block"},
		{ID: "status", Match: []string{"status.example.com"}, Action: "allow"},
		{ID: "rest", Match: []string{"*.example.com"}, Action: "challenge"},
	}, nil, "challenge")
	for _, tc := range []struct {
		host, path, ip, action, rule string
	}{
		{"a.example.com", "/x%2fy", "198.51.100.5", "allow", "home"},
		{"a.example.com", "/x;y", "203.0.113.5", "block", "no-admin"}, // the block rule could apply to it
		{"status.example.com", "/x%2fy", "203.0.113.5", "allow", "status"},
		{"b.example.com", "/x%2fy", "203.0.113.5", "challenge", "rest"},
	} {
		if d := p.evaluate(tc.host, tc.path, tc.ip); d.Action != tc.action || d.RuleID != tc.rule {
			t.Errorf("%s%s from %s: %+v, want %s by %s", tc.host, tc.path, tc.ip, d, tc.action, tc.rule)
		}
	}
	// a stricter rule first: the allow rule behind it does not override it
	q := mustPolicy(t, []rule{
		{ID: "no-admin", Match: []string{"a.example.com/admin"}, Action: "block"},
		{ID: "home", Match: []string{"*"}, From: []string{"198.51.100.0/24"}, Action: "allow"},
	}, nil, "challenge")
	if d := q.evaluate("a.example.com", "/x%2fy", "198.51.100.5"); d.Action != actionBlock {
		t.Errorf("a block rule that could apply and comes first: %+v", d)
	}
	if d := q.evaluate("a.example.com", "/y", "198.51.100.5"); d.Action != actionAllow {
		t.Errorf("a clean path from home: %+v", d)
	}
}

// A path that matches a path pattern of its host only when case is ignored is ambiguous: a case-insensitive router
// (Caddy's matchers, IIS, macOS) would send it where the case-sensitive gate did not look.
func TestCaseFoldedPathMatchesAreAmbiguous(t *testing.T) {
	p := mustPolicy(t, []rule{{ID: "no-admin", Match: []string{"a.example.com/admin"}, Action: "block"}},
		[]app{{ID: "grafana", Name: "Grafana", Match: []string{"a.example.com/grafana"}}}, "allow")
	for _, path := range []string{"/Admin", "/ADMIN/x", "/aDmIn/users"} {
		d := p.evaluate("a.example.com", path, "203.0.113.1")
		if !d.Ambiguous || d.Action != actionBlock || d.RuleID != "no-admin" {
			t.Errorf("%s: %+v", path, d)
		}
	}
	if d := p.evaluate("a.example.com", "/Grafana/x", "203.0.113.1"); !d.Ambiguous || !d.Uncertain || d.Action == actionAllow {
		t.Errorf("/Grafana/x: %+v", d)
	}
	for _, path := range []string{"/admin", "/administrator", "/Adminx", "/other/Admin"} {
		if d := p.evaluate("a.example.com", path, "203.0.113.1"); d.Ambiguous {
			t.Errorf("%s is not a case variant of a pattern: %+v", path, d)
		}
	}
	if d := p.evaluate("b.example.com", "/Admin", "203.0.113.1"); d.Ambiguous {
		t.Errorf("another host has no such pattern: %+v", d)
	}
}

// An ambiguous path on a host that has applications narrower than itself is for an unknown application: it is reported
// as uncertain, and the gate lets only a grant for everything cover it.
func TestAmbiguousPathOnAHostWithNarrowAppsIsUncertain(t *testing.T) {
	p := mustPolicy(t, nil, []app{
		{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}},
		{ID: "stats", Name: "Stats", Match: []string{"stats.example.com"}},
		{ID: "plain", Name: "Plain", Match: []string{"plain.example.com"}},
	}, "challenge")
	d := p.evaluate("stats.example.com", "/x/..%2fgrafana/a", "203.0.113.1")
	if !d.Ambiguous || !d.Uncertain || d.App.ID != "stats" {
		t.Errorf("%+v", d)
	}
	if d := p.evaluate("stats.example.com", "/grafana/a", "203.0.113.1"); d.Uncertain || d.App.ID != "grafana" {
		t.Errorf("a clean path is not uncertain: %+v", d)
	}
	if d := p.evaluate("plain.example.com", "/a%2fb", "203.0.113.1"); d.Uncertain || d.App.ID != "plain" {
		t.Errorf("no narrower app: %+v", d)
	}
	if d := p.evaluate("other.example.com", "/a%2fb", "203.0.113.1"); d.Uncertain || d.App.ID != "other.example.com" {
		t.Errorf("implicit app: %+v", d)
	}
}

// N1-N3: the three kinds of path that used to be cleaned silently and let through (dot segments, interior empty
// segments, escapes and raw bytes that are not in normal form) are ambiguous now: no allow rule with a path, no app
// narrower than the host, and on a host with path apps they are uncertain.
func TestPathsThatAreNotInNormalFormGetTheStrictSide(t *testing.T) {
	p := mustPolicy(t, []rule{
		{ID: "health", Match: []string{"app.example.com/healthz"}, Action: "allow"},
		{ID: "webhooks", Match: []string{"app.example.com/api/webhooks"}, Action: "allow"},
		{ID: "no-admin", Match: []string{"app.example.com/admin"}, Action: "block"},
	}, []app{
		{ID: "docs", Name: "Docs", Match: []string{"app.example.com/docs"}},
		{ID: "cafe", Name: "Cafe", Match: []string{"app.example.com/caf%C3%A9"}},
	}, "challenge")
	for _, path := range []string{"/graphql/../healthz", "/admin/api/export/../../../healthz", "/healthz/../graphql", "/./healthz", "/api//webhooks", "/api/./webhooks",
		"/%68ealthz", "/%64ocs/x", "/docs//x", "/docs/./x", "/caf\xc3\xa9", "/api/webhooks/../../healthz"} {
		d := p.evaluate("app.example.com", path, "203.0.113.1")
		if !d.Ambiguous || d.Action == actionAllow || !d.Uncertain || d.App.ID != "app.example.com" {
			t.Errorf("%q: %+v", path, d)
		}
	}
	// a block rule that could apply to the clean reading still applies
	if d := p.evaluate("app.example.com", "/x/../admin", "203.0.113.1"); d.Action != actionBlock {
		t.Errorf("/x/../admin: %+v", d)
	}
	// and the normal forms still work
	for path, want := range map[string]string{"/healthz": "health", "/api/webhooks": "webhooks", "/caf%C3%A9/x": "", "/caf%c3%a9/x": ""} {
		d := p.evaluate("app.example.com", path, "203.0.113.1")
		if d.Ambiguous || (want != "" && d.RuleID != want) {
			t.Errorf("%q: %+v", path, d)
		}
	}
	if d := p.evaluate("app.example.com", "/caf%C3%A9/x", "203.0.113.1"); d.App.ID != "cafe" {
		t.Errorf("a path in normal form belongs to its app: %+v", d)
	}
}
