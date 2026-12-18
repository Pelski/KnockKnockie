package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (e *env) describeOf(h map[string]string) (described, bool) {
	req := httptest.NewRequest("GET", "/verify", nil)
	for k, v := range h {
		req.Header.Set(k, v)
	}
	return e.rt.gate.describe(req)
}

// The three families of proxies describe the original request in their own headers; the gate understands all of
// them and agrees on what was asked.
func TestHeaderFamilies(t *testing.T) {
	e := newEnv(t)
	for _, tc := range []struct {
		name string
		h    map[string]string
	}{
		{"caddy forward_auth", map[string]string{
			"X-Forwarded-Method": "POST", "X-Forwarded-Host": "stats.example.com", "X-Forwarded-Uri": "/a/b?c=d", "X-Forwarded-For": "198.51.100.7",
			"X-Forwarded-Proto": "https",
		}},
		{"traefik ForwardAuth", map[string]string{
			"X-Forwarded-Method": "POST", "X-Forwarded-Host": "stats.example.com", "X-Forwarded-Uri": "/a/b?c=d", "X-Forwarded-For": "203.0.113.50, 198.51.100.7",
			"X-Forwarded-Proto": "https", "X-Forwarded-Port": "443",
		}},
		{"nginx auth_request", map[string]string{
			"X-Original-Method": "POST", "X-Original-URL": "https://stats.example.com/a/b?c=d", "X-Forwarded-For": "198.51.100.7",
		}},
		{"explicit headers", map[string]string{
			"X-KK-Method": "post", "X-KK-Host": "Stats.Example.com:443", "X-KK-Uri": "/a/b?c=d", "X-Forwarded-For": "198.51.100.7",
		}},
		{"explicit together with the proxy's own", map[string]string{
			"X-KK-Method": "POST", "X-KK-Host": "stats.example.com", "X-KK-Uri": "/a/b?c=d",
			"X-Forwarded-Method": "POST", "X-Forwarded-Host": "stats.example.com", "X-Forwarded-Uri": "/a/b?c=d",
			"X-Original-Method": "POST", "X-Original-URL": "http://stats.example.com/a/b?c=d", "X-Forwarded-For": "198.51.100.7",
		}},
	} {
		d, conflict := e.describeOf(tc.h)
		if conflict || d.method != "POST" || d.host != "stats.example.com" || d.uri != "/a/b?c=d" || d.ip != "198.51.100.7" {
			t.Errorf("%s: %+v conflict=%v", tc.name, d, conflict)
		}
	}
	// nothing but the request itself: the verify request's own method, the root path, no address
	d, conflict := e.describeOf(map[string]string{"X-Forwarded-Host": "stats.example.com"})
	if conflict || d.method != "GET" || d.uri != "/" || d.ip != "unknown" {
		t.Errorf("defaults: %+v", d)
	}
	// nginx: the URL may come without a path
	if d, _ := e.describeOf(map[string]string{"X-Original-URL": "https://stats.example.com?x=1"}); d.host != "stats.example.com" || d.uri != "/?x=1" {
		t.Errorf("original URL without a path: %+v", d)
	}
}

