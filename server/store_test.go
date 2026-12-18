package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// restart closes the runtime and opens a new one on the same directory, as a process restart would.
func (e *env) restart() {
	e.t.Helper()
	e.rt.close()
	log := newLogger(e.logbuf, e.clk.Now)
	rt, err := newRuntime(e.cfg, log, e.clk.Now)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(rt.close)
	e.rt = rt
}

func TestStateRoundTrip(t *testing.T) {
	e := newEnv(t)
	cli := randomSigner(t)
	e.pair(cli, "ci", "android", false, "api.example.com")
	e.register(e.phone, "apns", apnsToken1)
	in := e.browser("198.51.100.7")
	in.admit(3600)
	pending := e.browser("198.51.100.8")
	pr := pending.knock("/x")
	e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "203.0.113.9", Path: "/", UA: "curl/8"})
	cookie := in.cookies["__Secure-w"]
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)

	e.restart()
	if got := e.rt.st.listDevices(); len(got) != 2 || !mustDevice(t, e, cli).Approve == false {
		t.Fatalf("devices: %+v", got)
	}
	d := mustDevice(t, e, e.phone)
	if d.Push == nil || d.Push.Token != apnsToken1 || !d.Approve || d.Name != "iPhone" {
		t.Fatalf("device after restart: %+v", d)
	}
	if c := mustDevice(t, e, cli); len(c.PassHosts) != 1 || c.Approve {
		t.Fatalf("pass device after restart: %+v", c)
	}
	// the phone still authenticates with its key, and sees the same things
	st := e.state()
	if len(st.Sessions) != 1 || len(st.Pending) != 1 || st.Pending[0].ID != pr.ID || len(st.Entries) < 1 {
		t.Fatalf("state after restart: %+v", st)
	}
	// the browser's cookie still works, and so does the waiting browser's ticket
	if got := in.send("GET", "/x", nil); got.Code != 200 || in.cookies["__Secure-w"] != cookie {
		t.Fatalf("session after restart: %d", got.Code)
	}
	if w := pending.nav("/x"); w.Code != 403 || !strings.Contains(w.Body, "refresh") {
		t.Fatalf("waiting browser after restart: %d", w.Code)
	}
	if code, _ := e.decide(pr.ID, "approve", 600); code != 200 {
		t.Fatal("deciding a request after restart")
	}
	if got := pending.nav("/x"); cookieLine(got, "__Secure-w") == "" {
		t.Fatal("collecting after restart")
	}
}

func TestSecretsAreNotStoredInTheClear(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
	cookie, ticket := b.cookies["__Secure-w"], ""
	for _, name := range []string{"devices.json", "sessions.json", "requests.json", "entries.json", "ticket.key"} {
		data, err := os.ReadFile(filepath.Join(e.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), cookie) {
			t.Errorf("%s holds the session cookie", name)
		}
		if ticket != "" && strings.Contains(string(data), ticket) {
			t.Errorf("%s holds a ticket", name)
		}
	}
	data, _ := os.ReadFile(filepath.Join(e.dir, "sessions.json"))
	if !strings.Contains(string(data), sha256hex(cookie)) {
		t.Error("the session is stored under the hash of its token")
	}
	for _, name := range []string{"devices.json", "sessions.json", "requests.json", "entries.json", "ticket.key", "state.lock"} {
		st, err := os.Stat(filepath.Join(e.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v", name, st.Mode().Perm())
		}
	}
	if st, _ := os.Stat(e.dir); st.Mode().Perm()&0o077 != 0 {
		t.Errorf("state directory mode %v", st.Mode().Perm())
	}
	if m, _ := filepath.Glob(filepath.Join(e.dir, ".tmp-*")); len(m) != 0 {
		t.Errorf("temporary files left behind: %v", m)
	}
}

// crash drops the process without its shutdown write and starts a new one on the same directory.
func (e *env) crash() {
	e.t.Helper()
	e.rt.lock.Close()
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		e.t.Fatal(err)
	}
	e.rt = rt
}

func TestEndedSessionStaysEndedAfterACrash(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	e.rt.st.persist(fSessions)
	sess := e.rt.st.sessionList()[0]
	if code, _ := e.errorOf("POST", "/v1/endings", map[string]any{"sessionId": sess.ID, "signature": e.phone.sign(endMessage(sess.ID, sess.Challenge))}); code != 200 {
		t.Fatal("end")
	}
	// a crash: no shutdown write, no saver tick: the file must already say so
	e.crash()
	if n := len(e.rt.st.sessionList()); n != 0 {
		t.Fatalf("an ended session came back after a crash: %d", n)
	}
	// the same for the admin's end-all and for unpairing
	b.admit(3600)
	e.rt.st.adminEndAll()
	e.crash()
	if n := len(e.rt.st.sessionList()); n != 0 {
		t.Fatalf("end-all did not reach the disk: %d", n)
	}
	e.rt.st.removeDevice(e.device.ID)
	e.crash()
	if len(e.rt.st.listDevices()) != 0 {
		t.Fatal("an unpaired device came back after a crash")
	}
}

