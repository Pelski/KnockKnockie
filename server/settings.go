package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The settings are what can change while the server runs: rules, apps, limits, retention, push texts and the look of
// the pages. They live in the state directory (settings.json) and are changed through the API, the web UI or the
// CLI. The bootstrap (listeners, cookie names, secrets, ...) stays in the config file and the environment.
//
// A setting that is also set in the config file or the environment is seeded from it on the first start and is
// afterwards fixed: the config wins and the API shows it as read-only.

type limitsDoc struct {
	PendingTTL  string `json:"pendingTtl"`
	CollectTTL  string `json:"collectTtl"`
	TicketTTL   string `json:"ticketTtl"`
	IPLimit     int    `json:"ipLimit"`
	IPWindow    string `json:"ipWindow"`
	MinuteLimit int    `json:"minuteLimit"`
	HourLimit   int    `json:"hourLimit"`
	DenyBlock   string `json:"denyBlock"`
	MinSession  string `json:"minSession"`
	MaxSession  string `json:"maxSession"`
}

// sessionsDoc is what every session is bound to (see binding.go).
type sessionsDoc struct {
	Bind        string `json:"bind"`        // off, network, address
	BindCountry bool   `json:"bindCountry"` // the knock's country
	BindBrowser bool   `json:"bindBrowser"` // the knock's exact User-Agent
	OnMismatch  string `json:"onMismatch"`  // end, refuse
	Idle        string `json:"idle"`        // off, or a duration of at least 15m
}

type retentionDoc struct {
	EntriesRetention  string `json:"entriesRetention"`
	MaxEntries        int    `json:"maxEntries"`
	RequestsRetention string `json:"requestsRetention"`
	MaxRequests       int    `json:"maxRequests"`
	MaxSessions       int    `json:"maxSessions"`
}

type pushDoc struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type pageDoc struct {
	Title       string   `json:"title"`
	Lang        string   `json:"lang"`
	Accent      string   `json:"accent"`
	Background  string   `json:"background"`
	Text        string   `json:"text"`
	Font        string   `json:"font"`
	Landing     string   `json:"landing"`
	Refused     string   `json:"refused"` // the line under the scattering dots; empty in a document that predates it means "keep"
	Waiting     []string `json:"waiting"`
	LineSeconds int      `json:"lineSeconds"`
	Logo        string   `json:"logo"` // base64 of a PNG or SVG, "" for the built-in mark
}

type settingsDoc struct {
	Rules         []rule       `json:"rules"`
	Apps          []app        `json:"apps"`
	DefaultAction string       `json:"defaultAction"`
	BlockStatus   int          `json:"blockStatus"`
	Limits        limitsDoc    `json:"limits"`
	Sessions      sessionsDoc  `json:"sessions"` // empty in a document that predates it: keep the current one
	Retention     retentionDoc `json:"retention"`
	Push          pushDoc      `json:"push"`
	Page          pageDoc      `json:"page"`
}

