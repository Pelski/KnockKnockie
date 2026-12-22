package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// verifyStatus asks the gate the way nginx's auth_request does (/verify/status): only 200 or 403 are possible.
func (b *browser) verifyStatus(method, uri string) reply {
	b.t.Helper()
	req := httptest.NewRequest("GET", "/verify/status", nil)
	b.describe(req, method, uri)
	b.cookieHeader(req)
	rec := httptest.NewRecorder()
	b.e.rt.gate.ServeHTTP(rec, req)
	return b.collect(rec.Result())
}

func reservedEnv(t *testing.T) *env {
	return newEnv(t, func(c *config) {
		c.Rules = []rule{
			{ID: "health", Match: []string{"stats.example.com/healthz"}, Action: "allow"},
			{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"},
		}
	})
}

// H1 of the second audit: a press is "POST <prefix><token>" and nothing else. Nothing under the prefix is ever
// answered with 2xx, whatever its ?r= names, so a proxy never forwards it to the app.
func TestNothingUnderTheReservedPrefixIsLetThrough(t *testing.T) {
	e := reservedEnv(t)
	b := e.browser("198.51.100.7")
	land := b.nav("/x")
	action := actionOf(t, land.Body)
	token := strings.TrimPrefix(strings.SplitN(action, "?", 2)[0], "/_w/")
	if token == "" {
		t.Fatal("no token")
	}
	paths := []string{
		"/_w/../admin/users", "/_w/../admin/users?r=/healthz", "/_w/" + token + "/x", "/_w/" + token + "/../admin", "/_w/" + token + "?r=/healthz",
		"/_W/" + token, "/_w", "/_w/", "/_w/%2e%2e/admin", "/_w/..%2fadmin", "/_w/./" + token, "//_w/" + token, "/_w/" + token + "%2f..%2fadmin",
		"/x/../_w/" + token, "/_w/.", "/_w/..", "/_w/a;b", "/_w/" + strings.Repeat("a", 200),
	}
	for _, path := range paths {
		for _, method := range []string{"POST", "GET", "PUT", "DELETE"} {
			for _, uri := range []string{path, path + "?r=/healthz"} {
				if strings.Contains(path, "?r=") && uri != path {
					continue
				}
				if r := b.send(method, uri, nil); r.Code/100 == 2 {
					t.Errorf("%s %s was let through: %d", method, uri, r.Code)
				}
				if r := b.verifyStatus(method, uri); r.Code != 403 && r.Code != 404 {
					t.Errorf("status mode %s %s: %d", method, uri, r.Code)
				}
			}
		}
	}
	// the same with a live session that covers the host
	b.admit(3600)
	for _, path := range paths {
		for _, method := range []string{"POST", "GET"} {
			if r := b.send(method, path+"?r=/healthz", nil); r.Code/100 == 2 {
				t.Errorf("with a session: %s %s was let through: %d", method, path, r.Code)
			}
		}
	}
	// and with a rule that allows everything
	e.setDoc(func(d *settingsDoc) {
		d.Rules = []rule{{ID: "all", Match: []string{"*"}, Action: "allow"}}
	})
	for _, path := range paths {
		if r := b.send("POST", path+"?r=/healthz", nil); r.Code/100 == 2 {
			t.Errorf("under an allow-everything rule: POST %s was let through: %d", path, r.Code)
		}
		if r := b.send("GET", path, nil); r.Code/100 == 2 {
			t.Errorf("under an allow-everything rule: GET %s was let through: %d", path, r.Code)
		}
	}
	if r := b.send("GET", "/anything", nil); r.Code != 200 {
		t.Errorf("an allow-everything rule still allows other paths: %d", r.Code)
	}
}

func TestAPressForAnAllowedPageIsSentBackNotAllowed(t *testing.T) {
	e := reservedEnv(t)
	b := e.browser("198.51.100.7")
	land := b.nav("/x")
	token := strings.TrimPrefix(strings.SplitN(actionOf(t, land.Body), "?", 2)[0], "/_w/")
	// the target is a public path: the press is answered with a redirect there, never with 200
	if r := b.send("POST", "/_w/"+token+"?r=/healthz", nil); r.Code != 303 || r.H.Get("Location") != "/healthz" {
		t.Errorf("press for an allowed page: %d %q", r.Code, r.H.Get("Location"))
	}
	if r := b.verifyStatus("POST", "/_w/"+token+"?r=/healthz"); r.Code != 403 {
		t.Errorf("press for an allowed page in status mode: %d", r.Code)
	}
	if len(e.rt.st.reqs) != 0 {
		t.Error("a press for an allowed page creates no request")
	}
	// a blocked target is not pressed: back to it, where the refused page waits (the ticket is spent on that)
	if r := b.send("POST", "/_w/"+token+"?r=/admin", nil); r.Code != 303 || r.H.Get("Location") != "/admin" || len(e.rt.st.reqs) != 0 {
		t.Errorf("press for a blocked page: %d %q", r.Code, r.H.Get("Location"))
	}
	land = b.nav("/x")
	token = strings.TrimPrefix(strings.SplitN(actionOf(t, land.Body), "?", 2)[0], "/_w/")
	// a target inside the prefix is replaced by /
	if r := b.send("POST", "/_w/"+token+"?r=/_w/x", nil); r.Code != 303 || r.H.Get("Location") != "/" {
		t.Errorf("press for a target in the prefix: %d %q", r.Code, r.H.Get("Location"))
	}
	// a normal press still works
	if p := b.press(land.Body); p.Code != 303 {
		t.Errorf("a normal press: %d", p.Code)
	}
	if len(e.rt.st.reqs) != 1 {
		t.Errorf("requests: %d", len(e.rt.st.reqs))
	}
}

// The history keeps the reserved prefix, never the CSRF token that follows it.
func TestHistoryNeverHoldsTheCSRFToken(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	land := b.nav("/x")
	token := strings.TrimPrefix(strings.SplitN(actionOf(t, land.Body), "?", 2)[0], "/_w/")
	b.send("POST", "/_w/"+token+"x?r=/", nil)   // a wrong token: recorded as a refused attempt
	b.send("GET", "/_w/"+token, nil)            // not a press
	b.verifyStatus("POST", "/_w/"+token+"?r=/") // status mode records nothing
	b.send("POST", "/_w/"+token+"?r=/x", nil)   // the real press
	e.rt.st.mu.Lock()
	defer e.rt.st.mu.Unlock()
	saw := false
	for _, a := range e.rt.st.attempts {
		if strings.Contains(a.Path, token) {
			t.Errorf("the history holds the token: %+v", a)
		}
		if a.Path == "/_w/" {
			saw = true
		}
	}
	for _, r := range e.rt.st.reqs {
		if strings.Contains(r.Path, token) || r.Path != "/x" {
			t.Errorf("request path %q", r.Path)
		}
	}
	if !saw {
		t.Error("the refused press should be in the history as the prefix")
	}
}

// M1: an ambiguous path on a host with narrower apps is for an unknown app. A host-wide grant does not cover it, a
// grant for everything does, and nobody can knock for it.
func TestAmbiguousPathOnAHostWithAppsNeedsAnEverythingGrant(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Apps = []app{
			{ID: "grafana", Name: "Grafana", Match: []string{"stats.example.com/grafana"}},
			{ID: "prometheus", Name: "Prometheus", Match: []string{"stats.example.com/prometheus"}},
		}
	})
	hostApp := e.browser("198.51.100.7")
	hostApp.admit(3600) // approved for the implicit app stats.example.com
	for _, path := range []string{"/x/..%2fgrafana/a", "/x/%2e%2e/grafana/a", "/Grafana/a", "/grafana%2fa", "/x//../grafana/a", "/x%252fgrafana"} {
		if r := hostApp.at(testHost, path); r.Code/100 == 2 {
			t.Errorf("%s: a host-wide grant covered an ambiguous path: %d", path, r.Code)
		}
	}
	if r := hostApp.at(testHost, "/x/y"); r.Code != 200 {
		t.Errorf("an ordinary path of the host app: %d", r.Code)
	}
	// nobody can knock for it: a navigation gets a bare refusal, not the landing page, and no request is made
	n := len(e.rt.st.reqs)
	nav := e.browser("198.51.100.8").nav("/x/..%2fgrafana/a")
	if nav.Code != 403 || strings.Contains(nav.Body, "autofocus") || !isBare(nav) || len(e.rt.st.reqs) != n {
		t.Errorf("an uncertain path offered a knock: %d %q", nav.Code, nav.Body)
	}
	all := e.browser("198.51.100.9")
	all.admitScope(3600, scopeAll)
	if r := all.at(testHost, "/x/..%2fgrafana/a"); r.Code != 200 {
		t.Errorf("a grant for everything covers an uncertain path: %d", r.Code)
	}
}

func TestFragmentsAndCaseVariantsCannotReachPastRules(t *testing.T) {
	e := reservedEnv(t)
	b := e.browser("198.51.100.7")
	for _, path := range []string{"/healthz#/../admin", "/healthz#", "/admin#x", "/ADMIN", "/Admin/x"} {
		r := b.at(testHost, path)
		if r.Code/100 == 2 {
			t.Errorf("%s: %d", path, r.Code)
		}
	}
	if r := b.at(testHost, "/healthz"); r.Code != 200 {
		t.Errorf("/healthz: %d", r.Code)
	}
	if r := b.at(testHost, "/ADMIN"); r.Code != 403 {
		t.Errorf("a case variant of a blocked path is refused (block status here is the default 403): %d", r.Code)
	}
}
