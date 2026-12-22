package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRedirect = 2048
	passPast    = 120 * time.Second
	passFuture  = 60 * time.Second
	secretHdr   = "X-KK-Proxy-Secret"
)

type gate struct {
	cfg       *config
	secretSum [32]byte
	st        *store
	log       *logger
	now       func() time.Time
	ticketKey []byte
	onNew     func(request) // called once for every request created by a press
	badLog    logLimiter
	setup     *setupToken   // the first-run window; nil when there is none
	recov     *recoveryLink // the window of a passkey recovery link; nil when there is none

	seenMu    sync.Mutex // the proxy's last question: proof that the proxy is wired to the gate
	seenAt    time.Time
	seenHost  string
	seenCalls int64
}

// seen notes that the proxy asked (with the right secret).
func (g *gate) seen(host string) {
	g.seenMu.Lock()
	g.seenAt, g.seenHost = g.now(), host
	g.seenCalls++
	g.seenMu.Unlock()
}

func (g *gate) lastSeen() (at time.Time, host string, calls int64) {
	g.seenMu.Lock()
	defer g.seenMu.Unlock()
	return g.seenAt, g.seenHost, g.seenCalls
}

func newGate(cfg *config, st *store, log *logger, ticketKey []byte) *gate {
	return &gate{
		cfg: cfg, secretSum: sha256.Sum256([]byte(cfg.ProxySecret)), st: st, log: log,
		now: st.now, ticketKey: ticketKey, badLog: logLimiter{n: 20},
	}
}

