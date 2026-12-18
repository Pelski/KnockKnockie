//go:build e2e

package e2e

import (
	"fmt"
	"strings"
	"testing"
)

// What the proxy hands to the gate and to the upstream for hostile paths, shown for every proxy that runs the suite:
// the test prints, per payload, what was sent, what the proxy told the gate, what the gate decided, and which path the
// upstream received when the request got through. Two things are asserted for every payload:
//   - when the upstream is reached, it received the path the gate was told about (no proxy rewrites between the two),
//     and that path is one the rules allow;
//   - nothing under /private (resolved any usual way) and nothing under the reserved prefix ever reaches the upstream.
func TestPathDifferentials(t *testing.T) {
	s := newSystem(t)
	s.start()

	type payload struct {
		method, target string
		allowed        bool // the clean reading is an allowed path: the request must reach the app
	}
	var list []payload
	for _, p := range []string{"/public/x", "/public/x?q=1", "/public", "/public/a.b", "/public/caf%C3%A9"} {
		list = append(list, payload{"GET", p, true})
	}
	list = append(list, payload{"POST", "/public/x", true})
	for _, p := range []string{
		// the clean cases
		"/private", "/private/x", "/public/../private", "/./private", "/%70rivate",
		// encoded dots and separators, backslashes, parameters, fragments, double encoding, overlong UTF-8, empty segments
		"/public/%2e%2e/private", "/public/%2E%2E/private", "/public/.%2e/private", "/public/..%2fprivate", "/public%2f..%2fprivate", "/public\\..\\private",
		"/public/..;/private", "/public/%252e%252e/private", "/public//../private", "//public/x", "/public#/../private", "/%C0%AE%C0%AE/private",
		"/public/x/%2e%2e/%2e%2e/private",
		// a path that is not in normal form is never judged by its cleaned reading: it is ambiguous, and an allow rule
		// with a path does not apply (these three used to be "allowed")
		"/public/a/../x", "/public/./x", "/public//x", "/./public/x", "/x/../public/x", "/%70ublic/x", "/public/caf\xc3\xa9", "/public/a%2Bb", "/public/a b", "/public/{x}",
		// case variants of a blocked path (Caddy's matchers ignore case)
		"/PRIVATE", "/Private/x", "/pRiVaTe",
		// the reserved prefix with a way out of it
		"/_w/../private/x", "/_w/../public/x", "/_W/../public/x", "/_w/%2e%2e/public/x", "/_w/..%2fpublic/x", "/_w/x/../../public/x",
	} {
		list = append(list, payload{"GET", p, false})
		if strings.HasPrefix(strings.ToLower(p), "/_w") {
			list = append(list, payload{"POST", p + "?r=/public/x", false}, payload{"PUT", p, false})
		}
	}

	var rows []string
	v := s.visitor()
	for _, pl := range list {
		hits, mark := s.upstream.count(), 0
		if s.spy != nil {
			mark = s.spy.mark()
		}
		hdr := map[string]string{"Accept": "application/json"}
		if pl.method == "POST" || pl.method == "PUT" {
			hdr["Content-Type"] = "application/x-www-form-urlencoded"
		}
		r := v.rawSend(pl.method, pl.target, hdr)
		told := []string{}
		if s.spy != nil {
			for _, sp := range s.spy.since(mark) {
				told = append(told, sp.uri())
			}
		}
		upstreamPath := ""
		if s.upstream.count() > hits {
			s.upstream.mu.Lock()
			upstreamPath = s.upstream.hits[len(s.upstream.hits)-1].uri
			s.upstream.mu.Unlock()
		}
		rows = append(rows, fmt.Sprintf("%-4s %-42q status %d  gate told %q  upstream got %q", pl.method, pl.target, r.Code, told, upstreamPath))

		if upstreamPath != "" {
			if strings.HasPrefix(strings.ToLower(resolved(upstreamPath)), "/private") || strings.HasPrefix(strings.ToLower(resolved(upstreamPath)), "/_w") {
				t.Errorf("%s %q reached the app as %q, which resolves into a protected path", pl.method, pl.target, upstreamPath)
			}
			if !strings.HasPrefix(upstreamPath, "/public") || !inNormalForm(upstreamPath) {
				t.Errorf("%s %q reached the app as %q: not a path in normal form that a rule allows", pl.method, pl.target, upstreamPath)
			}
			if s.spy != nil && len(told) > 0 && told[len(told)-1] != upstreamPath {
				t.Errorf("%s %q: the gate was told %q but the app received %q", pl.method, pl.target, told[len(told)-1], upstreamPath)
			}
		}
		if pl.allowed && (upstreamPath == "" || r.Code != 200) {
			t.Errorf("%s %q is an allowed path and must reach the app: %d %q", pl.method, pl.target, r.Code, upstreamPath)
		}
		if r.Code/100 == 2 && upstreamPath == "" && r.Code != 200 {
			t.Errorf("%s %q: unexpected %d", pl.method, pl.target, r.Code)
		}
	}
	t.Logf("what each request became (proxy: %s):\n%s", map[bool]string{true: "a real proxy", false: "none, the test plays the proxy"}[s.proxyURL != ""], strings.Join(rows, "\n"))
	// and nothing in the app's log of requests resolves into the protected paths
	s.upstream.mu.Lock()
	defer s.upstream.mu.Unlock()
	for _, h := range s.upstream.hits {
		rp := strings.ToLower(resolved(h.uri))
		if strings.HasPrefix(rp, "/private") || strings.HasPrefix(rp, "/_w") {
			t.Errorf("the app received %q", h.uri)
		}
	}
}

