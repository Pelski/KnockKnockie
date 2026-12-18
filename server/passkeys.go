package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Passkeys: how the web console is signed in to. The first sign-in uses the admin key (the setup link makes one, or an
// existing deployment has some); the console then insists on a passkey and shows nothing else until one is registered.
// From then on the console signs in by passkey only; API keys keep working on /api/v1 and the command line. The passkeys
// live in passkeys.json (public keys only: nothing in it can sign in). Losing every passkey is recovered on the machine:
// `knockknockie passkeys reset` prints a one-time link that registers a new one without signing in.

const (
	maxPasskeys    = 20
	maxChallenges  = 256
	challengeTTL   = 5 * time.Minute
	passkeyFresh   = 5 * time.Minute // how long after a passkey assertion a new passkey may be added
	recoveryTTL    = 30 * time.Minute
	consoleKeyID   = "console"                     // the identity of a console session signed in with a passkey (no API key has this id: they are hex)
	consoleActor   = keyApproverTag + consoleKeyID // how a decision made in a passkey session is recorded
	defaultPKName  = "Passkey"
	maxCredIDBytes = 1023
)

var (
	errLastPasskey  = errors.New("last_passkey")
	errPasskeyLimit = errors.New("passkey_limit")
	errPasskeyDup   = errors.New("passkey_exists")
	errNoPasskey    = errors.New("unknown_passkey")
	errRollback     = errors.New("counter_rollback")
)

// consoleKey is who a passkey session acts as: the owner at the console, with the admin scope (which includes read) and
// the right to decide requests. It is not an API key and is never stored.
func consoleKey() apiKey {
	return apiKey{ID: consoleKeyID, Name: "Console", Scopes: []string{scopeAdmin, scopeApprove}}
}

// ---- stored passkeys ----

type passkey struct {
	ID           string    `json:"id"`           // short name for the console and the command line
	CredentialID string    `json:"credentialId"` // base64url
	UserHandle   string    `json:"userHandle"`   // base64url, random per passkey
	Name         string    `json:"name"`
	PublicKey    string    `json:"publicKey"` // the COSE key, base64url
	Alg          int       `json:"alg"`
	RPID         string    `json:"rpId"`
	SignCount    uint32    `json:"signCount"`
	CreatedAt    time.Time `json:"createdAt"`
	LastUsedAt   time.Time `json:"lastUsedAt"`
	key          *coseKey
}

type passkeysFile struct {
	Version  int        `json:"version"`
	Passkeys []*passkey `json:"passkeys"`
}

type passkeyView struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	RPID       string  `json:"rpId"`
	CreatedAt  string  `json:"createdAt"`
	LastUsedAt *string `json:"lastUsedAt"`
	Current    bool    `json:"current,omitempty"`
}

func (p *passkey) view() passkeyView {
	return passkeyView{ID: p.ID, Name: p.Name, RPID: p.RPID, CreatedAt: iso(p.CreatedAt), LastUsedAt: isoPtr(p.LastUsedAt)}
}

func passkeyIDOf(credID []byte) string {
	sum := sha256.Sum256(credID)
	return hex.EncodeToString(sum[:])[:12]
}

func validPasskeyName(n string) bool { return n != "" && len(n) <= maxKeyNameLen && cleanName(n) }

func (s *store) passkeyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.passkeys)
}

func (s *store) listPasskeys() []passkeyView {
	s.mu.Lock()
	list := make([]*passkey, 0, len(s.passkeys))
	for _, p := range s.passkeys {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
	out := make([]passkeyView, 0, len(list))
	for _, p := range list {
		out = append(out, p.view())
	}
	s.mu.Unlock()
	return out
}

// passkeyByID returns a copy of the passkey with this short id.
func (s *store) passkeyByID(id string) (passkey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.passkeys[id]
	if p == nil {
		return passkey{}, false
	}
	return *p, true
}

// passkeyByCredential finds a passkey by the credential id a browser reports (base64url).
func (s *store) passkeyByCredential(credID string) (passkey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.passkeys {
		if subtle.ConstantTimeCompare([]byte(p.CredentialID), []byte(credID)) == 1 {
			return *p, true
		}
	}
	return passkey{}, false
}

// credentialIDs lists the credential ids of every passkey (for excludeCredentials).
func (s *store) credentialIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.passkeys))
	for _, p := range s.passkeys {
		out = append(out, p.CredentialID)
	}
	sort.Strings(out)
	return out
}