func fmtDuration(d time.Duration) string {
	switch {
	case d > 0 && d%(24*time.Hour) == 0:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d > 0 && d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d > 0 && d%time.Minute == 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}

// settingsDoc is the settings as the configuration holds them.
func (c *config) settingsDoc() settingsDoc {
	d := settingsDoc{
		Rules: append([]rule{}, c.Rules...), Apps: append([]app{}, c.Apps...), DefaultAction: c.DefaultAction, BlockStatus: c.BlockStatus,
		Limits: limitsDoc{
			PendingTTL: fmtDuration(c.Limits.PendingTTL), CollectTTL: fmtDuration(c.Limits.CollectTTL), TicketTTL: fmtDuration(c.Limits.TicketTTL),
			IPLimit: c.Limits.IPLimit, IPWindow: fmtDuration(c.Limits.IPWindow), MinuteLimit: c.Limits.MinuteLimit, HourLimit: c.Limits.HourLimit,
			DenyBlock: fmtDuration(c.Limits.DenyBlock), MinSession: fmtDuration(c.Limits.MinSession), MaxSession: fmtDuration(c.Limits.MaxSession),
		},
		Sessions: sessionsDoc{Bind: c.SessionBind, BindCountry: c.SessionBindCountry, BindBrowser: c.SessionBindBrowser, OnMismatch: c.SessionMismatch, Idle: c.SessionIdle},
		Retention: retentionDoc{
			EntriesRetention: fmtDuration(c.EntriesRetention), MaxEntries: c.MaxEntries, RequestsRetention: fmtDuration(c.RequestsRetention),
			MaxRequests: c.MaxRequests, MaxSessions: c.MaxSessions,
		},
		Push: pushDoc{Title: c.PushTitle, Body: c.PushBody},
		Page: pageDoc{
			Title: c.PageTitle, Lang: c.PageLang, Accent: c.PageAccent, Background: c.PageBackground, Text: c.PageText, Font: c.PageFont,
			Landing: c.PageLanding, Refused: c.PageRefused, Waiting: append([]string{}, c.PageWaiting...), LineSeconds: c.PageLineSeconds,
		},
	}
	logo := c.logo
	if logo == nil {
		logo = c.logoData
	}
	if len(logo) > 0 {
		d.Page.Logo = base64.StdEncoding.EncodeToString(logo)
	}
	for i := range d.Rules {
		if d.Rules[i].ID == "" {
			d.Rules[i].ID = "rule-" + strconv.Itoa(i+1) // a config file may leave the ids out
		}
	}
	for i := range d.Apps {
		if d.Apps[i].ID == "" {
			d.Apps[i].ID = "app-" + strconv.Itoa(i+1)
		}
	}
	return d
}

// applyDoc writes a settings document into a copy of the configuration (the validators then see exactly what they
// see for a config file). It reports values that cannot even be read.
func (c *config) applyDoc(d settingsDoc) []string {
	var errs []string
	dur := func(path, v string, dst *time.Duration) {
		x, err := parseDuration(v)
		if err != nil || x <= 0 {
			errs = append(errs, fmt.Sprintf("%s: want a positive duration such as 120s, 10m, 14d, got %q", path, v))
			return
		}
		*dst = x
	}
	c.Rules, c.Apps, c.DefaultAction, c.BlockStatus = d.Rules, d.Apps, d.DefaultAction, d.BlockStatus
	dur("limits.pendingTtl", d.Limits.PendingTTL, &c.Limits.PendingTTL)
	dur("limits.collectTtl", d.Limits.CollectTTL, &c.Limits.CollectTTL)
	dur("limits.ticketTtl", d.Limits.TicketTTL, &c.Limits.TicketTTL)
	dur("limits.ipWindow", d.Limits.IPWindow, &c.Limits.IPWindow)
	dur("limits.denyBlock", d.Limits.DenyBlock, &c.Limits.DenyBlock)
	dur("limits.minSession", d.Limits.MinSession, &c.Limits.MinSession)
	dur("limits.maxSession", d.Limits.MaxSession, &c.Limits.MaxSession)
	c.Limits.IPLimit, c.Limits.MinuteLimit, c.Limits.HourLimit = d.Limits.IPLimit, d.Limits.MinuteLimit, d.Limits.HourLimit
	c.SessionBind, c.SessionBindCountry, c.SessionBindBrowser = d.Sessions.Bind, d.Sessions.BindCountry, d.Sessions.BindBrowser
	c.SessionMismatch, c.SessionIdle = d.Sessions.OnMismatch, d.Sessions.Idle
	dur("retention.entriesRetention", d.Retention.EntriesRetention, &c.EntriesRetention)
	dur("retention.requestsRetention", d.Retention.RequestsRetention, &c.RequestsRetention)
	c.MaxEntries, c.MaxRequests, c.MaxSessions = d.Retention.MaxEntries, d.Retention.MaxRequests, d.Retention.MaxSessions
	c.PushTitle, c.PushBody = d.Push.Title, d.Push.Body
	c.PageTitle, c.PageLang, c.PageAccent, c.PageBackground, c.PageText, c.PageFont = d.Page.Title, d.Page.Lang, d.Page.Accent, d.Page.Background, d.Page.Text, d.Page.Font
	c.PageLanding, c.PageWaiting, c.PageLineSeconds = d.Page.Landing, d.Page.Waiting, d.Page.LineSeconds
	if d.Page.Refused != "" { // an older document without the line keeps the current one
		c.PageRefused = d.Page.Refused
	}
	c.PageLogoFile, c.logo, c.logoData = "", nil, nil
	if d.Page.Logo != "" {
		if len(d.Page.Logo) > maxLogoBytes*2 {
			errs = append(errs, fmt.Sprintf("page.logo: more than %d bytes (it is inlined into every page)", maxLogoBytes))
		} else if b, err := base64.StdEncoding.DecodeString(d.Page.Logo); err != nil {
			errs = append(errs, "page.logo: not base64")
		} else {
			c.logoData = b
		}
	}
	return errs
}

// settingKeys maps each settings path to the config option that seeds and can fix it.
var settingKeys = []struct{ path, key string }{
	{"rules", "rules"}, {"apps", "apps"}, {"defaultAction", "default_action"}, {"blockStatus", "block_status"},
	{"limits.pendingTtl", "pending_ttl"}, {"limits.collectTtl", "collect_ttl"}, {"limits.ticketTtl", "ticket_ttl"}, {"limits.ipLimit", "ip_limit"},
	{"limits.ipWindow", "ip_window"}, {"limits.minuteLimit", "minute_limit"}, {"limits.hourLimit", "hour_limit"}, {"limits.denyBlock", "deny_block"},
	{"limits.minSession", "min_session"}, {"limits.maxSession", "max_session"},
	{"sessions.bind", "session_bind"}, {"sessions.bindCountry", "session_bind_country"}, {"sessions.bindBrowser", "session_bind_browser"},
	{"sessions.onMismatch", "session_mismatch"}, {"sessions.idle", "session_idle"},
	{"retention.entriesRetention", "entries_retention"}, {"retention.maxEntries", "max_entries"}, {"retention.requestsRetention", "requests_retention"},
	{"retention.maxRequests", "max_requests"}, {"retention.maxSessions", "max_sessions"},
	{"push.title", "push_title"}, {"push.body", "push_body"},
	{"page.title", "page_title"}, {"page.lang", "page_lang"}, {"page.accent", "page_color_accent"}, {"page.background", "page_color_background"},
	{"page.text", "page_color_text"}, {"page.font", "page_font"}, {"page.landing", "page_line_landing"}, {"page.refused", "page_line_refused"}, {"page.waiting", "page_lines_waiting"},
	{"page.lineSeconds", "page_line_seconds"}, {"page.logo", "page_logo_file"},
}

// fieldAt returns a pointer to the field of the document at a dotted path.
func fieldAt(d *settingsDoc, path string) any {
	v := reflect.ValueOf(d).Elem()
	for _, part := range strings.Split(path, ".") {
		found := false
		for i := 0; i < v.NumField(); i++ {
			tag, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
			if tag == part {
				v, found = v.Field(i), true
				break
			}
		}
		if !found {
			panic("settings path " + path)
		}
	}
	return v.Addr().Interface()
}

// fixedPaths lists the settings the configuration fixes.
func (c *config) fixedPaths() []string {
	var out []string
	for _, sk := range settingKeys {
		if c.set[sk.key] {
			out = append(out, sk.path)
		}
	}
	sort.Strings(out)
	return out
}

// overlay copies the fixed settings of src (the configuration) over dst.
func overlay(dst *settingsDoc, src *settingsDoc, fixed []string) {
	for _, p := range fixed {
		reflect.ValueOf(fieldAt(dst, p)).Elem().Set(reflect.ValueOf(fieldAt(src, p)).Elem())
	}
}

// pathNames turns config option names in a validation message into settings paths, so a message from the config
// validator reads right for a settings document.
func pathNames(msg string) string {
	pairs := make([]string, 0, 2*len(settingKeys))
	keys := append([]struct{ path, key string }{}, settingKeys...)
	sort.Slice(keys, func(i, j int) bool { return len(keys[i].key) > len(keys[j].key) })
	for _, sk := range keys {
		pairs = append(pairs, sk.key, sk.path)
	}
	return strings.NewReplacer(pairs...).Replace(msg)
}

// effective is an immutable snapshot of everything the settings decide. The gate, the store and the push code read it
// per request, so a change applies to the next request without a restart.
type effective struct {
	doc               settingsDoc
	etag              string
	Limits            limits
	EntriesRetention  time.Duration
	RequestsRetention time.Duration
	MaxEntries        int
	MaxRequests       int
	MaxSessions       int
	PushTitle         string
	PushBody          string
	DefaultAction     string
	BlockStatus       int
	Guard             sessionGuard
	Policy            *policy
	Pages             *pages
}

func canonical(d settingsDoc) []byte {
	if d.Rules == nil {
		d.Rules = []rule{}
	}
	if d.Apps == nil {
		d.Apps = []app{}
	}
	if d.Page.Waiting == nil {
		d.Page.Waiting = []string{}
	}
	for i := range d.Rules {
		if d.Rules[i].Match == nil {
			d.Rules[i].Match = []string{}
		}
	}
	for i := range d.Apps {
		if d.Apps[i].Match == nil {
			d.Apps[i].Match = []string{}
		}
	}
	b, _ := json.Marshal(d)
	return b
}

func etagOf(d settingsDoc) string {
	h := sha256.Sum256(canonical(d))
	return hex.EncodeToString(h[:])[:24]
}

// buildEffective validates a document exactly as the config file is validated (the same code), and compiles it.
//
// Problems the bootstrap itself has (they are in ignore: the configuration was validated when the server started) are
// not held against a settings document.
func buildEffective(base *config, doc settingsDoc, ignore map[string]bool) (*effective, []string) {
	tmp := *base
	errs := tmp.applyDoc(doc)
	if len(errs) == 0 {
		verrs, _ := tmp.validate()
		for _, e := range verrs {
			if !ignore[e] {
				errs = append(errs, pathNames(e))
			}
		}
	}
	if len(errs) > 0 {
		return nil, errs
	}
	idle, _ := parseIdle(tmp.SessionIdle) // validated above
	pol, perrs := compilePolicy(tmp.Rules, tmp.Apps, tmp.DefaultAction)
	if len(perrs) > 0 {
		return nil, perrs
	}
	logo := tmp.logo
	if logo == nil {
		logo = tmp.logoData
	}
	return &effective{
		doc: doc, etag: etagOf(doc), Limits: tmp.Limits, EntriesRetention: tmp.EntriesRetention, RequestsRetention: tmp.RequestsRetention,
		MaxEntries: tmp.MaxEntries, MaxRequests: tmp.MaxRequests, MaxSessions: tmp.MaxSessions, PushTitle: tmp.PushTitle, PushBody: tmp.PushBody,
		DefaultAction: tmp.DefaultAction, BlockStatus: tmp.BlockStatus, Policy: pol,
		Guard: sessionGuard{Bind: tmp.SessionBind, Country: tmp.SessionBindCountry, Browser: tmp.SessionBindBrowser, Mismatch: tmp.SessionMismatch, Idle: idle},
		Pages: newPages(pageConfig{
			Title: tmp.PageTitle, Lang: tmp.PageLang, Accent: tmp.PageAccent, Background: tmp.PageBackground, Text: tmp.PageText, Font: tmp.PageFont,
			Landing: tmp.PageLanding, Refused: tmp.PageRefused, Waiting: tmp.PageWaiting, LineSeconds: tmp.PageLineSeconds, Logo: logo,
		}),
	}, nil
}

// settingsStore holds the current settings and changes them atomically: a document is validated, written to
// settings.json (temp file, fsync, rename) and only then becomes the live one.
type settingsStore struct {
	mu       sync.Mutex
	base     *config
	path     string
	log      *logger
	stored   settingsDoc
	cur      atomic.Pointer[effective]
	ignore   map[string]bool // what the bootstrap configuration is already flagged for
	degraded string          // set when the settings were reset at start
	onSet    func()          // called after a change (wakes the apps)
}

const settingsVersion = 1

type settingsFile struct {
	Version  int         `json:"version"`
	Settings settingsDoc `json:"settings"`
}

// newSettingsStore starts from the configuration (the seed). load() then reads settings.json.
func newSettingsStore(base *config, dir string, log *logger) *settingsStore {
	ss := &settingsStore{base: base, path: filepath.Join(dir, "settings.json"), log: log, stored: base.settingsDoc(), ignore: map[string]bool{}}
	b2 := *base
	baseErrs, _ := b2.validate()
	for _, e := range baseErrs {
		ss.ignore[e] = true
	}
	ss.refresh()
	return ss
}

// refresh recomputes the live settings from the stored document and the config's fixed values. A stored document that
// no longer validates (the config's bootstrap changed under it) falls back to the seed.
func (ss *settingsStore) refresh() {
	doc := ss.stored
	cfgDoc := ss.base.settingsDoc()
	overlay(&doc, &cfgDoc, ss.base.fixedPaths())
	eff, errs := buildEffective(ss.base, doc, ss.ignore)
	if eff == nil {
		ss.log.log("settings_invalid", "errors", errs)
		eff, errs = buildEffective(ss.base, cfgDoc, ss.ignore)
		if eff == nil {
			panic(fmt.Sprintf("the configuration's own settings do not validate: %v", errs))
		}
	}
	ss.cur.Store(eff)
}

func (ss *settingsStore) eff() *effective { return ss.cur.Load() }

// load reads settings.json. Missing on a first start (no other state): the seed is written. Unreadable or invalid: the server refuses
// to start, because the rules and apps changed at runtime are in that file and the configuration's settings would
// silently replace them (a block rule gone, a default of allow in force). With reset_settings the damaged file is set
// aside and the seed is used.
func (ss *settingsStore) load() error {
	if ss.base.ResetSettings {
		ss.log.log("config_warning", "message", "reset_settings is on: a damaged or missing settings.json is replaced by the configuration's settings at every start; turn it off after the start that needed it")
	}
	data, err := os.ReadFile(ss.path)
	if errors.Is(err, os.ErrNotExist) {
		// the first start has no state at all; a missing file next to existing state is a lost file or a partial restore
		dir := filepath.Dir(ss.path)
		for _, n := range []string{"devices.json", "sessions.json", "requests.json"} {
			if _, e := os.Stat(filepath.Join(dir, n)); e == nil {
				return ss.damaged(fmt.Errorf("the file is missing, but %s exists", n), true)
			}
		}
		return ss.write(ss.stored)
	}
	if err != nil {
		return err
	}
	var f settingsFile
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil || f.Version != settingsVersion {
		if err == nil {
			err = fmt.Errorf("unsupported settings version %d", f.Version)
		}
		return ss.damaged(err, false)
	}
	if f.Settings.Page.Refused == "" { // a file written before the refused page existed
		f.Settings.Page.Refused = ss.base.PageRefused
	}
	if f.Settings.Sessions == (sessionsDoc{}) { // ... or before sessions could be bound
		f.Settings.Sessions = ss.base.settingsDoc().Sessions
	}
	cfgDoc := ss.base.settingsDoc()
	chk := f.Settings
	overlay(&chk, &cfgDoc, ss.base.fixedPaths())
	if _, errs := buildEffective(ss.base, chk, ss.ignore); len(errs) > 0 {
		return ss.damaged(fmt.Errorf("%s", strings.Join(errs, "; ")), false)
	}
	ss.stored = f.Settings
	ss.refresh()
	return nil
}

// damaged refuses to start unless the operator asked for the reset.
func (ss *settingsStore) damaged(cause error, missing bool) error {
	if !ss.base.ResetSettings {
		return fmt.Errorf("%s is damaged or no longer valid (%v). The rules, apps and limits changed at runtime are stored in it, so the server will not start with the configuration's settings in their place. Restore the file from a backup or fix it; or start once with reset_settings=true (KNOCKKNOCKIE_RESET_SETTINGS=true) to move it aside as settings.json.corrupt-<time> and use the configuration's settings", ss.path, cause)
	}
	if missing {
		ss.log.log("settings_reset", "error", cause.Error())
		ss.degraded = "settings.json was missing and has been replaced by the configuration's settings"
		return ss.write(ss.stored)
	}
	bad := ss.path + ".corrupt-" + strconv.FormatInt(time.Now().Unix(), 10)
	if err := os.Rename(ss.path, bad); err != nil {
		return fmt.Errorf("settings.json is unusable (%v) and cannot be set aside: %w", cause, err)
	}
	ss.log.log("settings_reset", "error", cause.Error(), "movedTo", filepath.Base(bad))
	ss.degraded = "settings.json was damaged and has been reset to the configuration's settings (kept as " + filepath.Base(bad) + ")"
	return ss.write(ss.stored) // the seed from the configuration
}

func (ss *settingsStore) write(doc settingsDoc) error {
	data, err := json.Marshal(settingsFile{Version: settingsVersion, Settings: doc})
	if err != nil {
		return err
	}
	return writeFileAtomic(ss.path, data)
}

// current returns what the API shows: the live document, its etag and the fixed paths.
func (ss *settingsStore) current() (etag string, doc settingsDoc, fixed []string) {
	e := ss.eff()
	return e.etag, e.doc, ss.base.fixedPaths()
}

// Errors of put.
var (
	errEtag  = errors.New("etag_mismatch")
	errFixed = errors.New("fixed")
	errValid = errors.New("invalid")
)

// put replaces the whole document. The etag must be the current one; fixed settings cannot change; the document is
// validated exactly as the config file is; the write is atomic.
func (ss *settingsStore) put(etag string, doc settingsDoc) ([]string, error) {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if etag != ss.eff().etag {
		return nil, errEtag
	}
	if doc.Page.Refused == "" { // a client that predates the refused line keeps the current one
		doc.Page.Refused = ss.eff().doc.Page.Refused
	}
	if doc.Sessions == (sessionsDoc{}) { // ... or the session bindings
		doc.Sessions = ss.eff().doc.Sessions
	}
	cfgDoc := ss.base.settingsDoc()
	fixed := ss.base.fixedPaths()
	forced := doc
	overlay(&forced, &cfgDoc, fixed)
	var differ []string
	for _, p := range fixed {
		if !reflect.DeepEqual(reflect.ValueOf(fieldAt(&doc, p)).Elem().Interface(), reflect.ValueOf(fieldAt(&forced, p)).Elem().Interface()) {
			differ = append(differ, p+" is fixed by the configuration file or the environment")
		}
	}
	if len(differ) > 0 {
		return differ, errFixed
	}
	eff, errs := buildEffective(ss.base, doc, ss.ignore)
	if eff == nil {
		return errs, errValid
	}
	if err := ss.write(doc); err != nil {
		return []string{err.Error()}, err
	}
	ss.stored = doc
	ss.cur.Store(eff)
	ss.log.log("settings_changed", "etag", eff.etag)
	if ss.onSet != nil {
		ss.onSet()
	}
	return nil, nil
}

// preview compiles the pages the current settings would give with another look; nothing is stored or applied.
func (ss *settingsStore) preview(page pageDoc) (*pages, []string) {
	e := ss.eff()
	doc := e.doc
	doc.Page = page
	cfgDoc := ss.base.settingsDoc()
	overlay(&doc, &cfgDoc, ss.base.fixedPaths())
	eff, errs := buildEffective(ss.base, doc, ss.ignore)
	if eff == nil {
		return nil, errs
	}
	return eff.Pages, nil
}