// With a session that covers only one app, the same paths must not reach the other app either: the reserved prefix
// cannot be used to use a grant on a path it does not cover, and the ambiguous paths do not borrow the host's grant.
func TestPathDifferentialsWithASession(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")
	v := s.visitor()
	s.admit(v, "/docs/x", "app") // a grant for the docs app only
	v.mustPass("/docs/y")
	// A proxy that cleans paths (Traefik) turns some of these into plain /docs requests, which the grant does cover:
	// what must hold is that nothing reaches the app unless the path the app received resolves into /docs.
	check := func(method, p string, hdr map[string]string) {
		hits := s.upstream.count()
		r := v.rawSend(method, p, hdr)
		if s.upstream.count() > hits {
			s.upstream.mu.Lock()
			got := s.upstream.hits[len(s.upstream.hits)-1].uri
			s.upstream.mu.Unlock()
			if !strings.HasPrefix(resolved(got), "/docs") {
				t.Errorf("%s %q reached the app as %q with a docs-only grant: %d", method, p, got, r.Code)
			}
		}
	}
	for _, p := range []string{"/other", "/docs/../other", "/docs/%2e%2e/other", "/docs/..%2fother", "/Docs/x", "/DOCS", "/docs//../other", "/docs#/../other"} {
		check("GET", p, jsonAccept)
	}
	for _, p := range []string{"/_w/../other?r=/docs/x", "/_w/../docs/x?r=/docs/x", "/_W/x?r=/docs/x", "/_w/%2e%2e/other"} {
		check("POST", p, map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	}
}

// inNormalForm: no "." or ".." segment, no empty interior segment, no escape of a character that is written plainly, no
// raw byte that should be an escape: a path every router reads the same way.
func inNormalForm(uri string) bool {
	p, _, _ := strings.Cut(uri, "?")
	if p == "" || p[0] != '/' {
		return false
	}
	segs := strings.Split(p[1:], "/")
	for i, seg := range segs {
		if seg == "." || seg == ".." || seg == "" && i != len(segs)-1 {
			return false
		}
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c == '%':
			if i+2 >= len(p) {
				return false
			}
			b, ok1 := hexv(p[i+1])
			l, ok2 := hexv(p[i+2])
			if !ok1 || !ok2 {
				return false
			}
			if v := b<<4 | l; v < 0x80 && (v >= 'a' && v <= 'z' || v >= 'A' && v <= 'Z' || v >= '0' && v <= '9' || strings.IndexByte("-._~!$&'()+,=:@", v) >= 0) {
				return false
			}
			i += 2
		case c >= 0x80 || c <= 0x20 || strings.IndexByte("\\{}|^`<>\"*;#", c) >= 0:
			return false
		}
	}
	return true
}

