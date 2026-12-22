package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// limits bounds what a stranger can cause. Defaults follow the contract.
type limits struct {
	PendingTTL  time.Duration // how long a request waits for a decision
	CollectTTL  time.Duration // how long an approval can be collected
	TicketTTL   time.Duration // lifetime of the ticket cookie
	IPLimit     int           // presses per address per IPWindow
	IPWindow    time.Duration
	MinuteLimit int // presses in total per minute
	HourLimit   int // presses in total per hour
	DenyBlock   time.Duration
	MinSession  time.Duration
	MaxSession  time.Duration
}

// config is the whole configuration. Every field is described once, in options().
type config struct {
	Listen, APIListen, PublicURL, ConsoleURL, ServerName, StateDir, Socket string

	CookieDomain, ProxySecret                              string
	ClientIPHeader, CountryHeader, APIClientIPHeader       string
	ClientIPHops, APIClientIPHops                          int
	AllowOpenGate                                          bool
	Rules                                                  []rule
	Apps                                                   []app
	DefaultAction                                          string
	BlockStatus                                            int
	AdminListen                                            string
	APIAdmin, ResetSettings, SetupLink                     bool
	OutsideDomain, PublicScheme                            string
	RefusalStatus                                          int
	MarkerHeader, MarkerValue, SessionCookie, TicketCookie string
	ReservedPrefix, PassHeader                             string
	Limits                                                 limits

	// what a session is bound to (see sessionGuard)
	SessionBind, SessionMismatch, SessionIdle string
	SessionBindCountry, SessionBindBrowser    bool

	EntriesRetention, RequestsRetention              time.Duration
	MaxEntries, MaxRequests, MaxSessions, MaxDevices int

	APIRateIP, APIRateKey, PairAttempts, SSEPerDevice, SSETotal int
	PairWindow, PairTTL                                         time.Duration

	APNsKey, APNsKeyID, APNsTeamID, APNsBundleID, APNsEnvironment string
	FCMServiceAccount                                             string
	PushTitle, PushBody                                           string

	PageTitle, PageLang, PageLogoFile, PageAccent, PageBackground, PageText, PageFont, PageLanding, PageRefused string
	PageWaiting                                                                                                 []string
	PageLineSeconds                                                                                             int

	// derived
	set      map[string]bool // options given by the config file or the environment (not by default)
	logoData []byte          // a logo given as data (settings), when no file is named
	logo     []byte          // contents of PageLogoFile
}

type optKind int

const (
	kString optKind = iota
	kSecret
	kInt
	kDur
	kBool
	kList  // JSON array, or comma-separated in the environment
	kLines // JSON array, or "|"-separated in the environment
	kJSON  // a JSON value in the file, JSON text in the environment
)

// opt describes one option: its JSON key, environment variable (KNOCKKNOCKIE_<KEY>), default and meaning.
type opt struct {
	key  string
	kind optKind
	dst  any // *string, *int, *time.Duration, *[]string
	def  string
	doc  string
}

func (o opt) env() string { return "KNOCKKNOCKIE_" + strings.ToUpper(o.key) }

func defaultWaiting() []string {
	return []string{"Someone has been asked.", "Waiting for an answer.", "Still here.", "This can take a moment.", "Please keep this page open."}
}

