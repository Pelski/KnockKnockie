package main

import (
	"crypto/ecdsa"
	"crypto/rand"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
)

const (
	maxRateEntries = 4096
	maxPathLen     = 200
	maxUALen       = 300
	maxPairings    = 20
	seenReportGap  = 5 * time.Minute // how often a session sighting marks the state as changed
	endAllSkew     = 120 * time.Second
	maxPending     = 50
	maxStateItems  = 200
)

// Which state file a change belongs to.
const (
	fDevices uint8 = 1 << iota
	fSessions
	fRequests
	fEntries
	fKeys
	fHooks
	fPasskeys
)

type pushReg struct {
	Provider    string `json:"provider"` // apns | fcm
	Token       string `json:"token"`
	Environment string `json:"environment,omitempty"` // apns: sandbox | production
}

type device struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Platform   string    `json:"platform"`
	PublicKey  string    `json:"publicKey"`
	KeyID      string    `json:"keyId"`
	Approve    bool      `json:"approve"`
	PassHosts  []string  `json:"passHosts"`
	CreatedAt  time.Time `json:"createdAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	EndAllAt   int64     `json:"endAllAt"` // the last accepted end-all timestamp
	Push       *pushReg  `json:"push,omitempty"`
	pub        *ecdsa.PublicKey
}

type request struct {
	ID         string    `json:"id"`
	Challenge  string    `json:"challenge"`
	Code       string    `json:"code"`
	Host       string    `json:"host"`
	Path       string    `json:"path"`
	IP         string    `json:"ip"`
	Country    string    `json:"country"`
	UserAgent  string    `json:"userAgent"`
	TicketHash string    `json:"ticketHash"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	State      string    `json:"state"` // pending|approved|denied|expired
	DecidedAt  time.Time `json:"decidedAt"`
	DecidedBy  string    `json:"decidedBy"`
	TTLSeconds int64     `json:"ttlSeconds"`
	SessionID  string    `json:"sessionId"`
	Consumed   bool      `json:"consumed"`  // collected by a browser
	Withdrawn  bool      `json:"withdrawn"` // approval revoked before collection
	Revoked    bool      `json:"revoked"`   // the session it made was ended before its time (by the owner, a removed approver, ...)
	AppID      string    `json:"appId"`
	AppName    string    `json:"appName"`
	AppShared  bool      `json:"appShared,omitempty"` // the app comes with every approval (see app.Shared)
	Undone     bool      `json:"undone,omitempty"`    // a refusal that was taken back
	UndoneAt   time.Time `json:"undoneAt,omitempty"`
	UndoneBy   string    `json:"undoneBy,omitempty"`
	Scope      string    `json:"scope"`          // "app" or "all", once decided
	SessionRef string    `json:"sessionRef"`     // the session the browser already had when it knocked: the approval adds a grant to it
	Bind       string    `json:"bind,omitempty"` // what the approval bound its session to by itself (network, address), on top of the settings
}

