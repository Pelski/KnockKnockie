package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// refused knocks and has the phone refuse it; the browser has seen the refused page.
func refuse(t *testing.T, e *env, b *browser) request {
	t.Helper()
	r := b.knock("/")
	if code, msg := e.decide(r.ID, "deny", 0); code != 200 {
		t.Fatalf("deny: %d %s", code, msg)
	}
	if got := b.nav("/"); !strings.Contains(got.Body, "Not this time.") {
		t.Fatalf("the refused page: %s", got.Body)
	}
	return r
}

func TestUndoLiftsTheBlockAndTheBrowserCanAskAgain(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	r := refuse(t, e, b)
	// the refusal is in the state, with what the apps need to take it back
	st := e.state()
	var ent *entryView
	for i := range st.Entries {
		if st.Entries[i].RequestID != nil && *st.Entries[i].RequestID == r.ID {
			ent = &st.Entries[i]
		}
	}
	until := iso(e.clk.Now().Add(30 * time.Minute))
	if ent == nil || !ent.Undoable || ent.Challenge != r.Challenge || ent.BlockedUntil == nil || *ent.BlockedUntil != until || ent.Undone {
		t.Fatalf("the refusal in the history: %+v", ent)
	}
	if len(st.Blocked) != 1 || st.Blocked[0].RequestID != r.ID || st.Blocked[0].IP != "198.51.100.7" || st.Blocked[0].Until != until || st.Blocked[0].Challenge != r.Challenge {
		t.Fatalf("blocked: %+v", st.Blocked)
	}
	// the address cannot ask again
	other := e.browser("198.51.100.7")
	other.press(other.nav("/").Body)
	if n := len(e.rt.st.reqs); n != 1 {
		t.Fatalf("a refused address asked again: %d requests", n)
	}
	// a signature over anything else is refused, and so is one from another request's challenge
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, "wrong"))}); c != 403 || m != "bad_signature" {
		t.Errorf("wrong challenge: %d %s", c, m)
	}
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(endMessage(r.ID, r.Challenge))}); c != 403 || m != "bad_signature" {
		t.Errorf("another message: %d %s", c, m)
	}
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": "0b0f6c1e-5a55-4c7e-9d0a-3f1f2a6f9b11", "signature": "x"}); c != 404 || m != "unknown_request" {
		t.Errorf("unknown: %d %s", c, m)
	}
	var out struct{ Request requestView }
	if c := e.call("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, r.Challenge))}, &out); c != 200 || !out.Request.Undone || out.Request.State != "denied" {
		t.Fatalf("undo: %d %+v", c, out)
	}
	// nothing was approved, the browser is back at the landing page and can knock at once
	if len(e.rt.st.sessionList()) != 0 {
		t.Error("taking back must approve nothing")
	}
	got := b.nav("/")
	if got.Code != 403 || !strings.Contains(got.Body, "autofocus") || strings.Contains(got.Body, "Not this time.") {
		t.Fatalf("after the undo the browser sees the landing page: %d %s", got.Code, got.Body)
	}
	if p := b.press(got.Body); p.Code != 303 {
		t.Fatalf("press: %d", p.Code)
	}
	if n := len(e.rt.st.reqs); n != 2 {
		t.Errorf("the browser could not ask again: %d requests", n)
	}
	// the state tells what happened
	st = e.state()
	if len(st.Blocked) != 0 {
		t.Errorf("blocked after the undo: %+v", st.Blocked)
	}
	for _, en := range st.Entries {
		if en.RequestID != nil && *en.RequestID == r.ID && (en.Undoable || !en.Undone || en.UndoneAt == nil || en.UndoneBy == nil || *en.UndoneBy != "e2e phone" && *en.UndoneBy == "") {
			t.Errorf("the entry after the undo: %+v", en)
		}
	}
	// repeating it is harmless: the same answer, no second event
	if c := e.call("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, r.Challenge))}, &out); c != 200 || !out.Request.Undone {
		t.Errorf("a second undo: %d %+v", c, out)
	}
	if n := strings.Count(e.logbuf.String(), `"event":"request_undone"`); n != 1 {
		t.Errorf("one undo, one log line, got %d", n)
	}
}

func TestUndoNeedsABlockThatIsStillInForceAndARefusal(t *testing.T) {
	e := newEnv(t)
	// a request that is not refused
	pending := e.browser("198.51.100.8").knock("/")
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": pending.ID, "signature": e.phone.sign(undoMessage(pending.ID, pending.Challenge))}); c != 409 || m != "nothing_to_undo" {
		t.Errorf("pending: %d %s", c, m)
	}
	// a refusal whose block ran out
	b := e.browser("198.51.100.7")
	r := refuse(t, e, b)
	e.clk.Advance(31 * time.Minute)
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, r.Challenge))}); c != 409 || m != "nothing_to_undo" {
		t.Errorf("expired block: %d %s", c, m)
	}
	st := e.state()
	if len(st.Blocked) != 0 {
		t.Errorf("an expired block is not listed: %+v", st.Blocked)
	}
	for _, en := range st.Entries {
		if en.Undoable {
			t.Errorf("an expired block is not undoable: %+v", en)
		}
	}
	// a newer refusal of the same address replaces the block: only that one can be taken back
	r2 := refuse(t, e, e.browser("198.51.100.7"))
	if c, m := e.errorOf("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, r.Challenge))}); c != 409 || m != "nothing_to_undo" {
		t.Errorf("an older refusal: %d %s", c, m)
	}
	var out struct{ Request requestView }
	if c := e.call("POST", "/v1/undo", map[string]any{"requestId": r2.ID, "signature": e.phone.sign(undoMessage(r2.ID, r2.Challenge))}, &out); c != 200 {
		t.Errorf("the newer one: %d", c)
	}
}

