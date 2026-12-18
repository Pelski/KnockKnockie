package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"knockknockie/internal/qr"
)

//go:embed ui/index.html
var uiIndex []byte

//go:embed ui/app.js
var uiScript []byte

//go:embed ui/favicon-light.svg
var uiFaviconLight []byte

//go:embed ui/favicon-dark.svg
var uiFaviconDark []byte

//go:embed ui/app.css
var uiStyle []byte

// The web UI lives on its own listener (admin_listen). It is a single page that talks to the same /api/v1 handlers
// as every other client. The first sign-in takes an admin key and leads straight to registering a passkey; from then on
// signing in takes a passkey and nothing else (see passkeys.go). The server keeps a session and the browser holds only an
// opaque cookie. There is no inline script or style anywhere (strict CSP), every
// write needs the session's CSRF token, and nothing is cached.

const (
	uiIdle        = 15 * time.Minute
	uiAbsolute    = 8 * time.Hour
	maxUISessions = 50
	maxPreviews   = 8
	previewLife   = 10 * time.Minute
	cookieSecure  = "__Host-kk_ui"
	cookiePlain   = "kk_ui"
)

const uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-src 'self'; " +
	"form-action 'none'; frame-ancestors 'none'; base-uri 'none'"

// uiSession is one signed-in browser. A session begins as a key session (the admin key signed in: keyID) that may do
// nothing but register a passkey; once a passkey exists it is a passkey session (cred: the passkey's short id) and has the
// whole console. asserted is when a passkey last proved that a person is there (sign-in, or the check before adding one).
type uiSession struct {
	keyID    string
	cred     string
	asserted time.Time
	created  time.Time
	last     time.Time
}

type uiPreview struct {
	pages   *pages
	expires time.Time
}

type ui struct {
	cfg   *config
	st    *store
	integ *integ
	log   *logger
	now   func() time.Time

	secretSum [32]byte
	csrfKey   []byte
	signins   *windowLimiter // failed sign-ins per address
	setupTok  *setupToken    // the first-run token (nil in tests that do not need it)
	recov     *recoveryLink  // the one-time link of `knockknockie passkeys reset`
	chal      *challenges    // WebAuthn challenges in flight
	begins    *windowLimiter // WebAuthn ceremonies started per address

	mu       sync.Mutex
	sessions map[string]*uiSession // by sha256 of the cookie value
	previews map[string]*uiPreview
}

func newUI(cfg *config, st *store, in *integ, log *logger) *ui {
	return &ui{
		cfg: cfg, st: st, integ: in, log: log, now: st.now, secretSum: sha256.Sum256([]byte(cfg.ProxySecret)), csrfKey: randBytes(32),
		signins: newWindowLimiter(st.now, cfg.PairAttempts, cfg.PairWindow, maxLimiterKey),
		begins:  newWindowLimiter(st.now, 60, time.Minute, maxLimiterKey),
		recov:   newRecoveryLink(cfg, st.now), chal: newChallenges(st.now),
		sessions: map[string]*uiSession{}, previews: map[string]*uiPreview{},
	}
}

// secure: the browser reached us over https (directly, or through the proxy that says so).
func secureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(firstElem(r.Header.Get("X-Forwarded-Proto")), "https")
}

// direct: no proxy headers and a loopback peer: someone on this machine.
func directLoopback(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Forwarded-Host") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	return net.ParseIP(host).IsLoopback()
}

// localBrowser: the request is from a browser on this machine to a loopback listener: no proxy headers, a loopback peer,
// the Host of a loopback name with this listener's port (not a name a visitor chose), and an Origin, when there is one,
// that is that same origin (so a page on another site, DNS rebinding included, is no local browser).
func (u *ui) localBrowser(r *http.Request) bool {
	if !directLoopback(r) {
		return false
	}
	_, port, err := net.SplitHostPort(u.cfg.AdminListen)
	if err != nil {
		return false
	}
	host, hport, err := net.SplitHostPort(r.Host)
	if err != nil || hport != port {
		return false
	}
	if h := strings.ToLower(host); h != "localhost" && h != "127.0.0.1" && h != "::1" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		ou, err := url.Parse(o)
		if err != nil || ou.Scheme != "http" || !strings.EqualFold(ou.Host, r.Host) {
			return false
		}
	}
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return false
	}
	return true
}

