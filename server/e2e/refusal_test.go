//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// An installed web app behind the gate: a hidden iframe navigating to an API path, a service worker fetching the
// document, and its worker, manifest and API calls. The iframe and the API calls get a typed text refusal (an empty,
// typeless 403 was offered to the phone as a download), and the worker's fetch of the document gets the page.
func TestRefusalsAreTypedAndAWorkerFetchOfAPageGetsThePage(t *testing.T) {
	s := newSystem(t)
	s.start()
	v := s.visitor()
	v.host = wikiHost
	const html = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	for _, tc := range []struct {
		name, uri string
		hdr       map[string]string
		page      bool
	}{
		{"iframe", "/api/session?renew=1", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, false},
		{"worker fetch of the document", "/", map[string]string{"Accept": "text/html", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}, true},
		{"navigation", "/", map[string]string{"Accept": html, "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, true},
		{"worker script", "/sw.js", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "same-origin", "Sec-Fetch-Dest": "serviceworker"}, false},
		{"api call", "/api/session?probe=1", map[string]string{"Accept": "application/json", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "empty"}, false},
		{"manifest", "/manifest.webmanifest", map[string]string{"Accept": "*/*", "Sec-Fetch-Mode": "cors", "Sec-Fetch-Dest": "manifest"}, false},
	} {
		r := v.send("GET", tc.uri, tc.hdr, nil)
		if r.Code != 403 || r.Upstream {
			t.Errorf("%s: %d", tc.name, r.Code)
			continue
		}
		ct := r.Header.Get("Content-Type")
		if tc.page {
			if !strings.HasPrefix(ct, "text/html") || !strings.Contains(r.Body, "<form") {
				t.Errorf("%s: want the landing page, got %q %q", tc.name, ct, r.Body)
			}
		} else if ct != "text/plain; charset=utf-8" || !strings.Contains(r.Body, "Forbidden") {
			t.Errorf("%s: want a typed text refusal, got %q %q", tc.name, ct, r.Body)
		}
		if r.Header.Get("X-Content-Type-Options") != "nosniff" || r.Header.Get("Content-Disposition") != "" {
			t.Errorf("%s: headers %v", tc.name, r.Header)
		}
	}
}

// A refused knock: the waiting page gives way to the scattering dots and the refusal line.
func TestRefusedKnockShowsTheRefusedPage(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")
	v := s.visitor()
	v.host = wikiHost
	v.press(v.nav("/").Body)
	req := s.pendingFor(v.host)
	if r := v.nav("/"); !strings.Contains(r.Body, "Someone has been asked") {
		t.Fatalf("the waiting page: %q", r.Body)
	}
	if code, out := s.decideReq(req, "", "deny", 0); code != 200 {
		t.Fatalf("deny: %d %v", code, out)
	}
	r := v.nav("/")
	if r.Code != 403 || !strings.Contains(r.Body, "Not this time.") || !strings.Contains(r.Body, `class="c d"`) ||
		strings.Contains(r.Body, "<form") || !strings.Contains(r.Body, `content="12"`) || r.Upstream {
		t.Fatalf("the refused page: %d %q", r.Code, r.Body)
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "text/html") || !strings.Contains(r.Header.Get("Content-Security-Policy"), "style-src 'sha256-") {
		t.Errorf("headers: %v", r.Header)
	}

	// the address is blocked: a new browser cannot ask
	other := s.visitor()
	other.host = wikiHost
	other.press(other.nav("/").Body)
	if len(s.pending()) != 0 {
		t.Fatal("a refused address asked again")
	}
	// the phone takes the refusal back: nothing is approved, the browser is back at the landing page and asks again
	msg := "kk-undo-v1\n" + str(req, "id") + "\n" + str(req, "challenge")
	if code, out := s.signedAPI(s.phone, "POST", "/v1/undo", map[string]any{"requestId": str(req, "id"), "signature": s.phone.sign(msg)}); code != 200 {
		t.Fatalf("undo: %d %v", code, out)
	}
	if code, out := s.signedAPI(s.phone, "POST", "/v1/undo", map[string]any{"requestId": str(req, "id"), "signature": s.phone.sign(msg)}); code != 200 {
		t.Fatalf("a repeat of the undo: %d %v", code, out)
	}
	back := v.nav("/")
	if back.Code != 403 || !strings.Contains(back.Body, "autofocus") || strings.Contains(back.Body, "Not this time.") || back.Upstream {
		t.Fatalf("after the undo the browser sees the landing page: %d %q", back.Code, back.Body)
	}
	v.press(back.Body)
	if len(s.pending()) != 1 {
		t.Fatal("the browser could not ask again after the undo")
	}
	_, st := s.signedAPI(s.phone, "GET", "/v1/state", nil)
	if blocked, _ := st["blocked"].([]any); len(blocked) != 0 {
		t.Errorf("blocked after the undo: %v", blocked)
	}
}