func (c *config) options() []opt {
	return []opt{
		{"listen", kString, &c.Listen, "127.0.0.1:8080", "Address of the gate listener (for the reverse proxy only): /verify, /page, /healthz. Beyond loopback it needs proxy_secret. The container image sets KNOCKKNOCKIE_LISTEN=:8080 in its environment, and the environment wins over a config file: to bind elsewhere, set KNOCKKNOCKIE_LISTEN."},
		{"api_listen", kString, &c.APIListen, "127.0.0.1:8081", "Address of the app API listener, published by the proxy on its own host. Empty disables the API (and pairing). The container image sets KNOCKKNOCKIE_API_LISTEN=:8081 in its environment, and the environment wins over a config file: to bind elsewhere, set KNOCKKNOCKIE_API_LISTEN."},
		{"public_url", kString, &c.PublicURL, "", "Public https URL of the API (e.g. https://knock.example.com). Printed in pairing links, sent in push data."},
		{"console_url", kString, &c.ConsoleURL, "", "Public https URL of the web console (e.g. https://console.example.com). Used for the first-run setup link and the passkey recovery link and, while one of them is open, lets the gate pass its page for this host. It is also the relying party of the console's passkeys (host and origin): without it the host the proxy reports is used."},
		{"server_name", kString, &c.ServerName, "KnockKnockie", "Name the app shows for this server."},
		{"state_dir", kString, &c.StateDir, "/var/lib/knockknockie", "Directory for devices, sessions, requests, entries and the admin socket."},
		{"socket", kString, &c.Socket, "", "Admin socket path. Default: <state_dir>/admin.sock."},

		{"cookie_domain", kString, &c.CookieDomain, "", "Registrable domain the session cookie covers, e.g. example.com. Required."},
		{"proxy_secret", kSecret, &c.ProxySecret, "", "Shared secret the proxy sends in X-KK-Proxy-Secret on /verify and /page (min 32 characters). Recommended."},
		{"client_ip_header", kString, &c.ClientIPHeader, "X-Forwarded-For", "The one header that carries the visitor's address. Only this header is trusted for the address."},
		{"client_ip_hops", kInt, &c.ClientIPHops, "1", "For a comma-separated header: take the Nth entry from the right (1 = the one your nearest proxy appended)."},
		{"country_header", kString, &c.CountryHeader, "", "Header carrying the visitor's country code (for example X-KK-Country, CF-IPCountry), if your proxy sets it. Empty: no country is recorded. Never name a header the visitor can send."},
		{"api_client_ip_header", kString, &c.APIClientIPHeader, "", "Header with the app's address on the API listener. Empty: the TCP peer (behind a proxy set X-Forwarded-For, and bind api_listen so only the proxy can reach it)."},
		{"setup_link", kBool, &c.SetupLink, "true", "On the very first start (no state in the state directory yet) print a one-time link that makes the first admin key in the console, and let the gate pass the setup page for 30 minutes. Off: only the command-line hint is printed and the gate never opens. On any later start the link is never offered, whatever this says."},
		{"api_admin", kBool, &c.APIAdmin, "false", "Honour the admin scope of an API key on the app API listener (the public knock host). Off: a key with admin works only on the admin listener (the console host, behind the gate) and for the CLI, so a leaked admin key is not enough without passing the gate. read, relay and approve keys are unaffected."},
		{"reset_settings", kBool, &c.ResetSettings, "false", "When settings.json is damaged or invalid, start with the settings from the configuration instead of refusing to start. The damaged file is kept as settings.json.corrupt-<time>. Without it the server will not start: the rules and apps changed at runtime would silently be replaced. Set it for one start only."},
		{"api_client_ip_hops", kInt, &c.APIClientIPHops, "1", "Like client_ip_hops, for api_client_ip_header."},
		{"allow_open_gate", kBool, &c.AllowOpenGate, "false", "Let the gate listener and the admin (web UI) listener run without proxy_secret on an address beyond loopback. Only for a network where nothing untrusted can connect."},
		{"rules", kJSON, &c.Rules, "[]", "Ordered policy rules, first match wins: [{\"id\":\"home\",\"match\":[\"*\"],\"from\":[\"198.51.100.7/32\"],\"action\":\"allow\"}, ...]. Patterns are host[/path]; action is allow, challenge or block. Seeds the runtime settings; fixed (read-only there) while set here."},
		{"apps", kJSON, &c.Apps, "[]", "Ordered apps, first match wins: [{\"id\":\"grafana\",\"name\":\"Grafana\",\"match\":[\"stats.example.com/grafana\"]}, ...]. A request that matches no app belongs to the implicit app of its host. Seeds the runtime settings; fixed while set here."},
		{"default_action", kString, &c.DefaultAction, "challenge", "What happens to a request no rule matches: allow, challenge or block. Runtime setting."},
		{"block_status", kInt, &c.BlockStatus, "403", "Status of a request refused by a block rule that is no page view (a browser page view gets the landing page; a press there shows the refused page). Never 401. Runtime setting."},
		{"admin_listen", kString, &c.AdminListen, "127.0.0.1:8082", "Address of the web UI (and the admin API) listener. Empty disables it. Beyond loopback it needs proxy_secret, like the gate listener: publish it deliberately, ideally behind the gate itself. On a loopback bind a browser on this machine (Host localhost, 127.0.0.1 or [::1] with this port, no forwarded headers) needs no secret; a proxy on the same machine must send the secret (X-KK-Proxy-Secret) or any forwarded header (X-Forwarded-For, X-Forwarded-Host, Forwarded)."},
		{"outside_domain", kString, &c.OutsideDomain, "refuse", "What to do with hosts outside cookie_domain: refuse or allow."},
		{"public_scheme", kString, &c.PublicScheme, "auto", "Scheme of the absolute redirects the gate sends: auto (from X-Forwarded-Proto or the nginx X-Original-URL), https, http, or relative (never absolute)."},
		{"refusal_status", kInt, &c.RefusalStatus, "403", "Status of a refusal. Never 401 (clients with stored passwords delete them on 401)."},
		{"marker_header", kString, &c.MarkerHeader, "X-W", "Name of the marker header added to every refusal."},
		{"marker_value", kString, &c.MarkerValue, "1", "Value of the marker header."},
		{"session_cookie", kString, &c.SessionCookie, "__Secure-w", "Name of the session cookie (Domain=cookie_domain)."},
		{"ticket_cookie", kString, &c.TicketCookie, "__Host-wt", "Name of the ticket cookie (host-only)."},
		{"reserved_prefix", kString, &c.ReservedPrefix, "/_w/", "Path prefix reserved for the press endpoint."},
		{"pass_header", kString, &c.PassHeader, "X-KK-Pass", "Header carrying a client's signed pass."},

		{"pending_ttl", kDur, &c.Limits.PendingTTL, "120s", "How long a request waits for a decision."},
		{"collect_ttl", kDur, &c.Limits.CollectTTL, "10m", "How long an approval can be collected by the browser."},
		{"ticket_ttl", kDur, &c.Limits.TicketTTL, "15m", "Lifetime of the ticket cookie."},
		{"ip_limit", kInt, &c.Limits.IPLimit, "3", "Requests per address (per /64 for IPv6) per ip_window."},
		{"ip_window", kDur, &c.Limits.IPWindow, "10m", "Window of ip_limit."},
		{"minute_limit", kInt, &c.Limits.MinuteLimit, "6", "New requests in total per minute."},
		{"hour_limit", kInt, &c.Limits.HourLimit, "40", "New requests in total per hour."},
		{"deny_block", kDur, &c.Limits.DenyBlock, "30m", "How long an address that was refused cannot ask again."},
		{"min_session", kDur, &c.Limits.MinSession, "5m", "Shortest session an approval can give."},
		{"max_session", kDur, &c.Limits.MaxSession, "30d", "Longest session an approval can give."},
		{"session_bind", kString, &c.SessionBind, "off", "What every session is bound to: off, network (the knock's IPv4 /24 or IPv6 /64) or address (the knock's IPv4 address, IPv6 /64). A session used from elsewhere stops working (see session_mismatch). An approval can also ask for the address binding by itself. Runtime setting."},
		{"session_bind_country", kBool, &c.SessionBindCountry, "false", "Bind every session to the country the knock came from (needs country_header). Runtime setting."},
		{"session_bind_browser", kBool, &c.SessionBindBrowser, "false", "Bind every session to the browser's exact User-Agent. A browser update changes it and ends the session. Runtime setting."},
		{"session_mismatch", kString, &c.SessionMismatch, "end", "What a bound session used from elsewhere does: end (the session ends at once, for every place) or refuse (only that request is refused). Runtime setting."},
		{"session_idle", kString, &c.SessionIdle, "off", "End a session nobody has used for this long (at least 15m), whatever its approval said; off for no limit. Runtime setting."},

		{"entries_retention", kDur, &c.EntriesRetention, "14d", "How long refused attempts (history entries) are kept."},
		{"max_entries", kInt, &c.MaxEntries, "2000", "Most history entries kept."},
		{"requests_retention", kDur, &c.RequestsRetention, "30d", "How long decided requests are kept (they feed the history)."},
		{"max_requests", kInt, &c.MaxRequests, "1000", "Most requests kept."},
		{"max_sessions", kInt, &c.MaxSessions, "2000", "Most open sessions; the oldest is replaced."},
		{"max_devices", kInt, &c.MaxDevices, "20", "Most paired devices."},

		{"api_rate_ip", kInt, &c.APIRateIP, "120", "API calls per address per minute, before authentication."},
		{"api_rate_key", kInt, &c.APIRateKey, "120", "API calls per paired key per minute."},
		{"pair_attempts", kInt, &c.PairAttempts, "5", "Failed pairing attempts per address per pair_window."},
		{"pair_window", kDur, &c.PairWindow, "1h", "Window of pair_attempts."},
		{"pair_ttl", kDur, &c.PairTTL, "10m", "Lifetime of a pairing token."},
		{"sse_per_device", kInt, &c.SSEPerDevice, "3", "Open event streams per device."},
		{"sse_total", kInt, &c.SSETotal, "200", "Open event streams in total."},

		{"apns_key", kSecret, &c.APNsKey, "", "Contents of the APNs .p8 key (token authentication)."},
		{"apns_key_id", kString, &c.APNsKeyID, "", "APNs key id."},
		{"apns_team_id", kString, &c.APNsTeamID, "", "Apple developer team id."},
		{"apns_bundle_id", kString, &c.APNsBundleID, "", "Bundle id of the app (the APNs topic)."},
		{"apns_environment", kString, &c.APNsEnvironment, "production", "Environment for tokens registered without one: production or sandbox."},
		{"fcm_service_account", kSecret, &c.FCMServiceAccount, "", "Contents of the Firebase service account JSON (FCM HTTP v1)."},
		{"push_title", kString, &c.PushTitle, "Someone is knocking: {host}", "Notification title. Placeholders: {host} {app} {code} {client} {ip} {country} {where}."},
		{"push_body", kString, &c.PushBody, "Code {code} · {client} · {where}", "Notification body; empty segments between ' · ' are dropped."},

		{"page_title", kString, &c.PageTitle, "{host}", "Title of the pages. {host} is the requested host."},
		{"page_lang", kString, &c.PageLang, "en", "lang attribute of the pages."},
		{"page_logo_file", kString, &c.PageLogoFile, "", "PNG or SVG file shown on the pages. Default: the built-in mark."},
		{"page_color_accent", kString, &c.PageAccent, "#e4e4e7", "Colour of lit dots and the focus line (#rgb or #rrggbb)."},
		{"page_color_background", kString, &c.PageBackground, "#0a0a0b", "Page background (#rgb or #rrggbb)."},
		{"page_color_text", kString, &c.PageText, "#74747a", "Text colour (#rgb or #rrggbb)."},
		{"page_font", kString, &c.PageFont, `ui-monospace,SFMono-Regular,Menlo,Consolas,"Liberation Mono",monospace`, "CSS font stack. The pages are set in small, quiet, upper-case letters, so a monospace stack suits them."},
		{"page_line_landing", kString, &c.PageLanding, "Press space to wait", "The landing line (it is the button)."},
		{"page_lines_waiting", kLines, &c.PageWaiting, strings.Join(defaultWaiting(), "|"), "Lines of the waiting page, shown in turn (environment: separated by |)."},
		{"page_line_refused", kString, &c.PageRefused, "Not this time.", "The line of the page a refused browser sees, under the scattering dots."},
		{"page_line_seconds", kInt, &c.PageLineSeconds, "6", "Seconds each waiting line is shown."},
	}
}