func (u *ui) headers(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Content-Security-Policy", uiCSP)
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	if secureRequest(r) {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

// authorizedProxy: with proxy_secret set, the proxy must send it. A browser on this machine that connects directly to a
// listener bound to loopback (no proxy headers at all) is the owner at the keyboard and needs no secret; anything that
// comes with proxy headers, or reaches a listener bound beyond loopback, does.
func (u *ui) authorizedProxy(r *http.Request) bool {
	if u.cfg.ProxySecret == "" {
		return true
	}
	if loopbackAddr(u.cfg.AdminListen) && u.localBrowser(r) {
		return true
	}
	got := sha256.Sum256([]byte(r.Header.Get(secretHdr)))
	return subtle.ConstantTimeCompare(got[:], u.secretSum[:]) == 1
}

func (u *ui) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.headers(w, r)
	if !u.authorizedProxy(r) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	p := r.URL.Path
	switch {
	case p == "/index.html" || consolePage(p):
		// the console is one page with real addresses: every screen has its own path and the page draws it. The first-run
		// token page keeps /setup (its token is in the fragment); the setup guide is /guide
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		asset(w, "text/html; charset=utf-8", uiIndex)
	case p == "/ui/app.js":
		asset(w, "text/javascript; charset=utf-8", uiScript)
	case p == "/ui/app.css":
		asset(w, "text/css; charset=utf-8", uiStyle)
	case p == "/ui/mark.svg":
		asset(w, "image/svg+xml", defaultLogo)
	case p == "/ui/favicon-light.svg":
		asset(w, "image/svg+xml", uiFaviconLight)
	case p == "/ui/favicon-dark.svg":
		asset(w, "image/svg+xml", uiFaviconDark)
	case p == "/ui/login":
		u.login(w, r)
	case p == "/ui/logout":
		u.logout(w, r)
	case p == "/ui/setup":
		u.setup(w, r)
	case p == "/ui/signin":
		u.signinInfo(w, r)
	case p == "/ui/passkey/login/begin":
		u.loginBegin(w, r)
	case p == "/ui/passkey/login/finish":
		u.loginFinish(w, r)
	case p == "/ui/passkey/reauth/begin":
		u.reauthBegin(w, r)
	case p == "/ui/passkey/reauth/finish":
		u.reauthFinish(w, r)
	case p == "/ui/passkey/register/begin":
		u.registerBegin(w, r)
	case p == "/ui/passkey/register/finish":
		u.registerFinish(w, r)
	case p == "/ui/recover/begin":
		u.recoverBegin(w, r)
	case p == "/ui/recover/finish":
		u.recoverFinish(w, r)
	case p == "/ui/passkeys" || strings.HasPrefix(p, "/ui/passkeys/"):
		u.passkeys(w, r, strings.TrimPrefix(strings.TrimPrefix(p, "/ui/passkeys"), "/"))
	case p == "/ui/session":
		u.sessionInfo(w, r)
	case p == "/ui/pairing":
		u.pairing(w, r)
	case p == "/ui/preview":
		u.createPreview(w, r)
	case strings.HasPrefix(p, "/ui/preview/"):
		u.showPreview(w, r, strings.TrimPrefix(p, "/ui/preview/"))
	case strings.HasPrefix(p, "/api/v1/") || p == "/api/v1":
		u.api(w, r, strings.TrimPrefix(p, "/api/v1"))
	default:
		// an address that is no screen: a person who followed a stale link is shown the page, which says so inside its
		// frame; everything else (an image, a script, an API call) gets the plain JSON answer
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && navigationRequest(r) && !strings.HasPrefix(p, "/ui/") && !strings.HasPrefix(p, "/api/") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusNotFound)
			if r.Method == http.MethodGet {
				w.Write(uiIndex)
			}
			return
		}
		apiErr(w, http.StatusNotFound, "not_found")
	}
}

