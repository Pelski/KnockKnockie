package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// First run without the command line. While no admin key exists, the server makes a one-time setup token and prints a
// link that carries it in the fragment (which no proxy or log ever sees). The console's setup page posts the token to
// /ui/setup, which makes the first admin key and signs in. The token is 256 random bits, kept only as a hash, good for
// 30 minutes and one use, refused as soon as any admin key exists, and exists on the console listener only.
const setupTTL = 30 * time.Minute

type setupToken struct {
	first bool // a truly first start: nothing was in the state directory before
	st    *store
	cfg   *config
	log   *logger
	now   func() time.Time

	mu      sync.Mutex
	hash    [32]byte
	expires time.Time
	live    bool // issued and not yet used
}

// firstStart: no state file exists yet. A server that already had state (even only a settings file) never offers the
// link again: a missing or damaged keys.json must not hand admin to whoever reads the logs.
func firstStart(dir string) bool {
	for _, n := range []string{"keys.json", "devices.json", "sessions.json", "settings.json"} {
		if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
			return false
		}
	}
	return true
}

func newSetupToken(cfg *config, st *store, log *logger, first bool) *setupToken {
	return &setupToken{st: st, cfg: cfg, log: log, now: st.now, first: first && cfg.SetupLink}
}

// issue makes a fresh token (the previous one stops working); ok is false when an admin key exists already.
func (s *setupToken) issue() (token string, ok bool) {
	if !s.first || s.st.hasAdminKey() {
		return "", false
	}
	token = base64.RawURLEncoding.EncodeToString(randBytes(32))
	s.mu.Lock()
	s.hash, s.expires, s.live = sha256.Sum256([]byte(token)), s.now().Add(setupTTL), true
	s.mu.Unlock()
	return token, true
}

// open: a token is valid right now and nothing could be signed in with an admin key yet.
func (s *setupToken) open() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	live := s.live && s.now().Before(s.expires)
	s.mu.Unlock()
	return live && !s.st.hasAdminKey()
}

// take uses the token up when it is the right one; every other case (wrong, expired, used, admin key exists) is false.
func (s *setupToken) take(token string) bool {
	if s == nil || token == "" || len(token) > 128 {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	s.mu.Lock()
	ok := s.live && s.now().Before(s.expires) && subtle.ConstantTimeCompare(sum[:], s.hash[:]) == 1
	if ok {
		s.live = false
	}
	s.mu.Unlock()
	return ok && !s.st.hasAdminKey()
}

// consoleHost is the host the console is published on (from console_url), "" when unknown.
func (c *config) consoleHost() string {
	if c.ConsoleURL == "" {
		return ""
	}
	u, err := url.Parse(c.ConsoleURL)
	if err != nil {
		return ""
	}
	return normHost(u.Host)
}

// forSetup says whether the gate lets this request through without asking: the first-run window is open, the request is
// for the console's host, and it is one of the few exact requests the setup page makes. Nothing else.
func (s *setupToken) forSetup(host, method, path string) bool {
	if !s.open() || host == "" || host != s.cfg.consoleHost() {
		return false
	}
	switch path {
	case "/setup", "/ui/app.js", "/ui/app.css", "/ui/mark.svg", "/ui/favicon-light.svg", "/ui/favicon-dark.svg", "/ui/session":
		return method == "GET" || method == "HEAD"
	case "/ui/setup":
		return method == "POST"
	}
	return false
}

// announce prints the link, once, as a plain line for a person on stderr. The structured log says only that a link was
// issued and until when: logs are shipped and read by others, and the token is admin. Without a link (not a first
// start, or setup_link off) and without an admin key, only the command-line hint is printed.
func (s *setupToken) announce(stderr io.Writer) {
	if s.st.hasAdminKey() {
		return
	}
	token, ok := s.issue()
	if !ok {
		fmt.Fprint(stderr, "\nknockknockie: no admin key yet. Make one on the command line: knockknockie keys create --name console --scope admin\n\n")
		return
	}
	frag := "/setup#" + token
	link := frag
	if s.cfg.ConsoleURL != "" {
		link = s.cfg.ConsoleURL + frag
	}
	until := s.now().Add(setupTTL)
	s.log.log("setup_link_issued", "validMinutes", int(setupTTL/time.Minute), "until", until.UTC().Format(time.RFC3339))
	fmt.Fprintf(stderr, "\nknockknockie: no admin key yet. To set the server up in your browser, open this link within %d minutes (it works once):\n\n  %s\n", int(setupTTL/time.Minute), link)
	if s.cfg.AdminListen != "" {
		if _, port, err := net.SplitHostPort(s.cfg.AdminListen); err == nil && loopbackAddr(s.cfg.AdminListen) {
			// localhost, not the address: a passkey cannot be bound to an IP address
			fmt.Fprintf(stderr, "  or, on this machine:  http://%s%s\n", net.JoinHostPort("localhost", port), frag)
		}
	}
	fmt.Fprint(stderr, "\nOr make the key on the command line: knockknockie keys create --name console --scope admin\n\n")
}

// hasAdminKey reports whether any key can administer the server.
func (s *store) hasAdminKey() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range s.keys {
		if k.hasExact(scopeAdmin) {
			return true
		}
	}
	return false
}