// removedOptions are options of the first round that policy and webhooks replaced; a config that still uses one is an
// error that names the replacement.
var removedOptions = map[string]string{
	"include":          `use rules instead: to gate only some hosts set default_action to "allow" and add rules {"id":"…","match":["host",…],"action":"challenge"} for the hosts to gate`,
	"exclude":          `use rules instead: add a rule {"id":"…","match":["host",…],"action":"allow"} before the rules that challenge those hosts`,
	"trusted_networks": `use a rule instead: {"id":"home","match":["*"],"from":["198.51.100.0/24"],"action":"allow"} as the first rule`,
	"webhook_url":      `webhooks are managed at runtime: the web UI, "knockknockie webhooks add --url …", or POST /api/v1/webhooks`,
	"webhook_secret":   `webhooks are managed at runtime: the web UI, "knockknockie webhooks add --url … --secret …", or POST /api/v1/webhooks`,
}

// parseDuration is time.ParseDuration plus a "d" suffix for days ("14d", "1d12h" is not supported).
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if v, err := strconv.Atoi(n); err == nil && v > 0 && v < 36500 {
			return time.Duration(v) * 24 * time.Hour, nil
		}
		return 0, fmt.Errorf("bad duration %q", s)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, err
	}
	return d, nil
}

func splitList(s, sep string) []string {
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// loadConfig reads the JSON file (path "" for none) and the environment (get), applies defaults and validates.
// Precedence: environment, environment *_FILE, JSON value, JSON *_file, default. errs make the configuration unusable;
// warns are things worth knowing.
func loadConfig(path string, get func(string) string) (c *config, errs, warns []string) {
	c = &config{}
	opts := c.options()
	known := map[string]bool{}
	for _, o := range opts {
		known[o.key] = true
		if o.kind == kSecret {
			known[o.key+"_file"] = true
		}
	}
	raw := map[string]json.RawMessage{}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Sprintf("config file %s: %v", path, err))
		} else {
			dec := json.NewDecoder(bytes.NewReader(data))
			if err := dec.Decode(&raw); err != nil {
				errs = append(errs, fmt.Sprintf("config file %s: %v", path, err))
				raw = map[string]json.RawMessage{}
			} else if dec.More() {
				errs = append(errs, fmt.Sprintf("config file %s: trailing data after the JSON object", path))
			}
		}
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if msg, gone := removedOptions[k]; gone {
			errs = append(errs, fmt.Sprintf("config file: %q was removed: %s", k, msg))
		} else if !known[k] {
			errs = append(errs, fmt.Sprintf("config file: unknown option %q", k))
		}
	}
	for k, msg := range removedOptions {
		for _, name := range []string{"KNOCKKNOCKIE_" + strings.ToUpper(k), "KNOCKKNOCKIE_" + strings.ToUpper(k) + "_FILE"} {
			if get(name) != "" {
				errs = append(errs, fmt.Sprintf("%s was removed: %s", name, msg))
			}
		}
	}
	sort.Strings(errs)
	c.set = map[string]bool{}
	for _, o := range opts {
		src, srcName, err := fromSources(o, raw, get)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if src == nil {
			src = &value{s: o.def}
			srcName = "default"
		} else {
			c.set[o.key] = true
		}
		if err := assign(o, *src); err != nil {
			errs = append(errs, fmt.Sprintf("%s (%s): %v", o.key, srcName, err))
		}
	}
	e, w := c.validate()
	return c, append(errs, e...), w
}