func (s *store) addPasskey(p *passkey) error {
	var err error
	werr := s.mutate(func() {
		if len(s.passkeys) >= maxPasskeys {
			err = errPasskeyLimit
			return
		}
		for _, o := range s.passkeys {
			if o.CredentialID == p.CredentialID {
				err = errPasskeyDup
				return
			}
		}
		s.passkeys[p.ID] = p
		s.mark(fPasskeys, true)
		s.log.log("passkey_added", "id", p.ID)
	})
	if err != nil {
		return err
	}
	return werr
}

// removePasskey deletes one. With keepLast it refuses to delete the last one (errLastPasskey).
func (s *store) removePasskey(id string, keepLast bool) error {
	var err error
	werr := s.mutate(func() {
		if s.passkeys[id] == nil {
			err = errNoPasskey
			return
		}
		if keepLast && len(s.passkeys) == 1 {
			err = errLastPasskey
			return
		}
		delete(s.passkeys, id)
		s.mark(fPasskeys, true)
		s.log.log("passkey_removed", "id", id)
	})
	if err != nil {
		return err
	}
	return werr
}

// removeAllPasskeys deletes every passkey and says how many there were.
func (s *store) removeAllPasskeys() (int, error) {
	n := 0
	err := s.mutate(func() {
		n = len(s.passkeys)
		if n == 0 {
			return
		}
		clear(s.passkeys)
		s.mark(fPasskeys, true)
		s.log.log("passkeys_removed", "count", n)
	})
	return n, err
}

func (s *store) renamePasskey(id, name string) error {
	var err error
	werr := s.mutate(func() {
		p := s.passkeys[id]
		if p == nil {
			err = errNoPasskey
			return
		}
		p.Name = name
		s.mark(fPasskeys, true)
	})
	if err != nil {
		return err
	}
	return werr
}

// passkeyAsserted records a sign-in with the passkey: the counter must not go back (when both the stored and the new
// value are nonzero), and the check and the update are one step so two replays of one assertion cannot both pass.
func (s *store) passkeyAsserted(id string, count uint32) error {
	var err error
	werr := s.mutate(func() {
		p := s.passkeys[id]
		switch {
		case p == nil:
			err = errNoPasskey
			return
		case p.SignCount != 0 && count != 0 && count <= p.SignCount:
			err = errRollback
			return
		}
		if count > p.SignCount {
			p.SignCount = count
		}
		p.LastUsedAt = s.now()
		s.mark(fPasskeys, true)
	})
	if err != nil {
		return err
	}
	return werr
}

// ---- challenges ----

// A challenge is 32 random bytes the server keeps until the ceremony ends: it is used once (taken whatever the outcome)
// and good for five minutes. It belongs to one kind of ceremony and, when there is one, to the session or recovery link
// that asked for it.
type challenge struct {
	value   []byte
	kind    string // login, reauth, register, recover
	bind    string // the session (or recovery link) it was issued to; "" for a sign-in
	user    []byte // registration: the user handle of the passkey being made
	name    string // registration: what the passkey is called
	expires time.Time
}

type challenges struct {
	now func() time.Time
	mu  sync.Mutex
	m   map[string]*challenge
}

func newChallenges(now func() time.Time) *challenges {
	return &challenges{now: now, m: map[string]*challenge{}}
}