// ServeHTTP exposes exactly /verify, /page and /healthz; everything else is an empty 404.
func (g *gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/verify":
		g.handle(w, r, false, false)
		return
	case "/verify/status":
		// for proxies that accept nothing but 2xx or 401/403 from their auth endpoint (nginx's auth_request): a
		// request is let through or plainly refused, nothing is created, consumed or counted, and the proxy sends the
		// refusal to /page, which does all of that. A path, not a query parameter: a proxy that forwards the visitor's
		// query to /verify (Caddy keeps it) must not let a visitor switch modes.
		g.handle(w, r, false, true)
		return
	case "/page":
		// any method: the proxy forwards the visitor's own (a refused PUT or DELETE is shown as a refusal too)
		g.handle(w, r, true, false)
		return
	case "/healthz":
		if r.Method == http.MethodGet {
			if g.st.saveFailing.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Write([]byte("ok"))
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

func (g *gate) authorized(r *http.Request) bool {
	if g.cfg.ProxySecret == "" {
		return true
	}
	got := sha256.Sum256([]byte(r.Header.Get(secretHdr)))
	return subtle.ConstantTimeCompare(got[:], g.secretSum[:]) == 1
}

func (g *gate) inDomain(host string) bool { return inCookieDomain(g.cfg, host) }

// inCookieDomain: the gate decides only about hosts inside cookie_domain.
func inCookieDomain(cfg *config, host string) bool {
	return host == cfg.CookieDomain || strings.HasSuffix(host, "."+cfg.CookieDomain)
}

// ---- describing the request ----

type described struct {
	method, host, uri string
	ip, country       string
	origin            string // scheme://authority of the page the visitor asked for, "" when unknown
}

func firstElem(v string) string {
	v, _, _ = strings.Cut(v, ",")
	return strings.TrimSpace(v)
}

// splitOriginalURL splits nginx's X-Original-URL ("https://host/path?q", or only "/path?q") into host and uri.
func splitOriginalURL(v string) (host, uri string) {
	v = strings.TrimSpace(v)
	for _, p := range []string{"https://", "http://"} {
		if rest, ok := strings.CutPrefix(v, p); ok {
			i := strings.IndexAny(rest, "/?")
			if i < 0 {
				return rest, ""
			}
			if rest[i] == '?' {
				return rest[:i], "/" + rest[i:]
			}
			return rest[:i], rest[i:]
		}
	}
	return "", v
}

// describe reads what the proxy says about the original request. Per field the explicit X-KK-* header, the
// X-Forwarded-* headers (Caddy, Traefik) and the X-Original-* headers (nginx) are all understood; when two of them
// that are present disagree the request is hostile or the proxy is misconfigured (a header the proxy does not
// overwrite is attacker-controlled), and conflict is reported. The visitor's address comes only from the one
// configured header.
func (g *gate) describe(r *http.Request) (d described, conflict bool) {
	h := r.Header
	origHost, origURI := splitOriginalURL(h.Get("X-Original-URL"))
	origScheme, _, _ := strings.Cut(h.Get("X-Original-URL"), "://")

	pick := func(norm func(string) string, vals ...string) string {
		out := ""
		for _, v := range vals {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			n := norm(v)
			if out != "" && n != out {
				conflict = true
			}
			if out == "" {
				out = n
			}
		}
		return out
	}
	d.method = pick(strings.ToUpper, h.Get("X-KK-Method"), h.Get("X-Forwarded-Method"), h.Get("X-Original-Method"))
	d.host = pick(func(s string) string {
		if n := normHost(firstElem(s)); n != "" {
			return n
		}
		return "\x00invalid"
	}, h.Get("X-KK-Host"), h.Get("X-Forwarded-Host"), origHost)
	if d.host == "\x00invalid" {
		d.host = ""
	}
	d.uri = pick(func(s string) string { return s }, h.Get("X-KK-Uri"), h.Get("X-Forwarded-Uri"), origURI)
	if d.method == "" {
		d.method = strings.ToUpper(r.Method)
	}
	if d.uri == "" {
		d.uri = "/"
	}
	d.origin = g.originOf(h, d.host, origScheme, h.Get("X-KK-Host"), h.Get("X-Forwarded-Host"), origHost)
	d.ip = clientAddr(h, g.cfg.ClientIPHeader, g.cfg.ClientIPHops)
	if g.cfg.CountryHeader != "" {
		d.country = strings.ToUpper(strings.TrimSpace(h.Get(g.cfg.CountryHeader)))
		if len(d.country) > 8 {
			d.country = ""
		}
		for _, c := range d.country {
			if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				d.country = ""
			}
		}
	}
	return d, conflict
}

// originOf builds scheme://authority for absolute redirects. Some proxies (Traefik's ForwardAuth) resolve a relative
// Location against the address of the gate before handing the refusal to the visitor, which would send the browser to
// the gate's private address; an absolute Location survives every proxy. The authority is the host as the visitor
// wrote it (with the port), taken from the same headers as the host and only when it names that very host; the scheme
// is public_scheme, or what the proxy says (X-Forwarded-Proto, nginx's X-Original-URL). Unknown: "" (a relative
// Location).
func (g *gate) originOf(h http.Header, host, origScheme string, authorities ...string) string {
	scheme := g.cfg.PublicScheme
	if scheme == "auto" {
		scheme = strings.ToLower(firstElem(h.Get("X-Forwarded-Proto")))
		if scheme == "" {
			scheme = strings.ToLower(origScheme)
		}
	}
	if scheme != "http" && scheme != "https" {
		return ""
	}
	for _, a := range authorities {
		a = strings.ToLower(firstElem(a))
		if a == "" {
			continue
		}
		if normHost(a) == host && validAuthority(a) {
			return scheme + "://" + a
		}
		return ""
	}
	return ""
}

func validAuthority(a string) bool {
	if a == "" || len(a) > 260 {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

// clientAddr takes the hops-th entry from the right of a comma-separated header (an attacker can only prepend to
// X-Forwarded-For, so counting from the right is spoof-resistant); "unknown" when absent or unparsable.
func clientAddr(h http.Header, name string, hops int) string {
	v := strings.Join(h.Values(name), ",")
	if v == "" {
		return "unknown"
	}
	parts := strings.Split(v, ",")
	if hops > len(parts) {
		return "unknown"
	}
	return normIP(parts[len(parts)-hops])
}

// ---- the decision ----

func (g *gate) handle(w http.ResponseWriter, r *http.Request, page, statusOnly bool) {
	if !g.authorized(r) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	d, conflict := g.describe(r)
	if d.host != "" {
		g.seen(d.host)
	}
	path, rawQuery := splitURI(d.uri)
	in := clientInfo{Host: d.host, IP: d.ip, Country: d.country, UA: r.Header.Get("User-Agent"), Path: path, AppID: d.host, AppName: d.host}
	now := g.now()
	prefix := g.cfg.ReservedPrefix

	// The reserved prefix belongs to the gate. A press is exactly "POST <prefix><token>" (the token is the CSRF value of
	// the landing page and nothing else); every other request whose path is, or could be read as, inside the prefix is
	// never let through, whatever the rules, a pass or a session say: it would be a way to a path the policy never saw.
	press := false
	pressToken := ""
	if d.method == http.MethodPost && strings.HasPrefix(path, prefix) {
		if rest := path[len(prefix):]; rest != "" && len(rest) <= 128 && validToken(rest) {
			press, pressToken = true, rest
		}
	}
	reserved := g.underPrefix(path)
	if reserved {
		in.Path = prefix // the history keeps the prefix, never the token
	}

	// the status of a plain refusal: auth_request understands only 401 and 403, so /verify/status always says 403 (the
	// page that follows, from /page, carries the configured refusal_status)
	deny := g.cfg.RefusalStatus
	if statusOnly {
		deny = http.StatusForbidden
	}
	record := func(kind string, in clientInfo) {
		if !statusOnly {
			g.st.recordAttempt(kind, in)
		}
	}

	pressTarget := "/"
	// allow lets the request through: 200 for the proxy, or, on /page, back to the page the browser asked for. A press
	// is never answered with 2xx (the proxy would forward the POST to the app under the reserved prefix): it is sent
	// back to the page it asked for.
	allow := func() {
		if press {
			if statusOnly {
				g.refuse(w, http.StatusForbidden)
				return
			}
			g.refuse(w, http.StatusSeeOther, func(h http.Header) { h.Set("Location", d.origin+pressTarget) })
			return
		}
		if !page {
			w.WriteHeader(http.StatusOK)
			return
		}
		target := safeRedirect(d.uri)
		if strings.HasPrefix(target, prefix) {
			target = "/"
		}
		g.refuse(w, http.StatusSeeOther, func(h http.Header) { h.Set("Location", d.origin+target) })
	}

	if conflict || d.host == "" {
		if in.Host == "" {
			in.Host, in.AppID, in.AppName = "unknown", "unknown", "unknown"
		}
		if g.badLog.allow(now) {
			g.log.log("gate_bad_request", "conflict", conflict)
		}
		record("other", in)
		g.refuse(w, deny)
		return
	}
	if !g.inDomain(d.host) {
		if g.cfg.OutsideDomain == "allow" {
			allow()
			return
		}
		record("other", in)
		g.refuse(w, deny)
		return
	}
	// What the request is for: a press is for the page the visitor was after (its ?r=), everything else for its own
	// path. The policy sees that path, so a press cannot ask for what the policy would have blocked or allowed.
	target := ""
	evalPath := path
	if press {
		target = safeRedirect(queryValue(rawQuery, "r"))
		if g.underPrefix(target) {
			target = "/"
		}
		pressTarget = target
		evalPath, _ = splitURI(target)
	}
	e := g.st.eff()
	dec := e.Policy.evaluate(d.host, evalPath, d.ip)
	in.AppID, in.AppName, in.AppShared = dec.App.ID, dec.App.Name, dec.App.Shared
	if dec.Uncertain {
		in.AppID, in.AppName, in.AppShared = d.host, d.host, false
	}
	letIn := !reserved || press // a request inside the prefix that is no press is never let in

	// block beats everything: a valid pass or session does not help
	if dec.Action == actionBlock {
		in.Blocked = true
		record("other", in)
		if statusOnly {
			g.refuse(w, http.StatusForbidden)
			return
		}
		// A browser is not told that it is blocked: it gets the landing page, and a press goes straight to the refused
		// page, as if the knock had been refused. No request is created and no phone rings.
		if press {
			if raw, _, ok := g.readTicket(r, d.host, now, true, pressToken); ok {
				g.refuse(w, http.StatusSeeOther, func(h http.Header) {
					h.Set("Location", d.origin+target)
					http.SetCookie(w, g.ticketCookie(g.refusedMark(d.host, raw, now), int(e.Limits.TicketTTL/time.Second)))
				})
				return
			}
			g.refuse(w, http.StatusSeeOther, func(h http.Header) { h.Set("Location", d.origin+target) })
			return
		}
		if !reserved && isNavigation(r.Header, d.method) {
			if seed, ok := g.readRefusedMark(r, d.host, now); ok {
				g.page(w, pageData{Host: d.host, Denied: true, ReqID: seed}, nil)
				return
			}
			g.landingPage(w, in.Host, d.uri)
			return
		}
		g.refuse(w, e.BlockStatus)
		return
	}
	// First run: while the setup link is open, the console's setup page is let through, and nothing else (a block rule
	// still wins, above).
	if !reserved && (g.setup.forSetup(d.host, d.method, path) || g.recov.forRecover(d.host, d.method, path)) {
		allow()
		return
	}
	if dec.Action == actionAllow && letIn {
		allow()
		return
	}

	h := r.Header
	passFailed := false
	if pass := h.Get(g.cfg.PassHeader); pass != "" && letIn {
		if g.passValid(pass, d.host, now) {
			allow()
			return
		}
		passFailed = true
	}

	// A session lets the browser in when one of its grants covers the application. One that does not is remembered: a
	// press from this browser adds a grant to it (the server records which session, the visitor does not choose).
	sessionRef := ""
	for _, c := range r.Cookies() {
		if c.Name != g.cfg.SessionCookie {
			continue
		}
		if !letIn {
			break
		}
		appID, shared := dec.App.ID, dec.App.Shared
		if dec.Uncertain {
			appID, shared = grantAll, false // which app the path is for is not known: only a grant for everything covers it
		}
		lastPath := path
		if reserved {
			lastPath = "" // a press carries its token in the path: nothing under the reserved prefix is ever remembered
		}
		covered, sid := g.st.touchSession(c.Value, where{IP: d.ip, Country: d.country, UA: in.UA}, appID, shared, d.host, lastPath)
		if covered {
			allow()
			return
		}
		if sessionRef == "" {
			sessionRef = sid
		}
	}

	if statusOnly {
		g.refuse(w, deny)
		return
	}
	if dec.Uncertain {
		// nobody can knock for a path whose application is unknown: a bare refusal, and it is in the history
		record("other", in)
		g.refuse(w, deny)
		return
	}

	// A press: POST <prefix><csrf>?r=<path>. Without a valid ticket and its matching token it is no press; the
	// person is sent back to the page, so a stale form (expired ticket, other tab) yields a fresh landing page.
	if press && !passFailed {
		raw, nonce, ok := g.readTicket(r, d.host, now, true, pressToken)
		if !ok {
			record("other", in)
			g.refuse(w, http.StatusSeeOther, func(h http.Header) { h.Set("Location", d.origin+target) })
			return
		}
		pressed := in
		pressed.Path = evalPath
		switch out, req := g.st.press(nonce, pressed, sessionRef); out {
		case pressCreated:
			if g.onNew != nil {
				g.onNew(req)
			}
			g.refuse(w, http.StatusSeeOther, func(h http.Header) {
				h.Set("Location", d.origin+target)
				g.setTicket(w, d.host, raw, now)
			})
		case pressExists:
			g.refuse(w, http.StatusSeeOther, func(h http.Header) { h.Set("Location", d.origin+target) })
		default:
			g.landing(w, in, d.uri)
		}
		return
	}

	if isNavigation(h, d.method) && !passFailed {
		if _, nonce, ok := g.readTicket(r, d.host, now, false, ""); ok {
			switch v := g.st.viewTicket(nonce, in); v.Kind {
			case viewPending:
				g.page(w, pageData{Host: d.host, Code: v.Code, ReqID: v.ReqID}, nil)
				return
			case viewDenied:
				g.page(w, pageData{Host: d.host, Denied: true, ReqID: v.ReqID}, nil)
				return
			case viewSession:
				if err := g.st.saveIfNeeded(); err != nil {
					g.log.log("state_error", "error", err.Error())
				}
				g.refuse(w, http.StatusSeeOther, func(h http.Header) {
					loc := safeRedirect(d.uri)
					if g.underPrefix(loc) {
						loc = "/"
					}
					h.Set("Location", d.origin+loc)
					http.SetCookie(w, &http.Cookie{
						Name: g.cfg.SessionCookie, Value: v.Token, Domain: g.cfg.CookieDomain, Path: "/",
						Expires: now.Add(v.TTL), MaxAge: int(v.TTL / time.Second),
						Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
					})
					http.SetCookie(w, g.ticketCookie("", -1))
				})
				return
			}
		}
		g.landing(w, in, d.uri)
		return
	}

	kind := "other"
	if passFailed {
		kind = "pass"
	}
	record(kind, in)
	g.refuse(w, deny)
}

// underPrefix: the path is, or after cleaning and ignoring case could be read as, inside the reserved prefix.
func (g *gate) underPrefix(path string) bool {
	prefix := g.cfg.ReservedPrefix
	if len(path) >= len(prefix) && strings.EqualFold(path[:len(prefix)], prefix) {
		return true
	}
	norm, _ := normalizePath(path)
	return pathHasPrefixFold(norm, strings.TrimSuffix(prefix, "/"))
}

// landing answers with the landing page and a fresh ticket.
func (g *gate) landing(w http.ResponseWriter, in clientInfo, uri string) {
	g.st.recordAttempt("page", in)
	g.landingPage(w, in.Host, uri)
}

// landingPage writes the landing page and its fresh ticket, and records nothing.
func (g *gate) landingPage(w http.ResponseWriter, host, uri string) {
	now := g.now()
	ticket := g.mkTicket(host, randBytes(32), now)
	target := safeRedirect(uri)
	if strings.HasPrefix(target, g.cfg.ReservedPrefix) {
		target = "/"
	}
	action := g.cfg.ReservedPrefix + g.csrf(ticket) + "?r=" + url.QueryEscape(target)
	g.page(w, pageData{Host: host, Action: action}, func(h http.Header) {
		http.SetCookie(w, g.ticketCookie(ticket, int(g.st.eff().Limits.TicketTTL/time.Second)))
	})
}

// refuse writes a refusal with the fixed header set. A redirect has no body. Every other refusal carries its status
// text as a plain-text body: a browser that navigates to a refusal without a content type or a body (a standalone web
// app, a service worker that passes a navigation through) may offer to download it instead of showing it.
func (g *gate) refuse(w http.ResponseWriter, status int, extra ...func(http.Header)) {
	h := w.Header()
	g.refusalHeaders(h)
	for _, f := range extra {
		f(h)
	}
	if status < 400 {
		w.WriteHeader(status)
		return
	}
	text := http.StatusText(status)
	if text == "" {
		text = "Refused"
	}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(len(text)+1))
	w.WriteHeader(status)
	w.Write([]byte(text + "\n"))
}

func (g *gate) refusalHeaders(h http.Header) {
	h.Set(g.cfg.MarkerHeader, g.cfg.MarkerValue)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
}

func (g *gate) page(w http.ResponseWriter, d pageData, extra func(http.Header)) {
	body, csp := g.st.eff().Pages.render(d, g.now())
	g.refusalHeaders(w.Header())
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if extra != nil {
		extra(w.Header())
	}
	w.WriteHeader(g.cfg.RefusalStatus)
	w.Write(body)
}

// ---- pass ----

// passValid checks `v1.<keyId>.<unixSeconds>.<signature>` for the request host.
func (g *gate) passValid(v, host string, now time.Time) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 4 || parts[0] != "v1" {
		return false
	}
	dev, ok := g.st.passDevice(parts[1], host)
	if !ok {
		return false
	}
	ts, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return false
	}
	at := time.Unix(ts, 0)
	if at.Before(now.Add(-passPast)) || at.After(now.Add(passFuture)) {
		return false
	}
	return verifySig(dev.pub, passMessage(dev.KeyID, ts, host), parts[3])
}

