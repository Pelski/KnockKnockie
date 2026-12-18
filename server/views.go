package main

import (
	"sort"
	"time"
)

// The JSON shapes of the app API (spec section 3). Times are RFC 3339 UTC without fractions.

type requestView struct {
	ID        string  `json:"id"`
	Challenge string  `json:"challenge"`
	Code      string  `json:"code"`
	State     string  `json:"state"`
	Host      string  `json:"host"`
	Path      string  `json:"path"`
	IP        string  `json:"ip"`
	Country   *string `json:"country"`
	UserAgent string  `json:"userAgent"`
	Client    client  `json:"client"`
	CreatedAt string  `json:"createdAt"`
	ExpiresAt string  `json:"expiresAt"`
	DecidedAt *string `json:"decidedAt"`
	DecidedBy *string `json:"decidedBy"`
	App       appRef  `json:"app"`
	Scope     *string `json:"scope"`
	Bind      string  `json:"bind,omitempty"`   // what an approval bound its session to by itself: network or address
	Undone    bool    `json:"undone,omitempty"` // a refusal that was taken back
	// more data (optional): only on pending knocks
	AttemptsFromAddress *int  `json:"attemptsFromAddress,omitempty"`
	LetInBefore         *bool `json:"letInBefore,omitempty"`
}

type sessionView struct {
	ID         string      `json:"id"`
	Challenge  string      `json:"challenge"`
	RequestID  string      `json:"requestId"`
	Host       string      `json:"host"`
	IP         string      `json:"ip"`
	Country    *string     `json:"country"`
	Client     client      `json:"client"`
	CreatedAt  string      `json:"createdAt"`
	ExpiresAt  string      `json:"expiresAt"`
	LastSeenAt string      `json:"lastSeenAt"`
	LastIP     string      `json:"lastIp"`
	Grants     []grantView `json:"grants"`
	// what the session is bound to (the stricter of the settings and its approvals), absent when nothing
	Bind   string `json:"bind,omitempty"`
	BindIP string `json:"bindIp,omitempty"` // the address, or the network in CIDR form
	// more data (optional)
	LastHost   *string `json:"lastHost"`
	LastPath   *string `json:"lastPath"`
	Requests   int     `json:"requests"`
	ApprovedBy *string `json:"approvedBy"` // the name of the device or key behind the latest grant
}

type grantView struct {
	App        string  `json:"app"` // an application id, or "*"
	AppName    *string `json:"appName"`
	ExpiresAt  string  `json:"expiresAt"`
	RequestID  string  `json:"requestId"`
	ApprovedBy string  `json:"approvedBy"`
	// more data (optional)
	ApprovedByName *string `json:"approvedByName"`
}

type entryView struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Host    string  `json:"host"`
	Path    string  `json:"path"`
	IP      string  `json:"ip"`
	Country *string `json:"country"`
	Client  client  `json:"client"`
	Count   int     `json:"count"`
	At      string  `json:"at"`
	App     appRef  `json:"app"`
	// more data (optional)
	Outcome    string  `json:"outcome"`
	DecidedBy  *string `json:"decidedBy"`
	DecidedAt  *string `json:"decidedAt"`
	TTLSeconds *int64  `json:"ttlSeconds"`
	Scope      *string `json:"scope"`
	RequestID  *string `json:"requestId"`
	// a refusal: while its block is in force it can be taken back (the challenge is what the signature covers); afterwards it
	// says so
	Undoable     bool    `json:"undoable,omitempty"`
	BlockedUntil *string `json:"blockedUntil,omitempty"`
	Challenge    string  `json:"challenge,omitempty"`
	Undone       bool    `json:"undone,omitempty"`
	UndoneAt     *string `json:"undoneAt,omitempty"`
	UndoneBy     *string `json:"undoneBy,omitempty"`
}

// blockedView: an address a refusal keeps from asking again right now, and the refusal that did it.
type blockedView struct {
	RequestID string  `json:"requestId"`
	Challenge string  `json:"challenge"`
	IP        string  `json:"ip"`
	Country   *string `json:"country"`
	Host      string  `json:"host"`
	Path      string  `json:"path"`
	Client    client  `json:"client"`
	App       appRef  `json:"app"`
	Since     string  `json:"since"`
	Until     string  `json:"until"`
}

type deviceView struct {
	Name      string   `json:"name"`
	Approve   bool     `json:"approve"`
	PassHosts []string `json:"passHosts"`
}