func (c *challenges) put(ch *challenge) string {
	id := b64.EncodeToString(randBytes(16))
	ch.value = randBytes(32)
	now := c.now()
	ch.expires = now.Add(challengeTTL)
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= maxChallenges {
		for k, o := range c.m {
			if !now.Before(o.expires) {
				delete(c.m, k)
			}
		}
	}
	for len(c.m) >= maxChallenges { // still full: the oldest goes
		oldest := ""
		for k, o := range c.m {
			if oldest == "" || o.expires.Before(c.m[oldest].expires) {
				oldest = k
			}
		}
		delete(c.m, oldest)
	}
	c.m[id] = ch
	return id
}

// take removes and returns the challenge when it is the right kind, for the right session and not expired.
func (c *challenges) take(id, kind, bind string) (*challenge, bool) {
	c.mu.Lock()
	ch := c.m[id]
	delete(c.m, id)
	c.mu.Unlock()
	if ch == nil || ch.kind != kind || ch.bind != bind || !c.now().Before(ch.expires) {
		return nil, false
	}
	return ch, true
}

// ---- the recovery link ----

// recoveryLink is the one-time link `knockknockie passkeys reset` prints: 256 random bits in the fragment, kept as a hash
// in memory, good for 30 minutes and one use. It lets a browser register a passkey without signing in. A new link
// replaces the one before.
type recoveryLink struct {
	cfg *config
	now func() time.Time

	mu      sync.Mutex
	hash    [32]byte
	expires time.Time
	live    bool
}

func newRecoveryLink(cfg *config, now func() time.Time) *recoveryLink {
	return &recoveryLink{cfg: cfg, now: now}
}

func (l *recoveryLink) issue() (token string, expires time.Time) {
	token = b64.EncodeToString(randBytes(32))
	l.mu.Lock()
	l.hash, l.expires, l.live = sha256.Sum256([]byte(token)), l.now().Add(recoveryTTL), true
	expires = l.expires
	l.mu.Unlock()
	return token, expires
}

func (l *recoveryLink) matches(token string) bool {
	if token == "" || len(token) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	return l.live && l.now().Before(l.expires) && subtle.ConstantTimeCompare(sum[:], l.hash[:]) == 1
}

// valid says the token would be accepted now, and uses nothing up.
func (l *recoveryLink) valid(token string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.matches(token)
}

// take uses the token up when it is the right one.
func (l *recoveryLink) take(token string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	ok := l.matches(token)
	if ok {
		l.live = false
	}
	return ok
}

func (l *recoveryLink) open() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.live && l.now().Before(l.expires)
}

// forRecover says whether the gate lets this request through without asking: a recovery link is open, the request is for
// the console's host, and it is one of the few exact requests the recovery page makes. Nothing else.
func (l *recoveryLink) forRecover(host, method, path string) bool {
	if !l.open() || host == "" || host != l.cfg.consoleHost() {
		return false
	}
	switch path {
	case "/recover", "/ui/app.js", "/ui/app.css", "/ui/mark.svg", "/ui/favicon-light.svg", "/ui/favicon-dark.svg":
		return method == "GET" || method == "HEAD"
	case "/ui/recover/begin", "/ui/recover/finish":
		return method == "POST"
	}
	return false
}

// ---- relying party ----

// relyingParty says which relying party id and origin a ceremony on this request is for. A browser on this machine at a
// loopback address uses that address (the name has to be localhost: a passkey cannot be bound to an IP address). Otherwise
// console_url decides, and only without it is the host the proxy reports used.
func (u *ui) relyingParty(r *http.Request) (rpID, origin string, ok bool) {
	var scheme, host, port string
	switch {
	case u.localBrowser(r):
		scheme = "http"
		host, port, _ = net.SplitHostPort(r.Host)
	case u.cfg.ConsoleURL != "":
		cu, err := url.Parse(u.cfg.ConsoleURL)
		if err != nil {
			return "", "", false
		}
		scheme, host, port = cu.Scheme, cu.Hostname(), cu.Port()
	default:
		scheme = "http"
		if secureRequest(r) {
			scheme = "https"
		}
		hp := r.Host
		if xf := firstElem(r.Header.Get("X-Forwarded-Host")); xf != "" {
			hp = xf
		}
		if h, p, err := net.SplitHostPort(hp); err == nil {
			host, port = h, p
		} else {
			host = strings.Trim(hp, "[]")
		}
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "" || net.ParseIP(host) != nil || strings.ContainsAny(host, " /@\\") {
		return "", "", false
	}
	if port == "" || scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		return host, scheme + "://" + host, true
	}
	return host, scheme + "://" + host + ":" + port, true
}