// consolePages are the first path segments of the console's screens; the page's own route table (PATHS in app.js) uses
// the same ones, and a test holds the two together. "" is the Overview, "setup" the first-run token page, "recover" the
// page of a passkey recovery link.
var consolePages = map[string]bool{
	"": true, "overview": true, "rules": true, "apps": true, "devices": true, "keys": true, "webhooks": true,
	"appearance": true, "limits": true, "about": true, "guide": true, "setup": true, "recover": true, "passkeys": true,
}

// consolePage: the path is a screen of the console or something inside one (the guide's steps, an open panel).
func consolePage(p string) bool {
	first, _, _ := strings.Cut(strings.TrimPrefix(p, "/"), "/")
	if p == "/setup" || p == "/recover" || p == "/" {
		return true
	}
	return first != "" && first != "setup" && first != "recover" && consolePages[first] && !strings.Contains(p, "//") && len(p) <= 100
}

// navigationRequest: a browser asking for a page (not an image, a script or an API call).
func navigationRequest(r *http.Request) bool {
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" && d != "document" {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func asset(w http.ResponseWriter, ctype string, b []byte) {
	w.Header().Set("Content-Type", ctype)
	w.Write(b)
}

// ---- sessions ----

func (u *ui) cookieValue(r *http.Request) string {
	name := cookiePlain
	if secureRequest(r) {
		name = cookieSecure
	}
	if c, err := r.Cookie(name); err == nil {
		return c.Value
	}
	return ""
}

// session returns the live session of the request and marks it used; idle and absolute limits apply.
func (u *ui) session(r *http.Request) (*uiSession, string) { return u.sessionAt(r, true) }

// sessionAt is session; touch says whether the call counts as the person being there. The page's own polling
// (state, events, pairing status) does not, so an idle console signs out even while it is open.
func (u *ui) sessionAt(r *http.Request, touch bool) (*uiSession, string) {
	v := u.cookieValue(r)
	if v == "" {
		return nil, ""
	}
	h := sha256hex(v)
	u.mu.Lock()
	defer u.mu.Unlock()
	s := u.sessions[h]
	now := u.now()
	if s == nil {
		return nil, ""
	}
	if now.Sub(s.last) > uiIdle || now.Sub(s.created) > uiAbsolute {
		delete(u.sessions, h)
		return nil, ""
	}
	if touch {
		s.last = now
	}
	cp := *s
	return &cp, h
}

func (u *ui) csrf(idHash string) string {
	m := hmac.New(sha256.New, u.csrfKey)
	m.Write([]byte(idHash))
	return hex.EncodeToString(m.Sum(nil))
}

func (u *ui) clientKey(r *http.Request) string {
	ip := clientAddr(r.Header, u.cfg.ClientIPHeader, u.cfg.ClientIPHops)
	if ip == "unknown" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err == nil {
			ip = normIP(host)
		}
	}
	return limitKey(ip)
}

func (u *ui) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	secure := secureRequest(r)
	name := cookiePlain
	if secure {
		name = cookieSecure
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

// sameOrigin rejects a write that the browser says came from elsewhere.
func sameOrigin(r *http.Request) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" && s != "none" {
		return false
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	ou, err := url.Parse(o)
	if err != nil {
		return false
	}
	host := r.Host
	if xf := firstElem(r.Header.Get("X-Forwarded-Host")); xf != "" {
		host = xf
	}
	return strings.EqualFold(ou.Host, host)
}

// writeOK checks what every state-changing request of a signed-in session must carry.
func (u *ui) writeOK(w http.ResponseWriter, r *http.Request, idHash string) bool {
	if !sameOrigin(r) {
		apiErr(w, http.StatusForbidden, "forbidden_origin")
		return false
	}
	got := r.Header.Get("X-CSRF-Token")
	want := u.csrf(idHash)
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		apiErr(w, http.StatusForbidden, "csrf")
		return false
	}
	if r.ContentLength != 0 && !isJSON(r) {
		apiErr(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return false
	}
	return true
}

