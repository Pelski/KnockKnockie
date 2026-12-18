package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	maxBody       = 64 << 10
	apiSkew       = 60 * time.Second
	nonceLife     = 2*apiSkew + 10*time.Second
	maxNonces     = 20000
	maxLimiterKey = 8192
	sseDebounce   = 40 * time.Millisecond
	sseWrite      = 10 * time.Second
)

// sseKeepalive is how often an idle event stream gets a comment line (a variable so tests can shorten it).
var sseKeepalive = 25 * time.Second

// api is the app-facing listener: signed JSON calls, one event stream, pairing. Every byte of it is hostile until
// the signature says otherwise.
type api struct {
	cfg   *config
	st    *store
	log   *logger
	now   func() time.Time
	byIP  *windowLimiter // calls per address, before authentication
	byKey *windowLimiter // calls per paired key
	pairs *windowLimiter // failed pairing attempts per address
	nonce *nonceCache

	authLog logLimiter

	integ    *integ         // the /api/v1 handlers; nil disables the integration API
	keyFails *windowLimiter // failed bearer authentications per address
}

func newAPI(cfg *config, st *store, log *logger) *api {
	now := st.now
	return &api{
		cfg: cfg, st: st, log: log, now: now,
		byIP:  newWindowLimiter(now, cfg.APIRateIP, time.Minute, maxLimiterKey),
		byKey: newWindowLimiter(now, cfg.APIRateKey, time.Minute, maxLimiterKey),
		pairs: newWindowLimiter(now, cfg.PairAttempts, cfg.PairWindow, maxLimiterKey),
		nonce: newNonceCache(now, nonceLife, maxNonces), authLog: logLimiter{n: 20},
		keyFails: newWindowLimiter(now, cfg.PairAttempts, cfg.PairWindow, maxLimiterKey),
	}
}

// noteAuthFailure logs a rejected call, at most 20 lines a minute so a flood cannot flood the log. Never the
// header, the signature or the body.
func (a *api) noteAuthFailure(ip, reason string) {
	if a.authLog.allow(a.now()) {
		a.log.log("api_unauthorized", "ip", ip, "reason", reason)
	}
}

func (a *api) clientIP(r *http.Request) string {
	if a.cfg.APIClientIPHeader != "" {
		return clientAddr(r.Header, a.cfg.APIClientIPHeader, a.cfg.APIClientIPHops)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return normIP(r.RemoteAddr)
	}
	return normIP(host)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(append(b, '\n'))
}

func apiErr(w http.ResponseWriter, status int, code string) {
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "60")
	}
	writeJSON(w, status, map[string]string{"error": code})
}