// ---- console endpoints ----

// credentialIn is what the page sends back from navigator.credentials: binary values are base64url.
type credentialIn struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	} `json:"response"`
}

func unb64(s string) ([]byte, bool) {
	b, err := b64.DecodeString(s)
	return b, err == nil && len(b) <= 32<<10
}

// ceremonyOK checks what every passkey call shares: POST, https (or a browser on this machine) and the console's origin.
func (u *ui) ceremonyOK(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return false
	}
	if !secureRequest(r) && !u.localBrowser(r) {
		apiErr(w, http.StatusForbidden, "https_required")
		return false
	}
	if !sameOrigin(r) {
		apiErr(w, http.StatusForbidden, "forbidden_origin")
		return false
	}
	return true
}

// signinInfo is public: whether a passkey exists, which decides whether the sign-in page asks for a key. Nothing else.
func (u *ui) signinInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"passkeys": u.st.passkeyCount() > 0})
}

// signinFailed answers a ceremony that did not verify: the same 401 whatever went wrong, counted against the address.
func (u *ui) signinFailed(w http.ResponseWriter, r *http.Request, why string) {
	addr := u.clientKey(r)
	if u.signins.blocked(addr) { // a valid sign-in is never refused; guessing is
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	u.signins.add(addr)
	u.log.log("ui_passkey_refused", "why", why)
	apiErr(w, http.StatusUnauthorized, "unauthorized")
}

func (u *ui) beginAllowed(w http.ResponseWriter, r *http.Request) bool {
	if !u.begins.allow(u.clientKey(r)) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return false
	}
	return true
}

// requestOptions is the publicKey argument of navigator.credentials.get: no allowed credentials (the browser offers
// the discoverable ones of this site) and user verification required.
func requestOptions(rpID string, value []byte) map[string]any {
	return map[string]any{
		"challenge": b64.EncodeToString(value), "rpId": rpID, "timeout": int(challengeTTL/time.Millisecond) - 30000,
		"userVerification": "required", "allowCredentials": []any{},
	}
}

// loginBegin starts a passkey sign-in.
func (u *ui) loginBegin(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) || !u.beginAllowed(w, r) {
		return
	}
	if u.st.passkeyCount() == 0 {
		apiErr(w, http.StatusConflict, "no_passkey")
		return
	}
	rpID, _, ok := u.relyingParty(r)
	if !ok {
		apiErr(w, http.StatusBadRequest, "passkey_host")
		return
	}
	ch := &challenge{kind: "login"}
	id := u.chal.put(ch)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "publicKey": requestOptions(rpID, ch.value)})
}