type stateView struct {
	ServerName string        `json:"serverName"`
	Device     deviceView    `json:"device"`
	Pending    []requestView `json:"pending"`
	Sessions   []sessionView `json:"sessions"`
	Entries    []entryView   `json:"entries"`
	Blocked    []blockedView `json:"blocked,omitempty"`
	// what the settings bind every session to (off, network, address): an approval cannot ask for less
	SessionBind string `json:"sessionBind"`
}

// keyDeviceView is a device as an integration key sees it: enough to name the approver of a request.
type keyDeviceView struct {
	KeyID   string `json:"keyId"`
	Name    string `json:"name"`
	Approve bool   `json:"approve"`
}

// keyStateView is the state an integration key reads (scope read): the same lists as a device sees, no device.
type keyStateView struct {
	ServerName  string          `json:"serverName"`
	Devices     []keyDeviceView `json:"devices"`
	Pending     []requestView   `json:"pending"`
	Sessions    []sessionView   `json:"sessions"`
	Entries     []entryView     `json:"entries"`
	Blocked     []blockedView   `json:"blocked,omitempty"`
	SessionBind string          `json:"sessionBind"`
}

func (r *request) view(effective string) requestView {
	return requestView{
		ID: r.ID, Challenge: r.Challenge, Code: r.Code, State: effective, Host: r.Host, Path: r.Path, IP: r.IP,
		Country: strPtr(r.Country), UserAgent: r.UserAgent, Client: clientOf(r.UserAgent), CreatedAt: iso(r.CreatedAt),
		ExpiresAt: iso(r.ExpiresAt), DecidedAt: isoPtr(r.DecidedAt), DecidedBy: strPtr(r.DecidedBy),
		App: r.appRef(), Scope: strPtr(r.Scope), Bind: r.Bind, Undone: r.Undone,
	}
}

// view shows the session; bind is what the settings bind every session to.
func (x *session) view(pol *policy, names map[string]string, bind string) sessionView {
	grants := make([]grantView, 0, len(x.Grants))
	var latest grant
	for _, g := range x.Grants {
		if g.ExpiresAt.After(latest.ExpiresAt) {
			latest = g
		}
		gv := grantView{App: g.App, ExpiresAt: iso(g.ExpiresAt), RequestID: g.RequestID, ApprovedBy: g.ApprovedBy, ApprovedByName: strPtr(names[g.ApprovedBy])}
		if g.App != grantAll {
			n := pol.appName(g.App)
			gv.AppName = &n
		}
		grants = append(grants, gv)
	}
	sort.Slice(grants, func(i, j int) bool { return grants[i].App < grants[j].App })
	bindIP := ""
	if bind = tighter(bind, x.Bind); bind != "" {
		bindIP = boundTo(bind, x.anchor().IP)
	}
	return sessionView{Grants: grants, LastHost: strPtr(x.LastHost), LastPath: strPtr(x.LastPath), Requests: x.Requests, ApprovedBy: strPtr(names[latest.ApprovedBy]),
		Bind: bind, BindIP: bindIP,
		ID: x.ID, Challenge: x.Challenge, RequestID: x.RequestID, Host: x.Host, IP: x.IP, Country: strPtr(x.Country),
		Client: clientOf(x.UserAgent), CreatedAt: iso(x.CreatedAt), ExpiresAt: iso(x.ExpiresAt),
		LastSeenAt: iso(x.LastSeenAt), LastIP: x.LastIP,
	}
}

// effective is the state a viewer sees: a pending request whose time is up is expired, even before the sweep.
func (s *store) effective(r *request) string {
	if r.State == "pending" && !s.now().Before(r.ExpiresAt) {
		return "expired"
	}
	return r.State
}

// requestByID returns the view of one request.
func (s *store) requestByID(id string) (requestView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.reqs[id]
	if r == nil {
		return requestView{}, false
	}
	return r.view(s.effective(r)), true
}

// openSessions returns the views of the open sessions, newest first, at most maxStateItems.
func (s *store) openSessions() []sessionView {
	list := s.sessionList()
	names := s.approverNames()
	pol, bind := s.eff().Policy, s.eff().Guard.Bind
	if len(list) > maxStateItems {
		list = list[:maxStateItems]
	}
	out := make([]sessionView, 0, len(list))
	for i := range list {
		out = append(out, list[i].view(pol, names, bind))
	}
	return out
}