func TestCorruptSessionsFileStartsClosed(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
	e.rt.close()
	if err := os.WriteFile(filepath.Join(e.dir, "sessions.json"), []byte(`{"version":1,"sessions":[{"id":"x"`), 0o600); err != nil {
		t.Fatal(err)
	}
	log := newLogger(e.logbuf, e.clk.Now)
	rt, err := newRuntime(e.cfg, log, e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.lock.Close()
	e.rt = rt
	if got := b.send("GET", "/x", nil); got.Code != 403 {
		t.Fatalf("a corrupt state file must not let anyone in: %d", got.Code)
	}
	if len(rt.st.sessionList()) != 0 {
		t.Fatal("sessions out of a corrupt file")
	}
	matches, _ := filepath.Glob(filepath.Join(e.dir, "sessions.json.corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("the corrupt file must be set aside, found %v", matches)
	}
	if !strings.Contains(e.logbuf.String(), "state_corrupt") {
		t.Fatal("not logged")
	}
	// the devices survive: the owner can still approve and end
	if _, ok := rt.st.deviceByKey(e.phone.id); !ok {
		t.Fatal("devices lost with the sessions file")
	}
}

func TestCorruptDevicesFileDropsSessionsToo(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	b.admit(3600)
	e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
	e.rt.close()
	os.WriteFile(filepath.Join(e.dir, "devices.json"), []byte("garbage"), 0o600)
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.lock.Close()
	if len(rt.st.listDevices()) != 0 || len(rt.st.sessionList()) != 0 {
		t.Fatal("with no devices nobody could end a session: none may be restored")
	}
	if !strings.Contains(e.logbuf.String(), "state_closed") {
		t.Fatal("not logged")
	}
}

func TestOtherCorruptFilesAreSetAside(t *testing.T) {
	for _, name := range []string{"requests.json", "entries.json"} {
		e := newEnv(t)
		e.browser("198.51.100.7").knock("/")
		e.rt.st.persist(fDevices | fSessions | fRequests | fEntries)
		e.rt.close()
		os.WriteFile(filepath.Join(e.dir, name), []byte(`{"version":2}`), 0o600) // a version we do not know
		rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m, _ := filepath.Glob(filepath.Join(e.dir, name+".corrupt-*")); len(m) != 1 {
			t.Errorf("%s not set aside", name)
		}
		if _, ok := rt.st.deviceByKey(e.phone.id); !ok {
			t.Errorf("%s: devices lost", name)
		}
		rt.lock.Close()
	}
}

func TestStateDirIsLocked(t *testing.T) {
	e := newEnv(t)
	if _, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now); err == nil || !strings.Contains(err.Error(), "already uses") {
		t.Fatalf("a second server on one state directory: %v", err)
	}
}

func TestTicketKeyIsStableAcrossRestarts(t *testing.T) {
	e := newEnv(t)
	key := append([]byte{}, e.rt.gate.ticketKey...)
	e.restart()
	if string(key) != string(e.rt.gate.ticketKey) {
		t.Fatal("tickets would not survive a restart")
	}
	// a damaged key file is replaced
	e.rt.close()
	os.WriteFile(filepath.Join(e.dir, "ticket.key"), []byte("short"), 0o600)
	log := newLogger(e.logbuf, e.clk.Now)
	rt, err := newRuntime(e.cfg, log, e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.lock.Close()
	if len(rt.gate.ticketKey) != 32 || string(rt.gate.ticketKey) == string(key) {
		t.Fatal("ticket key not regenerated")
	}
}

func TestRetentionAndCaps(t *testing.T) {
	e := newEnv(t, func(c *config) {
		c.MaxRequests = 4
		c.MaxSessions = 3
		c.EntriesRetention = time.Hour
		c.RequestsRetention = 2 * time.Hour
	})
	// requests: the oldest finished one makes room; pending ones are never evicted
	var ids []string
	for i := 0; i < 4; i++ {
		b := e.browser(testAddr(i))
		r := b.knock("/")
		ids = append(ids, r.ID)
		e.decide(r.ID, "deny", 0)
		e.clk.Advance(time.Second)
	}
	b := e.browser(testAddr(50))
	extra := b.knock("/")
	if len(e.rt.st.reqs) != 4 || e.rt.st.reqByID(ids[0]) != nil || e.rt.st.reqByID(extra.ID) == nil {
		t.Fatalf("%d requests; oldest kept: %v", len(e.rt.st.reqs), e.rt.st.reqByID(ids[0]) != nil)
	}
	// every slot pending: a new press is refused rather than growing the table
	e2 := newEnv(t, func(c *config) { c.MaxRequests = 2; c.Limits.IPLimit = 9 })
	e2.browser("198.51.100.77").knock("/")
	e2.browser(testAddr(2)).knock("/")
	nb := e2.browser(testAddr(3))
	nb.press(nb.nav("/").Body)
	if len(e2.rt.st.reqs) != 2 {
		t.Fatalf("%d requests with every slot pending", len(e2.rt.st.reqs))
	}

	// sessions: the oldest open one is replaced
	e3 := newEnv(t, func(c *config) { c.MaxSessions = 3 })
	var browsers []*browser
	for i := 0; i < 4; i++ {
		bb := e3.browser(testAddr(60 + i))
		bb.admit(3600)
		browsers = append(browsers, bb)
		e3.clk.Advance(time.Second)
	}
	if n := len(e3.rt.st.sessionList()); n != 3 {
		t.Fatalf("%d sessions, cap is 3", n)
	}
	if got := browsers[0].send("GET", "/x", nil); got.Code != 403 {
		t.Fatal("the oldest session should have been replaced")
	}
	if got := browsers[3].send("GET", "/x", nil); got.Code != 200 {
		t.Fatal("the newest session must work")
	}

	// entries: retention by age
	e4 := newEnv(t, func(c *config) { c.EntriesRetention = time.Hour })
	e4.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "203.0.113.1", Path: "/"})
	e4.clk.Advance(30 * time.Minute)
	e4.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "203.0.113.2", Path: "/"})
	e4.clk.Advance(40 * time.Minute)
	e4.rt.st.sweep()
	if n := len(e4.rt.st.attempts); n != 1 {
		t.Fatalf("%d entries after retention", n)
	}
	// finished requests: retention by age, but never shorter than the ticket's own life
	e5 := newEnv(t, func(c *config) { c.RequestsRetention = time.Minute })
	r := e5.browser("198.51.100.7").knock("/")
	e5.decide(r.ID, "deny", 0)
	e5.clk.Advance(5 * time.Minute)
	e5.rt.st.sweep()
	if e5.rt.st.reqByID(r.ID) == nil {
		t.Fatal("a request must be kept while its ticket is valid, or the ticket could press again")
	}
	e5.clk.Advance(time.Hour)
	e5.rt.st.sweep()
	if e5.rt.st.reqByID(r.ID) != nil {
		t.Fatal("old request not dropped")
	}
}