func (u *ui) login(w http.ResponseWriter, r *http.Request) {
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
	if u.st.passkeyCount() > 0 { // once a passkey exists the console signs in with passkeys only: no key is even looked at
		apiErr(w, http.StatusForbidden, "passkey_only")
		return
	}
	key := u.clientKey(r)
	b, ok := body(w, r, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	k, found := u.st.authKey(strings.TrimSpace(in.Key))
	if !found || !k.hasExact(scopeAdmin) { // only an admin key may start the passkey registration that follows
		if u.signins.blocked(key) { // a valid key is never refused; guessing is
			apiErr(w, http.StatusTooManyRequests, "rate_limited")
			return
		}
		u.signins.add(key)
		u.log.log("ui_signin_failed")
		apiErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	h := u.startSession(w, r, uiSession{keyID: k.ID})
	u.log.log("ui_signin", "key", k.ID)
	writeJSON(w, http.StatusOK, u.sessionDoc(r, k, h))
}

// startSession opens a session as sess describes (its key or passkey, and its freshness): a new session and its cookie.
// It returns the session's id hash.
func (u *ui) startSession(w http.ResponseWriter, r *http.Request, sess uiSession) string {
	value := base64.RawURLEncoding.EncodeToString(randBytes(32))
	h := sha256hex(value)
	now := u.now()
	u.mu.Lock()
	if len(u.sessions) >= maxUISessions {
		var oldest string
		for id, s := range u.sessions {
			if oldest == "" || s.last.Before(u.sessions[oldest].last) {
				oldest = id
			}
		}
		delete(u.sessions, oldest)
	}
	sess.created, sess.last = now, now
	u.sessions[h] = &sess
	u.mu.Unlock()
	u.setCookie(w, r, value, int(uiAbsolute/time.Second))
	return h
}

// sessionDoc is what the console learns on sign-in: its CSRF value and who it is. address and network are the address
// the console is reached from and the network around it (/32, or /64 for IPv6), for "add my network".
func (u *ui) sessionDoc(r *http.Request, k apiKey, idHash string) map[string]any {
	if k.ID != consoleKeyID { // a key session: the console may do nothing but register a passkey
		return map[string]any{"csrf": u.csrf(idHash), "passkeyRequired": true, "name": k.Name, "scopes": []string{}, "keyId": k.ID, "serverName": u.cfg.ServerName, "version": version}
	}
	doc := map[string]any{"csrf": u.csrf(idHash), "keyId": k.ID, "name": k.Name, "scopes": k.Scopes, "serverName": u.cfg.ServerName, "version": version}
	if ip := u.clientAddress(r); ip != "" {
		doc["address"], doc["network"], doc["addressShared"] = ip, networkOf(ip), addressMayBeShared(ip, r.RemoteAddr)
	}
	return doc
}

// clientAddress is the address the request comes from, as the console sees it ("" when unknown).
func (u *ui) clientAddress(r *http.Request) string {
	ip := clientAddr(r.Header, u.cfg.ClientIPHeader, u.cfg.ClientIPHops)
	if ip == "unknown" {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return ""
		}
		ip = normIP(host)
	}
	if net.ParseIP(ip) == nil {
		return ""
	}
	return ip
}

// addressMayBeShared: the address the console sees may be the proxy's or the container network's, the same for every
// visitor, so a rule made from it could open the gate to everyone. True for loopback, private, CGNAT, link-local and
// unspecified addresses, and for the TCP peer itself (the client address header did not name anyone else).
func addressMayBeShared(ip, remoteAddr string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return true
	}
	if p.IsLoopback() || p.IsPrivate() || p.IsLinkLocalUnicast() || p.IsLinkLocalMulticast() || p.IsUnspecified() {
		return true
	}
	if v4 := p.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 { // 100.64.0.0/10
		return true
	}
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		if peer := net.ParseIP(host); peer != nil && peer.Equal(p) {
			return true
		}
	}
	return false
}

