//go:build e2e

package e2e

import "testing"

const ssoHost = "id.example.test"

// The walk the owner met: a browser approved for one app is sent to the sign-in host, which must come along with the
// approval, while any other host still asks.
func TestSharedAppComesWithAnApproval(t *testing.T) {
	s := newSystem(t)
	s.start()
	s.pair(s.phone, "ios")

	v := s.visitor()
	v.host = ssoHost
	v.mustChallenge("/login") // no approval at all: the shared app is asked for like any other
	if len(s.pending()) != 0 {
		t.Fatal("a challenge alone must not create a knock")
	}

	v.host = appHost
	s.admit(v, "/docs/x", "app") // docs only
	v.mustPass("/docs/y")

	v.host = ssoHost
	v.mustPass("/login")
	v.mustPass("/callback?code=1")
	v.host = wikiHost
	v.mustChallenge("/") // another app still asks
	v.host = appHost
	v.mustChallenge("/other") // and so does the rest of the first host

	// the phone sees one grant, not a grant for the shared app
	_, st := s.signedAPI(s.phone, "GET", "/v1/state", nil)
	sessions, _ := st["sessions"].([]any)
	if len(sessions) != 1 {
		t.Fatalf("sessions: %v", st["sessions"])
	}
	grants, _ := sessions[0].(map[string]any)["grants"].([]any)
	if len(grants) != 1 {
		t.Fatalf("shared coverage must not appear as a grant: %v", grants)
	}

	// a browser that has no approval is not helped by someone else's
	other := s.visitor()
	other.host = ssoHost
	other.mustChallenge("/login")
}