// assertion verifies the sign-in answer in body against a challenge of this kind and returns the passkey that made it.
func (u *ui) assertion(r *http.Request, b []byte, kind, bind string) (passkey, error) {
	var in struct {
		ID         string       `json:"id"`
		Credential credentialIn `json:"credential"`
	}
	if !strictJSON(b, &in) {
		return passkey{}, errors.New("bad request")
	}
	ch, ok := u.chal.take(in.ID, kind, bind)
	if !ok {
		return passkey{}, errors.New("unknown or used challenge")
	}
	rpID, origin, ok := u.relyingParty(r)
	if !ok {
		return passkey{}, errors.New("bad host")
	}
	rawID, ok := unb64(in.Credential.RawID)
	if !ok || in.Credential.ID != in.Credential.RawID {
		return passkey{}, errors.New("bad credential id")
	}
	p, found := u.st.passkeyByCredential(b64.EncodeToString(rawID))
	if !found || p.RPID != rpID {
		return passkey{}, errors.New("unknown credential")
	}
	cd, ok1 := unb64(in.Credential.Response.ClientDataJSON)
	ad, ok2 := unb64(in.Credential.Response.AuthenticatorData)
	sig, ok3 := unb64(in.Credential.Response.Signature)
	if !ok1 || !ok2 || !ok3 || p.key == nil {
		return passkey{}, errors.New("bad response")
	}
	if in.Credential.Response.UserHandle != "" {
		uh, ok := unb64(in.Credential.Response.UserHandle)
		if !ok || b64.EncodeToString(uh) != p.UserHandle {
			return passkey{}, errors.New("user handle mismatch")
		}
	}
	count, err := verifyAssertion(p.key, cd, ad, sig, ch.value, rpID, origin)
	if err != nil {
		return passkey{}, err
	}
	if err := u.st.passkeyAsserted(p.ID, count); err != nil {
		return passkey{}, err
	}
	return p, nil
}

// loginFinish completes a passkey sign-in and starts the session.
func (u *ui) loginFinish(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	b, ok := body(w, r, 32<<10)
	if !ok {
		return
	}
	p, err := u.assertion(r, b, "login", "")
	if err != nil {
		u.signinFailed(w, r, err.Error())
		return
	}
	now := u.now()
	h := u.startSession(w, r, uiSession{cred: p.ID, asserted: now})
	u.log.log("ui_passkey_signin", "passkey", p.ID)
	writeJSON(w, http.StatusOK, u.sessionDoc(r, consoleKey(), h))
}

// reauthBegin and reauthFinish: a signed-in session proves again that a person with a passkey is there (user
// verification), which is what allows adding a passkey for the next five minutes.
func (u *ui) reauthBegin(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	_, h, ok := u.currentAt(w, r, true)
	if !ok || !u.writeOK(w, r, h) || !u.beginAllowed(w, r) {
		return
	}
	rpID, _, ok := u.relyingParty(r)
	if !ok {
		apiErr(w, http.StatusBadRequest, "passkey_host")
		return
	}
	ch := &challenge{kind: "reauth", bind: h}
	id := u.chal.put(ch)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "publicKey": requestOptions(rpID, ch.value)})
}

func (u *ui) reauthFinish(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	_, h, ok := u.currentAt(w, r, true)
	if !ok || !u.writeOK(w, r, h) {
		return
	}
	b, ok := body(w, r, 32<<10)
	if !ok {
		return
	}
	if _, err := u.assertion(r, b, "reauth", h); err != nil {
		u.signinFailed(w, r, err.Error())
		return
	}
	u.mu.Lock()
	if s := u.sessions[h]; s != nil {
		s.asserted = u.now()
	}
	u.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"freshFor": int(passkeyFresh / time.Second)})
}

// creationOptions is the publicKey argument of navigator.credentials.create: attestation none, a resident key when the
// authenticator can, user verification required, ES256, EdDSA and RS256. Each passkey gets its own random user handle, so
// that making a second one on the same authenticator does not replace the first.
func (u *ui) creationOptions(rpID, name string, user, value []byte) map[string]any {
	exclude := []any{}
	for _, id := range u.st.credentialIDs() {
		exclude = append(exclude, map[string]any{"type": "public-key", "id": id})
	}
	site := u.cfg.ServerName
	if site == "" {
		site = "KnockKnockie"
	}
	return map[string]any{
		"rp":        map[string]any{"id": rpID, "name": site},
		"user":      map[string]any{"id": b64.EncodeToString(user), "name": name, "displayName": name},
		"challenge": b64.EncodeToString(value),
		"pubKeyCredParams": []any{
			map[string]any{"type": "public-key", "alg": algES256},
			map[string]any{"type": "public-key", "alg": algEdDSA},
			map[string]any{"type": "public-key", "alg": algRS256},
		},
		"timeout":                int(challengeTTL/time.Millisecond) - 30000,
		"attestation":            "none",
		"authenticatorSelection": map[string]any{"residentKey": "preferred", "userVerification": "required"},
		"excludeCredentials":     exclude,
	}
}