// A header the proxy does not overwrite is attacker-controlled. When two families disagree the request is refused.
func TestConflictingHeadersAreRefused(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Rules = []rule{{ID: "open", Match: []string{"open.example.com"}, Action: "allow"}} })
	for name, h := range map[string]map[string]string{
		"explicit host against the proxy's": {"X-Forwarded-Host": "stats.example.com", "X-KK-Host": "open.example.com"},
		"explicit uri":                      {"X-Forwarded-Host": "stats.example.com", "X-Forwarded-Uri": "/a", "X-KK-Uri": "/b"},
		"explicit method":                   {"X-Forwarded-Host": "stats.example.com", "X-Forwarded-Method": "GET", "X-KK-Method": "POST"},
		"nginx host against explicit":       {"X-Original-URL": "https://stats.example.com/", "X-KK-Host": "open.example.com"},
	} {
		req := httptest.NewRequest("GET", "/verify", nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		for k, v := range h {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		if rec.Code != 403 || rec.Body.String() != "Forbidden\n" {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if !strings.Contains(e.logbuf.String(), "gate_bad_request") {
		t.Error("a conflict must be logged")
	}
	// an unusable host is refused too
	b := e.browser("198.51.100.7")
	b.host = "not a host"
	if got := b.nav("/"); got.Code != 403 || !isBare(got) {
		t.Errorf("bad host: %d", got.Code)
	}
}

func TestClientAddressComesOnlyFromTheConfiguredHeader(t *testing.T) {
	e := newEnv(t)
	// an attacker can only prepend to X-Forwarded-For: the entry the nearest proxy appended is the last one
	d, _ := e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-Forwarded-For": "203.0.113.1, 203.0.113.9, 198.51.100.7"})
	if d.ip != "198.51.100.7" {
		t.Errorf("rightmost: %s", d.ip)
	}
	// X-KK-Ip is not trusted unless it is the configured header: it could be set by the visitor
	d, _ = e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-Forwarded-For": "198.51.100.7", "X-KK-Ip": "203.0.113.1"})
	if d.ip != "198.51.100.7" {
		t.Errorf("X-KK-Ip must not win over the configured header: %s", d.ip)
	}
	// a trusted network cannot be claimed with a header the gate does not trust
	e2 := newEnv(t, func(c *config) {
		c.Rules = []rule{{ID: "home", Match: []string{"*"}, From: []string{"203.0.113.0/24"}, Action: "allow"}}
	})
	b := e2.browser("198.51.100.7")
	if got := b.send("GET", "/x", map[string]string{"X-KK-Ip": "203.0.113.1", "Accept": "application/json"}); got.Code != 403 {
		t.Errorf("spoofed trusted address passed: %d", got.Code)
	}
	// configured to X-KK-Ip (nginx example): that header is the address
	e3 := newEnv(t, func(c *config) { c.ClientIPHeader = "X-KK-Ip" })
	d, _ = e3.describeOf(map[string]string{"X-Original-URL": "https://" + testHost + "/", "X-KK-Ip": "198.51.100.7"})
	if d.ip != "198.51.100.7" {
		t.Errorf("configured X-KK-Ip: %s", d.ip)
	}
	// hops: two proxies in front of the gate
	e4 := newEnv(t, func(c *config) { c.ClientIPHops = 2 })
	d, _ = e4.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-Forwarded-For": "203.0.113.2, 198.51.100.7, 192.0.2.1"})
	if d.ip != "198.51.100.7" {
		t.Errorf("hops=2: %s", d.ip)
	}
	if d, _ = e4.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-Forwarded-For": "198.51.100.7"}); d.ip != "unknown" {
		t.Errorf("fewer entries than hops must be unknown: %s", d.ip)
	}
	// garbage is "unknown", never a crash, and IPv4-mapped IPv6 is unmapped
	for in, want := range map[string]string{"not-an-ip": "unknown", "": "unknown", "::ffff:198.51.100.7": "198.51.100.7", "2001:DB8::1": "2001:db8::1", " 198.51.100.7 ": "198.51.100.7"} {
		if d, _ = e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "X-Forwarded-For": in}); d.ip != want {
			t.Errorf("%q: %s, want %s", in, d.ip, want)
		}
	}
}

func TestCountryHeader(t *testing.T) {
	e := newEnv(t, func(c *config) { c.CountryHeader = "CF-IPCountry" })
	d, _ := e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "CF-IPCountry": "pl"})
	if d.country != "PL" {
		t.Errorf("country: %q", d.country)
	}
	for _, bad := range []string{"<script>", "PL\x00", strings.Repeat("A", 20)} {
		if d, _ := e.describeOf(map[string]string{"X-Forwarded-Host": testHost, "CF-IPCountry": bad}); d.country != "" {
			t.Errorf("accepted country %q", bad)
		}
	}
}

// ---- the page mode: a proxy (nginx auth_request) that cannot return the verify response sends the refusal and the
// reserved prefix to /page.

type pageBrowser struct {
	*browser
}

func (b pageBrowser) page(method, uri string, hdr map[string]string) reply {
	b.t.Helper()
	req := httptest.NewRequest(method, "/page", nil)
	req.Header.Set(secretHdr, testSecret)
	req.Header.Set("X-Original-Method", method)
	req.Header.Set("X-Original-URL", "https://"+b.host+uri)
	req.Header.Set("X-Forwarded-For", b.ip)
	req.Header.Set("User-Agent", b.ua)
	b.cookieHeader(req)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	b.e.rt.gate.ServeHTTP(rec, req)
	return b.collect(rec.Result())
}

func (b pageBrowser) nav(uri string) reply {
	return b.page("GET", uri, map[string]string{"Sec-Fetch-Mode": "navigate", "Accept": "text/html"})
}