// networkOf is the CIDR an address stands for: itself for IPv4 (/32), its /64 for IPv6.
func networkOf(ip string) string {
	p := net.ParseIP(ip)
	if p == nil {
		return ""
	}
	if v4 := p.To4(); v4 != nil {
		return v4.String() + "/32"
	}
	return p.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

func (u *ui) logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	s, h := u.session(r)
	if s != nil && !u.writeOK(w, r, h) {
		return
	}
	if s != nil {
		u.mu.Lock()
		delete(u.sessions, h)
		u.mu.Unlock()
	}
	u.setCookie(w, r, "", -1)
	writeJSON(w, http.StatusOK, struct{}{})
}

func (u *ui) endSession(h string) {
	u.mu.Lock()
	delete(u.sessions, h)
	u.mu.Unlock()
}

// signedIn returns the live session of the request and who it acts as: the console (a passkey session, ending when its
// passkey is removed) or, while no passkey exists, the admin key that signed in (a key session, ending when the key is
// removed, lacks admin, or a passkey appears: from then on only passkeys sign in). It answers 401 otherwise.
func (u *ui) signedIn(w http.ResponseWriter, r *http.Request, touch bool) (uiSession, string, apiKey, bool) {
	s, h := u.sessionAt(r, touch)
	if s == nil {
		apiErr(w, http.StatusUnauthorized, "unauthorized")
		return uiSession{}, "", apiKey{}, false
	}
	if s.cred != "" {
		if _, ok := u.st.passkeyByID(s.cred); ok {
			return *s, h, consoleKey(), true
		}
	} else if u.st.passkeyCount() == 0 {
		if k, ok := u.st.keyByID(s.keyID); ok && k.hasExact(scopeAdmin) {
			return *s, h, k, true
		}
	}
	u.endSession(h)
	apiErr(w, http.StatusUnauthorized, "unauthorized")
	return uiSession{}, "", apiKey{}, false
}

// current returns who the session acts as; a key session that has not registered a passkey yet is refused with
// 403 passkey_required: it reaches nothing of the console.
func (u *ui) current(w http.ResponseWriter, r *http.Request) (apiKey, string, bool) {
	return u.currentAt(w, r, true)
}

func (u *ui) currentAt(w http.ResponseWriter, r *http.Request, touch bool) (apiKey, string, bool) {
	s, h, k, ok := u.signedIn(w, r, touch)
	if !ok {
		return apiKey{}, "", false
	}
	if s.cred == "" {
		apiErr(w, http.StatusForbidden, "passkey_required")
		return apiKey{}, "", false
	}
	return k, h, true
}

// passkeySession is current for the calls that also need the session itself.
func (u *ui) passkeySession(w http.ResponseWriter, r *http.Request) (uiSession, string, apiKey, bool) {
	s, h, k, ok := u.signedIn(w, r, true)
	if ok && s.cred == "" {
		apiErr(w, http.StatusForbidden, "passkey_required")
		return uiSession{}, "", apiKey{}, false
	}
	return s, h, k, ok
}

func (u *ui) sessionInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	_, h, k, ok := u.signedIn(w, r, true)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, u.sessionDoc(r, k, h))
}

// api serves /api/v1 to a signed-in session (cookie + CSRF) or, for scripts, to a bearer key.
// pollHdr marks a call the page makes on a timer. The server ignores it for idle purposes unless the route is one of
// pollRoutes.
const pollHdr = "X-KK-Poll"

var pollRoutes = map[string]bool{"/status": true, "/devices": true, "/settings": true, "/push": true, "/sessions": true}