// registerAllowed says whether this session may add a passkey now: the first one (a key session, nothing else exists) at
// once, any later one only within five minutes of a passkey assertion.
func (u *ui) registerAllowed(w http.ResponseWriter, s uiSession) bool {
	if s.cred == "" {
		return true // signedIn has checked that this is the admin key and that no passkey exists
	}
	if u.now().Sub(s.asserted) > passkeyFresh {
		apiErr(w, http.StatusForbidden, "reauth_required")
		return false
	}
	return true
}

func (u *ui) newCreation(r *http.Request, name, kind, bind string) (id string, opts map[string]any, status int, code string) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultPKName
	}
	if !validPasskeyName(name) {
		return "", nil, http.StatusBadRequest, "bad_name"
	}
	rpID, _, ok := u.relyingParty(r)
	if !ok {
		return "", nil, http.StatusBadRequest, "passkey_host"
	}
	if u.st.passkeyCount() >= maxPasskeys {
		return "", nil, http.StatusConflict, "passkey_limit"
	}
	ch := &challenge{kind: kind, bind: bind, user: randBytes(16), name: name}
	id = u.chal.put(ch)
	return id, u.creationOptions(rpID, name, ch.user, ch.value), 0, ""
}

// registerBegin starts adding a passkey to the signed-in session.
func (u *ui) registerBegin(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	s, h, _, ok := u.signedIn(w, r, true)
	if !ok || !u.writeOK(w, r, h) || !u.registerAllowed(w, s) || !u.beginAllowed(w, r) {
		return
	}
	b, ok := body(w, r, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if len(b) > 0 && !decodeBody(w, b, &in) {
		return
	}
	id, opts, status, code := u.newCreation(r, in.Name, "register", h)
	if code != "" {
		apiErr(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "publicKey": opts})
}

// creationIn is the body of a registration's second call.
type creationIn struct {
	ID         string       `json:"id"`
	Token      string       `json:"token,omitempty"`
	Credential credentialIn `json:"credential"`
}

// finishCreation verifies the answer of a credential creation against the challenge and makes the passkey (not yet stored).
func (u *ui) finishCreation(r *http.Request, in creationIn, kind, bind string) (*passkey, int, string) {
	ch, ok := u.chal.take(in.ID, kind, bind)
	if !ok {
		return nil, http.StatusBadRequest, "challenge_expired"
	}
	rpID, origin, ok := u.relyingParty(r)
	if !ok {
		return nil, http.StatusBadRequest, "passkey_host"
	}
	rawID, ok := unb64(in.Credential.RawID)
	cd, ok1 := unb64(in.Credential.Response.ClientDataJSON)
	att, ok2 := unb64(in.Credential.Response.AttestationObject)
	if !ok || !ok1 || !ok2 || in.Credential.ID != in.Credential.RawID || len(rawID) == 0 || len(rawID) > maxCredIDBytes {
		return nil, http.StatusBadRequest, errBadRequest
	}
	reg, err := verifyRegistration(cd, att, rawID, ch.value, rpID, origin)
	if err != nil {
		u.log.log("ui_passkey_register_refused", "why", err.Error())
		return nil, http.StatusBadRequest, "passkey_invalid"
	}
	p := &passkey{
		ID: passkeyIDOf(reg.credID), CredentialID: b64.EncodeToString(reg.credID), UserHandle: b64.EncodeToString(ch.user), Name: ch.name,
		PublicKey: b64.EncodeToString(reg.cose), Alg: reg.key.alg, RPID: rpID, SignCount: reg.signs, CreatedAt: u.now(), key: reg.key,
	}
	return p, 0, ""
}

func (u *ui) storePasskey(w http.ResponseWriter, p *passkey) bool {
	switch err := u.st.addPasskey(p); {
	case err == nil:
		return true
	case errors.Is(err, errPasskeyDup):
		apiErr(w, http.StatusConflict, "passkey_exists")
	case errors.Is(err, errPasskeyLimit):
		apiErr(w, http.StatusConflict, "passkey_limit")
	default:
		apiErr(w, http.StatusInternalServerError, errStorage)
	}
	return false
}

// registerFinish stores the new passkey. A key session that made the first one becomes a passkey session (and gets a new
// cookie: the privilege changed); a passkey session simply gains another passkey and uses its freshness up.
func (u *ui) registerFinish(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	s, h, _, ok := u.signedIn(w, r, true)
	if !ok || !u.writeOK(w, r, h) || !u.registerAllowed(w, s) {
		return
	}
	b, ok := body(w, r, 32<<10)
	if !ok {
		return
	}
	var in creationIn
	if !decodeBody(w, b, &in) {
		return
	}
	p, status, code := u.finishCreation(r, in, "register", h)
	if code != "" {
		apiErr(w, status, code)
		return
	}
	if !u.storePasskey(w, p) {
		return
	}
	if s.cred == "" {
		u.endSession(h)
		nh := u.startSession(w, r, uiSession{cred: p.ID, asserted: u.now()})
		u.log.log("ui_passkey_first", "passkey", p.ID)
		doc := u.sessionDoc(r, consoleKey(), nh)
		doc["passkey"] = p.view()
		writeJSON(w, http.StatusOK, doc)
		return
	}
	u.mu.Lock()
	if cur := u.sessions[h]; cur != nil {
		cur.asserted = time.Time{}
	}
	u.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": p.view()})
}

// passkeys lists them (GET), renames one (PUT) or removes one (DELETE). The last one cannot be removed here: that is what
// the command line is for.
func (u *ui) passkeys(w http.ResponseWriter, r *http.Request, id string) {
	s, h, _, ok := u.passkeySession(w, r)
	if !ok {
		return
	}
	switch {
	case id == "" && r.Method == http.MethodGet:
		list := u.st.listPasskeys()
		for i := range list {
			list[i].Current = list[i].ID == s.cred
		}
		writeJSON(w, http.StatusOK, map[string]any{"passkeys": list})
	case id != "" && r.Method == http.MethodPut:
		if !u.writeOK(w, r, h) {
			return
		}
		b, ok := body(w, r, 4<<10)
		if !ok {
			return
		}
		var in struct {
			Name string `json:"name"`
		}
		if !decodeBody(w, b, &in) {
			return
		}
		name := strings.TrimSpace(in.Name)
		if !validPasskeyName(name) {
			apiErrDetails(w, http.StatusBadRequest, "invalid", []string{fmt.Sprintf("name: 1-%d characters without control characters", maxKeyNameLen)})
			return
		}
		switch err := u.st.renamePasskey(id, name); {
		case err == nil:
			writeJSON(w, http.StatusOK, struct{}{})
		case errors.Is(err, errNoPasskey):
			apiErr(w, http.StatusNotFound, "unknown_passkey")
		default:
			apiErr(w, http.StatusInternalServerError, errStorage)
		}
	case id != "" && r.Method == http.MethodDelete:
		if !u.writeOK(w, r, h) {
			return
		}
		switch err := u.st.removePasskey(id, true); {
		case err == nil:
			writeJSON(w, http.StatusOK, struct{}{})
		case errors.Is(err, errNoPasskey):
			apiErr(w, http.StatusNotFound, "unknown_passkey")
		case errors.Is(err, errLastPasskey):
			apiErr(w, http.StatusConflict, "last_passkey")
		default:
			apiErr(w, http.StatusInternalServerError, errStorage)
		}
	default:
		w.Header().Set("Allow", "GET, PUT, DELETE")
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}

// recoverBegin starts registering a passkey with a recovery link's token. It uses nothing up.
func (u *ui) recoverBegin(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	b, ok := body(w, r, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Token string `json:"token"`
		Name  string `json:"name"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	if !u.recov.valid(token) {
		u.recoverRefused(w, r)
		return
	}
	if !u.beginAllowed(w, r) {
		return
	}
	id, opts, status, code := u.newCreation(r, in.Name, "recover", sha256hex(token))
	if code != "" {
		apiErr(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "publicKey": opts})
}

func (u *ui) recoverRefused(w http.ResponseWriter, r *http.Request) {
	addr := u.clientKey(r)
	if u.signins.blocked(addr) { // a valid token is never refused; guessing is
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	u.signins.add(addr)
	u.log.log("ui_recover_refused")
	apiErr(w, http.StatusForbidden, "recover_unavailable")
}

// recoverFinish registers the passkey and, only then, uses the link up; the browser is signed in with the new passkey.
func (u *ui) recoverFinish(w http.ResponseWriter, r *http.Request) {
	if !u.ceremonyOK(w, r, http.MethodPost) {
		return
	}
	b, ok := body(w, r, 32<<10)
	if !ok {
		return
	}
	var in creationIn
	if !decodeBody(w, b, &in) {
		return
	}
	token := strings.TrimSpace(in.Token)
	if !u.recov.valid(token) {
		u.recoverRefused(w, r)
		return
	}
	p, status, code := u.finishCreation(r, in, "recover", sha256hex(token))
	if code != "" {
		apiErr(w, status, code)
		return
	}
	if !u.recov.take(token) { // someone else finished first
		u.recoverRefused(w, r)
		return
	}
	if !u.storePasskey(w, p) {
		return
	}
	h := u.startSession(w, r, uiSession{cred: p.ID, asserted: u.now()})
	u.gateSession(w, r, consoleKey())
	u.log.log("ui_recover_done", "passkey", p.ID)
	doc := u.sessionDoc(r, consoleKey(), h)
	doc["passkey"] = p.view()
	writeJSON(w, http.StatusOK, doc)
}

// ---- admin socket ----

// passkeysAdmin serves /passkeys on the admin socket: list, remove, and the recovery link.
func (a *admin) passkeysAdmin(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/passkeys"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"passkeys": a.st.listPasskeys()})
	case rest == "reset" && r.Method == http.MethodPost:
		var in struct {
			RemoveAll bool `json:"removeAll"`
		}
		if !strictJSON(mustBody(r), &in) {
			apiErr(w, http.StatusBadRequest, errBadRequest)
			return
		}
		removed := 0
		if in.RemoveAll {
			n, err := a.st.removeAllPasskeys()
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errStorage, "message": "the change could not be written to the state directory: fix the disk and try again"})
				return
			}
			removed = n
		}
		token, expires := a.recov.issue()
		frag := "/recover#" + token
		out := map[string]any{"path": frag, "expiresAt": iso(expires), "validMinutes": int(recoveryTTL / time.Minute), "removed": removed}
		if a.cfg.ConsoleURL != "" {
			out["link"] = a.cfg.ConsoleURL + frag
		}
		if _, port, err := net.SplitHostPort(a.cfg.AdminListen); err == nil && loopbackAddr(a.cfg.AdminListen) {
			out["local"] = "http://" + net.JoinHostPort("localhost", port) + frag // a passkey cannot be bound to an IP address
		}
		a.log.log("passkey_reset_link_issued", "validMinutes", int(recoveryTTL/time.Minute), "removedAll", in.RemoveAll)
		writeJSON(w, http.StatusOK, out)
	case rest != "" && rest != "reset" && r.Method == http.MethodDelete:
		switch err := a.st.removePasskey(rest, false); {
		case err == nil:
			writeJSON(w, http.StatusOK, map[string]any{"removed": rest, "remaining": a.st.passkeyCount()})
		case errors.Is(err, errNoPasskey):
			apiErr(w, http.StatusNotFound, "unknown_passkey")
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errStorage, "message": "the change could not be written to the state directory: the passkey is removed in memory but will come back after a restart; fix the disk and try again"})
		}
	default:
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
	}
}
