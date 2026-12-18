package main

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
)

// Limits on the size of the policy: every list is bounded.
const (
	maxRules      = 200
	maxApps       = 100
	maxPatterns   = 20
	maxNetworks   = 20
	maxPatternLen = 300
	maxPolicyName = 80
	actionAllow   = "allow"
	actionChall   = "challenge"
	actionBlock   = "block"
	grantAll      = "*"
	scopeApp      = "app"
	scopeAll      = "all"
)

// rule is one line of the policy: the first rule that matches decides what happens to a request.
type rule struct {
	ID     string   `json:"id"`
	Name   string   `json:"name,omitempty"`
	Match  []string `json:"match"`
	From   []string `json:"from,omitempty"`
	Action string   `json:"action"`
}

// app is what the owner sees and what an approval can be limited to. A request that matches no app belongs to the
// implicit app of its host.
type app struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Match []string `json:"match"`
	// Shared: the app comes with every approval. A browser that holds any live grant is also let into it (a sign-in
	// host, shared assets) without a knock of its own; it never widens anything else.
	Shared bool `json:"shared,omitempty"`
}

type appRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Shared bool   `json:"shared,omitempty"`
}

// pattern is "host[/path]": a host pattern (hostMatches) and an optional path prefix on a segment boundary.
type pattern struct {
	host string
	path string // normalised, no trailing slash; "" matches every path
}

type compiledRule struct {
	rule
	pats []pattern
	from []netip.Prefix
}

type compiledApp struct {
	app
	pats []pattern
}

// policy is the compiled, immutable form of the rules and apps.
type policy struct {
	rules         []compiledRule
	apps          []compiledApp
	defaultAction string
}

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// appIDRe: an app id has no dot, so it can never be the id of the implicit application of a host (a host's own name):
// that one would share its grants.
var appIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// parsePattern reads "host[/path]". The path part is a prefix on a segment boundary; a trailing "/*" or "/" means the
// same as none. It must be written in normal form (no dot segments, no duplicate slashes, no ambiguous characters).
func parsePattern(s string) (pattern, error) {
	if s == "" || len(s) > maxPatternLen {
		return pattern{}, fmt.Errorf("a pattern must be 1-%d characters", maxPatternLen)
	}
	host, path, hasPath := strings.Cut(s, "/")
	host = strings.ToLower(host)
	if !validPattern(host) {
		return pattern{}, fmt.Errorf("%q: the host part must be lowercase labels, * for one label, a leading *. for subdomains", s)
	}
	p := pattern{host: host}
	if !hasPath {
		return p, nil
	}
	path = "/" + path
	path = strings.TrimSuffix(path, "/*")
	if path != "/" {
		path = strings.TrimSuffix(path, "/")
	}
	if strings.Contains(path, "*") {
		return pattern{}, fmt.Errorf("%q: * is allowed only as a trailing /*", s)
	}
	if path == "/" || path == "" {
		return p, nil
	}
	for i := 0; i < len(path); i++ {
		c := path[i]
		if !(isUnreserved(c) || c == '/' || c == '%' || strings.IndexByte("!$&'()+,=:@", c) >= 0) {
			return pattern{}, fmt.Errorf("%q: write the path as a browser sends it: non-ASCII and reserved characters percent-encoded (%%C5%%BC, %%3F), and no ? or #", s)
		}
	}
	norm, amb := normalizePath(path)
	if amb || strings.TrimSuffix(norm, "/") != path {
		return pattern{}, fmt.Errorf("%q: the path must be in normal form: no ., .. or empty segments, no ; or \\, no escape of a character that can be written plainly (%%41, %%2B, %%2e), no encoded / or dots, and escapes only for the rest (%%C5%%BC, %%3F, %%20)", s)
	}
	p.path = strings.TrimSuffix(norm, "/")
	return p, nil
}

func parsePatterns(list []string, what string, errs *[]string) []pattern {
	if len(list) == 0 {
		*errs = append(*errs, what+": needs at least one pattern")
	}
	if len(list) > maxPatterns {
		*errs = append(*errs, fmt.Sprintf("%s: at most %d patterns", what, maxPatterns))
		return nil
	}
	var out []pattern
	for i, s := range list {
		p, err := parsePattern(s)
		if err != nil {
			*errs = append(*errs, fmt.Sprintf("%s[%d]: %v", what, i, err))
			continue
		}
		out = append(out, p)
	}
	return out
}

