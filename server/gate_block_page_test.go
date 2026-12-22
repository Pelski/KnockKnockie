package main

import (
	"strings"
	"testing"
)

// A browser on a blocked path is not told so: it sees the landing page, and Space shows the refused page, with no
// request, no push and nothing to approve. The proxy and anything that is no navigation still get the bare status.
func TestABlockedBrowserSeesTheLandingPageAndAPressIsRefused(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Rules = []rule{{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"}}
		c.BlockStatus = 451
	})
	b := e.browser("198.51.100.7")

	land := b.nav("/admin")
	if land.Code != 403 || !strings.Contains(land.Body, "<form") || isBare(land) {
		t.Fatalf("landing on a blocked path: %d %q", land.Code, land.Body)
	}
	pressed := b.press(land.Body)
	if pressed.Code != 303 || pressed.H.Get("Location") != "/admin" {
		t.Fatalf("press: %d %s", pressed.Code, pressed.H.Get("Location"))
	}
	refused := b.nav("/admin")
	if refused.Code != 403 || !strings.Contains(refused.Body, `class="c d"`) || strings.Contains(refused.Body, "<form") {
		t.Fatalf("after the press the refused page: %d %q", refused.Code, refused.Body)
	}
	if again := b.nav("/admin"); again.Body != refused.Body {
		t.Error("the refused page looks the same on a refresh")
	}
	e.rt.st.mu.Lock()
	n := len(e.rt.st.reqs)
	e.rt.st.mu.Unlock()
	if n != 0 {
		t.Fatalf("a blocked press creates no request, have %d", n)
	}

	// the mark is for the blocked path only: elsewhere on the host the browser can knock as usual
	if r := b.knock("/"); r.Path != "/" {
		t.Fatalf("knock elsewhere: %+v", r)
	}

	// a press without a valid ticket goes back to a fresh landing page
	other := e.browser("198.51.100.8")
	forged := other.send("POST", "/_w/AAAA?r=/admin", nil)
	if forged.Code != 303 {
		t.Fatalf("forged press: %d", forged.Code)
	}
	if page := other.nav("/admin"); !strings.Contains(page.Body, "<form") {
		t.Fatal("a forged press shows the refused page")
	}

	// not a page: the configured status, bare; the proxy's status mode: 403
	if r := b.send("GET", "/admin", map[string]string{"Sec-Fetch-Dest": "image"}); r.Code != 451 || !isBare(r) {
		t.Errorf("a resource on a blocked path: %d", r.Code)
	}
	if r := b.verifyStatus("GET", "/admin"); r.Code != 403 {
		t.Errorf("status mode: %d", r.Code)
	}
	// a valid session does not help against a block
	in := e.browser("198.51.100.11")
	in.admitScope(3600, scopeAll)
	if r := in.nav("/admin"); r.Code == 200 || r.Code == 303 {
		t.Errorf("a session on a blocked path: %d", r.Code)
	}
}

// The refused mark is no ticket and a ticket is no refused mark: neither can be turned into the other.
func TestTheRefusedMarkAndTheTicketAreNotInterchangeable(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.Rules = []rule{{ID: "no-admin", Match: []string{"stats.example.com/admin"}, Action: "block"}}
	})
	b := e.browser("198.51.100.7")
	land := b.nav("/admin")
	b.press(land.Body)
	mark := b.cookies["__Host-wt"]
	if mark == "" {
		t.Fatal("no mark")
	}
	// the mark used as a ticket for a press on an open path does nothing
	open := e.browser("198.51.100.9")
	page := open.nav("/")
	open.cookies["__Host-wt"] = mark
	if r := open.press(page.Body); r.Code != 303 {
		t.Fatalf("press: %d", r.Code)
	}
	e.rt.st.mu.Lock()
	n := len(e.rt.st.reqs)
	e.rt.st.mu.Unlock()
	if n != 0 {
		t.Fatal("a refused mark served as a ticket")
	}
	// a fresh ticket does not show the refused page
	fresh := e.browser("198.51.100.10")
	fresh.nav("/admin")
	if r := fresh.nav("/admin"); !strings.Contains(r.Body, "<form") {
		t.Fatal("a plain ticket showed the refused page")
	}
}