func TestPageMode(t *testing.T) {
	e := newEnv(t)
	b := pageBrowser{e.browser("198.51.100.7")}

	land := b.nav("/docs?a=1")
	if land.Code != 403 || !strings.Contains(land.Body, "autofocus") || b.cookies["__Host-wt"] == "" || land.H.Get("X-W") != "1" {
		t.Fatalf("landing via /page: %d %s", land.Code, land.Body)
	}
	if !strings.Contains(land.Body, `action="/_w/`) {
		t.Fatal("the press must go to the reserved prefix")
	}
	p := b.page("POST", html2(actionOf(t, land.Body)), nil)
	if p.Code != 303 || p.H.Get("Location") != "https://stats.example.com/docs?a=1" {
		t.Fatalf("press via /page: %d %q", p.Code, p.H.Get("Location"))
	}
	r := e.onlyRequest()
	if r.Host != testHost || r.IP != "198.51.100.7" {
		t.Fatalf("request: %+v", r)
	}
	if w := b.nav("/docs?a=1"); w.Code != 403 || !strings.Contains(w.Body, "refresh") {
		t.Fatalf("waiting via /page: %d", w.Code)
	}
	e.decide(r.ID, "approve", 3600)
	got := b.nav("/docs?a=1")
	if got.Code != 303 || got.H.Get("Location") != "https://stats.example.com/docs?a=1" || cookieLine(got, "__Secure-w") == "" {
		t.Fatalf("collect via /page: %d %v", got.Code, got.H)
	}
	// a request inside the reserved prefix is never let in, not even with a valid session: it gets the landing page
	back := b.page("GET", "/_w/whatever", map[string]string{"Sec-Fetch-Mode": "navigate"})
	if back.Code != 403 || !strings.Contains(back.Body, "autofocus") {
		t.Fatalf("a request in the reserved prefix on /page: %d %q", back.Code, back.H.Get("Location"))
	}
	if back := b.page("GET", "/docs", nil); back.Code != 303 || back.H.Get("Location") != "https://stats.example.com/docs" {
		t.Fatalf("allowed: %d %q", back.Code, back.H.Get("Location"))
	}
}

func html2(s string) string { return strings.ReplaceAll(s, "&amp;", "&") }

func TestPageModeNeedsTheSecretAndHostRules(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Rules = []rule{{ID: "open", Match: []string{"open.example.com"}, Action: "allow"}} })
	b := pageBrowser{e.browser("198.51.100.7")}
	req := httptest.NewRequest("GET", "/page", nil)
	req.Header.Set("X-Original-URL", "https://"+testHost+"/")
	rec := httptest.NewRecorder()
	e.rt.gate.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("/page without the secret: %d", rec.Code)
	}
	b.host = "open.example.com"
	if got := b.nav("/x"); got.Code != 303 || got.H.Get("Location") != "https://open.example.com/x" {
		t.Fatalf("excluded host via /page: %d", got.Code)
	}
	b.host = "elsewhere.example.org"
	if got := b.nav("/"); got.Code != 403 || !isBare(got) {
		t.Fatalf("outside the domain via /page: %d", got.Code)
	}
}

func TestVerifyAnyMethodIsAccepted(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	for _, m := range []string{"GET", "POST", "PUT", "DELETE", "HEAD", "OPTIONS", "PATCH"} {
		req := httptest.NewRequest(m, "/verify", nil)
		b.describe(req, "GET", "/x")
		req.Header.Del("X-Forwarded-Method")
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Errorf("%s /verify: %d", m, rec.Code)
		}
	}
	_ = http.MethodGet
}