// ---- tickets ----

// A ticket is base64url(nonce || expiry) "." base64url(HMAC): stateless until pressed.

func (g *gate) mac(kind string, host string, data []byte) []byte {
	m := hmac.New(sha256.New, g.ticketKey)
	m.Write([]byte(kind))
	m.Write([]byte{0})
	m.Write([]byte(host))
	m.Write([]byte{0})
	m.Write(data)
	return m.Sum(nil)
}

func (g *gate) mkTicket(host string, nonce []byte, now time.Time) string {
	p := make([]byte, 40)
	copy(p, nonce)
	binary.BigEndian.PutUint64(p[32:], uint64(now.Add(g.st.eff().Limits.TicketTTL).Unix()))
	return b64.EncodeToString(p) + "." + b64.EncodeToString(g.mac("t", host, p))
}

func (g *gate) csrf(ticket string) string {
	return b64.EncodeToString(g.mac("c", "", []byte(ticket)))
}

func (g *gate) parseTicket(v, host string, now time.Time) (nonce string, ok bool) {
	pl, sig, found := strings.Cut(v, ".")
	if !found {
		return "", false
	}
	p, err := b64.DecodeString(pl)
	if err != nil || len(p) != 40 {
		return "", false
	}
	s, err := b64.DecodeString(sig)
	if err != nil || !hmac.Equal(s, g.mac("t", host, p)) {
		return "", false
	}
	if !now.Before(time.Unix(int64(binary.BigEndian.Uint64(p[32:])), 0)) {
		return "", false
	}
	return string(p[:32]), true
}

