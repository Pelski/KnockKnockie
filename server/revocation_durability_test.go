package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// failStateFile makes writes of one state file fail (a directory stands where the file belongs, so the atomic rename
// cannot succeed) while every other file keeps working. The returned func brings the old file back: the disk works.
func failStateFile(t *testing.T, dir, name string) (heal func()) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.Rename(p, p+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		os.Remove(p)
		if err := os.Rename(p+".old", p); err != nil {
			t.Fatal(err)
		}
	}
}

// adminDo calls an admin handler directly; the answer is the status and the "error" code ("" on success).
func adminDo(h http.HandlerFunc, method, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	var out struct {
		Error string `json:"error"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Error
}

func fileHolds(t *testing.T, dir, name, needle string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), needle)
}

// A device removal writes devices.json first and sessions.json after it. When only the second fails the removal is not
// done: every retry keeps answering storage_error (never "unknown device"), and the first one after the disk works
// succeeds, with both files agreeing after a restart.
func TestDeviceRemovalIsNotDoneUntilTheSessionsFileIsToo(t *testing.T) {
	remove := map[string]func(e *env) (int, string){
		"admin by id": func(e *env) (int, string) {
			return adminDo(e.rt.admin.deviceRemove, "DELETE", "/devices/"+e.device.ID, "")
		},
		"admin by prefix": func(e *env) (int, string) {
			return adminDo(e.rt.admin.deviceRemove, "DELETE", "/devices/"+e.device.ID[:6], "")
		},
		"the device itself": func(e *env) (int, string) {
			return e.errorOf("DELETE", "/v1/device", nil)
		},
	}
	for name, call := range remove {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			b := e.browser("198.51.100.7")
			b.admit(3600)
			if len(e.rt.st.sessionList()) != 1 {
				t.Fatal("no session to revoke")
			}
			sess := e.rt.st.sessionList()[0]
			e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
			heal := failStateFile(t, e.dir, "sessions.json")

			for i := range 3 {
				if code, msg := call(e); code != 500 || msg != errStorage {
					t.Fatalf("attempt %d: %d %q, want storage_error", i, code, msg)
				}
			}
			if fileHolds(t, e.dir, "devices.json", e.device.ID) {
				t.Fatal("setup: devices.json was expected to be written without the device")
			}
			heal()
			if code, msg := call(e); code != 200 {
				t.Fatalf("the retry once the disk works: %d %q", code, msg)
			}
			if fileHolds(t, e.dir, "sessions.json", sess.ID) {
				t.Fatal("sessions.json still holds the session of the removed device")
			}
			if code, _ := call(e); code != 404 && code != 401 {
				t.Fatalf("once it is durable the device is plainly gone: %d", code)
			}
			e.crash()
			if len(e.rt.st.listDevices()) != 0 {
				t.Fatal("the removed device came back after a restart")
			}
			if len(e.rt.st.sessionList()) != 0 {
				t.Fatal("the session the device let in came back after a restart")
			}
		})
	}
}

// The same for an integration key: keys.json is written first, the sessions it let in after.
func TestKeyRemovalIsNotDoneUntilTheSessionsFileIsToo(t *testing.T) {
	e := newEnv(t)
	k, _, err := e.rt.st.createKey("ci", []string{scopeApprove})
	if err != nil {
		t.Fatal(err)
	}
	e.rt.st.mu.Lock()
	sess := &session{ID: "s1", TokenHash: "h1", ExpiresAt: e.clk.Now().Add(time.Hour),
		Grants: []grant{{App: "*", ApprovedBy: keyApproverTag + k.ID, ExpiresAt: e.clk.Now().Add(time.Hour)}}}
	e.rt.st.sessions[sess.ID] = sess
	e.rt.st.byToken[sess.TokenHash] = sess
	e.rt.st.mu.Unlock()
	e.rt.st.persist(fKeys | fSessions | fRequests)
	heal := failStateFile(t, e.dir, "sessions.json")
	for i := range 3 {
		if found, err := e.rt.st.removeKey(k.ID); !found || err == nil {
			t.Fatalf("attempt %d: found=%v err=%v", i, found, err)
		}
	}
	heal()
	if found, err := e.rt.st.removeKey(k.ID); !found || err != nil {
		t.Fatalf("the retry once the disk works: found=%v err=%v", found, err)
	}
	if fileHolds(t, e.dir, "sessions.json", `"s1"`) {
		t.Fatal("sessions.json still holds the session of the removed key")
	}
	if found, _ := e.rt.st.removeKey(k.ID); found {
		t.Fatal("once it is durable the key is plainly gone")
	}
	e.crash()
	if len(e.rt.st.sessionList()) != 0 {
		t.Fatal("the session of the removed key came back after a restart")
	}
}

// Ending a session writes sessions.json; a failed write answers storage_error to every retry, and the retry that
// reaches the disk is a success, not "unknown session".
func TestSessionEndingIsNotDoneUntilItIsDurable(t *testing.T) {
	setup := func(t *testing.T) (*env, session, func()) {
		e := newEnv(t)
		b := e.browser("198.51.100.7")
		b.admit(3600)
		e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
		return e, e.rt.st.sessionList()[0], failStateFile(t, e.dir, "sessions.json")
	}
	reloaded := func(e *env) {
		e.crash()
		if n := len(e.rt.st.sessionList()); n != 0 {
			t.Fatalf("the ended session came back after a restart: %d", n)
		}
	}

	t.Run("signed by a device", func(t *testing.T) {
		e, sess, heal := setup(t)
		body := map[string]any{"sessionId": sess.ID, "signature": e.phone.sign(endMessage(sess.ID, sess.Challenge))}
		for i := range 3 {
			if code, msg := e.errorOf("POST", "/v1/endings", body); code != 500 || msg != errStorage {
				t.Fatalf("attempt %d: %d %q", i, code, msg)
			}
		}
		bad := map[string]any{"sessionId": sess.ID, "signature": e.phone.sign(endMessage(sess.ID, "other"))}
		if code, msg := e.errorOf("POST", "/v1/endings", bad); code != 500 || msg != errStorage {
			t.Fatalf("a wrong signature while it is not durable: %d %q", code, msg)
		}
		heal()
		if code, msg := e.errorOf("POST", "/v1/endings", body); code != 200 {
			t.Fatalf("the retry once the disk works: %d %q", code, msg)
		}
		if code, msg := e.errorOf("POST", "/v1/endings", body); code != 404 || msg != errUnknownSession {
			t.Fatalf("once it is durable the session is gone: %d %q", code, msg)
		}
		reloaded(e)
	})

	t.Run("by the admin, by prefix", func(t *testing.T) {
		e, sess, heal := setup(t)
		end := func() (int, string) {
			return adminDo(e.rt.admin.sessionsEnd, "POST", "/sessions/end", `{"id":"`+sess.ID[:10]+`"}`)
		}
		for i := range 3 {
			if code, msg := end(); code != 500 || msg != errStorage {
				t.Fatalf("attempt %d: %d %q", i, code, msg)
			}
		}
		heal()
		if code, msg := end(); code != 200 {
			t.Fatalf("the retry once the disk works: %d %q", code, msg)
		}
		if code, _ := end(); code != 404 {
			t.Fatalf("once it is durable the session is gone: %d", code)
		}
		reloaded(e)
	})

	t.Run("end-all by the admin", func(t *testing.T) {
		e, _, heal := setup(t)
		for i := range 2 {
			if n, err := e.rt.st.adminEndAll(); err == nil {
				t.Fatalf("attempt %d: acknowledged (%d)", i, n)
			}
		}
		heal()
		if n, err := e.rt.st.adminEndAll(); err != nil || n != 1 {
			t.Fatalf("the retry must report what it ended: %d %v", n, err)
		}
		reloaded(e)
	})

	t.Run("end-all signed by a device", func(t *testing.T) {
		e, _, heal := setup(t)
		ts := e.clk.Now().Unix()
		body := map[string]any{"all": true, "timestamp": ts, "signature": e.phone.sign(endAllMessage(ts))}
		for i := range 3 { // devices.json takes the timestamp, sessions.json fails: the same signed call is not "stale"
			if code, msg := e.errorOf("POST", "/v1/endings", body); code != 500 || msg != errStorage {
				t.Fatalf("attempt %d: %d %q", i, code, msg)
			}
		}
		heal()
		if code, msg := e.errorOf("POST", "/v1/endings", body); code != 200 {
			t.Fatalf("the retry once the disk works: %d %q", code, msg)
		}
		if code, msg := e.errorOf("POST", "/v1/endings", body); code != 403 && code != 409 && code != 400 {
			t.Fatalf("once it is durable the same call is stale: %d %q", code, msg)
		}
		reloaded(e)
	})
}

// Ending one grant of a session that has two: the retry of the signed call (made over the challenge the ending
// replaced) keeps answering storage_error and then succeeds, and the grant stays gone after a restart.
func TestGrantEndingIsNotDoneUntilItIsDurable(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	b.host = "wiki.example.com"
	r := b.knock("/")
	e.decide(r.ID, "approve", 3600)
	b.nav("/")
	sess := e.rt.st.sessionList()[0]
	if len(sess.Grants) != 2 {
		t.Fatalf("setup: %d grants", len(sess.Grants))
	}
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
	heal := failStateFile(t, e.dir, "sessions.json")
	body := map[string]any{"sessionId": sess.ID, "appId": "wiki.example.com",
		"signature": e.phone.sign(endGrantMessage(sess.ID, sess.Challenge, "wiki.example.com"))}
	for i := range 3 {
		if code, msg := e.errorOf("POST", "/v1/endings", body); code != 500 || msg != errStorage {
			t.Fatalf("attempt %d: %d %q", i, code, msg)
		}
	}
	heal()
	if code, msg := e.errorOf("POST", "/v1/endings", body); code != 200 {
		t.Fatalf("the retry once the disk works: %d %q", code, msg)
	}
	if code, msg := e.errorOf("POST", "/v1/endings", body); code != 403 {
		t.Fatalf("once it is durable the same call no longer applies: %d %q", code, msg)
	}
	e.crash()
	list := e.rt.st.sessionList()
	if len(list) != 1 || len(list[0].Grants) != 1 || list[0].Grants[0].App == "wiki.example.com" {
		t.Fatalf("the ended grant came back after a restart: %+v", list)
	}
}