type session struct {
	ID         string    `json:"id"`
	TokenHash  string    `json:"tokenHash"`
	Challenge  string    `json:"challenge"`
	RequestID  string    `json:"requestId"`
	Host       string    `json:"host"`
	IP         string    `json:"ip"`
	Country    string    `json:"country"`
	UserAgent  string    `json:"userAgent"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	LastIP     string    `json:"lastIp"`
	Grants     []grant   `json:"grants"` // what this session lets in; the cookie is the same for all of them
	LastHost   string    `json:"lastHost"`
	LastPath   string    `json:"lastPath"`
	Requests   int       `json:"requests"`         // gated requests this session has let through
	Bind       string    `json:"bind,omitempty"`   // what its approvals bound it to by themselves (network, address); the settings may bind it more
	BindIP     string    `json:"bindIp,omitempty"` // the address a binding compares with, when not IP (an approval that bound an older session)
	reportedAt time.Time
}

// anchor is where the session was let in: what a binding compares a browser with.
func (x *session) anchor() where {
	ip := x.IP
	if x.BindIP != "" {
		ip = x.BindIP
	}
	return where{IP: ip, Country: x.Country, UA: x.UserAgent}
}

// grant lets a browser's session into one application ("*": every gated application) until it expires.
type grant struct {
	App        string    `json:"app"`
	ExpiresAt  time.Time `json:"expiresAt"`
	RequestID  string    `json:"requestId"`
	ApprovedBy string    `json:"approvedBy"` // the key id of the device, or "key:<id>" of an integration key
}

const maxGrants = 50 // per session

// attempt aggregates refusals per address (the /64 for IPv6), host, hour and kind.
type attempt struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // page|other|pass
	Host      string    `json:"host"`
	Path      string    `json:"path"`
	IP        string    `json:"ip"`
	Country   string    `json:"country"`
	UserAgent string    `json:"userAgent"`
	Count     int       `json:"count"`
	FirstAt   time.Time `json:"firstAt"`
	LastAt    time.Time `json:"lastAt"`
	AppID     string    `json:"appId"`
	AppName   string    `json:"appName"`
	Blocked   bool      `json:"blocked"` // turned away by a block rule
}

// clientInfo describes the browser behind one gate request.
type clientInfo struct {
	Host, Path, IP, Country, UA string
	AppID, AppName              string // the application the policy put the request in
	AppShared                   bool   // ... and whether it comes with every approval
	Blocked                     bool   // the refusal is a block rule's
}

// appRef is the application of the request as the views and webhooks show it.
func (r *request) appRef() appRef { return appRef{ID: r.AppID, Name: r.AppName, Shared: r.AppShared} }

type pairing struct {
	name      string
	approve   bool
	passHosts []string
	expires   time.Time
	used      bool    // the token paired a device; it stays until it expires so `pair` can report who enrolled
	device    *device // set when used
}

type store struct {
	mu   sync.Mutex
	now  func() time.Time
	cfg  *config
	set  *settingsStore
	emit func(event string, data any) // webhook events; never blocks
	log  *logger
	dir  string
	hub  *hub

	devices  map[string]*device // by id
	byKey    map[string]*device // by key id
	reqs     map[string]*request
	byTicket map[string]*request
	byIP     map[string]*request // pending request per rate-limit key
	sessions map[string]*session
	byToken  map[string]*session
	attempts map[string]*attempt
	keys     map[string]*apiKey // integration keys by id
	hooks    map[string]*hookRec
	passkeys map[string]*passkey // console passkeys by short id
	hookList atomic.Pointer[[]hookRec]
	pairings map[string]*pairing // by sha256 of the normalised token

	ipTimes map[string][]time.Time
	created []time.Time           // creation times within the last hour
	denied  map[string]*denyBlock // the addresses a refusal blocks, by rate-limit key

	dirty  uint8
	urgent uint8 // files to write before the current call returns
	// Files with an urgent change that is not on disk yet: marked and waiting for a write (pending), being written now
	// (inflight), or whose last write failed (pending again). A revocation is not acknowledged while any is.
	pending  uint8
	inflight uint8

	// What a revocation changed in memory whose files are not all on disk yet, kept so a retry is still the same
	// request (answering storage_error, then success) and never "unknown": it is forgotten by settle.
	removed     map[string]*device  // devices removed (by id)
	removedKeys map[string]bool     // integration keys removed
	ended       map[string]*session // sessions ended (by id)
	endedGrants map[string]string   // grants ended ("session\x00app") and the challenge the ending was signed over
	degraded    []string            // what the server started without (damaged files that were set aside)

	historyPoked  time.Time // when the apps were last woken for a history-only change
	historyQueued bool      // a history-only change is waiting for the next 5 s slot

	saveMu      sync.Mutex
	saveFailing atomic.Bool // the last write of a state file failed (health reports it)
}

func newStore(cfg *config, now func() time.Time, log *logger, dir string) *store {
	return &store{
		now: now, cfg: cfg, set: newSettingsStore(cfg, dir, log), log: log, dir: dir, hub: newHub(),
		devices: map[string]*device{}, byKey: map[string]*device{}, reqs: map[string]*request{}, byTicket: map[string]*request{},
		byIP: map[string]*request{}, sessions: map[string]*session{}, byToken: map[string]*session{}, attempts: map[string]*attempt{}, keys: map[string]*apiKey{}, hooks: map[string]*hookRec{}, passkeys: map[string]*passkey{}, removedKeys: map[string]bool{},
		ended: map[string]*session{}, endedGrants: map[string]string{},
		pairings: map[string]*pairing{}, removed: map[string]*device{}, ipTimes: map[string][]time.Time{}, denied: map[string]*denyBlock{},
	}
}

func (s *store) lock() { s.mu.Lock() }

// eff is the live settings: limits, retention, policy, pages. A change applies to the next call.
func (s *store) eff() *effective { return s.set.eff() }

// fire hands an event to the webhooks (when any are configured); the data must not hold secrets.
func (s *store) fire(event string, data any) {
	if s.emit != nil {
		s.emit(event, data)
	}
}

// unlock releases the lock and then writes whatever the call marked urgent (ended sessions, devices): such a change
// must not be lost to a crash, or an ended session would come back to life.
func (s *store) unlock() {
	urgent := s.urgent
	s.urgent = 0
	s.mu.Unlock()
	if urgent != 0 {
		s.persist(urgent)
	}
}

// mutate runs f under the lock, then writes the files f marked urgent, and returns the error of that write. A
// revocation (a removed device, an ended session) must not be acknowledged when it did not reach the disk: after a
// restart the old files would bring it back.
func (s *store) mutate(f func()) error {
	s.mu.Lock()
	f()
	// what an earlier write could not save (or has not finished saving) is written now, and fails this call too until
	// the disk works again
	urgent := s.urgent | (s.pending|s.inflight)&revocationFiles
	s.urgent = 0
	s.mu.Unlock()
	if urgent != 0 {
		return s.persist(urgent)
	}
	return nil
}

// mark records a change: the file is written soon (or at once when urgent) and open streams are woken.
func (s *store) mark(file uint8, urgent bool) {
	s.dirty |= file
	if urgent {
		s.urgent |= file
		s.pending |= file
	}
	s.hub.poke()
}

// revocationFiles are the files a revocation touches: devices, sessions, requests (withdrawn approvals), keys.
const revocationFiles = fDevices | fSessions | fRequests | fKeys

// settle forgets the pending revocations once none of their files is waiting for the disk; the caller holds s.mu. A
// change marked urgent after a write began keeps its file pending, so nothing is forgotten early.
func (s *store) settle() {
	if (s.pending|s.inflight)&revocationFiles != 0 {
		return
	}
	clear(s.removed)
	clear(s.removedKeys)
	clear(s.ended)
	clear(s.endedGrants)
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func isoPtr(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	v := iso(t)
	return &v
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ---- requests ----

type pressOutcome int

const (
	pressCreated pressOutcome = iota
	pressExists
	pressLimited
)

func randTwoDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(100))
	if err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return fmt.Sprintf("%02d", n.Int64())
}

// freeCode picks a two-digit code that no pending request shows: the owner tells two knocks apart by it.
func (s *store) freeCode() string {
	used := map[string]bool{}
	for _, r := range s.reqs {
		if r.State == "pending" {
			used[r.Code] = true
		}
	}
	for i := 0; i < 200; i++ {
		if c := randTwoDigits(); !used[c] {
			return c
		}
	}
	return randTwoDigits() // every code is taken: more pending requests than codes cannot happen under the limits
}

func (s *store) expireIfDue(r *request, now time.Time) {
	if r.State == "pending" && !now.Before(r.ExpiresAt) {
		r.State = "expired"
		s.mark(fRequests, false)
		s.log.log("request_expired", "id", r.ID)
		s.fire("request.expired", map[string]any{"requestId": r.ID, "host": r.Host, "app": r.appRef(), "expiresAt": iso(r.ExpiresAt)})
	}
}

// press creates a request for the ticket unless a limit says no. The copy returned with pressCreated feeds the push.
func (s *store) press(ticketNonce string, in clientInfo, sessionRef string) (pressOutcome, request) {
	s.lock()
	defer s.unlock()
	now := s.now()
	th := sha256hex(ticketNonce)
	if _, ok := s.byTicket[th]; ok {
		return pressExists, request{}
	}
	lk := limitKey(in.IP)
	if blk, ok := s.denied[lk]; ok {
		if now.Before(blk.Until) {
			return pressLimited, request{}
		}
		delete(s.denied, lk)
	}
	if p := s.byIP[lk]; p != nil {
		s.expireIfDue(p, now)
		if p.State == "pending" {
			return pressLimited, request{}
		}
		delete(s.byIP, lk)
	}
	times := recent(s.ipTimes[lk], now.Add(-s.eff().Limits.IPWindow))
	if len(times) >= s.eff().Limits.IPLimit {
		s.ipTimes[lk] = times
		return pressLimited, request{}
	}
	s.created = recent(s.created, now.Add(-time.Hour))
	if len(s.created) >= s.eff().Limits.HourLimit {
		return pressLimited, request{}
	}
	perMinute := 0
	for _, t := range s.created {
		if t.After(now.Add(-time.Minute)) {
			perMinute++
		}
	}
	if perMinute >= s.eff().Limits.MinuteLimit {
		return pressLimited, request{}
	}
	if len(s.reqs) >= s.eff().MaxRequests && !s.evictRequest() {
		return pressLimited, request{}
	}
	r := &request{
		ID: newUUID(), Challenge: randChallenge(), Code: s.freeCode(),
		Host: in.Host, Path: cleanText(in.Path, maxPathLen), IP: in.IP, Country: cleanText(in.Country, 8),
		UserAgent: cleanText(in.UA, maxUALen), TicketHash: th, AppID: in.AppID, AppName: in.AppName, AppShared: in.AppShared, SessionRef: sessionRef,
		CreatedAt: now, ExpiresAt: now.Add(s.eff().Limits.PendingTTL), State: "pending",
	}
	s.reqs[r.ID] = r
	s.byTicket[th] = r
	s.byIP[lk] = r
	s.created = append(s.created, now)
	s.ipTimes[lk] = append(times, now)
	s.capIPTimes(now)
	s.mark(fRequests, false)
	s.log.log("request_created", "id", r.ID, "host", r.Host, "ip", r.IP, "country", r.Country, "code", r.Code)
	s.fire("request.created", requestCreatedData(r))
	return pressCreated, *r
}

func recent(ts []time.Time, since time.Time) []time.Time {
	i := 0
	for i < len(ts) && !ts[i].After(since) {
		i++
	}
	return ts[i:]
}

// capIPTimes keeps the per-address table bounded: expired entries go first, then the oldest.
func (s *store) capIPTimes(now time.Time) {
	if len(s.ipTimes) <= maxRateEntries {
		return
	}
	since := now.Add(-s.eff().Limits.IPWindow)
	for k, v := range s.ipTimes {
		if len(recent(v, since)) == 0 {
			delete(s.ipTimes, k)
		}
	}
	for len(s.ipTimes) > maxRateEntries {
		var oldest string
		var ot time.Time
		for k, v := range s.ipTimes {
			if last := v[len(v)-1]; oldest == "" || last.Before(ot) {
				oldest, ot = k, last
			}
		}
		delete(s.ipTimes, oldest)
	}
}

// evictRequest drops the oldest request that is not pending; false when there is none.
func (s *store) evictRequest() bool {
	var oldest *request
	for _, r := range s.reqs {
		if r.State == "pending" {
			continue
		}
		if oldest == nil || r.CreatedAt.Before(oldest.CreatedAt) {
			oldest = r
		}
	}
	if oldest == nil {
		return false
	}
	s.dropRequest(oldest)
	return true
}

func (s *store) dropRequest(r *request) {
	delete(s.reqs, r.ID)
	delete(s.byTicket, r.TicketHash)
	for k, p := range s.byIP {
		if p == r {
			delete(s.byIP, k)
		}
	}
	s.dirty |= fRequests
}

// denyBlock: a refusal keeps its address from asking again until Until. It lives in memory, like the other rate limits.
type denyBlock struct {
	Since, Until time.Time
	RequestID    string // the refusal that caused it: only that one can be taken back
}

type viewKind int

const (
	viewNone viewKind = iota
	viewPending
	viewSession
	viewDenied
)

type ticketView struct {
	Kind  viewKind
	Code  string        // pending
	ReqID string        // pending
	Token string        // session: raw cookie value
	TTL   time.Duration // session
}

// viewTicket tells what the ticket's request is now. An approval is consumed here, under the lock, so exactly one
// browser turns it into a session.
func (s *store) viewTicket(ticketNonce string, in clientInfo) ticketView {
	s.lock()
	defer s.unlock()
	now := s.now()
	r := s.byTicket[sha256hex(ticketNonce)]
	if r == nil {
		return ticketView{}
	}
	s.expireIfDue(r, now)
	switch {
	case r.State == "pending":
		return ticketView{Kind: viewPending, Code: r.Code, ReqID: r.ID}
	case r.State == "denied" && !r.Undone:
		return ticketView{Kind: viewDenied, ReqID: r.ID}
	case r.State == "approved" && !r.Consumed && !r.Withdrawn && now.Before(r.DecidedAt.Add(s.eff().Limits.CollectTTL)):
		// A bound approval is collected only where the knock came from: a ticket cookie carried elsewhere gets nothing.
		guard := s.eff().Guard
		if why := guard.mismatch(r.Bind, where{IP: r.IP, Country: r.Country, UA: r.UserAgent}, where{IP: in.IP, Country: in.Country, UA: in.UA}); why != "" {
			s.log.log("collect_refused", "id", r.ID, "reason", why, "ip", in.IP)
			if guard.Mismatch == mismatchEnd {
				r.Withdrawn = true
				s.mark(fRequests, true)
			}
			return ticketView{}
		}
		r.Consumed = true
		token := randToken()
		ttl := time.Duration(r.TTLSeconds) * time.Second
		var sess *session
		// A browser that already had a session when it knocked keeps it: the approval adds a grant. Which session is
		// the server's own record from the press (the ticket names nothing), so a visitor cannot widen another one.
		if base := s.sessions[r.SessionRef]; r.SessionRef != "" && base != nil && base.live(now) {
			sess = s.addGrant(base, r, token, in, now, ttl)
			ttl = sess.ExpiresAt.Sub(now)
		} else {
			sess = s.createSession(r, token, in, now, ttl)
		}
		r.SessionID = sess.ID
		s.mark(fRequests, false)
		s.log.log("request_consumed", "id", r.ID, "session", sess.ID)
		return ticketView{Kind: viewSession, Token: token, TTL: ttl}
	}
	return ticketView{}
}
func (s *store) createSession(r *request, token string, in clientInfo, now time.Time, ttl time.Duration) *session {
	if len(s.sessions) >= s.eff().MaxSessions {
		var oldest *session
		for _, o := range s.sessions {
			if oldest == nil || o.CreatedAt.Before(oldest.CreatedAt) {
				oldest = o
			}
		}
		if oldest != nil {
			s.endSession(oldest, "replaced")
		}
	}
	sess := &session{
		ID: newUUID(), TokenHash: sha256hex(token), Challenge: randChallenge(), RequestID: r.ID,
		Host: in.Host, IP: in.IP, Country: cleanText(in.Country, 8), UserAgent: cleanText(in.UA, maxUALen),
		CreatedAt: now, ExpiresAt: now.Add(ttl), LastSeenAt: now, LastIP: in.IP, reportedAt: now,
		Grants: []grant{{App: grantApp(r), ExpiresAt: now.Add(ttl), RequestID: r.ID, ApprovedBy: r.DecidedBy}},
		Bind:   tighter("", r.Bind),
	}
	s.sessions[sess.ID] = sess
	s.byToken[sess.TokenHash] = sess
	s.mark(fSessions, true)
	s.fire("session.created", sessionData(sess, r.ID, s.eff().Policy))
	return sess
}

// createSetupSession makes the gate session of the first-run setup: the console host's application, for ttl, approved
// by the key the setup made. It returns the cookie value.
func (s *store) createSetupSession(in clientInfo, by apiKey, ttl time.Duration) (string, time.Duration) {
	token := randToken()
	s.lock()
	defer s.unlock()
	now := s.now()
	app := s.eff().Policy.evaluate(in.Host, "/", in.IP).App.ID
	r := &request{AppID: app, DecidedBy: by.approverID()}
	sess := s.createSession(r, token, in, now, ttl)
	sess.RequestID = ""
	sess.Grants[0].RequestID = ""
	return token, ttl
}

// grantApp is what an approval lets in: the request's application, or everything.
func grantApp(r *request) string {
	if r.Scope == scopeAll {
		return grantAll
	}
	return r.AppID
}

func (x *session) live(now time.Time) bool {
	for _, g := range x.Grants {
		if now.Before(g.ExpiresAt) {
			return true
		}
	}
	return false
}

// covers reports whether a live grant lets the session into the application. A shared application (a sign-in host,
// shared assets) is covered by any live grant: it comes with every approval, and the grant is never widened for it.
func (x *session) covers(appID string, shared bool, now time.Time) bool {
	for _, g := range x.Grants {
		if now.Before(g.ExpiresAt) && (shared || g.App == grantAll || g.App == appID) {
			return true
		}
	}
	return false
}

func (x *session) latest() time.Time {
	var t time.Time
	for _, g := range x.Grants {
		if g.ExpiresAt.After(t) {
			t = g.ExpiresAt
		}
	}
	return t
}

// addGrant adds the approval's grant to a session the browser already had. The cookie value is renewed (so its
// lifetime can follow the longest grant); the old value stops working.
//
// An approval that binds by itself binds the whole session (one cookie, one place), to where this knock came from.
func (s *store) addGrant(sess *session, r *request, token string, in clientInfo, now time.Time, ttl time.Duration) *session {
	if bindRank(r.Bind) > bindRank(sess.Bind) {
		sess.Bind, sess.BindIP = r.Bind, in.IP
	}
	app := grantApp(r)
	kept := sess.Grants[:0:0]
	for _, g := range sess.Grants {
		if g.App != app && now.Before(g.ExpiresAt) {
			kept = append(kept, g)
		}
	}
	if len(kept) >= maxGrants { // bounded: the grant that ends first makes room
		sort.Slice(kept, func(i, j int) bool { return kept[i].ExpiresAt.Before(kept[j].ExpiresAt) })
		kept = kept[1:]
	}
	sess.Grants = append(kept, grant{App: app, ExpiresAt: now.Add(ttl), RequestID: r.ID, ApprovedBy: r.DecidedBy})
	sess.ExpiresAt = sess.latest()
	sess.Challenge = randChallenge() // signatures made over the old challenge (ending a grant) are dead
	delete(s.byToken, sess.TokenHash)
	sess.TokenHash = sha256hex(token)
	s.byToken[sess.TokenHash] = sess
	s.mark(fSessions, true)
	s.fire("session.created", sessionData(sess, r.ID, s.eff().Policy))
	return sess
}

// endSession forgets a session: its cookie stops working at once.
func (s *store) endSession(sess *session, reason string) {
	if _, ok := s.sessions[sess.ID]; !ok {
		return
	}
	delete(s.sessions, sess.ID)
	delete(s.byToken, sess.TokenHash)
	s.mark(fSessions, true)
	if reason != "expired" {
		s.ended[sess.ID] = sess
		for _, g := range sess.Grants {
			s.markRevoked(g.RequestID)
		}
	}
	s.log.log("session_ended", "id", sess.ID, "reason", reason)
	s.fire("session.ended", map[string]any{"sessionId": sess.ID, "reason": reason})
}

// markRevoked notes that what a request approved was taken back early.
func (s *store) markRevoked(requestID string) {
	if r := s.reqs[requestID]; r != nil && !r.Revoked {
		r.Revoked = true
		s.mark(fRequests, false)
	}
}

// touchSession validates a session cookie value and records the sighting. A session idle for longer than the idle
// limit ends. A session used from where its binding does not allow is refused, and ended unless the settings say
// refuse: neither gives a session id back, so a knock from there makes a new session instead of adding to this one.
func (s *store) touchSession(token string, at where, appID string, shared bool, host, path string) (covered bool, sessionID string) {
	h := sha256hex(token)
	s.lock()
	defer s.unlock()
	sess := s.byToken[h]
	now := s.now()
	if sess == nil || !sess.live(now) {
		return false, ""
	}
	guard := s.eff().Guard
	if guard.Idle > 0 && now.Sub(sess.LastSeenAt) > guard.Idle {
		s.endSession(sess, "idle")
		return false, ""
	}
	if why := guard.mismatch(sess.Bind, sess.anchor(), at); why != "" {
		if guard.Mismatch == mismatchEnd {
			s.endSession(sess, why)
		} // refuse: the request goes on as one without a session, and its refusal is in the history
		return false, ""
	}
	if !sess.covers(appID, shared, now) {
		return false, sess.ID // a session, but not for this application: the browser may knock to add a grant
	}
	sess.LastSeenAt = now
	sess.LastIP = at.IP
	if path != "" { // empty: a request the history does not describe (a press under the reserved prefix)
		sess.LastHost, sess.LastPath = cleanText(host, 253), cleanText(path, maxPathLen)
	}
	sess.Requests++
	if now.Sub(sess.reportedAt) >= seenReportGap {
		sess.reportedAt = now
		s.mark(fSessions, false)
	} else {
		s.dirty |= fSessions
	}
	return true, sess.ID
}

// ---- attempts ----

// recordAttempt aggregates a refusal per rate-limit key of the address, host, hour and kind. When the table is
// full new aggregates are skipped, so a flood costs O(1) under the lock.
func (s *store) recordAttempt(kind string, in clientInfo) {
	now := s.now()
	id := sha256hex(fmt.Sprintf("%s|%s|%d|%s|%v", limitKey(in.IP), in.Host, now.Truncate(time.Hour).Unix(), kind, in.Blocked))[:32]
	s.lock()
	defer s.unlock()
	a := s.attempts[id]
	if a == nil {
		if len(s.attempts) >= s.eff().MaxEntries {
			s.evictAttempts()
		}
		a = &attempt{
			ID: id, Kind: kind, Host: cleanText(in.Host, 253), Path: cleanText(in.Path, maxPathLen), IP: in.IP,
			Country: cleanText(in.Country, 8), UserAgent: cleanText(in.UA, maxUALen), FirstAt: now,
			AppID: in.AppID, AppName: in.AppName, Blocked: in.Blocked,
		}
		s.attempts[id] = a
		s.markHistory() // a new line in the history is news for the apps, but not urgent news
	}
	a.Count++
	a.LastAt = now
	s.dirty |= fEntries // a higher count is not: a flood must not wake every open stream
}

// historyEvery is the most often a history-only change (a new line of refused attempts) wakes the apps. A visitor
// can make such lines at will; decisions, new requests and session changes are not throttled.
const historyEvery = 5 * time.Second

// markHistory records a change of the history only: the apps are told at once if the last such wake was 5 s ago or
// more, otherwise at the next sweep after the 5 s are over.
func (s *store) markHistory() {
	s.dirty |= fEntries
	if now := s.now(); now.Sub(s.historyPoked) >= historyEvery {
		s.historyPoked, s.historyQueued = now, false
		s.hub.poke()
	} else {
		s.historyQueued = true
	}
}

// evictAttempts drops the oldest eighth of the table, so a full table keeps recording and a flood pays O(log n) per
// new aggregate instead of blinding the history.
func (s *store) evictAttempts() {
	target := len(s.attempts) - max(1, len(s.attempts)/8)
	all := make([]*attempt, 0, len(s.attempts))
	for _, a := range s.attempts {
		all = append(all, a)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].LastAt.Before(all[j].LastAt) })
	for _, a := range all[:len(s.attempts)-target] {
		delete(s.attempts, a.ID)
	}
}

// ---- decisions and endings (signed by a device) ----

// Error codes shared with the API layer.
const (
	errUnknownRequest = "unknown_request"
	errAlreadyDecided = "already_decided"
	errExpired        = "expired"
	errNotApprover    = "not_approver"
	errBadSignature   = "bad_signature"
	errUnknownSession = "unknown_session"
	errStale          = "stale"
	errBadRequest     = "bad_request"
)

// actor is who changes something: a paired device (its signature is checked against its key), or an integration key
// that may decide by itself (Pub is nil).
type actor struct {
	KeyID   string // recorded as decidedBy / approvedBy: the device's key id, or "key:<id>"
	Device  string // the device's id; "" for an integration key
	Key     string // the integration key's id; "" for a device
	Approve bool
	Pub     *ecdsa.PublicKey
}

// actorOK: the actor may still decide (its device is still paired, its key still exists). The caller holds s.mu.
func (s *store) actorOK(a actor) bool {
	return a.Approve && (a.Device == "" || s.devices[a.Device] != nil) && (a.Key == "" || s.keys[a.Key] != nil)
}

func deviceActor(d *device) actor {
	return actor{KeyID: d.KeyID, Device: d.ID, Approve: d.Approve, Pub: d.pub}
}

func (a actor) verifies(msg, sig string) bool { return a.Pub == nil || verifySig(a.Pub, msg, sig) }

// decide applies a decision of an actor. The signature covers what the owner was shown (host, address, code),
// rebuilt here from the record, never taken from the caller.
func (s *store) decide(a actor, reqID, decision string, ttl int64, scope, bind, sig string) (request, string) {
	s.lock()
	defer s.unlock()
	if !s.actorOK(a) { // unpaired since the call was authenticated
		return request{}, errNotApprover
	}
	r := s.reqs[reqID]
	if r == nil {
		return request{}, errUnknownRequest
	}
	if decision != "approve" && decision != "deny" || scope != scopeApp && scope != scopeAll ||
		bind != "" && (decision != "approve" || bindRank(bind) < 1) {
		return request{}, errBadRequest
	}
	if !a.verifies(decisionMessage(r.ID, r.Challenge, decision, ttl, scope, r.AppID, r.Host, r.IP, r.Code, bind), sig) {
		return request{}, errBadSignature
	}
	now := s.now()
	s.expireIfDue(r, now)
	switch r.State {
	case "approved", "denied":
		return request{}, errAlreadyDecided
	case "expired":
		return request{}, errExpired
	}
	r.DecidedAt, r.DecidedBy, r.Scope, r.Bind = now, a.KeyID, scope, bind
	if decision == "approve" {
		secs := min(max(ttl, int64(s.eff().Limits.MinSession/time.Second)), int64(s.eff().Limits.MaxSession/time.Second))
		r.TTLSeconds = secs
		r.State = "approved"
	} else {
		r.State = "denied"
		s.denied[limitKey(r.IP)] = &denyBlock{Since: now, Until: now.Add(s.eff().Limits.DenyBlock), RequestID: r.ID}
		s.capDenied(now)
	}
	s.mark(fRequests, false)
	s.log.log("request_decided", "id", r.ID, "state", r.State, "by", a.KeyID, "scope", scope, "bind", bind)
	state := "approved"
	if decision == "deny" {
		state = "denied"
	}
	ev := map[string]any{
		"requestId": r.ID, "host": r.Host, "app": r.appRef(), "state": state, "scope": scope,
		"decidedBy": a.KeyID, "decidedAt": iso(now),
	}
	if bind != "" {
		ev["bind"] = bind
	}
	s.fire("request.decided", ev)
	return *r, ""
}

const errNothingToUndo = "nothing_to_undo"

// undoRefusal takes a refusal back while its block is in force: the address may ask again at once. It approves nothing.
// The signature covers the request and its challenge (the same key and rules as a decision). Repeating it is harmless.
func (s *store) undoRefusal(a actor, reqID, sig string) (request, string) {
	s.lock()
	defer s.unlock()
	if !s.actorOK(a) {
		return request{}, errNotApprover
	}
	r := s.reqs[reqID]
	if r == nil {
		return request{}, errUnknownRequest
	}
	if !a.verifies(undoMessage(r.ID, r.Challenge), sig) {
		return request{}, errBadSignature
	}
	if r.Undone {
		return *r, "" // already taken back: the same answer
	}
	now := s.now()
	lk := limitKey(r.IP)
	blk := s.denied[lk]
	if r.State != "denied" || blk == nil || blk.RequestID != r.ID || !now.Before(blk.Until) {
		return request{}, errNothingToUndo
	}
	delete(s.denied, lk)
	r.Undone, r.UndoneAt, r.UndoneBy = true, now, a.KeyID
	s.mark(fRequests, false)
	s.log.log("request_undone", "id", r.ID, "by", a.KeyID)
	s.fire("request.undone", map[string]any{"requestId": r.ID, "host": r.Host, "app": r.appRef(), "ip": r.IP, "undoneBy": a.KeyID, "undoneAt": iso(now)})
	return *r, ""
}

const errStorage = "storage_error"

func (s *store) endOne(a actor, sessionID, sig string) string {
	code := ""
	err := s.mutate(func() {
		sess, waiting := s.sessions[sessionID], false
		if sess == nil { // ended earlier but not yet durable: a retry is still the same request
			sess = s.ended[sessionID]
			waiting = sess != nil
		}
		switch {
		case !s.actorOK(a):
			code = errNotApprover
		case sess == nil || !waiting && !sess.live(s.now()):
			code = errUnknownSession
		case !a.verifies(endMessage(sessionID, sess.Challenge), sig):
			code = errBadSignature
		case waiting: // already ended in memory; this call answers once the write succeeds
		default:
			s.endSession(sess, "ended")
		}
	})
	if err != nil {
		return errStorage // whatever else the call found: until the change is durable the answer is this one
	}
	return code
}

// endGrant removes one grant ("*" for the all-applications grant) from a session; the session ends with its last
// grant. The signature names the application, so it cannot be replayed against another grant.
func (s *store) endGrant(a actor, sessionID, appID, sig string) string {
	code := ""
	err := s.mutate(func() {
		sess := s.sessions[sessionID]
		now := s.now()
		// ended earlier but not yet durable: a retry is still the same request (the grant's own ending signed over
		// the challenge it replaced; a session ended whole is still known with its grants)
		oldChallenge, grantWaiting := s.endedGrants[sessionID+"\x00"+appID]
		sessionWaiting := false
		if sess == nil && !grantWaiting {
			if sess = s.ended[sessionID]; sess != nil {
				for _, g := range sess.Grants {
					sessionWaiting = sessionWaiting || g.App == appID
				}
			}
		}
		switch {
		case !s.actorOK(a):
			code = errNotApprover
		case grantWaiting:
			if !a.verifies(endGrantMessage(sessionID, oldChallenge, appID), sig) {
				code = errBadSignature
			}
		case sessionWaiting:
			if !a.verifies(endGrantMessage(sessionID, sess.Challenge, appID), sig) {
				code = errBadSignature
			}
		case sess == nil || !sess.live(now):
			code = errUnknownSession
		case !a.verifies(endGrantMessage(sessionID, sess.Challenge, appID), sig):
			code = errBadSignature
		default:
			kept := sess.Grants[:0:0]
			found := false
			for _, g := range sess.Grants {
				if g.App == appID {
					found = true
					s.markRevoked(g.RequestID)
				} else if now.Before(g.ExpiresAt) {
					kept = append(kept, g)
				}
			}
			switch {
			case !found:
				code = errUnknownSession
			case len(kept) == 0:
				s.endSession(sess, "ended")
			default:
				sess.Grants = kept
				sess.ExpiresAt = sess.latest()
				s.endedGrants[sessionID+"\x00"+appID] = sess.Challenge
				sess.Challenge = randChallenge()
				s.mark(fSessions, true)
				s.log.log("grant_ended", "session", sess.ID, "app", appID)
				s.fire("session.ended", map[string]any{"sessionId": sess.ID, "reason": "grant ended", "app": appID})
			}
		}
	})
	if err != nil {
		return errStorage
	}
	return code
}

// endAll ends every session, expires pending requests and withdraws approvals nobody collected yet. The timestamp
// must be within 120 s of now and strictly greater than the last one accepted from the same key.
func (s *store) endAll(a actor, ts int64, sig string) string {
	code := ""
	err := s.mutate(func() {
		d := s.devices[a.Device]
		if !s.actorOK(a) {
			code = errNotApprover
			return
		}
		if a.Pub != nil { // a device signs, with a fresh timestamp; an integration key is its own authority
			if !verifySig(a.Pub, endAllMessage(ts), sig) {
				code = errBadSignature
				return
			}
			skew := s.now().Sub(time.Unix(ts, 0))
			if skew > endAllSkew || skew < -endAllSkew {
				code = errStale
				return
			}
			if ts <= d.EndAllAt {
				// the very same ending again while it is not durable: it is in memory, this call answers once it is on disk
				if ts != d.EndAllAt || (s.pending|s.inflight)&revocationFiles == 0 {
					code = errStale
				}
				return
			}
			d.EndAllAt = ts
			s.mark(fDevices, true)
		}
		s.endEverything("ended")
	})
	if err != nil {
		return errStorage // whatever else the call found: until the change is durable the answer is this one
	}
	return code
}
func (s *store) endEverything(reason string) {
	for _, sess := range s.sessions {
		s.endSession(sess, reason)
	}
	for _, r := range s.reqs {
		switch {
		case r.State == "pending":
			r.State = "expired"
			s.mark(fRequests, true)
		case r.State == "approved" && !r.Consumed && !r.Withdrawn:
			r.Withdrawn = true
			s.mark(fRequests, true) // an uncollected approval must not come back after a crash
		}
	}
}

// revokeBy ends the sessions a device let in and withdraws its approvals nobody collected: a lost phone is removed
// to take its access away, not only its future decisions.
func (s *store) revokeBy(keyID string) {
	now := s.now()
	for _, sess := range s.sessions {
		kept := sess.Grants[:0:0]
		for _, g := range sess.Grants {
			if g.ApprovedBy != keyID && now.Before(g.ExpiresAt) {
				kept = append(kept, g)
			} else if g.ApprovedBy == keyID {
				s.markRevoked(g.RequestID)
			}
		}
		switch {
		case len(kept) == len(sess.Grants):
		case len(kept) == 0:
			s.endSession(sess, "approver removed")
		default:
			sess.Grants = kept
			sess.ExpiresAt = sess.latest()
			s.mark(fSessions, true)
			s.fire("session.ended", map[string]any{"sessionId": sess.ID, "reason": "approver removed"})
		}
	}
	for _, r := range s.reqs {
		if r.DecidedBy == keyID && r.State == "approved" && !r.Consumed && !r.Withdrawn {
			r.Withdrawn = true
			s.mark(fRequests, true)
		}
	}
}
func (s *store) capDenied(now time.Time) {
	if len(s.denied) <= maxRateEntries {
		return
	}
	for k, b := range s.denied {
		if !now.Before(b.Until) {
			delete(s.denied, k)
		}
	}
	for len(s.denied) > maxRateEntries {
		var oldest string
		var ot time.Time
		for k, b := range s.denied {
			if oldest == "" || b.Until.Before(ot) {
				oldest, ot = k, b.Until
			}
		}
		delete(s.denied, oldest)
	}
}

// ---- devices and pairing ----

const (
	errPairingFailed = "pairing_failed"
	errAlreadyPaired = "already_paired"
	errTooManyDevs   = "too_many_devices"
	errTooManyPairs  = "too_many_pairings"
)

// newPairing issues a one-use token. passHosts must already be normalised.
func (s *store) newPairing(name string, approve bool, passHosts []string) (token string, expires time.Time, code string) {
	s.lock()
	defer s.unlock()
	now := s.now()
	for h, p := range s.pairings {
		if !now.Before(p.expires) {
			delete(s.pairings, h)
		}
	}
	if len(s.pairings) >= maxPairings {
		return "", time.Time{}, errTooManyPairs
	}
	token = newPairToken()
	expires = now.Add(s.cfg.PairTTL)
	s.pairings[sha256hex(token)] = &pairing{name: name, approve: approve, passHosts: passHosts, expires: expires}
	return token, expires, ""
}

// pairingID names a pairing token for `pair` to wait on, without revealing the token.
func pairingID(token string) string { return sha256hex(token)[:16] }

// pairStatus tells what became of a pairing: pending, paired (with the device that enrolled) or gone (expired).
func (s *store) pairStatus(id string) (state string, d device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for h, p := range s.pairings {
		if h[:16] != id {
			continue
		}
		switch {
		case p.used:
			return "paired", *p.device
		case now.Before(p.expires):
			return "pending", device{}
		}
	}
	return "expired", device{}
}

func validDeviceName(n string) bool {
	if n == "" || len(n) > 60 {
		return false
	}
	for _, c := range n {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) { // C0, C1, and format characters such as bidi overrides
			return false
		}
	}
	return !strings.ContainsAny(n, "<>")
}

// completePair turns a valid token, a public key and its proof of possession into a device.
// addDevice enrols a device from its public key (the owner got the key from the device by other means).
func (s *store) addDevice(name, platform, publicKey string, approve bool, passHosts []string) (device, string) {
	pub, raw, err := parsePublicKey(publicKey)
	if err != nil {
		return device{}, errBadRequest
	}
	keyID := keyIDOf(raw)
	s.lock()
	defer s.unlock()
	if s.byKey[keyID] != nil {
		return device{}, errAlreadyPaired
	}
	if len(s.devices) >= s.cfg.MaxDevices {
		return device{}, errTooManyDevs
	}
	now := s.now()
	d := &device{
		ID: newUUID(), Name: name, Platform: platform, PublicKey: publicKey, KeyID: keyID, Approve: approve,
		PassHosts: append([]string{}, passHosts...), CreatedAt: now, LastSeenAt: now, pub: pub,
	}
	s.devices[d.ID] = d
	s.byKey[keyID] = d
	s.mark(fDevices, true)
	s.log.log("device_added", "id", d.ID, "keyId", keyID, "platform", platform, "approve", approve)
	s.fire("device.paired", map[string]any{"deviceId": d.ID, "name": d.Name, "platform": d.Platform, "keyId": keyID, "approve": d.Approve})
	return *d, ""
}

func (s *store) completePair(token, name, platform, publicKey, proof string) (device, string) {
	norm := normPairToken(token)
	pub, raw, err := parsePublicKey(publicKey)
	if norm == "" || err != nil || platform != "ios" && platform != "android" {
		return device{}, errPairingFailed
	}
	keyID := keyIDOf(raw)
	s.lock()
	defer s.unlock()
	now := s.now()
	th := sha256hex(norm)
	p := s.pairings[th]
	if p == nil || p.used || !now.Before(p.expires) {
		return device{}, errPairingFailed
	}
	// The proof is over the token exactly as the device sent it: it proves possession of the key.
	if !verifySig(pub, pairMessage(keyID, token), proof) {
		return device{}, errPairingFailed
	}
	if s.byKey[keyID] != nil {
		return device{}, errAlreadyPaired
	}
	if len(s.devices) >= s.cfg.MaxDevices {
		return device{}, errTooManyDevs
	}
	// The name the owner gave to `pair` wins; otherwise the device's own, if it is a sane one.
	if p.name != "" {
		name = p.name
	} else if !validDeviceName(name) {
		name = "Phone"
	}
	d := &device{
		ID: newUUID(), Name: name, Platform: platform, PublicKey: publicKey, KeyID: keyID, Approve: p.approve,
		PassHosts: append([]string{}, p.passHosts...), CreatedAt: now, LastSeenAt: now, pub: pub,
	}
	s.devices[d.ID] = d
	s.byKey[keyID] = d
	p.used, p.device = true, &device{ID: d.ID, Name: d.Name, Platform: d.Platform, KeyID: d.KeyID, Approve: d.Approve}
	s.mark(fDevices, true)
	s.log.log("device_paired", "id", d.ID, "keyId", keyID, "platform", platform, "approve", d.Approve)
	s.fire("device.paired", map[string]any{"deviceId": d.ID, "name": d.Name, "platform": d.Platform, "keyId": keyID, "approve": d.Approve})
	return *d, ""
}

// deviceByKey returns a copy of the device with that key id.
func (s *store) deviceByKey(keyID string) (device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.byKey[keyID]
	if d == nil {
		return device{}, false
	}
	return *d, true
}

// touchDevice records that a device made a call (written lazily).
func (s *store) touchDevice(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.devices[id]; d != nil {
		now := s.now()
		if now.Sub(d.LastSeenAt) >= time.Minute {
			d.LastSeenAt = now
			s.dirty |= fDevices
		}
	}
}

// removeDevice unpairs a device and revokes what it approved; the error is a failed write (nothing is then safe).
func (s *store) removeDevice(id string) (bool, error) {
	found := false
	err := s.mutate(func() {
		d := s.devices[id]
		if d == nil {
			// removed earlier but not yet durable: a retry is still the same request, and answers once it is
			found = s.removed[id] != nil
			return
		}
		found = true
		cp := *d
		s.removed[id] = &cp
		delete(s.devices, id)
		delete(s.byKey, d.KeyID)
		s.mark(fDevices, true)
		s.revokeBy(d.KeyID)
		s.log.log("device_removed", "id", id, "keyId", d.KeyID)
		s.fire("device.removed", map[string]any{"deviceId": id, "keyId": d.KeyID})
	})
	if found {
		s.hub.kick(id)
	}
	return found, err
}

func (s *store) setPush(id string, reg *pushReg) bool {
	s.lock()
	defer s.unlock()
	d := s.devices[id]
	if d == nil {
		return false
	}
	d.Push = reg
	s.mark(fDevices, false)
	return true
}

// dropPush forgets a token the provider reported dead, unless the device has registered a newer one since.
func (s *store) dropPush(id, token string) {
	s.lock()
	defer s.unlock()
	if d := s.devices[id]; d != nil && d.Push != nil && d.Push.Token == token {
		d.Push = nil
		s.mark(fDevices, false)
		s.log.log("push_token_forgotten", "device", id)
	}
}

// passDevice returns a copy of the device with that key id when its pass hosts include host.
func (s *store) passDevice(keyID, host string) (device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.byKey[keyID]
	if d == nil {
		return device{}, false
	}
	for _, h := range d.PassHosts {
		if h == host {
			return *d, true
		}
	}
	return device{}, false
}

func (s *store) listDevices() []device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]device, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

// pushTargetFor is the push registration of one device, approver or not.
func (s *store) pushTargetFor(id string) (pushTarget, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.devices {
		if d.ID == id && d.Push != nil {
			return pushTarget{DeviceID: d.ID, Reg: *d.Push}, true
		}
	}
	return pushTarget{}, false
}

// pushTargets lists the push registrations of the devices that may approve.
func (s *store) pushTargets() []pushTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []pushTarget
	for _, d := range s.devices {
		if d.Approve && d.Push != nil {
			out = append(out, pushTarget{DeviceID: d.ID, Reg: *d.Push})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// ---- housekeeping ----

// sweep expires requests and sessions and applies the retention rules.
func (s *store) sweep() {
	s.lock()
	defer s.unlock()
	now := s.now()
	if s.historyQueued && now.Sub(s.historyPoked) >= historyEvery {
		s.historyPoked, s.historyQueued = now, false
		s.hub.poke()
	}
	keep := max(s.eff().RequestsRetention, s.eff().Limits.TicketTTL+s.eff().Limits.CollectTTL+s.eff().Limits.PendingTTL)
	for _, r := range s.reqs {
		s.expireIfDue(r, now)
		if r.State != "pending" && now.Sub(r.CreatedAt) > keep {
			s.dropRequest(r)
		}
	}
	idle := s.eff().Guard.Idle
	for _, sess := range s.sessions {
		if !sess.live(now) {
			s.endSession(sess, "expired")
		} else if idle > 0 && now.Sub(sess.LastSeenAt) > idle {
			s.endSession(sess, "idle")
		}
	}
	for id, a := range s.attempts {
		if now.Sub(a.LastAt) > s.eff().EntriesRetention {
			delete(s.attempts, id)
			s.dirty |= fEntries
		}
	}
	for k, b := range s.denied {
		if !now.Before(b.Until) {
			delete(s.denied, k)
		}
	}
	for k, v := range s.byIP {
		if v.State != "pending" {
			delete(s.byIP, k)
		}
	}
	for k, v := range s.ipTimes {
		if len(recent(v, now.Add(-s.eff().Limits.IPWindow))) == 0 {
			delete(s.ipTimes, k)
		}
	}
	for h, p := range s.pairings {
		if !now.Before(p.expires) {
			delete(s.pairings, h)
		}
	}
}

// sessionList returns copies of the open sessions, newest first.
func (s *store) sessionList() []session {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]session, 0, len(s.sessions))
	for _, x := range s.sessions {
		if x.live(now) {
			cp := *x
			cp.Grants = nil
			for _, g := range x.Grants {
				if now.Before(g.ExpiresAt) {
					cp.Grants = append(cp.Grants, g)
				}
			}
			out = append(out, cp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// adminEnd ends one session by id (or id prefix) from the CLI. A session ended earlier whose ending is not yet on disk
// still answers: the retry is the same request.
func (s *store) adminEnd(id string) (ended string, ok bool, err error) {
	err = s.mutate(func() {
		var hit *session
		waiting := false
		for _, m := range []map[string]*session{s.sessions, s.ended} {
			for _, x := range m {
				if x.ID == id || len(id) >= 8 && strings.HasPrefix(x.ID, id) {
					if hit != nil && hit != x {
						return // ambiguous prefix
					}
					hit, waiting = x, s.sessions[x.ID] == nil
				}
			}
		}
		if hit == nil {
			return
		}
		if !waiting {
			s.endSession(hit, "ended by admin")
		}
		ended, ok = hit.ID, true
	})
	return
}

// adminEndAll ends everything from the CLI; returns the number of sessions that were open (counting those whose
// ending is still waiting for the disk).
func (s *store) adminEndAll() (n int, err error) {
	err = s.mutate(func() {
		n = len(s.sessions) + len(s.ended)
		s.endEverything("ended by admin")
	})
	return
}

// adminRemoveByPrefix resolves a device id or unambiguous prefix.
// removedDeviceByKey finds a device whose removal is not yet on disk; only its own unpairing call may use it.
func (s *store) removedDeviceByKey(keyID string) (device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.removed {
		if d.KeyID == keyID {
			return *d, true
		}
	}
	return device{}, false
}

func (s *store) resolveDevice(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.removed[id] != nil {
		return id, true
	}
	var hit string
	// a device removed but not yet durable still answers to its prefix: the retry is the same request
	for _, m := range []map[string]*device{s.devices, s.removed} {
		for _, d := range m {
			if d.ID == id {
				return d.ID, true
			}
			if len(id) >= 4 && strings.HasPrefix(d.ID, id) {
				if hit != "" && hit != d.ID {
					return "", false
				}
				hit = d.ID
			}
		}
	}
	return hit, hit != ""
}

// stats for the health endpoint.
func (s *store) stats() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	pending := 0
	for _, r := range s.reqs {
		if r.State == "pending" {
			pending++
		}
	}
	return map[string]int{"devices": len(s.devices), "sessions": len(s.sessions), "pending": pending, "requests": len(s.reqs), "entries": len(s.attempts)}
}