// readTicket finds a valid ticket cookie for the host; with checkCSRF the press token must match it.
func (g *gate) readTicket(r *http.Request, host string, now time.Time, checkCSRF bool, csrf string) (raw, nonce string, ok bool) {
	for _, c := range r.Cookies() {
		if c.Name != g.cfg.TicketCookie {
			continue
		}
		n, valid := g.parseTicket(c.Value, host, now)
		if !valid {
			continue
		}
		if checkCSRF && subtle.ConstantTimeCompare([]byte(csrf), []byte(g.csrf(c.Value))) != 1 {
			continue
		}
		return c.Value, n, true
	}
	return "", "", false
}

func (g *gate) ticketCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: g.cfg.TicketCookie, Value: value, Path: "/", MaxAge: maxAge,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

// refusedMark turns a pressed ticket of a blocked browser into the mark that shows it the refused page: the ticket's
// nonce with a fresh expiry, under its own MAC kind, so it never reads as a ticket and a ticket never reads as one.
func (g *gate) refusedMark(host, ticket string, now time.Time) string {
	pl, _, _ := strings.Cut(ticket, ".")
	old, _ := b64.DecodeString(pl) // the ticket was just verified: 40 bytes
	p := make([]byte, 40)
	copy(p, old[:32])
	binary.BigEndian.PutUint64(p[32:], uint64(now.Add(g.st.eff().Limits.TicketTTL).Unix()))
	return b64.EncodeToString(p) + "." + b64.EncodeToString(g.mac("x", host, p))
}