// stateOf builds what a device sees. A device that may not approve sees nothing about visitors. The lock is held
// only to pick and copy the newest items (a pointer sort, then at most 250 copies); the views, which parse user agents,
// are built outside it, so a busy phone cannot stall the gate.
func (s *store) stateOf(dev device) stateView {
	v := stateView{
		ServerName: s.cfg.ServerName, Device: deviceView{Name: dev.Name, Approve: dev.Approve, PassHosts: append([]string{}, dev.PassHosts...)},
		Pending: []requestView{}, Sessions: []sessionView{}, Entries: []entryView{}, SessionBind: s.eff().Guard.Bind,
	}
	if dev.Approve {
		v.Pending, v.Sessions, v.Entries = s.lists()
		v.Blocked = s.blockedList()
	}
	return v
}

// keyState builds what an integration key with scope read sees.
func (s *store) keyState() keyStateView {
	v := keyStateView{ServerName: s.cfg.ServerName, Devices: []keyDeviceView{}, SessionBind: s.eff().Guard.Bind}
	for _, d := range s.listDevices() {
		v.Devices = append(v.Devices, keyDeviceView{KeyID: d.KeyID, Name: d.Name, Approve: d.Approve})
	}
	v.Pending, v.Sessions, v.Entries = s.lists()
	v.Blocked = s.blockedList()
	return v
}

// lists builds the pending requests, open sessions and history.
func (s *store) lists() (pending []requestView, sessions []sessionView, entries []entryView) {
	pending, entries = []requestView{}, []entryView{}
	sessions = s.openSessions()

	type row struct {
		at  time.Time
		id  string
		req *request
		att *attempt
	}
	var pend []*request
	var rows []row

	s.mu.Lock()
	now := s.now()
	names := s.approverNamesLocked()
	blockedUntil := map[string]time.Time{} // refusals whose block is still in force
	for _, b := range s.denied {
		if now.Before(b.Until) {
			blockedUntil[b.RequestID] = b.Until
		}
	}
	// what the owner wants to know about an address that knocks (worked out after the lock is released: only the
	// address, the time and whether the approval still stands are taken from each request)
	type addrRec struct {
		ip    string
		at    time.Time
		letIn bool
	}
	recs := make([]addrRec, 0, len(s.reqs))
	for _, r := range s.reqs {
		recs = append(recs, addrRec{ip: r.IP, at: r.CreatedAt, letIn: r.State == "approved" && !r.Withdrawn && !r.Revoked})
	}
	for _, r := range s.reqs {
		if r.State == "pending" && now.Before(r.ExpiresAt) {
			pend = append(pend, r)
			continue
		}
		at := r.DecidedAt
		if at.IsZero() {
			at = r.ExpiresAt
		}
		rows = append(rows, row{at: at, id: r.ID, req: r})
	}
	for _, a := range s.attempts {
		rows = append(rows, row{at: a.LastAt, id: a.ID, att: a})
	}
	sort.Slice(pend, func(i, j int) bool {
		if !pend[i].CreatedAt.Equal(pend[j].CreatedAt) {
			return pend[i].CreatedAt.After(pend[j].CreatedAt)
		}
		return pend[i].ID < pend[j].ID
	})
	if len(pend) > maxPending {
		pend = pend[:maxPending]
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].at.Equal(rows[j].at) {
			return rows[i].at.After(rows[j].at)
		}
		return rows[i].id < rows[j].id
	})
	if len(rows) > maxStateItems {
		rows = rows[:maxStateItems]
	}
	pc := make([]request, len(pend))
	for i, r := range pend {
		pc[i] = *r
	}
	rc := make([]request, 0, len(rows))
	ac := make([]attempt, 0, len(rows))
	kinds := make([]string, len(rows))
	for i, r := range rows {
		if r.req != nil {
			rc = append(rc, *r.req)
			kinds[i] = effectiveAt(r.req, now)
		} else {
			ac = append(ac, *r.att)
		}
	}
	s.mu.Unlock()

	recent, letIn := map[string]int{}, map[string]bool{}
	for _, a := range recs {
		k := limitKey(a.ip)
		if now.Sub(a.at) <= 24*time.Hour {
			recent[k]++
		}
		if a.letIn {
			letIn[k] = true
		}
	}
	for i := range pc {
		pv := pc[i].view("pending")
		k := limitKey(pc[i].IP)
		n, li := max(recent[k], 1), letIn[k]
		pv.AttemptsFromAddress, pv.LetInBefore = &n, &li
		pending = append(pending, pv)
	}
	ri, ai := 0, 0
	for i, r := range rows {
		if r.req != nil {
			q := &rc[ri]
			ri++
			ev := entryView{
				ID: q.ID, Kind: kinds[i], Host: q.Host, Path: q.Path, IP: q.IP, Country: strPtr(q.Country),
				Client: clientOf(q.UserAgent), Count: 1, At: iso(r.at), App: q.appRef(),
				Outcome: outcomeOf(kinds[i], q.Withdrawn), DecidedBy: strPtr(names[q.DecidedBy]), DecidedAt: isoPtr(q.DecidedAt),
				Scope: strPtr(q.Scope), RequestID: strPtr(q.ID),
			}
			if kinds[i] == "approved" && q.TTLSeconds > 0 {
				ttl := q.TTLSeconds
				ev.TTLSeconds = &ttl
			}
			if kinds[i] == "denied" {
				if until, ok := blockedUntil[q.ID]; ok && !q.Undone {
					ev.Undoable, ev.BlockedUntil, ev.Challenge = true, strPtr(iso(until)), q.Challenge
				}
				if q.Undone {
					ev.Undone, ev.UndoneAt, ev.UndoneBy = true, isoPtr(q.UndoneAt), strPtr(names[q.UndoneBy])
				}
			}
			entries = append(entries, ev)
		} else {
			a := &ac[ai]
			ai++
			entries = append(entries, entryView{
				ID: a.ID, Kind: a.Kind, Host: a.Host, Path: a.Path, IP: a.IP, Country: strPtr(a.Country),
				Client: clientOf(a.UserAgent), Count: a.Count, At: iso(a.LastAt), App: appRef{ID: a.AppID, Name: a.AppName},
				Outcome: map[bool]string{true: "blocked", false: "refused"}[a.Blocked],
			})
		}
	}
	return pending, sessions, entries
}