func TestUndoByRelayAndByKeys(t *testing.T) {
	e := newEnv(t)
	_, relay := e.newKey("relay", scopeRelay)
	_, approver := e.newKey("bot", scopeApprove)
	_, admin := e.newKey("console", scopeAdmin)
	_, reader := e.newKey("reader", scopeRead)
	b := e.browser("198.51.100.7")
	r := refuse(t, e, b)
	body := func(sig string) map[string]any {
		return map[string]any{"requestId": r.ID, "keyId": e.phone.id, "signature": sig}
	}
	var out errBody
	if c := e.keyCall(reader, "POST", "/api/v1/undo", map[string]any{"requestId": r.ID}, &out); c != 403 {
		t.Errorf("a read key: %d %s", c, out.Error)
	}
	if c := e.keyCall(relay, "POST", "/api/v1/undo", map[string]any{"requestId": r.ID}, &out); c != 403 || out.Error != "signature_required" {
		t.Errorf("relay without a device: %d %s", c, out.Error)
	}
	if c := e.keyCall(relay, "POST", "/api/v1/undo", body(strings.Repeat("A", 86)), &out); c != 403 || out.Error != "bad_signature" {
		t.Errorf("forged: %d %s", c, out.Error)
	}
	if c := e.keyCall(approver, "POST", "/api/v1/undo", map[string]any{"requestId": r.ID, "signature": "x"}, &out); c != 400 {
		t.Errorf("a key of its own does not sign: %d %s", c, out.Error)
	}
	var ok struct{ Request requestView }
	if c := e.keyCall(relay, "POST", "/api/v1/undo", body(e.phone.sign(undoMessage(r.ID, r.Challenge))), &ok); c != 200 || !ok.Request.Undone {
		t.Fatalf("relayed undo: %d %+v", c, ok)
	}
	// an approve key and an admin key (the console) take a refusal back by themselves
	for name, tok := range map[string]string{"approve": approver, "admin": admin} {
		bb := e.browser("198.51.100.9")
		rr := refuse(t, e, bb)
		if c := e.keyCall(tok, "POST", "/api/v1/undo", map[string]any{"requestId": rr.ID}, &ok); c != 200 || !ok.Request.Undone {
			t.Errorf("%s key: %d %+v", name, c, ok)
		}
		if got := bb.nav("/"); !strings.Contains(got.Body, "autofocus") {
			t.Errorf("%s key: the browser is not back at the landing page", name)
		}
	}
}

func TestUndoKeepsTheKnockLimitsOfTheAddress(t *testing.T) {
	e := newEnv(t, func(c *config) { c.Limits.IPLimit = 2 })
	_, admin := e.newKey("console", scopeAdmin)
	undo := func(r request) {
		t.Helper()
		var ok struct{ Request requestView }
		if c := e.keyCall(admin, "POST", "/api/v1/undo", map[string]any{"requestId": r.ID}, &ok); c != 200 {
			t.Fatalf("undo: %d", c)
		}
	}
	r1 := refuse(t, e, e.browser("198.51.100.7"))
	undo(r1)
	r2 := refuse(t, e, e.browser("198.51.100.7"))
	undo(r2)
	// two knocks in the window: the third is not made, whatever was taken back
	b := e.browser("198.51.100.7")
	b.press(b.nav("/").Body)
	if n := len(e.rt.st.reqs); n != 2 {
		t.Errorf("the limit of knocks per address still applies: %d requests", n)
	}
}

func TestUndoSendsItsWebhookEventOnce(t *testing.T) {
	e := newEnv(t)
	sink := newHookSink(t, nil)
	e.addHook(sink.srv.URL+"/in", "request.undone")
	e.startHooks()
	r := refuse(t, e, e.browser("198.51.100.7"))
	for i := 0; i < 2; i++ { // the second is the harmless repeat
		if c := e.call("POST", "/v1/undo", map[string]any{"requestId": r.ID, "signature": e.phone.sign(undoMessage(r.ID, r.Challenge))}, nil); c != 200 {
			t.Fatalf("undo: %d", c)
		}
	}
	waitFor(t, "the event", func() bool { return len(sink.got()) >= 1 })
	time.Sleep(150 * time.Millisecond)
	calls := sink.got()
	if len(calls) != 1 {
		t.Fatalf("%d deliveries, want one", len(calls))
	}
	var env struct {
		Event string
		Data  map[string]any
	}
	if err := json.Unmarshal(calls[0].body, &env); err != nil || env.Event != "request.undone" || env.Data["requestId"] != r.ID || env.Data["undoneBy"] != e.phone.id || env.Data["ip"] != "198.51.100.7" || env.Data["host"] != testHost {
		t.Errorf("request.undone: %s", calls[0].body)
	}
}