// readRefusedMark finds a valid refused mark for the host; the seed of the page's scatter comes from its nonce, so the
// page looks the same on every refresh.
func (g *gate) readRefusedMark(r *http.Request, host string, now time.Time) (seed string, ok bool) {
	for _, c := range r.Cookies() {
		if c.Name != g.cfg.TicketCookie {
			continue
		}
		pl, sig, found := strings.Cut(c.Value, ".")
		if !found {
			continue
		}
		p, err := b64.DecodeString(pl)
		if err != nil || len(p) != 40 {
			continue
		}
		s, err := b64.DecodeString(sig)
		if err != nil || !hmac.Equal(s, g.mac("x", host, p)) || !now.Before(time.Unix(int64(binary.BigEndian.Uint64(p[32:])), 0)) {
			continue
		}
		return hex.EncodeToString(p[:16]), true
	}
	return "", false
}

// setTicket re-issues the pressed ticket (same nonce) so it outlives the wait and the collection window.
func (g *gate) setTicket(w http.ResponseWriter, host, old string, now time.Time) {
	pl, _, _ := strings.Cut(old, ".")
	p, err := b64.DecodeString(pl)
	if err != nil || len(p) != 40 {
		return
	}
	http.SetCookie(w, g.ticketCookie(g.mkTicket(host, p[:32], now), int(g.st.eff().Limits.TicketTTL/time.Second)))
}

