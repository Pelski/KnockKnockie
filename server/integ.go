package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
)

// The integration API (/api/v1): what other software, the CLI and the web UI use. One set of handlers serves three
// kinds of caller, each authenticated where it comes in:
//   - an integration key (Authorization: Bearer kk_<id>_<secret>) on the API listener, limited by the key's scopes;
//   - the web UI (a signed-in session with CSRF) on the admin listener, limited by the scopes of the key it signed in with;
//   - the CLI over the admin socket, which is the owner's own authority (read and admin).

const maxSettingsBody = 1 << 20 // a settings document can hold a logo (base64, 256 KiB at most)

// principal is an authenticated caller.
type principal struct {
	key     *apiKey // an integration key, or the key a UI session signed in with
	console bool    // a console session signed in with a passkey: the owner at the console (admin, and may decide requests)
	root    bool    // the admin socket
	noAdmin bool    // the admin scope (and the read it implies) is not honoured here: the public app API without api_admin
	bigBody bool    // may send a settings document with a logo (the console and the socket); the app API takes 64 KiB at most
}

func (p principal) has(scope string) bool {
	if p.root {
		return scope == scopeAdmin || scope == scopeRead
	}
	if p.console {
		return scope == scopeAdmin || scope == scopeRead || scope == scopeApprove
	}
	if p.key == nil {
		return false
	}
	if p.noAdmin {
		return scope != scopeAdmin && p.key.hasExact(scope)
	}
	return p.key.has(scope)
}

// streamID names the caller's event streams for the per-caller stream limit.
func (p principal) streamID() string {
	if p.root {
		return "socket"
	}
	if p.console {
		return keyApproverTag + consoleKeyID
	}
	return keyApproverTag + p.key.ID
}

type integ struct {
	a     *api
	adm   *admin
	st    *store
	cfg   *config
	log   *logger
	hooks *webhooks
	push  *pushStore
	gate  *gate
}

func apiErrDetails(w http.ResponseWriter, status int, code string, details []string) {
	writeJSON(w, status, map[string]any{"error": code, "details": details})
}

func scopeErr(w http.ResponseWriter) { apiErr(w, http.StatusForbidden, "scope") }

func need(w http.ResponseWriter, p principal, scope string) bool {
	if p.has(scope) {
		return true
	}
	if scope == scopeAdmin && p.noAdmin && p.key != nil && p.key.hasExact(scopeAdmin) {
		apiErr(w, http.StatusForbidden, "admin_listener_only") // the key is fine, but admin is not honoured on this listener
		return false
	}
	scopeErr(w)
	return false
}

func method(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
	return false
}