// Traefik's ForwardAuth resolves a relative Location against the gate's own address before the visitor sees it, so the
// gate sends absolute ones when it knows the scheme and the host as the visitor wrote it.
func TestRedirectsAreAbsoluteWhenTheProxyTellsTheOrigin(t *testing.T) {
	n := 0
	press := func(e *env, extra map[string]string) string {
		t.Helper()
		n++
		b := e.browser("198.51.100." + itoa(n))
		land := b.nav("/a?b=1")
		hdr := map[string]string{}
		for k, v := range extra {
			hdr[k] = v
		}
		return b.send("POST", actionOf(t, land.Body), hdr).H.Get("Location")
	}
	e := newEnv(t)
	for name, tc := range map[string]struct {
		hdr  map[string]string
		want string
	}{
		"no scheme known":   {nil, "/a?b=1"},
		"caddy and traefik": {map[string]string{"X-Forwarded-Proto": "https"}, "https://stats.example.com/a?b=1"},
		"with a port":       {map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "Stats.Example.com:8443"}, "https://stats.example.com:8443/a?b=1"},
		"plain http":        {map[string]string{"X-Forwarded-Proto": "http"}, "http://stats.example.com/a?b=1"},
		"proto chain":       {map[string]string{"X-Forwarded-Proto": "https, http"}, "https://stats.example.com/a?b=1"},
		"garbage scheme":    {map[string]string{"X-Forwarded-Proto": "javascript"}, "/a?b=1"},
		"host with junk":    {map[string]string{"X-Forwarded-Proto": "https", "X-Forwarded-Host": "stats.example.com/evil"}, ""}, // not a host: refused outright
	} {
		if got := press(e, tc.hdr); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	forced := newEnv(t, func(c *config) { c.PublicScheme = "https" })
	if got := press(forced, nil); got != "https://stats.example.com/a?b=1" {
		t.Errorf("public_scheme=https: %q", got)
	}
	rel := newEnv(t, func(c *config) { c.PublicScheme = "relative" })
	if got := press(rel, map[string]string{"X-Forwarded-Proto": "https"}); got != "/a?b=1" {
		t.Errorf("public_scheme=relative: %q", got)
	}
	// nothing the visitor controls can make the redirect leave the host
	for i, host := range []string{"evil.example.net", "stats.example.com@evil.example.net", "stats.example.com.evil.net"} {
		b := e.browser("198.51.101." + itoa(i+1))
		b.host = "stats.example.com"
		land := b.nav("/")
		got := b.send("POST", actionOf(t, land.Body), map[string]string{"X-Forwarded-Proto": "https", "X-KK-Host": host}).H.Get("Location")
		if strings.Contains(got, "evil") {
			t.Errorf("redirect to %q for host %q", got, host)
		}
	}
}

// nginx's auth_request accepts only 2xx, 401 and 403 from the auth endpoint: on /verify/status the gate answers
// allow or refuse and does nothing else, and /page does the rest.
func TestVerifyStatusMode(t *testing.T) {
	e := newEnv(t)
	b := pageBrowser{e.browser("198.51.100.7")}
	status := func(cookies bool, extra map[string]string) reply {
		req := httptest.NewRequest("GET", "/verify/status", nil)
		req.Header.Set(secretHdr, testSecret)
		req.Header.Set("X-Original-Method", "GET")
		req.Header.Set("X-Original-URL", "https://"+b.host+"/docs")
		req.Header.Set("X-Forwarded-For", b.ip)
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Accept", "text/html")
		if cookies {
			b.cookieHeader(req)
		}
		for k, v := range extra {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		e.rt.gate.ServeHTTP(rec, req)
		return b.collect(rec.Result())
	}
	// a stranger: a plain 403, no page, no ticket, nothing recorded
	if got := status(true, nil); got.Code != 403 || !isBare(got) || len(b.cookies) != 0 || len(e.rt.st.attempts) != 0 {
		t.Fatalf("stranger: %d %q %v", got.Code, got.Body, b.cookies)
	}
	// /page shows the page and counts it
	land := b.nav("/docs")
	if land.Code != 403 || !strings.Contains(land.Body, "autofocus") || len(e.rt.st.attempts) != 1 {
		t.Fatalf("page: %d", land.Code)
	}
	b.page("POST", html2(actionOf(t, land.Body)), nil)
	r := e.onlyRequest()
	e.decide(r.ID, "approve", 600)
	// an approval is not consumed by the verify call (that would be a 303 nginx cannot relay) but by /page
	if got := status(true, nil); got.Code != 403 || cookieLine(got, "__Secure-w") != "" {
		t.Fatalf("verify with an approval waiting: %d", got.Code)
	}
	if e.rt.st.reqByID(r.ID).Consumed {
		t.Fatal("the verify call consumed the approval")
	}
	got := b.nav("/docs")
	if got.Code != 303 || cookieLine(got, "__Secure-w") == "" {
		t.Fatalf("/page collects: %d", got.Code)
	}
	// with the session cookie the verify call lets the request through
	if got := status(true, nil); got.Code != 200 {
		t.Fatalf("session: %d", got.Code)
	}
	// and the other allow paths work as usual
	cli := randomSigner(t)
	e.pair(cli, "ci", "android", false, testHost)
	if got := status(false, map[string]string{"X-KK-Pass": cli.pass(testHost, e.clk.Now().Unix())}); got.Code != 200 {
		t.Fatalf("pass: %d", got.Code)
	}
	// /page always shows its pages
	req := httptest.NewRequest("GET", "/page", nil)
	req.Header.Set(secretHdr, testSecret)
	req.Header.Set("X-Original-URL", "https://"+b.host+"/")
	req.Header.Set("X-Forwarded-For", "198.51.100.99")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	rec := httptest.NewRecorder()
	e.rt.gate.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "autofocus") {
		t.Fatal("/page must always show its pages")
	}
}