type value struct {
	s    string
	list []string // set when the source was a JSON array
}

// fromSources finds the winning value for o, or nil when only the default applies.
func fromSources(o opt, raw map[string]json.RawMessage, get func(string) string) (*value, string, error) {
	if v := get(o.env()); v != "" {
		return &value{s: v}, o.env(), nil
	}
	if o.kind == kSecret {
		if p := get(o.env() + "_FILE"); p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, "", fmt.Errorf("%s_FILE: %v", o.env(), err)
			}
			return &value{s: strings.TrimRight(string(b), "\r\n")}, o.env() + "_FILE", nil
		}
	}
	if m, ok := raw[o.key]; ok {
		v, err := jsonValue(o, m)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %v", o.key, err)
		}
		return v, "config file", nil
	}
	if o.kind == kSecret {
		if m, ok := raw[o.key+"_file"]; ok {
			var p string
			if err := json.Unmarshal(m, &p); err != nil {
				return nil, "", fmt.Errorf("%s_file: want a path string", o.key)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, "", fmt.Errorf("%s_file: %v", o.key, err)
			}
			return &value{s: strings.TrimRight(string(b), "\r\n")}, "config file", nil
		}
	}
	return nil, "", nil
}

func jsonValue(o opt, m json.RawMessage) (*value, error) {
	switch o.kind {
	case kList, kLines:
		var l []string
		if err := json.Unmarshal(m, &l); err != nil {
			return nil, fmt.Errorf("want an array of strings")
		}
		return &value{list: l}, nil
	case kInt:
		var n int
		if err := json.Unmarshal(m, &n); err != nil {
			return nil, fmt.Errorf("want an integer")
		}
		return &value{s: strconv.Itoa(n)}, nil
	case kJSON:
		return &value{s: string(m)}, nil
	case kBool:
		var b bool
		if err := json.Unmarshal(m, &b); err != nil {
			return nil, fmt.Errorf("want true or false")
		}
		return &value{s: strconv.FormatBool(b)}, nil
	default:
		var s string
		if err := json.Unmarshal(m, &s); err != nil {
			return nil, fmt.Errorf("want a string")
		}
		return &value{s: s}, nil
	}
}