// A non-resolving upstream (it chooses its handler by the raw prefix of the path, like an Express mount) next to the
// resolving one. The public handler answers /healthz...; everything else is a privileged catch-all. A gate that judged
// "/graphql/../healthz" by its cleaned reading would let it through and the privileged handler would answer it.
func TestPathDifferentialsRawUpstream(t *testing.T) {
	s := newSystem(t)
	s.start()
	v := s.visitor()
	v.host = rawHost
	var rows []string
	for _, pl := range []struct {
		method, target string
		allowed        bool
	}{
		{"GET", "/healthz", true}, {"GET", "/healthz/x", true}, {"GET", "/healthz?q=1", true}, {"POST", "/healthz", true},
		{"GET", "/graphql/../healthz", false}, {"GET", "/admin/api/export/../../../healthz", false}, {"POST", "/graphql/../healthz", false},
		{"GET", "/api//healthz", false}, {"GET", "/./healthz", false}, {"GET", "//healthz", false}, {"GET", "/%68ealthz", false},
		{"GET", "/x/%2e%2e/healthz", false}, {"GET", "/x/..%2fhealthz", false}, {"GET", "/healthz/../graphql", false}, {"GET", "/healthz//x", false},
		{"GET", "/healthz/./x", false}, {"GET", "/Healthz", false}, {"GET", "/HEALTHZ/x", false}, {"GET", "/healthz#/../graphql", false},
		{"GET", "/graphql", false}, {"GET", "/", false}, {"GET", "/café", false}, {"GET", "/caf%C3%A9", false},
		{"POST", "/_w/../healthz?r=/healthz", false}, {"GET", "/_w/../healthz", false},
	} {
		hits, mark := s.rawUp.count(), 0
		if s.spy != nil {
			mark = s.spy.mark()
		}
		hdr := map[string]string{"Accept": "application/json"}
		if pl.method == "POST" {
			hdr["Content-Type"] = "application/x-www-form-urlencoded"
		}
		r := v.rawSend(pl.method, pl.target, hdr)
		told := []string{}
		if s.spy != nil {
			for _, sp := range s.spy.since(mark) {
				told = append(told, sp.uri())
			}
		}
		got, handler := "", ""
		if s.rawUp.count() > hits {
			s.rawUp.mu.Lock()
			got = s.rawUp.hits[len(s.rawUp.hits)-1].uri
			s.rawUp.mu.Unlock()
			handler = r.Body[strings.LastIndex(r.Body, "[handler="):]
		}
		rows = append(rows, fmt.Sprintf("%-4s %-40q status %d  gate told %q  raw upstream got %q %s", pl.method, pl.target, r.Code, told, got, handler))
		if strings.Contains(handler, "PRIVILEGED") {
			t.Errorf("%s %q reached the privileged handler of the raw upstream as %q", pl.method, pl.target, got)
		}
		if got != "" && (!strings.HasPrefix(got, "/healthz") || !inNormalForm(got)) {
			t.Errorf("%s %q reached the raw upstream as %q", pl.method, pl.target, got)
		}
		if got != "" && s.spy != nil && len(told) > 0 && told[len(told)-1] != got {
			t.Errorf("%s %q: the gate was told %q but the upstream received %q", pl.method, pl.target, told[len(told)-1], got)
		}
		if pl.allowed && (got == "" || r.Code != 200 || !strings.Contains(handler, "health")) {
			t.Errorf("%s %q must reach the public handler: %d %q", pl.method, pl.target, r.Code, got)
		}
	}
	t.Logf("what each request became at the non-resolving upstream:\n%s", strings.Join(rows, "\n"))
}

func (u *upstream) countHits() int { return u.count() }