func cleanName(s string) bool {
	if len(s) > maxPolicyName {
		return false
	}
	for _, c := range s {
		if c < 0x20 || c == 0x7f || strings.ContainsRune("<>", c) {
			return false
		}
	}
	return true
}

// compilePolicy validates rules, apps and the default action and compiles them; errs says everything that is wrong.
func compilePolicy(rules []rule, apps []app, defaultAction string) (*policy, []string) {
	var errs []string
	p := &policy{defaultAction: defaultAction}
	switch defaultAction {
	case actionAllow, actionChall, actionBlock:
	default:
		errs = append(errs, fmt.Sprintf("default_action must be allow, challenge or block, got %q", defaultAction))
	}
	if len(rules) > maxRules {
		errs = append(errs, fmt.Sprintf("rules: at most %d", maxRules))
		rules = nil
	}
	seen := map[string]bool{}
	for i, r := range rules {
		w := fmt.Sprintf("rules[%d]", i)
		if !idRe.MatchString(r.ID) {
			errs = append(errs, w+": id must be 1-64 letters, digits, . _ -")
		} else if seen[r.ID] {
			errs = append(errs, w+": duplicate id "+r.ID)
		}
		seen[r.ID] = true
		if !cleanName(r.Name) {
			errs = append(errs, w+": the name is too long or has control characters")
		}
		switch r.Action {
		case actionAllow, actionChall, actionBlock:
		default:
			errs = append(errs, fmt.Sprintf("%s: action must be allow, challenge or block, got %q", w, r.Action))
		}
		cr := compiledRule{rule: r, pats: parsePatterns(r.Match, w+".match", &errs)}
		if len(r.From) > maxNetworks {
			errs = append(errs, fmt.Sprintf("%s.from: at most %d networks", w, maxNetworks))
		} else {
			for j, n := range r.From {
				pf, err := netip.ParsePrefix(n)
				if err != nil {
					a, aerr := netip.ParseAddr(n)
					if aerr != nil {
						errs = append(errs, fmt.Sprintf("%s.from[%d]: %q is not a CIDR such as 198.51.100.0/24", w, j, n))
						continue
					}
					pf = netip.PrefixFrom(a, a.BitLen())
				}
				cr.from = append(cr.from, pf.Masked())
			}
		}
		p.rules = append(p.rules, cr)
	}
	if len(apps) > maxApps {
		errs = append(errs, fmt.Sprintf("apps: at most %d", maxApps))
		apps = nil
	}
	seenApp := map[string]bool{}
	for i, a := range apps {
		w := fmt.Sprintf("apps[%d]", i)
		if !appIDRe.MatchString(a.ID) {
			errs = append(errs, w+": id must be 1-64 letters, digits, _ or - (no dot: a host's own name is the id of its implicit application)")
		} else if seenApp[a.ID] {
			errs = append(errs, w+": duplicate id "+a.ID)
		}
		seenApp[a.ID] = true
		if a.Name == "" || !cleanName(a.Name) {
			errs = append(errs, w+": name must be 1-80 characters without control characters")
		}
		p.apps = append(p.apps, compiledApp{app: a, pats: parsePatterns(a.Match, w+".match", &errs)})
	}
	return p, errs
}

func (c *compiledRule) matchesHost(host string) bool {
	for _, p := range c.pats {
		if hostMatches(p.host, host) {
			return true
		}
	}
	return false
}

// decision is what the policy says about one request.
type decision struct {
	Action    string
	RuleID    string // "" when the default decided
	App       appRef
	Host      string
	Path      string // the normalised path; the path as received when it is ambiguous
	Ambiguous bool
	// Uncertain: the path is ambiguous and the host has applications narrower than itself, so which application the
	// request is for is not known. Only a grant for everything may cover it, and nobody can knock for it.
	Uncertain bool
	// HostWide: the path is ambiguous and a rule without a path part (it covers every path) decided it.
	HostWide bool
}

func rank(action string) int {
	switch action {
	case actionBlock:
		return 2
	case actionChall:
		return 1
	}
	return 0
}

// pathScoped reports whether the rule matches the host through a pattern that has a path part.
func hostHasPathPattern(pats []pattern, host string) bool {
	for _, pt := range pats {
		if pt.path != "" && hostMatches(pt.host, host) {
			return true
		}
	}
	return false
}