// body reads a bounded JSON body (empty is allowed).
func body(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	var mb *http.MaxBytesError
	switch {
	case errors.As(err, &mb):
		apiErr(w, http.StatusRequestEntityTooLarge, "payload_too_large")
		return nil, false
	case err != nil:
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return nil, false
	case len(b) > 0 && !isJSON(r):
		apiErr(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
		return nil, false
	}
	return b, true
}

// serve routes one authenticated call; rest is the path after /api/v1.
func (g *integ) serve(w http.ResponseWriter, r *http.Request, p principal, rest string) {
	segs := strings.Split(strings.Trim(rest, "/"), "/")
	id := ""
	if len(segs) >= 2 {
		id = segs[1]
	}
	switch {
	case rest == "/state":
		if method(w, r, http.MethodGet) && need(w, p, scopeRead) {
			writeJSON(w, http.StatusOK, g.st.keyState())
		}
	case rest == "/events":
		if method(w, r, http.MethodGet) && need(w, p, scopeRead) {
			g.a.events(w, r, p.streamID())
		}
	case rest == "/undo":
		if method(w, r, http.MethodPost) {
			g.undo(w, r, p)
		}
	case rest == "/decisions":
		if method(w, r, http.MethodPost) {
			g.decisions(w, r, p)
		}
	case rest == "/endings":
		if method(w, r, http.MethodPost) {
			g.endings(w, r, p)
		}
	case rest == "/settings":
		g.settings(w, r, p)
	case rest == "/meta":
		if method(w, r, http.MethodGet) && need(w, p, scopeAdmin) {
			g.meta(w)
		}
	case rest == "/status":
		if method(w, r, http.MethodGet) && need(w, p, scopeAdmin) {
			g.status(w)
		}
	case rest == "/setup/signin":
		if method(w, r, http.MethodGet) && need(w, p, scopeAdmin) {
			g.signinGuide(w, r)
		}
	case rest == "/setup/snippets":
		if method(w, r, http.MethodGet) && need(w, p, scopeAdmin) {
			writeJSON(w, http.StatusOK, g.snippets())
		}
	case segs[0] == "push" && len(segs) <= 2:
		g.pushRoutes(w, r, p, id)
	case rest == "/policy/test":
		if method(w, r, http.MethodPost) && need(w, p, scopeAdmin) {
			g.policyTest(w, r)
		}
	case segs[0] == "devices" && len(segs) <= 2:
		g.devices(w, r, p, id)
	case rest == "/pairings":
		if method(w, r, http.MethodPost) && need(w, p, scopeAdmin) {
			g.newPairing(w, r)
		}
	case segs[0] == "pairings" && len(segs) == 2:
		if method(w, r, http.MethodGet) && need(w, p, scopeAdmin) {
			g.pairing(w, id)
		}
	case segs[0] == "keys" && len(segs) <= 2:
		g.keys(w, r, p, id)
	case segs[0] == "webhooks" && len(segs) <= 3:
		g.webhooks(w, r, p, segs)
	case segs[0] == "sessions" && len(segs) <= 2:
		g.sessions(w, r, p, id)
	default:
		apiErr(w, http.StatusNotFound, "not_found")
	}
}

// ---- decisions and endings ----

func (g *integ) decisions(w http.ResponseWriter, r *http.Request, p principal) {
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		decisionIn
		KeyID *string `json:"keyId"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	act, ok := g.actorFor(w, p, in.KeyID, in.Signature)
	if !ok {
		return
	}
	g.a.applyDecision(w, act, in.decisionIn)
}

// undo takes a refusal back. Like a decision it can be relayed (keyId, a device's signature, scope relay) or made by a key
// of its own: with scope approve, or admin (the console).
func (g *integ) undo(w http.ResponseWriter, r *http.Request, p principal) {
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		undoIn
		KeyID *string `json:"keyId"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	var act actor
	switch {
	case in.KeyID != nil:
		act, ok = g.actorFor(w, p, in.KeyID, in.Signature)
	case p.has(scopeApprove) || p.has(scopeAdmin):
		if in.Signature != "" {
			apiErr(w, http.StatusBadRequest, errBadRequest)
			return
		}
		act, ok = actor{KeyID: "console", Approve: true}, true
		if p.console {
			act = actor{KeyID: consoleActor, Approve: true}
		}
		if p.key != nil {
			act = actor{KeyID: p.key.approverID(), Key: p.key.ID, Approve: true}
		}
	case p.has(scopeRelay):
		apiErr(w, http.StatusForbidden, "signature_required")
		return
	default:
		scopeErr(w)
		return
	}
	if !ok {
		return
	}
	g.a.applyUndo(w, act, in.undoIn)
}

func (g *integ) endings(w http.ResponseWriter, r *http.Request, p principal) {
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		endingIn
		KeyID *string `json:"keyId"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	act, ok := g.actorFor(w, p, in.KeyID, in.Signature)
	if !ok {
		return
	}
	g.a.applyEnding(w, act, in.endingIn)
}

// actorFor decides who acts. With keyId the call relays a decision a paired device signed (scope relay): the server
// checks the device's signature, so the integration cannot decide anything the device did not. Without keyId a key
// with scope approve decides by itself.
func (g *integ) actorFor(w http.ResponseWriter, p principal, keyID *string, sig string) (actor, bool) {
	switch {
	case keyID != nil:
		if !p.has(scopeRelay) {
			scopeErr(w)
			return actor{}, false
		}
		if sig == "" {
			apiErr(w, http.StatusForbidden, "signature_required")
			return actor{}, false
		}
		dev, found := g.st.deviceByKey(*keyID)
		if !found || !dev.Approve {
			apiErr(w, http.StatusForbidden, errNotApprover)
			return actor{}, false
		}
		return deviceActor(&dev), true
	case p.has(scopeApprove):
		if sig != "" {
			apiErr(w, http.StatusBadRequest, errBadRequest)
			return actor{}, false
		}
		if p.key == nil { // the console, signed in with a passkey
			return actor{KeyID: consoleActor, Approve: true}, true
		}
		return actor{KeyID: p.key.approverID(), Key: p.key.ID, Approve: true}, true
	case p.has(scopeRelay):
		apiErr(w, http.StatusForbidden, "signature_required")
	default:
		scopeErr(w)
	}
	return actor{}, false
}

// ---- settings, meta, policy tester ----

func (g *integ) settingsView() map[string]any {
	etag, doc, fixed := g.st.set.current()
	if fixed == nil {
		fixed = []string{}
	}
	return map[string]any{"etag": etag, "settings": json.RawMessage(canonical(doc)), "fixed": fixed}
}

func (g *integ) settings(w http.ResponseWriter, r *http.Request, p principal) {
	if !method(w, r, http.MethodGet, http.MethodPut) || !need(w, p, scopeAdmin) {
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, g.settingsView())
		return
	}
	limit := int64(maxBody)
	if p.bigBody || p.root {
		limit = maxSettingsBody
	}
	b, ok := body(w, r, limit)
	if !ok {
		return
	}
	var in struct {
		ETag     string      `json:"etag"`
		Settings settingsDoc `json:"settings"`
	}
	if !strictJSON(b, &in) {
		apiErrDetails(w, http.StatusBadRequest, "invalid", []string{"the body must be {\"etag\": \"…\", \"settings\": {…the whole document…}} with no unknown fields"})
		return
	}
	details, err := g.st.set.put(in.ETag, in.Settings)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, g.settingsView())
	case errors.Is(err, errEtag):
		apiErr(w, http.StatusPreconditionFailed, "etag_mismatch")
	case errors.Is(err, errFixed):
		apiErrDetails(w, 422, "fixed", details)
	case errors.Is(err, errValid):
		apiErrDetails(w, http.StatusBadRequest, "invalid", details)
	default:
		g.log.log("settings_error", "error", err.Error())
		apiErr(w, http.StatusInternalServerError, errStorage)
	}
}

func (g *integ) meta(w http.ResponseWriter) {
	push := []string{}
	if g.adm != nil {
		push = g.adm.pusher.providerNames()
	}
	fixed := g.cfg.fixedPaths()
	if fixed == nil {
		fixed = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"version": version, "fixed": fixed, "cookieDomain": g.cfg.CookieDomain, "publicUrl": g.cfg.PublicURL, "consoleUrl": g.cfg.ConsoleURL,
		"listeners": map[string]string{"gate": g.cfg.Listen, "api": g.cfg.APIListen, "admin": g.cfg.AdminListen},
		"features":  map[string]any{"push": push},
	})
}

// splitTestURL takes "https://host:port/path?query" or "host/path" and returns the host and the path exactly as typed
// (a raw request hands the gate the raw path: nothing is decoded, cleaned or encoded here).
func splitTestURL(s string) (host, path string, ok bool) {
	if _, rest, found := strings.Cut(s, "://"); found {
		s = rest
	}
	end := strings.IndexAny(s, "/?")
	authority, tail := s, ""
	if end >= 0 {
		authority, tail = s[:end], s[end:]
	}
	if i := strings.IndexByte(tail, '?'); i >= 0 {
		tail = tail[:i]
	}
	if tail == "" {
		tail = "/"
	}
	host = normHost(authority)
	return host, tail, host != ""
}

// browserForm is the path as a browser sends it: bytes a URL cannot hold raw (non-ASCII, space, " < > ` { } | ^) are
// percent-encoded, nothing else is touched.
func browserForm(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		if c := path[i]; c >= 0x80 || c <= 0x20 && c != 0 || strings.IndexByte("\"<>`{}|^", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// reading is what the policy says about one reading of a request path.
func (g *integ) reading(host, path, ip string) map[string]any {
	d := g.st.eff().Policy.evaluate(host, path, ip)
	var notes []string
	if d.Ambiguous {
		notes = append(notes, "the path is ambiguous (it is not already in normal form, or holds encoded separators or dots, odd characters, or differs from a pattern only in case): no rule matches it through a path, and it belongs to no app narrower than its host")
	}
	if d.HostWide {
		notes = append(notes, "a rule without a path part decided this ambiguous path: it covers every path")
	}
	if d.Uncertain {
		notes = append(notes, "uncertain: the host has apps narrower than itself, so the app is unknown. The gate refuses the request outright (nobody can knock for it); only a grant for everything covers it")
	}
	if d.App.Shared && !d.Uncertain {
		notes = append(notes, "shared app: covered by any approval (a browser that is let in anywhere is let in here too; the test cannot know about sessions)")
	}
	out := map[string]any{"path": path, "normalizedPath": d.Path, "ambiguous": d.Ambiguous, "uncertain": d.Uncertain, "hostWide": d.HostWide,
		"action": d.Action, "app": d.App, "notes": notes}
	if d.RuleID == "" {
		out["ruleId"] = nil
	} else {
		out["ruleId"] = d.RuleID
	}
	return out
}

func (g *integ) policyTest(w http.ResponseWriter, r *http.Request) {
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		URL string `json:"url"`
		IP  string `json:"ip"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	host, path, ok := splitTestURL(in.URL)
	if !ok || len(in.URL) > 2000 {
		apiErrDetails(w, http.StatusBadRequest, "invalid", []string{"url: not a URL or host name"})
		return
	}
	ip := "unknown"
	if in.IP != "" {
		a, err := netip.ParseAddr(in.IP)
		if err != nil {
			apiErrDetails(w, http.StatusBadRequest, "invalid", []string{"ip: not an IP address"})
			return
		}
		ip = normIP(a.String())
	}
	if !inCookieDomain(g.cfg, host) {
		action := "refuse"
		if g.cfg.OutsideDomain == "allow" {
			action = actionAllow
		}
		writeJSON(w, http.StatusOK, map[string]any{"host": host, "path": path, "normalizedPath": path, "ambiguous": false, "uncertain": false, "hostWide": false,
			"action": action, "ruleId": nil, "app": appRef{ID: host, Name: host}, "notes": []string{},
			"note": "outside cookie_domain: decided by outside_domain, not by the rules"})
		return
	}
	// The path as typed is what a proxy that forwards the raw path (nginx) hands the gate. A browser sends bytes that a
	// URL cannot hold percent-encoded, and some proxies (Caddy) encode them too: when that reading differs it is shown
	// as well, never substituted silently.
	out := g.reading(host, path, ip)
	out["host"] = host
	if enc := browserForm(path); enc != path {
		out["browser"] = g.reading(host, enc, ip)
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- devices and pairings ----

func (g *integ) devices(w http.ResponseWriter, r *http.Request, p principal, id string) {
	if !need(w, p, scopeAdmin) {
		return
	}
	switch {
	case id == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"devices": deviceRows(g.st.listDevices())})
	case id == "" && r.Method == http.MethodPost:
		b, ok := body(w, r, maxBody)
		if !ok {
			return
		}
		var in struct {
			Name      string   `json:"name"`
			Platform  string   `json:"platform"`
			PublicKey string   `json:"publicKey"`
			Approve   bool     `json:"approve"`
			PassHosts []string `json:"passHosts"`
		}
		if !decodeBody(w, b, &in) {
			return
		}
		name := strings.TrimSpace(in.Name)
		if in.Platform == "" {
			in.Platform = "other"
		}
		var bad []string
		if !validDeviceName(name) {
			bad = append(bad, "name: 1-60 characters without control characters or < >")
		}
		if in.Platform != "ios" && in.Platform != "android" && in.Platform != "other" {
			bad = append(bad, "platform: ios, android or other")
		}
		if len(in.PassHosts) > 100 {
			bad = append(bad, "passHosts: at most 100")
		}
		var hosts []string
		for _, h := range in.PassHosts {
			if n := normHost(h); n == "" {
				bad = append(bad, "passHosts: not a host name: "+h)
			} else {
				hosts = append(hosts, n)
			}
		}
		if _, _, err := parsePublicKey(in.PublicKey); err != nil {
			bad = append(bad, "publicKey: "+err.Error())
		}
		if len(bad) > 0 {
			apiErrDetails(w, http.StatusBadRequest, "invalid", bad)
			return
		}
		d, code := g.st.addDevice(name, in.Platform, in.PublicKey, in.Approve, hosts)
		switch code {
		case "":
			writeJSON(w, http.StatusCreated, deviceRows([]device{d})[0])
		case errAlreadyPaired, errTooManyDevs:
			apiErr(w, http.StatusConflict, code)
		default:
			apiErr(w, http.StatusBadRequest, errBadRequest)
		}
	case id != "" && r.Method == http.MethodDelete:
		full, ok := g.st.resolveDevice(id)
		if !ok {
			apiErr(w, http.StatusNotFound, "unknown_device")
			return
		}
		found, err := g.st.removeDevice(full)
		switch {
		case err != nil:
			apiErr(w, http.StatusInternalServerError, errStorage)
		case !found:
			apiErr(w, http.StatusNotFound, "unknown_device")
		default:
			writeJSON(w, http.StatusOK, struct{}{})
		}
	default:
		method(w, r, http.MethodGet, http.MethodPost, http.MethodDelete)
	}
}

func (g *integ) newPairing(w http.ResponseWriter, r *http.Request) {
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
	if g.adm == nil {
		apiErr(w, http.StatusNotFound, "not_found")
		return
	}
	status, out := g.adm.issuePairing(pairRequest{Name: in.Name, NoApprove: in.Approve != nil && !*in.Approve, PassHosts: in.PassHosts})
	m, isMap := out.(map[string]any)
	if status != http.StatusOK || !isMap {
		writeJSON(w, status, out)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": m["id"], "link": m["link"], "code": m["code"], "url": m["url"], "expiresAt": m["expiresAt"]})
}

func (g *integ) pairing(w http.ResponseWriter, id string) {
	state, d := g.st.pairStatus(id)
	out := map[string]any{"state": state}
	if state == "paired" {
		out["device"] = deviceRows([]device{d})[0]
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- keys ----

func (g *integ) keys(w http.ResponseWriter, r *http.Request, p principal, id string) {
	if !need(w, p, scopeAdmin) {
		return
	}
	switch {
	case id == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"keys": g.st.listKeys()})
	case id == "" && r.Method == http.MethodPost:
		b, ok := body(w, r, maxBody)
		if !ok {
			return
		}
		var in struct {
			Name   string   `json:"name"`
			Scopes []string `json:"scopes"`
		}
		if !decodeBody(w, b, &in) {
			return
		}
		k, token, err := g.st.createKey(strings.TrimSpace(in.Name), in.Scopes)
		switch {
		case err == nil:
			writeJSON(w, http.StatusCreated, map[string]any{"id": k.ID, "name": k.Name, "scopes": k.Scopes, "key": token})
		case strings.HasPrefix(err.Error(), "at most"), strings.HasPrefix(err.Error(), "name"), strings.HasPrefix(err.Error(), "scopes"):
			apiErrDetails(w, http.StatusBadRequest, "invalid", []string{err.Error()})
		default:
			apiErr(w, http.StatusInternalServerError, errStorage)
		}
	case id != "" && r.Method == http.MethodDelete:
		if len(id) != keyIDLen {
			apiErr(w, http.StatusNotFound, "unknown_key")
			return
		}
		found, err := g.st.removeKey(id)
		switch {
		case err != nil:
			apiErr(w, http.StatusInternalServerError, errStorage)
		case !found:
			apiErr(w, http.StatusNotFound, "unknown_key")
		default:
			writeJSON(w, http.StatusOK, struct{}{})
		}
	default:
		method(w, r, http.MethodGet, http.MethodPost, http.MethodDelete)
	}
}

// ---- webhooks ----

type hookView struct {
	ID        string   `json:"id"`
	URL       string   `json:"url"`
	Events    []string `json:"events"`
	HasSecret bool     `json:"hasSecret"`
	CreatedAt string   `json:"createdAt"`
}

func viewHook(h hookRec) hookView {
	return hookView{ID: h.ID, URL: h.URL, Events: append([]string{}, h.Events...), HasSecret: h.Secret != "", CreatedAt: iso(h.CreatedAt)}
}

func (g *integ) webhooks(w http.ResponseWriter, r *http.Request, p principal, segs []string) {
	if !need(w, p, scopeAdmin) {
		return
	}
	id, sub := "", ""
	if len(segs) >= 2 {
		id = segs[1]
	}
	if len(segs) == 3 {
		sub = segs[2]
	}
	switch {
	case id == "" && r.Method == http.MethodGet:
		list := g.st.listHooks()
		out := make([]hookView, 0, len(list))
		for _, h := range list {
			out = append(out, viewHook(h))
		}
		writeJSON(w, http.StatusOK, map[string]any{"webhooks": out})
	case id == "" && r.Method == http.MethodPost:
		g.saveHook(w, r, hookRec{}, true)
	case id != "" && sub == "" && r.Method == http.MethodPut:
		h, ok := g.st.hookByID(id)
		if !ok {
			apiErr(w, http.StatusNotFound, "unknown_webhook")
			return
		}
		g.saveHook(w, r, h, false)
	case id != "" && sub == "" && r.Method == http.MethodDelete:
		found, err := g.st.removeHook(id)
		switch {
		case err != nil:
			apiErr(w, http.StatusInternalServerError, errStorage)
		case !found:
			apiErr(w, http.StatusNotFound, "unknown_webhook")
		default:
			g.hooks.forget(id)
			writeJSON(w, http.StatusOK, struct{}{})
		}
	case id != "" && sub == "test" && r.Method == http.MethodPost:
		h, ok := g.st.hookByID(id)
		if !ok {
			apiErr(w, http.StatusNotFound, "unknown_webhook")
			return
		}
		writeJSON(w, http.StatusOK, g.hooks.test(h))
	case id != "" && sub == "deliveries" && r.Method == http.MethodGet:
		if _, ok := g.st.hookByID(id); !ok {
			apiErr(w, http.StatusNotFound, "unknown_webhook")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deliveries": g.hooks.deliveries(id)})
	case id == "" || sub == "":
		method(w, r, http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete)
	default:
		method(w, r, http.MethodGet, http.MethodPost)
	}
}

// saveHook creates a webhook (cur is empty) or changes one: the fields given replace the old ones. A secret that was
// generated is returned this once; it is never shown again (hasSecret says there is one).
func (g *integ) saveHook(w http.ResponseWriter, r *http.Request, cur hookRec, create bool) {
	b, ok := body(w, r, maxBody)
	if !ok {
		return
	}
	var in struct {
		URL    *string   `json:"url"`
		Secret *string   `json:"secret"`
		Events *[]string `json:"events"`
	}
	if !decodeBody(w, b, &in) {
		return
	}
	var bad []string
	if in.URL != nil {
		cur.URL = *in.URL
	}
	if err := validateHookURL(cur.URL); err != nil {
		bad = append(bad, err.Error())
	}
	if in.Events != nil || create {
		var ev []string
		if in.Events != nil {
			ev = *in.Events
		}
		if list, err := validHookEvents(ev); err != nil {
			bad = append(bad, err.Error())
		} else {
			cur.Events = list
		}
	}
	generated := ""
	switch {
	case in.Secret != nil && !validHookSecret(*in.Secret):
		bad = append(bad, "secret: 16-200 printable characters")
	case in.Secret != nil:
		cur.Secret = *in.Secret
	case create:
		generated = newHookSecret()
		cur.Secret = generated
	}
	if len(bad) > 0 {
		apiErrDetails(w, http.StatusBadRequest, "invalid", bad)
		return
	}
	saved, code, err := g.st.putHook(cur)
	switch {
	case err != nil:
		apiErr(w, http.StatusInternalServerError, errStorage)
	case code == "too_many":
		apiErrDetails(w, http.StatusBadRequest, "invalid", []string{"at most 20 webhooks; remove one first"})
	case code != "":
		apiErr(w, http.StatusNotFound, code)
	case create:
		out := map[string]any{"id": saved.ID, "url": saved.URL, "events": saved.Events}
		out["secret"] = generated
		if in.Secret != nil {
			out["secret"] = *in.Secret
		}
		writeJSON(w, http.StatusCreated, out)
	default:
		writeJSON(w, http.StatusOK, viewHook(saved))
	}
}

// ---- sessions ----

func (g *integ) sessions(w http.ResponseWriter, r *http.Request, p principal, id string) {
	if !need(w, p, scopeAdmin) {
		return
	}
	switch {
	case id == "" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"sessions": g.st.openSessions()})
	case id != "" && r.Method == http.MethodDelete:
		_, found, err := g.st.adminEnd(id)
		switch {
		case err != nil:
			apiErr(w, http.StatusInternalServerError, errStorage)
		case !found:
			apiErr(w, http.StatusNotFound, errUnknownSession)
		default:
			writeJSON(w, http.StatusOK, struct{}{})
		}
	default:
		method(w, r, http.MethodGet, http.MethodDelete)
	}
}