var routes = map[string]map[string]bool{
	"/v1/pair":      {"POST": true},
	"/v1/state":     {"GET": true},
	"/v1/events":    {"GET": true},
	"/v1/decisions": {"POST": true},
	"/v1/endings":   {"POST": true},
	"/v1/undo":      {"POST": true},
	"/v1/push":      {"PUT": true, "DELETE": true},
	"/v1/device":    {"DELETE": true},
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")

	if rest, ok := strings.CutPrefix(r.URL.Path, "/api/v1"); ok && (rest == "" || rest[0] == '/') {
		a.serveIntegration(w, r, rest, a.cfg.APIAdmin, false)
		return
	}
	methods, known := routes[r.URL.Path]
	if !known {
		apiErr(w, http.StatusNotFound, "not_found")
		return
	}
	if !methods[r.Method] {
		allow := make([]string, 0, 2)
		for _, m := range []string{"GET", "POST", "PUT", "DELETE"} {
			if methods[m] {
				allow = append(allow, m)
			}
		}
		h.Set("Allow", strings.Join(allow, ", "))
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	ip := a.clientIP(r)
	if !a.byIP.allow(limitKey(ip)) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	if r.URL.Path == "/v1/pair" {
		a.pair(w, r, ip)
		return
	}
	dev, body, ok := a.authenticate(w, r, ip)
	if !ok {
		return
	}
	switch r.URL.Path {
	case "/v1/state":
		writeJSON(w, http.StatusOK, a.st.stateOf(dev))
	case "/v1/events":
		a.events(w, r, dev.ID)
	case "/v1/decisions":
		a.decisions(w, dev, body)
	case "/v1/endings":
		a.endings(w, dev, body)
	case "/v1/undo":
		a.undo(w, deviceActor(&dev), body)
	case "/v1/push":
		a.push(w, r, dev, body)
	case "/v1/device":
		if _, err := a.st.removeDevice(dev.ID); err != nil {
			apiErr(w, http.StatusInternalServerError, errStorage)
			return
		}
		writeJSON(w, http.StatusOK, struct{}{})
	}
}

// serveIntegration authenticates a bearer key and hands the call to the integration handlers. A call without a
// well-formed token is a plain 401 that costs nothing: a web page can make a visitor's browser send such calls to a public
// address at will, and that must not lock out the keys behind the same address. Only a well-formed token that fails
// counts against the address, and a valid key is never refused. adminHere says whether the admin scope is honoured on
// this listener (always on the console listener; on the app API only with api_admin); console says it is the console
// listener, the only one that takes a large settings document.
func (a *api) serveIntegration(w http.ResponseWriter, r *http.Request, rest string, adminHere, console bool) {
	if a.integ == nil {
		apiErr(w, http.StatusNotFound, "not_found")
		return
	}
	ip := a.clientIP(r)
	if !a.byIP.allow(limitKey(ip)) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	key := limitKey(ip)
	tok, shaped := "", false
	if vals := r.Header.Values("Authorization"); len(vals) == 1 {
		if scheme, t, found := strings.Cut(vals[0], " "); found && strings.EqualFold(scheme, "Bearer") {
			tok = strings.TrimSpace(t)
			_, _, shaped = parseKeyToken(tok)
		}
	}
	var k apiKey
	ok := false
	if shaped {
		k, ok = a.st.authKey(tok)
	}
	if !ok {
		if shaped {
			if a.keyFails.blocked(key) {
				apiErr(w, http.StatusTooManyRequests, "rate_limited")
				return
			}
			a.keyFails.add(key)
			a.noteAuthFailure(ip, "bad_key")
		} else {
			a.noteAuthFailure(ip, "malformed")
		}
		apiErr(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !a.byKey.allow(keyApproverTag + k.ID) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	a.integ.serve(w, r, principal{key: &k, noAdmin: !adminHere, bigBody: console}, rest)
}

var errTooLarge = errors.New("body too large")

// readBody reads at most maxBody bytes.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	var mb *http.MaxBytesError
	if errors.As(err, &mb) {
		return nil, errTooLarge
	}
	return b, err
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// authenticate checks X-KK-Auth: v1.<keyId>.<unixSeconds>.<nonce>.<signature> over the request, then the nonce and
// the per-key rate. Every refusal of the credentials is the same 401 with no detail.
func (a *api) authenticate(w http.ResponseWriter, r *http.Request, ip string) (dev device, body []byte, ok bool) {
	deny := func(reason string) (device, []byte, bool) {
		a.noteAuthFailure(ip, reason)
		apiErr(w, http.StatusUnauthorized, "unauthorized")
		return device{}, nil, false
	}
	vals := r.Header.Values("X-KK-Auth")
	if len(vals) != 1 {
		return deny("missing")
	}
	parts := strings.Split(vals[0], ".")
	if len(parts) != 5 || parts[0] != "v1" || !isHex(parts[1], 16) || len(parts[3]) != 22 || len(parts[4]) != 86 || r.RequestURI == "" || r.RequestURI[0] != '/' {
		return deny("malformed")
	}
	keyID, nonce, sig := parts[1], parts[3], parts[4]
	ts, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return deny("malformed")
	}
	if d := a.now().Sub(time.Unix(ts, 0)); d > apiSkew || d < -apiSkew {
		return deny("stale")
	}
	// The body is read (bounded) before the key is looked up, so a known and an unknown key answer alike.
	body, err = readBody(w, r)
	if errors.Is(err, errTooLarge) {
		apiErr(w, http.StatusRequestEntityTooLarge, "payload_too_large")
		return device{}, nil, false
	}
	if err != nil {
		apiErr(w, http.StatusBadRequest, "bad_request")
		return device{}, nil, false
	}
	dev, found := a.st.deviceByKey(keyID)
	if !found && r.Method == http.MethodDelete && r.URL.Path == "/v1/device" {
		// unpairing retried while its removal is not yet on disk: this call, and only this one, still knows the key
		dev, found = a.st.removedDeviceByKey(keyID)
	}
	if !found {
		return deny("unknown_key")
	}
	sum := sha256.Sum256(body)
	if !verifySig(dev.pub, apiMessage(keyID, ts, nonce, r.Method, r.RequestURI, hex.EncodeToString(sum[:])), sig) {
		return deny("bad_signature")
	}
	// The per-key rate comes before the nonce is remembered: nonces are stored only for calls within the rate, so no
	// key can fill the cache and lock the other devices out. A nonce lives about 130 s and the rate window is 60 s, so
	// a key holds at most about three times api_rate_key live nonces (config validation checks that max_devices of them
	// fit in the cache).
	if !a.byKey.allow(keyID) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return device{}, nil, false
	}
	fresh, full := a.nonce.add(keyID + ":" + nonce)
	if full {
		apiErr(w, http.StatusServiceUnavailable, "busy")
		return device{}, nil, false
	}
	if !fresh {
		return deny("replay")
	}
	if len(body) > 0 && !isJSON(r) {
		apiErr(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return device{}, nil, false
	}
	a.st.touchDevice(dev.ID)
	return dev, body, true
}

func isJSON(r *http.Request) bool {
	ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	return strings.EqualFold(strings.TrimSpace(ct), "application/json")
}

// strictJSON parses exactly one JSON object into v: no unknown fields, no trailing data.
func strictJSON(body []byte, v any) bool {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

func validID(s string) bool { return len(s) >= 8 && len(s) <= 64 && validToken(s) }

func validToken(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ---- pairing ----

type pairBody struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	PublicKey string `json:"publicKey"`
	Proof     string `json:"proof"`
}

func (a *api) pair(w http.ResponseWriter, r *http.Request, ip string) {
	key := limitKey(ip)
	if a.pairs.blocked(key) {
		apiErr(w, http.StatusTooManyRequests, "rate_limited")
		return
	}
	fail := func(status int, code string) {
		a.pairs.add(key)
		a.log.log("pair_failed", "ip", ip, "reason", code)
		apiErr(w, status, code)
	}
	body, err := readBody(w, r)
	if err != nil {
		if errors.Is(err, errTooLarge) {
			fail(http.StatusRequestEntityTooLarge, "payload_too_large")
		} else {
			fail(http.StatusBadRequest, "bad_request")
		}
		return
	}
	var in pairBody
	if !isJSON(r) {
		fail(http.StatusUnsupportedMediaType, "unsupported_media_type")
		return
	}
	if !strictJSON(body, &in) || len(in.Token) > 64 || len(in.Name) > 200 || len(in.PublicKey) > 200 || len(in.Proof) > 200 {
		fail(http.StatusBadRequest, "bad_request")
		return
	}
	dev, code := a.st.completePair(in.Token, strings.TrimSpace(in.Name), in.Platform, in.PublicKey, in.Proof)
	switch code {
	case "":
		writeJSON(w, http.StatusOK, map[string]any{"deviceId": dev.ID, "keyId": dev.KeyID, "approve": dev.Approve, "serverName": a.cfg.ServerName})
	case errAlreadyPaired:
		apiErr(w, http.StatusConflict, code)
	case errTooManyDevs:
		apiErr(w, http.StatusConflict, code)
	default:
		fail(http.StatusForbidden, errPairingFailed)
	}
}

// ---- decisions and endings ----

func statusOf(code string) int {
	switch code {
	case errUnknownRequest, errUnknownSession:
		return http.StatusNotFound
	case errAlreadyDecided, errNothingToUndo:
		return http.StatusConflict
	case errExpired:
		return http.StatusGone
	case errNotApprover, errBadSignature:
		return http.StatusForbidden
	case errStale, errBadRequest:
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// decisionIn is the body of a decision; the integration API adds the device key id for relayed decisions.
type decisionIn struct {
	RequestID  string `json:"requestId"`
	Decision   string `json:"decision"`
	TTLSeconds int64  `json:"ttlSeconds"`
	Scope      string `json:"scope"`
	Bind       string `json:"bind"` // optional, approvals only: network or address (signed as kk-decision-v2)
	Signature  string `json:"signature"`
}

func (in *decisionIn) valid() bool {
	return validID(in.RequestID) && in.TTLSeconds >= 0 && in.TTLSeconds <= 366*24*3600 && len(in.Signature) <= 128 &&
		(in.Decision == "approve" || in.Decision == "deny") && (in.Scope == scopeApp || in.Scope == scopeAll) &&
		(in.Bind == "" || in.Decision == "approve" && (in.Bind == bindNetwork || in.Bind == bindAddress))
}

func (a *api) decisions(w http.ResponseWriter, dev device, body []byte) {
	var in decisionIn
	if !decodeBody(w, body, &in) {
		return
	}
	a.applyDecision(w, deviceActor(&dev), in)
}

// applyDecision is shared by the device API and the integration API.
func (a *api) applyDecision(w http.ResponseWriter, act actor, in decisionIn) {
	if !in.valid() {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	rq, code := a.st.decide(act, in.RequestID, in.Decision, in.TTLSeconds, in.Scope, in.Bind, in.Signature)
	if code != "" {
		apiErr(w, statusOf(code), code)
		return
	}
	v, _ := a.st.requestByID(rq.ID)
	out := map[string]any{"request": v}
	if rq.State == "approved" {
		out["ttlSeconds"] = rq.TTLSeconds // what the approval gives: the asked time held to min_session..max_session
	}
	writeJSON(w, http.StatusOK, out)
}

// undoIn is the body of taking back a refusal.
type undoIn struct {
	RequestID string `json:"requestId"`
	Signature string `json:"signature"`
}

// undo takes a refusal back on the device API: the signature is the device's.
func (a *api) undo(w http.ResponseWriter, act actor, body []byte) {
	var in undoIn
	if !decodeBody(w, body, &in) {
		return
	}
	a.applyUndo(w, act, in)
}

func (a *api) applyUndo(w http.ResponseWriter, act actor, in undoIn) {
	if !validID(in.RequestID) || len(in.Signature) > 128 {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	rq, code := a.st.undoRefusal(act, in.RequestID, in.Signature)
	if code != "" {
		apiErr(w, statusOf(code), code)
		return
	}
	v, _ := a.st.requestByID(rq.ID)
	writeJSON(w, http.StatusOK, map[string]any{"request": v})
}

// endingIn is the body of an ending: one session, one grant of a session, or everything.
type endingIn struct {
	SessionID *string `json:"sessionId"`
	AppID     *string `json:"appId"`
	All       *bool   `json:"all"`
	Timestamp *int64  `json:"timestamp"`
	Signature string  `json:"signature"`
}

func (a *api) endings(w http.ResponseWriter, dev device, body []byte) {
	var in endingIn
	if !decodeBody(w, body, &in) {
		return
	}
	a.applyEnding(w, deviceActor(&dev), in)
}

func validAppID(s string) bool { return s == grantAll || idRe.MatchString(s) }

func (a *api) applyEnding(w http.ResponseWriter, act actor, in endingIn) {
	if len(in.Signature) > 128 {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	var code string
	switch {
	case in.All != nil && *in.All && in.SessionID == nil && in.AppID == nil && (in.Timestamp != nil || act.Pub == nil):
		ts := int64(0)
		if in.Timestamp != nil {
			ts = *in.Timestamp
		}
		code = a.st.endAll(act, ts, in.Signature)
	case in.SessionID != nil && in.All == nil && in.Timestamp == nil && validID(*in.SessionID) && in.AppID == nil:
		code = a.st.endOne(act, *in.SessionID, in.Signature)
	case in.SessionID != nil && in.All == nil && in.Timestamp == nil && validID(*in.SessionID) && in.AppID != nil && validAppID(*in.AppID):
		code = a.st.endGrant(act, *in.SessionID, *in.AppID, in.Signature)
	default:
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	if code != "" {
		apiErr(w, statusOf(code), code)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": a.st.openSessions()})
}

// decodeBody parses the body strictly and answers 400 itself when it cannot.
func decodeBody(w http.ResponseWriter, body []byte, v any) bool {
	if !strictJSON(body, v) {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return false
	}
	return true
}

// ---- push registration ----

func validPushToken(provider, token string) bool {
	switch provider {
	case "apns":
		if len(token) < 32 || len(token) > 200 {
			return false
		}
		for i := 0; i < len(token); i++ {
			c := token[i]
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
		return true
	case "fcm":
		if len(token) < 20 || len(token) > 4096 {
			return false
		}
		for i := 0; i < len(token); i++ {
			c := token[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == ':' || c == '.') {
				return false
			}
		}
		return true
	}
	return false
}

func (a *api) push(w http.ResponseWriter, r *http.Request, dev device, body []byte) {
	if r.Method == http.MethodDelete {
		if len(body) != 0 {
			apiErr(w, http.StatusBadRequest, errBadRequest)
			return
		}
		a.st.setPush(dev.ID, nil)
		writeJSON(w, http.StatusOK, struct{}{})
		return
	}
	var in struct {
		Provider    string `json:"provider"`
		Token       string `json:"token"`
		Environment string `json:"environment"`
	}
	if !decodeBody(w, body, &in) {
		return
	}
	if !validPushToken(in.Provider, in.Token) || in.Environment != "" && in.Environment != "sandbox" && in.Environment != "production" {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	reg := &pushReg{Provider: in.Provider, Token: in.Token}
	if in.Provider == "apns" {
		reg.Environment = in.Environment
	}
	a.st.setPush(dev.ID, reg)
	writeJSON(w, http.StatusOK, struct{}{})
}

// ---- events ----

func (a *api) events(w http.ResponseWriter, r *http.Request, streamID string) {
	sub := a.st.hub.subscribe(streamID, a.cfg.SSEPerDevice, a.cfg.SSETotal)
	if sub == nil {
		apiErr(w, http.StatusTooManyRequests, "too_many_streams")
		return
	}
	defer a.st.hub.unsubscribe(sub)
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{}) // the stream outlives the server's read timeout
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	write := func(s string) bool {
		rc.SetWriteDeadline(time.Now().Add(sseWrite))
		if _, err := io.WriteString(w, s); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	w.WriteHeader(http.StatusOK)
	if !write(": connected\n\n") {
		return
	}
	tick := time.NewTicker(sseKeepalive)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-sub.done:
			return
		case <-sub.ch:
			// let a burst of changes settle, then say it once
			time.Sleep(sseDebounce)
			select {
			case <-sub.ch:
			default:
			}
			if !write("event: change\ndata: {}\n\n") {
				return
			}
		case <-tick.C:
			if !write(": keepalive\n\n") {
				return
			}
		}
	}
}
