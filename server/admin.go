package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"
)

// admin is the control interface of the running server: HTTP over a Unix socket in the state directory (0600).
// Whoever can open the socket can pair devices and end sessions, so the socket and its directory are the access
// control; nothing here is reachable from the network.
type admin struct {
	cfg     *config
	st      *store
	log     *logger
	pusher  *pusher
	started time.Time
	integ   *integ        // the /api/v1 handlers, served on the socket with the owner's authority
	recov   *recoveryLink // the one-time link of `passkeys reset`
}

func newAdmin(cfg *config, st *store, log *logger, p *pusher) *admin {
	return &admin{cfg: cfg, st: st, log: log, pusher: p, started: time.Now()}
}

type adminServer struct {
	err   chan error
	srv   *http.Server
	path  string
	close func()
}

// listen creates the socket (removing a stale one) and serves on it until ctx ends.
func (a *admin) listen(ctx context.Context, path string) (*adminServer, error) {
	if len(path) > 100 {
		return nil, errors.New("socket path is too long for a Unix socket (limit about 100 bytes): set socket to a shorter path")
	}
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, errors.New("another process already answers on " + path)
	}
	os.Remove(path)
	old := syscall.Umask(0o177)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	mux := http.NewServeMux()
	mux.HandleFunc("/health", a.health)
	mux.HandleFunc("/pair", a.pair)
	mux.HandleFunc("/pair/wait", a.pairWait)
	mux.HandleFunc("/devices", a.devices)
	mux.HandleFunc("/devices/", a.deviceRemove)
	mux.HandleFunc("/passkeys", a.passkeysAdmin)
	mux.HandleFunc("/passkeys/", a.passkeysAdmin)
	mux.HandleFunc("/sessions", a.sessions)
	mux.HandleFunc("/sessions/end", a.sessionsEnd)
	mux.HandleFunc("/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if a.integ == nil {
			apiErr(w, http.StatusNotFound, "not_found")
			return
		}
		a.integ.serve(w, r, principal{root: true}, strings.TrimPrefix(r.URL.Path, "/api/v1"))
	})
	srv := httpServer(mux, ctx, 5*time.Second, 10*time.Second, 10*time.Second, 16<<10)
	s := &adminServer{err: make(chan error, 1), srv: srv, path: path}
	go func() { s.err <- srv.Serve(ln) }()
	s.close = func() { srv.Close(); os.Remove(path) }
	return s, nil
}

func (a *admin) health(w http.ResponseWriter, r *http.Request) {
	ok := !a.st.saveFailing.Load()
	status := http.StatusOK
	if !ok {
		status = http.StatusServiceUnavailable
	}
	push := a.pusher.providerNames()
	writeJSON(w, status, map[string]any{
		"ok": ok, "version": version, "uptimeSeconds": int(time.Since(a.started).Seconds()), "stats": a.st.stats(),
		"streams": a.st.hub.count(), "push": push, "degraded": a.st.degradedList(),
	})
}

type pairRequest struct {
	Name      string   `json:"name"`
	NoApprove bool     `json:"noApprove"`
	PassHosts []string `json:"passHosts"`
	URL       string   `json:"url"`
}

func (a *admin) pair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	var in pairRequest
	if !strictJSON(mustBody(r), &in) {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	status, body := a.issuePairing(in)
	writeJSON(w, status, body)
}

// issuePairing makes a pairing token (the CLI and the integration API share this).
func (a *admin) issuePairing(in pairRequest) (int, any) {
	apiURL := strings.TrimRight(in.URL, "/")
	if apiURL == "" {
		apiURL = a.cfg.PublicURL
	}
	if apiURL == "" || !isHTTPURL(apiURL) {
		return http.StatusBadRequest, map[string]string{"error": "no_url", "message": "set public_url in the configuration or pass --url"}
	}
	if a.cfg.APIListen == "" {
		return http.StatusBadRequest, map[string]string{"error": "api_disabled", "message": "api_listen is empty: the app API is off"}
	}
	name := strings.TrimSpace(in.Name) // empty: the device names itself
	if name != "" && !validDeviceName(name) {
		return http.StatusBadRequest, map[string]string{"error": "bad_name"}
	}
	var hosts []string
	for _, h := range in.PassHosts {
		n := normHost(h)
		if n == "" {
			return http.StatusBadRequest, map[string]string{"error": "bad_host", "message": "not a host name: " + h}
		}
		hosts = append(hosts, n)
	}
	token, expires, code := a.st.newPairing(name, !in.NoApprove, hosts)
	if code != "" {
		return http.StatusTooManyRequests, map[string]string{"error": code, "message": "too many unused pairing tokens: wait for them to expire"}
	}
	a.log.log("pairing_issued", "name", name, "approve", !in.NoApprove, "passHosts", hosts)
	return http.StatusOK, map[string]any{
		"token": token, "code": groupToken(token), "url": apiURL, "expiresAt": iso(expires), "id": pairingID(token),
		"link": "knockie://pair?u=" + url.QueryEscape(apiURL) + "&t=" + token,
	}
}