// foldOnly reports whether the path matches a path pattern of this host only when letter case is ignored.
func (p *policy) foldOnly(host, norm string) bool {
	check := func(pats []pattern) bool {
		for _, pt := range pats {
			if pt.path != "" && hostMatches(pt.host, host) && !pathHasPrefix(norm, pt.path) && pathHasPrefixFold(norm, pt.path) {
				return true
			}
		}
		return false
	}
	for i := range p.rules {
		if check(p.rules[i].pats) {
			return true
		}
	}
	for i := range p.apps {
		if check(p.apps[i].pats) {
			return true
		}
	}
	return false
}

// evaluate decides what happens to a request for host and rawPath from ip: the first rule that matches decides, then
// the app. A path that is ambiguous (see normalizePath), or that matches a path pattern of its host only when case is
// ignored, is never matched by a rule through its path and never belongs to an app narrower than its host: every rule
// that could apply is considered. A rule without a path part that is reached in order still decides (it covers every
// path), and otherwise the strictest outcome wins (a default of allow becomes challenge). The tester in the console and
// the gate call this same function.
func (p *policy) evaluate(host, rawPath, ip string) decision {
	norm, amb := normalizePath(rawPath)
	if !amb && p.foldOnly(host, norm) {
		amb = true
	}
	d := decision{Host: host, Path: norm, Ambiguous: amb, App: appRef{ID: host, Name: host}}
	if amb {
		d.Path = rawPath
	}
	addr, _ := netip.ParseAddr(ip)
	fromOK := func(r *compiledRule) bool {
		if len(r.from) == 0 {
			return true
		}
		if !addr.IsValid() {
			return false
		}
		for _, n := range r.from {
			if n.Contains(addr) {
				return true
			}
		}
		return false
	}
	if !amb {
		d.Action = p.defaultAction
		for i := range p.rules {
			r := &p.rules[i]
			if !fromOK(r) {
				continue
			}
			for _, pt := range r.pats {
				if hostMatches(pt.host, host) && pathHasPrefix(norm, pt.path) {
					d.Action, d.RuleID = r.Action, r.ID
					goto decided
				}
			}
		}
	} else {
		// the strictest rule that could apply so far, and where a rule that surely applies (no path part) ends the walk
		bestAct, bestID, best := p.defaultAction, "", rank(p.defaultAction)
		hostWide := false
		if bestAct == actionAllow {
			bestAct, best = actionChall, 1
		}
		for i := range p.rules {
			r := &p.rules[i]
			if !fromOK(r) || !r.matchesHost(host) {
				continue
			}
			sure := false
			for _, pt := range r.pats {
				sure = sure || pt.path == "" && hostMatches(pt.host, host)
			}
			if sure {
				// it covers every path: it decides, unless an earlier rule that could apply is stricter
				if r.Action == actionAllow {
					if bestID != "" {
						break // an earlier, stricter rule already holds
					}
					bestAct, bestID, best, hostWide = actionAllow, r.ID, 0, true
					break
				}
				if rank(r.Action) > best || bestID == "" && rank(r.Action) == best {
					bestAct, bestID, best, hostWide = r.Action, r.ID, rank(r.Action), true
				}
				break
			}
			if r.Action != actionAllow && (rank(r.Action) > best || bestID == "" && rank(r.Action) == best) {
				bestAct, bestID, best = r.Action, r.ID, rank(r.Action)
			}
		}
		d.Action, d.RuleID, d.HostWide = bestAct, bestID, hostWide
		// the app: a host-wide app that is reached before any narrower one names it; a narrower app that could match
		// makes the application unknown
	apps:
		for i := range p.apps {
			if hostHasPathPattern(p.apps[i].pats, host) {
				d.Uncertain = true
			}
			for _, pt := range p.apps[i].pats {
				if pt.path == "" && hostMatches(pt.host, host) {
					d.App = p.apps[i].ref()
					break apps
				}
			}
		}
		return d
	}
decided:
	for i := range p.apps {
		for _, pt := range p.apps[i].pats {
			if hostMatches(pt.host, host) && pathHasPrefix(norm, pt.path) {
				d.App = p.apps[i].ref()
				return d
			}
		}
	}
	return d
}

// appName resolves the display name of an app id under the current policy: a configured app, else the id (an
// implicit app is named by its host).
func (a *compiledApp) ref() appRef { return appRef{ID: a.ID, Name: a.Name, Shared: a.Shared} }

func (p *policy) appName(id string) string {
	for i := range p.apps {
		if p.apps[i].ID == id {
			return p.apps[i].Name
		}
	}
	return id
}