func (u *ui) api(w http.ResponseWriter, r *http.Request, rest string) {
	if r.Header.Get("Authorization") != "" {
		u.integ.a.serveIntegration(w, r, rest, true, true)
		return
	}
	// the page polls these on its own: they do not keep a session alive. The state, the event stream and pairing
	// progress never do; the other reads do not either when the page marks them as timer-driven (pollHdr), and only
	// reads on these routes honour the mark: nothing a person does is ever called a poll.
	poll := r.Method == http.MethodGet && (rest == "/state" || rest == "/events" || strings.HasPrefix(rest, "/pairings/") ||
		r.Header.Get(pollHdr) == "1" && pollRoutes[rest])
	k, h, ok := u.currentAt(w, r, !poll)
	if !ok {
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !u.writeOK(w, r, h) {
		return
	}
	if !u.integ.a.byKey.allow("ui:" + h) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	p := principal{key: &k, bigBody: true}
	if k.ID == consoleKeyID {
		p = principal{console: true, bigBody: true}
	}
	u.integ.serve(w, r, p, rest)
}

// pairing issues a pairing and draws its QR code as an image the page can show without any script.
func (u *ui) pairing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	k, h, ok := u.current(w, r)
	if !ok || !u.writeOK(w, r, h) {
		return
	}
	if !k.has(scopeAdmin) {
		scopeErr(w)
		return
	}
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		Name      string   `json:"name"`
		Approve   *bool    `json:"approve"`
		PassHosts []string `json:"passHosts"`
	}
	if len(b) > 0 && !decodeBody(w, b, &in) {
		return
	}
	status, out := u.integ.adm.issuePairing(pairRequest{Name: in.Name, NoApprove: in.Approve != nil && !*in.Approve, PassHosts: in.PassHosts})
	m, isMap := out.(map[string]any)
	if status != http.StatusOK || !isMap {
		writeJSON(w, status, out)
		return
	}
	resp := map[string]any{"id": m["id"], "link": m["link"], "code": m["code"], "url": m["url"], "expiresAt": m["expiresAt"]}
	if matrix, err := qr.Encode(m["link"].(string)); err == nil {
		resp["qr"] = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(qr.SVG(matrix)))
	}
	writeJSON(w, http.StatusCreated, resp)
}

// ---- appearance preview ----

func (u *ui) createPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	k, h, ok := u.current(w, r)
	if !ok || !u.writeOK(w, r, h) {
		return
	}
	if !k.has(scopeAdmin) {
		scopeErr(w)
		return
	}
	b, ok := body(w, r, maxSettingsBody)
	if !ok {
		return
	}
	var in struct {
		Page pageDoc `json:"page"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	pg, errs := u.st.set.preview(in.Page)
	if pg == nil {
		apiErrDetails(w, http.StatusBadRequest, "invalid", errs)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(randBytes(16))
	now := u.now()
	u.mu.Lock()
	for t, p := range u.previews {
		if now.After(p.expires) {
			delete(u.previews, t)
		}
	}
	for len(u.previews) >= maxPreviews {
		var oldest string
		for t, p := range u.previews {
			if oldest == "" || p.expires.Before(u.previews[oldest].expires) {
				oldest = t
			}
		}
		delete(u.previews, oldest)
	}
	u.previews[token] = &uiPreview{pages: pg, expires: now.Add(previewLife)}
	u.mu.Unlock()
	writeJSON(w, http.StatusCreated, map[string]string{"token": token})
}

// showPreview renders the gate's own page from a draft look, for the frame in the Appearance screen: the same code as
// the gate, with sample values, and a policy that lets only this UI frame it.
func (u *ui) showPreview(w http.ResponseWriter, r *http.Request, rest string) {
	if r.Method != http.MethodGet {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if _, _, ok := u.current(w, r); !ok {
		return
	}
	token, state, _ := strings.Cut(rest, "/")
	u.mu.Lock()
	p := u.previews[token]
	if p != nil && u.now().After(p.expires) {
		delete(u.previews, token)
		p = nil
	}
	u.mu.Unlock()
	if p == nil || state != "landing" && state != "waiting" && state != "refused" {
		apiErr(w, http.StatusNotFound, "not_found")
		return
	}
	d := pageData{Host: "stats.example.com", Action: "#", Preview: true}
	switch state {
	case "waiting":
		d = pageData{Host: "stats.example.com", Code: "47", ReqID: "00000000-0000-4000-8000-000000000000"}
	case "refused":
		d = pageData{Host: "stats.example.com", Denied: true, ReqID: "00000000-0000-4000-8000-000000000000"}
	}
	b, csp := p.pages.render(d, u.now())
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", strings.Replace(csp, "frame-ancestors 'none'", "frame-ancestors 'self'", 1))
	h.Set("X-Frame-Options", "SAMEORIGIN")
	w.Write(b)
}