// ---- request parsing ----

func splitURI(uri string) (path, query string) {
	path, query, _ = strings.Cut(uri, "?")
	// a "#" stays in the path: the gate cannot know what the application does with it, so the policy treats it as
	// ambiguous (a browser never sends one)
	return path, query
}

func queryValue(raw, key string) string {
	q, _ := url.ParseQuery(raw)
	return q.Get(key)
}

// safeRedirect returns r when it is a same-host path, else "/".
func safeRedirect(r string) string {
	if len(r) == 0 || len(r) > maxRedirect || r[0] != '/' || strings.HasPrefix(r, "//") {
		return "/"
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c == '\\' || c <= 0x20 || c >= 0x7f {
			return "/"
		}
	}
	return r
}

// isNavigation: does a GET want the landing page. Fetch Metadata says what the request is for. A destination of
// "document" is a page whatever else it claims. Any destination that is a resource or a nested context (image, script,
// style, worker, manifest, and iframe, frame, embed, object: the pages forbid framing) is never a page. What is left,
// an empty or an absent destination, is a navigation when the mode says so or when the request asks for HTML: that
// covers an older browser without Fetch Metadata and a service worker that re-fetches a navigation as a plain fetch
// (mode cors, destination empty, Accept text/html), which must be shown the page like the navigation it stands for.
func isNavigation(h http.Header, method string) bool {
	if method != http.MethodGet {
		return false
	}
	switch h.Get("Sec-Fetch-Dest") {
	case "document":
		return true
	case "", "empty":
	default:
		return false
	}
	return h.Get("Sec-Fetch-Mode") == "navigate" || strings.Contains(strings.ToLower(h.Get("Accept")), "text/html")
}