func effectiveAt(r *request, now time.Time) string {
	if r.State == "pending" && !now.Before(r.ExpiresAt) {
		return "expired"
	}
	return r.State
}

// requestCreatedData is the data of the request.created webhook event (no secrets: the challenge is a signing
// input the receiver needs to relay a decision, and it is useless without a device key).
func requestCreatedData(r *request) map[string]any {
	return map[string]any{
		"requestId": r.ID, "challenge": r.Challenge, "code": r.Code, "host": r.Host, "path": r.Path, "ip": r.IP, "country": strPtr(r.Country),
		"userAgent": r.UserAgent, "client": clientOf(r.UserAgent), "app": r.appRef(),
		"createdAt": iso(r.CreatedAt), "expiresAt": iso(r.ExpiresAt),
	}
}

// sessionData is the data of the session.created webhook event.
func sessionData(x *session, requestID string, pol *policy) map[string]any {
	v := x.view(pol, nil, "")
	return map[string]any{
		"requestId": requestID, "sessionId": v.ID, "host": v.Host, "ip": v.IP, "country": v.Country, "client": v.Client, "expiresAt": v.ExpiresAt,
		"createdAt": v.CreatedAt, "grants": v.Grants,
	}
}

// outcomeOf names what became of a knock in plain words.
func outcomeOf(state string, withdrawn bool) string {
	switch {
	case state == "approved" && withdrawn:
		return "withdrawn"
	case state == "approved":
		return "let_in"
	}
	return state // denied, expired
}

// approverNames maps the id an approval records (a device's key id, or "key:<id>") to the name the owner gave it.
func (s *store) approverNames() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.approverNamesLocked()
}

func (s *store) approverNamesLocked() map[string]string {
	m := make(map[string]string, len(s.devices)+len(s.keys)+1)
	m[keyApproverTag+consoleKeyID] = consoleKey().Name
	for _, d := range s.devices {
		m[d.KeyID] = d.Name
	}
	for id, k := range s.keys {
		m[keyApproverTag+id] = k.Name
	}
	return m
}

// blockedList: the addresses a refusal keeps from asking again right now, the latest block first.
func (s *store) blockedList() []blockedView {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var out []blockedView
	for _, b := range s.denied {
		r := s.reqs[b.RequestID]
		if r == nil || r.Undone || !now.Before(b.Until) {
			continue
		}
		out = append(out, blockedView{
			RequestID: r.ID, Challenge: r.Challenge, IP: r.IP, Country: strPtr(r.Country), Host: r.Host, Path: r.Path,
			Client: clientOf(r.UserAgent), App: r.appRef(), Since: iso(b.Since), Until: iso(b.Until),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Since != out[j].Since {
			return out[i].Since > out[j].Since
		}
		return out[i].RequestID < out[j].RequestID
	})
	return out
}