func assign(o opt, v value) error {
	switch d := o.dst.(type) {
	case *string:
		*d = v.s
	case *int:
		n, err := strconv.Atoi(strings.TrimSpace(v.s))
		if err != nil {
			return fmt.Errorf("want an integer, got %q", v.s)
		}
		*d = n
	case *time.Duration:
		dur, err := parseDuration(v.s)
		if err != nil || dur <= 0 {
			return fmt.Errorf("want a positive duration such as 120s, 10m, 14d, got %q", v.s)
		}
		*d = dur
	case *[]rule:
		if err := decodeStrictJSON(v.s, d); err != nil {
			return fmt.Errorf("not a JSON array of rules: %v", err)
		}
		for i := range *d { // a rule written without an id gets one from its position
			if (*d)[i].ID == "" {
				(*d)[i].ID = "rule-" + strconv.Itoa(i+1)
			}
		}
	case *[]app:
		if err := decodeStrictJSON(v.s, d); err != nil {
			return fmt.Errorf("not a JSON array of apps: %v", err)
		}
	case *bool:
		switch strings.ToLower(strings.TrimSpace(v.s)) {
		case "true", "1", "yes", "on":
			*d = true
		case "false", "0", "no", "off", "":
			*d = false
		default:
			return fmt.Errorf("want true or false, got %q", v.s)
		}
	case *[]string:
		switch {
		case v.list != nil:
			*d = v.list
		case o.kind == kLines:
			*d = splitList(v.s, "|")
		default:
			*d = splitList(v.s, ",")
		}
	}
	return nil
}

func decodeStrictJSON(text string, v any) error {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return fmt.Errorf("trailing data")
	}
	return nil
}

func validHexColour(s string) bool {
	if len(s) != 4 && len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// validFont allows only what a font stack needs, so nothing can break out of the style rule.
func validFont(s string) bool {
	if s == "" || len(s) > 300 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune(" ,-_.'\"", c)) {
			return false
		}
	}
	return true
}

// validPattern: lowercase host labels where a label may be *; a lone * matches every host.
func validPattern(p string) bool {
	if p == "*" {
		return true
	}
	if p == "" || len(p) > 253 || strings.Contains(p, "..") || p[0] == '.' || p[len(p)-1] == '.' {
		return false
	}
	for _, l := range strings.Split(p, ".") {
		if l == "*" {
			continue
		}
		if l == "" || !validHost(l) || strings.Contains(l, "*") {
			return false
		}
	}
	return true
}