func TestAttemptsAreAggregated(t *testing.T) {
	e := newEnv(t)
	b := e.browser("198.51.100.7")
	for i := 0; i < 5; i++ {
		b.send("GET", "/x", nil)
	}
	b.nav("/")
	e.clk.Advance(time.Hour)
	b.send("GET", "/x", nil)
	st := e.state()
	var other []entryView
	for _, en := range st.Entries {
		if en.Kind == "other" {
			other = append(other, en)
		}
	}
	if len(other) != 2 || other[0].Count != 1 || other[1].Count != 5 {
		t.Fatalf("one aggregate per hour: %+v", other)
	}
	if !containsKind(st.Entries, "page") {
		t.Fatal("the landing page must be recorded")
	}
	// an IPv6 client rotating inside its /64 is one aggregate
	for i := 0; i < 5; i++ {
		e.rt.st.recordAttempt("other", clientInfo{Host: testHost, IP: "2001:db8:9:9::" + itoa(i+1), Path: "/"})
	}
	n := 0
	for _, a := range e.rt.st.attempts {
		if strings.HasPrefix(a.IP, "2001:db8:9:9:") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d aggregates for one /64", n)
	}
}

func TestWriteIsAtomic(t *testing.T) {
	dir := shortTempDir(t)
	path := filepath.Join(dir, "f.json")
	if err := writeFileAtomic(path, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(path, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "two" {
		t.Fatal("not replaced")
	}
	os.Chmod(dir, 0o500)
	defer os.Chmod(dir, 0o700)
	if os.Geteuid() != 0 {
		if err := writeFileAtomic(path, []byte("three")); err == nil {
			t.Fatal("writing into a read-only directory must fail")
		}
		if b, _ := os.ReadFile(path); string(b) != "two" {
			t.Fatal("a failed write damaged the old file")
		}
	}
}

func TestSaveFailureIsVisibleInHealth(t *testing.T) {
	e := newEnv(t)
	e.browser("198.51.100.7").knock("/")
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	os.Chmod(e.dir, 0o500)
	defer os.Chmod(e.dir, 0o700)
	if err := e.rt.st.saveIfNeeded(); err == nil {
		t.Fatal("expected a write error")
	}
	rec := doGet(e.rt.gate, "/healthz")
	if rec.Code != 503 {
		t.Fatalf("healthz with failing writes: %d", rec.Code)
	}
	os.Chmod(e.dir, 0o700)
	if err := e.rt.st.saveIfNeeded(); err != nil {
		t.Fatal(err)
	}
	if rec := doGet(e.rt.gate, "/healthz"); rec.Code != 200 {
		t.Fatalf("healthz after recovery: %d", rec.Code)
	}
}