// ---- console endpoint ----

// setup makes the first admin key from the setup token and signs in. The key is in the answer, once.
func (u *ui) setup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if !secureRequest(r) && !u.localBrowser(r) {
		apiErr(w, http.StatusForbidden, "https_required")
		return
	}
	if !sameOrigin(r) {
		apiErr(w, http.StatusForbidden, "forbidden_origin")
		return
	}
	b, ok := body(w, r, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Token string `json:"token"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	addr := u.clientKey(r)
	if u.st.passkeyCount() > 0 || !u.setupTok.take(strings.TrimSpace(in.Token)) {
		if u.signins.blocked(addr) { // a valid token is never refused; guessing is
			apiErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		u.signins.add(addr)
		u.log.log("ui_setup_refused")
		apiErr(w, http.StatusForbidden, "setup_unavailable")
		return
	}
	k, secret, err := u.st.createKey("Console", []string{scopeAdmin})
	if err != nil {
		u.log.log("ui_setup_error", "error", err.Error())
		apiErr(w, http.StatusInternalServerError, errStorage)
		return
	}
	h := u.startSession(w, r, uiSession{keyID: k.ID})
	u.gateSession(w, r, k)
	u.log.log("ui_setup_done", "key", k.ID)
	doc := u.sessionDoc(r, k, h)
	doc["key"] = secret
	writeJSON(w, http.StatusOK, doc)
}

// setupGateTTL is how long the browser that did the first-run setup stays let in to the console host: long enough to
// pair a phone from the setup guide, after which the phone decides like for every other site.
const setupGateTTL = time.Hour

// gateSession lets this browser through the gate to the console host for an hour. The setup window closes with the
// token, and no phone can be paired before the console is used, so without this the console would shut on the person
// who just set it up. It is a normal gate session: its grant is the console host's application only, it is recorded as
// approved by the new admin key (so removing the key takes it back), and it ends like any other.
func (u *ui) gateSession(w http.ResponseWriter, r *http.Request, k apiKey) {
	host := u.cfg.consoleHost()
	if host == "" || !secureRequest(r) {
		return // not behind a gate that could be asking
	}
	ip := u.clientAddress(r)
	if ip == "" {
		ip = "unknown"
	}
	token, ttl := u.st.createSetupSession(clientInfo{Host: host, IP: ip, UA: r.UserAgent()}, k, setupGateTTL)
	http.SetCookie(w, &http.Cookie{
		Name: u.cfg.SessionCookie, Value: token, Domain: u.cfg.CookieDomain, Path: "/",
		Expires: u.now().Add(ttl), MaxAge: int(ttl / time.Second), Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}