func validCookieName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func validHeaderName(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func isHTTPURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

const maxLogoBytes = 256 << 10

// validate checks the values together. It must tell about every problem, not the first.
func (c *config) validate() (errs, warns []string) {
	bad := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	warn := func(f string, a ...any) { warns = append(warns, fmt.Sprintf(f, a...)) }

	c.CookieDomain = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(c.CookieDomain)), ".")
	switch {
	case c.CookieDomain == "":
		bad("cookie_domain is required (the registrable domain of the protected hosts, e.g. example.com)")
	case !validHost(c.CookieDomain) || !strings.Contains(c.CookieDomain, "."):
		bad("cookie_domain must be a domain such as example.com, got %q", c.CookieDomain)
	}
	switch {
	case c.ProxySecret == "" && !loopbackAddr(c.Listen) && !c.AllowOpenGate:
		bad("proxy_secret is not set and listen %q is reachable beyond this machine: anyone who can connect could describe requests to the gate and be let in. Set proxy_secret (the proxy sends it as X-KK-Proxy-Secret), bind listen to 127.0.0.1, or on a trusted private network set allow_open_gate=true", c.Listen)
	case c.ProxySecret == "" && !loopbackAddr(c.Listen):
		warn("allow_open_gate is on: the gate listener %q answers anyone who can connect; keep it on a private network nothing untrusted can reach", c.Listen)
	case c.ProxySecret == "":
		warn("proxy_secret is not set: any local process can use the gate listener %q; set it, or keep the listener reachable only by the proxy", c.Listen)
	case len(c.ProxySecret) < 32:
		bad("proxy_secret must be at least 32 characters (try: openssl rand -hex 32)")
	}
	if c.Listen == "" {
		bad("listen must not be empty")
	}
	if c.APIListen != "" && c.APIClientIPHeader != "" && !loopbackAddr(c.APIListen) {
		warn("api_client_ip_header is set while api_listen %q is reachable beyond this machine: anyone who can connect directly can forge the header and dodge the per-address limits; let only the proxy reach it", c.APIListen)
	}
	if c.ResetSettings {
		warn("reset_settings is on: a damaged or missing settings.json is replaced by the configuration's settings at every start, silently dropping the rules and apps changed at runtime; turn it off after the start that needed it")
	}
	if c.AdminListen != "" && !loopbackAddr(c.AdminListen) {
		switch {
		case c.ProxySecret == "" && !c.AllowOpenGate:
			bad("proxy_secret is not set and admin_listen %q is reachable beyond this machine: the web UI would be open to anyone who can connect (it asks for an admin key, but it must not be published by accident). Set proxy_secret (the proxy sends it as X-KK-Proxy-Secret), bind admin_listen to 127.0.0.1, or set allow_open_gate=true", c.AdminListen)
		case c.ProxySecret == "":
			warn("allow_open_gate is on: the admin listener %q answers anyone who can connect", c.AdminListen)
		}
	}
	for _, pair := range [][2]string{{"admin_listen", c.AdminListen}, {"api_listen", c.APIListen}, {"listen", c.Listen}} {
		for _, other := range [][2]string{{"admin_listen", c.AdminListen}, {"api_listen", c.APIListen}, {"listen", c.Listen}} {
			if pair[0] < other[0] && pair[1] != "" && pair[1] == other[1] {
				bad("%s and %s must differ: they are separate listeners", pair[0], other[0])
			}
		}
	}
	if c.StateDir == "" {
		bad("state_dir must not be empty")
	}
	if c.APIListen == "" {
		warn("api_listen is empty: the app API is off, so devices cannot pair")
	} else if c.PublicURL == "" {
		warn("public_url is not set: pairing links need it (or pass --url to `pair`), and push data omits the server address")
	}
	if c.PublicURL != "" {
		c.PublicURL = strings.TrimRight(c.PublicURL, "/")
		u, err := url.Parse(c.PublicURL)
		switch {
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "":
			bad("public_url must be an http(s) URL without query, got %q", c.PublicURL)
		case u.Scheme == "http":
			warn("public_url is plain http: the app will only talk to it on a trusted network; use https")
		}
	}
	if c.ConsoleURL != "" {
		c.ConsoleURL = strings.TrimRight(c.ConsoleURL, "/")
		u, err := url.Parse(c.ConsoleURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || normHost(u.Host) == "" {
			bad("console_url must be an http(s) URL with a host and no path, got %q", c.ConsoleURL)
		} else if h := normHost(u.Host); c.CookieDomain != "" && h != c.CookieDomain && !strings.HasSuffix(h, "."+c.CookieDomain) {
			bad("console_url host %q is not inside cookie_domain %q: the gate would not be asked about it, so the setup page could not pass it", h, c.CookieDomain)
		} else if p, perr := url.Parse(c.PublicURL); c.PublicURL != "" && perr == nil && normHost(p.Host) == h {
			bad("console_url and public_url name the same host %q: the console must be on its own host, behind the gate (public_url is the app API, not behind it)", h)
		}
	}
	if c.ServerName == "" || len(c.ServerName) > 60 {
		bad("server_name must be 1-60 characters")
	}
	if !validHeaderName(c.ClientIPHeader) {
		bad("client_ip_header %q is not a header name", c.ClientIPHeader)
	}
	if c.APIClientIPHeader != "" && !validHeaderName(c.APIClientIPHeader) {
		bad("api_client_ip_header %q is not a header name", c.APIClientIPHeader)
	}
	if c.CountryHeader != "" && !validHeaderName(c.CountryHeader) {
		bad("country_header %q is not a header name", c.CountryHeader)
	}
	if !validHeaderName(c.MarkerHeader) {
		bad("marker_header %q is not a header name", c.MarkerHeader)
	}
	if !validHeaderName(c.PassHeader) {
		bad("pass_header %q is not a header name", c.PassHeader)
	}
	if strings.ContainsAny(c.MarkerValue, "\r\n") || len(c.MarkerValue) > 64 {
		bad("marker_value must be a short single line")
	}
	if c.ClientIPHops < 1 || c.ClientIPHops > 10 || c.APIClientIPHops < 1 || c.APIClientIPHops > 10 {
		bad("client_ip_hops and api_client_ip_hops must be between 1 and 10")
	}
	for _, n := range []struct{ k, v string }{{"session_cookie", c.SessionCookie}, {"ticket_cookie", c.TicketCookie}} {
		if !validCookieName(n.v) {
			bad("%s %q is not a valid cookie name", n.k, n.v)
		}
	}
	if c.SessionCookie == c.TicketCookie {
		bad("session_cookie and ticket_cookie must differ")
	}
	if strings.HasPrefix(c.SessionCookie, "__Host-") {
		bad("session_cookie %q: a __Host- cookie cannot carry a Domain, and the session cookie must (it covers every host under cookie_domain); use __Secure-", c.SessionCookie)
	} else if !strings.HasPrefix(c.SessionCookie, "__Secure-") {
		warn("session_cookie %q has no __Secure- prefix: browsers will not protect it from being overwritten by plain-http siblings", c.SessionCookie)
	}
	if !strings.HasPrefix(c.TicketCookie, "__Host-") {
		bad("ticket_cookie %q must start with __Host-: only a host-only cookie cannot be planted by a sibling site, which would get its request approved in the victim's place", c.TicketCookie)
	}
	if p := c.ReservedPrefix; len(p) < 3 || p[0] != '/' || p[len(p)-1] != '/' || strings.ContainsAny(p, "?#\\ \t") {
		bad("reserved_prefix must look like /_w/ (leading and trailing slash)")
	}
	if c.RefusalStatus < 400 || c.RefusalStatus > 499 || c.RefusalStatus == 401 || c.RefusalStatus == 407 {
		bad("refusal_status must be a 4xx status other than 401 and 407 (401 makes clients delete stored passwords), got %d", c.RefusalStatus)
	}
	switch c.OutsideDomain {
	case "refuse", "allow":
	default:
		bad("outside_domain must be refuse or allow, got %q", c.OutsideDomain)
	}
	switch c.PublicScheme {
	case "auto", "https", "http", "relative":
	default:
		bad("public_scheme must be auto, https, http or relative, got %q", c.PublicScheme)
	}
	if c.OutsideDomain == "allow" {
		warn("outside_domain=allow: hosts outside cookie_domain are let through ungated")
	}
	if _, perrs := compilePolicy(c.Rules, c.Apps, c.DefaultAction); len(perrs) > 0 {
		for _, e := range perrs {
			bad("%s", e)
		}
	}
	if c.BlockStatus < 400 || c.BlockStatus > 499 || c.BlockStatus == 401 || c.BlockStatus == 407 {
		bad("block_status must be a 4xx status other than 401 and 407, got %d", c.BlockStatus)
	}
	l := c.Limits
	if l.MinSession > l.MaxSession {
		bad("min_session exceeds max_session")
	}
	if bindRank(c.SessionBind) < 0 {
		bad("session_bind must be off, network or address, got %q", c.SessionBind)
	}
	switch c.SessionMismatch {
	case mismatchEnd, mismatchRefuse:
	default:
		bad("session_mismatch must be end or refuse, got %q", c.SessionMismatch)
	}
	if _, ok := parseIdle(c.SessionIdle); !ok {
		bad("session_idle must be off or a duration of at least 15m such as 12h or 3d, got %q", c.SessionIdle)
	}
	if c.SessionBindCountry && c.CountryHeader == "" {
		warn("session_bind_country is on but country_header is empty: no country is known, so nothing is bound to one")
	}
	if l.PendingTTL > time.Hour {
		warn("pending_ttl is over an hour: requests will wait a long time")
	}
	if c.PageLineSeconds > 3600 {
		bad("page_line_seconds must be at most 3600")
	}
	for _, n := range []struct {
		k string
		v int
	}{{"ip_limit", l.IPLimit}, {"minute_limit", l.MinuteLimit}, {"hour_limit", l.HourLimit}, {"max_entries", c.MaxEntries},
		{"max_requests", c.MaxRequests}, {"max_sessions", c.MaxSessions}, {"max_devices", c.MaxDevices}, {"api_rate_ip", c.APIRateIP},
		{"api_rate_key", c.APIRateKey}, {"pair_attempts", c.PairAttempts}, {"sse_per_device", c.SSEPerDevice}, {"sse_total", c.SSETotal},
		{"page_line_seconds", c.PageLineSeconds}} {
		if n.v < 1 {
			bad("%s must be at least 1", n.k)
		}
	}
	if c.MaxDevices*c.APIRateKey*3 > maxNonces {
		bad("max_devices (%d) x api_rate_key (%d) x 3 exceeds the %d nonces the API remembers: a busy key could fill the cache and lock the others out; lower one of them", c.MaxDevices, c.APIRateKey, maxNonces)
	}
	if c.MaxRequests > 100000 || c.MaxEntries > 100000 || c.MaxSessions > 100000 {
		bad("max_requests, max_entries and max_sessions are bounded at 100000 (the state files are rewritten as a whole)")
	}

	// push
	apns := []string{c.APNsKey, c.APNsKeyID, c.APNsTeamID, c.APNsBundleID}
	set := 0
	for _, v := range apns {
		if v != "" {
			set++
		}
	}
	if set != 0 && set != len(apns) {
		bad("APNs needs all of apns_key, apns_key_id, apns_team_id and apns_bundle_id (or none)")
	}
	switch c.APNsEnvironment {
	case "production", "sandbox":
	default:
		bad("apns_environment must be production or sandbox")
	}
	if c.APNsKey != "" {
		if _, err := parseP8(c.APNsKey); err != nil {
			bad("apns_key: %v", err)
		}
	}
	if c.FCMServiceAccount != "" {
		if _, err := parseServiceAccount(c.FCMServiceAccount); err != nil {
			bad("fcm_service_account: %v", err)
		}
	}
	if set == 0 && c.FCMServiceAccount == "" {
		warn("no push provider is configured (APNs or FCM): phones only learn of knocks while the app is open (webhooks can feed other software)")
	}
	if c.PushTitle == "" {
		bad("push_title must not be empty")
	}

	// pages
	for _, col := range []struct{ k, v string }{{"page_color_accent", c.PageAccent}, {"page_color_background", c.PageBackground}, {"page_color_text", c.PageText}} {
		if !validHexColour(col.v) {
			bad("%s must be #rgb or #rrggbb, got %q", col.k, col.v)
		}
	}
	if !validFont(c.PageFont) {
		bad("page_font may contain only letters, digits, spaces and , - _ . ' \"")
	}
	if c.PageLang == "" || len(c.PageLang) > 35 || !validLang(c.PageLang) {
		bad("page_lang must be a language tag such as en or pl, got %q", c.PageLang)
	}
	if c.PageLanding == "" || len(c.PageLanding) > 200 {
		bad("page_line_landing must be 1-200 characters")
	}
	if c.PageRefused == "" || len(c.PageRefused) > 200 {
		bad("page_line_refused must be 1-200 characters")
	}
	if len(c.PageWaiting) == 0 || len(c.PageWaiting) > 12 {
		bad("page_lines_waiting needs 1-12 lines")
	}
	for _, w := range c.PageWaiting {
		if w == "" || len(w) > 200 {
			bad("each waiting line must be 1-200 characters")
			break
		}
	}
	if len(c.PageTitle) > 200 {
		bad("page_title is too long")
	}
	c.logo = nil
	if c.PageLogoFile != "" {
		b, err := os.ReadFile(c.PageLogoFile)
		switch {
		case err != nil:
			bad("page_logo_file: %v", err)
		case len(b) > maxLogoBytes:
			bad("page_logo_file is %d bytes; the limit is %d (it is inlined into every page)", len(b), maxLogoBytes)
		case logoMime(b) == "":
			bad("page_logo_file must be a PNG or SVG image")
		default:
			c.logo = b
		}
	} else if len(c.logoData) > 0 {
		switch {
		case len(c.logoData) > maxLogoBytes:
			bad("page_logo_file is %d bytes; the limit is %d (it is inlined into every page)", len(c.logoData), maxLogoBytes)
		case logoMime(c.logoData) == "":
			bad("page_logo_file must be a PNG or SVG image")
		}
	}
	return errs, warns
}

func validLang(s string) bool {
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return s[0] != '-'
}

func (c *config) socketPath() string {
	if c.Socket != "" {
		return c.Socket
	}
	return c.StateDir + "/admin.sock"
}

// loopbackAddr reports whether a listen address only accepts connections from this machine.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

// environ lists the process environment (replaced in tests).
var environ = os.Environ

// unknownEnv names KNOCKKNOCKIE_* variables that mean nothing: a typo would otherwise be silently ignored.
func unknownEnv(c *config) []string {
	known := map[string]bool{"KNOCKKNOCKIE_CONFIG": true}
	for _, o := range c.options() {
		known[o.env()] = true
		if o.kind == kSecret {
			known[o.env()+"_FILE"] = true
		}
	}
	var out []string
	for _, kv := range environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "KNOCKKNOCKIE_") && !known[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}