// pairWait holds the request until the pairing is used or expires (at most 20 s), so the CLI can say who enrolled.
func (a *admin) pairWait(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	// The server's 10 s timeouts are for short calls; this one holds the request for up to 20 s, and `pair` repeats it
	// for the whole life of the link.
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	rc.SetWriteDeadline(time.Now().Add(40 * time.Second))
	deadline := time.Now().Add(20 * time.Second)
	for {
		state, d := a.st.pairStatus(id)
		if state != "pending" || time.Now().After(deadline) {
			out := map[string]any{"state": state}
			if state == "paired" {
				out["device"] = map[string]any{"id": d.ID, "name": d.Name, "platform": d.Platform, "keyId": d.KeyID, "fingerprint": fingerprint(d.KeyID), "approve": d.Approve}
			}
			writeJSON(w, http.StatusOK, out)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// fingerprint is the key id in two groups of eight, as the apps show it ("51183a60 89435246").
func fingerprint(keyID string) string {
	if len(keyID) != 16 {
		return keyID
	}
	return keyID[:8] + " " + keyID[8:]
}

func mustBody(r *http.Request) []byte {
	b, _ := io.ReadAll(io.LimitReader(r.Body, maxBody))
	return b
}

type deviceRow struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Platform    string   `json:"platform"`
	KeyID       string   `json:"keyId"`
	Fingerprint string   `json:"fingerprint"`
	Approve     bool     `json:"approve"`
	PassHosts   []string `json:"passHosts"`
	CreatedAt   string   `json:"createdAt"`
	LastSeenAt  string   `json:"lastSeenAt"`
	Push        string   `json:"push"`
}

func deviceRows(list []device) []deviceRow {
	rows := make([]deviceRow, 0, len(list))
	for _, d := range list {
		row := deviceRow{ID: d.ID, Name: d.Name, Platform: d.Platform, KeyID: d.KeyID, Approve: d.Approve, PassHosts: append([]string{}, d.PassHosts...),
			Fingerprint: fingerprint(d.KeyID), CreatedAt: iso(d.CreatedAt), LastSeenAt: iso(d.LastSeenAt)}
		if d.Push != nil {
			row.Push = d.Push.Provider
		}
		rows = append(rows, row)
	}
	return rows
}

func (a *admin) devices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	rows := deviceRows(a.st.listDevices())
	writeJSON(w, http.StatusOK, map[string]any{"devices": rows})
}

func (a *admin) deviceRemove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	id, ok := a.st.resolveDevice(strings.TrimPrefix(r.URL.Path, "/devices/"))
	if !ok {
		apiErr(w, http.StatusNotFound, "unknown_device")
		return
	}
	found, err := a.st.removeDevice(id)
	switch {
	case err != nil:
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errStorage, "message": "the change could not be written to the state directory: the device is removed in memory but will come back after a restart; fix the disk and try again"})
	case !found:
		apiErr(w, http.StatusNotFound, "unknown_device")
	default:
		writeJSON(w, http.StatusOK, map[string]string{"removed": id})
	}
}

type sessionRow struct {
	ID         string `json:"id"`
	Host       string `json:"host"`
	IP         string `json:"ip"`
	Country    string `json:"country"`
	Client     string `json:"client"`
	CreatedAt  string `json:"createdAt"`
	ExpiresAt  string `json:"expiresAt"`
	LastSeenAt string `json:"lastSeenAt"`
}

func (a *admin) sessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	list := a.st.sessionList()
	rows := make([]sessionRow, 0, len(list))
	for _, x := range list {
		rows = append(rows, sessionRow{ID: x.ID, Host: x.Host, IP: x.IP, Country: x.Country, Client: clientOf(x.UserAgent).label(),
			CreatedAt: iso(x.CreatedAt), ExpiresAt: iso(x.ExpiresAt), LastSeenAt: iso(x.LastSeenAt)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": rows})
}

func (a *admin) sessionsEnd(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiErr(w, http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	var in struct {
		ID  string `json:"id"`
		All bool   `json:"all"`
	}
	if !strictJSON(mustBody(r), &in) || in.All == (in.ID != "") {
		apiErr(w, http.StatusBadRequest, errBadRequest)
		return
	}
	storageFailed := func() {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errStorage, "message": "the change could not be written to the state directory: it is lost on restart; fix the disk and try again"})
	}
	if in.All {
		n, err := a.st.adminEndAll()
		if err != nil {
			storageFailed()
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"ended": n})
		return
	}
	id, ok, err := a.st.adminEnd(in.ID)
	if err != nil {
		storageFailed()
		return
	}
	if !ok {
		apiErr(w, http.StatusNotFound, errUnknownSession)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ended": id})
}
