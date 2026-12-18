package main

import (
	"strings"
	"testing"
)

// What a GET is answered with, by the headers a browser sends. Several rows come from what an installed web app sent
// behind a gate: a hidden iframe that navigated to an API path, a service worker that fetched the document, and the
// worker, manifest and API calls of the same app.
func TestWhichRequestsGetThePageAndWhichAPlainRefusal(t *testing.T) {
	e := newEnv(t)
	const html = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	for _, tc := range []struct {
		name string
		hdr  map[string]string
		page bool
	}{
		{"top-level navigation", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		{"navigation, no destination", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate"}, true},
		{"navigation with any Accept", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		{"document in another mode (standalone launch)", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "same-origin", "Sec-Fetch-Dest": "document"}, true},
		{"service worker re-fetching a navigation", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}, true},
		{"fetch asking for html, no destination", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "cors"}, true},
		{"no Fetch Metadata, Accept html", map[string]string{"Accept": html}, true},

		{"hidden iframe navigation", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		{"frame", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "frame"}, false},
		{"embed", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "embed"}, false},
		{"object", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "object"}, false},
		{"service worker script", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "same-origin", "Sec-Fetch-Dest": "serviceworker"}, false},
		{"manifest", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "manifest"}, false},
		{"image", map[string]string{"Accept": "image/avif,image/webp,*/*", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "image"}, false},
		{"script", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "script"}, false},
		{"api call", map[string]string{"Accept": "application/json", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}, false},
		{"fetch, any Accept", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}, false},
		{"no Fetch Metadata, Accept any", map[string]string{"Accept": "*/*"}, false},
		{"nothing at all", map[string]string{}, false},
	} {
		b := e.browser("198.51.100.7")
		got := b.send("GET", "/api/session?renew=1", tc.hdr)
		if got.Code != 403 {
			t.Errorf("%s: %d", tc.name, got.Code)
			continue
		}
		isPage := strings.Contains(got.Body, "<form") && got.H.Get("Content-Type") == "text/html; charset=utf-8"
		if isPage != tc.page {
			t.Errorf("%s: page=%v, want %v (%q)", tc.name, isPage, tc.page, got.Body)
		}
		if !tc.page && !isBare(got) {
			t.Errorf("%s: not a typed text refusal: %q %v", tc.name, got.Body, got.H)
		}
		if got.H.Get("Content-Disposition") != "" || got.H.Get("Content-Type") == "" || got.H.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", tc.name, got.H)
		}
	}
	// only GET is ever a page
	b := e.browser("198.51.100.7")
	for _, m := range []string{"POST", "PUT", "DELETE"} {
		if got := b.send(m, "/x", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}); !isBare(got) {
			t.Errorf("%s: %q", m, got.Body)
		}
	}
}

// Every refusal of the gate says what it is: a status text as text/plain, never a typeless empty body, whatever the
// reason (policy, block rule with its own status, outside the domain, refusal status from the configuration).
func TestEveryRefusalIsTypedAndHasABody(t *testing.T) {
	for _, status := range []int{403, 404, 451} {
		st := status
		e := newEnv(t, func(c *config) {
			c.RefusalStatus, c.BlockStatus = st, 451
			c.Rules = []rule{{ID: "no", Match: []string{"stats.example.com/admin"}, Action: "block"}}
		})
		b := e.browser("198.51.100.7")
		json := map[string]string{"Accept": "application/json"}
		for name, got := range map[string]reply{
			"refusal": b.send("GET", "/x", json),
			"block":   b.send("GET", "/admin", json),
			"post":    b.send("POST", "/x", json),
		} {
			want := st
			if name == "block" {
				want = 451
			}
			if got.Code != want || !isBare(got) {
				t.Errorf("status %d, %s: %d %q %v", st, name, got.Code, got.Body, got.H)
			}
		}
		b.host = "elsewhere.example.org"
		if got := b.send("GET", "/x", json); got.Code != st || !isBare(got) {
			t.Errorf("status %d outside the domain: %d %q", st, got.Code, got.Body)
		}
	}
}
