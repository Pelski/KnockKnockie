package main

import (
	"net/netip"
	"strings"
	"time"
)

// A session can be bound to where the browser knocked from: its network or its address, its country, its browser.
// The owner sets what every session is bound to (session_bind, session_bind_country, session_bind_browser); an
// approval can bind its own session more tightly ("only from this address"). A bound session used from elsewhere is
// refused, and by default ended at once: a session cookie that turns up somewhere else is a stolen one, or the browser
// moved, and the browser can knock again from where it is now.

const (
	bindOff     = "off"
	bindNetwork = "network"
	bindAddress = "address"

	mismatchEnd    = "end"
	mismatchRefuse = "refuse"

	minIdle = 15 * time.Minute // a session sighting reaches the disk only every seenReportGap: the limit must be well above it
)

// bindRank orders the bindings from loose to tight; -1 is not a binding. "" is off (records without one).
func bindRank(b string) int {
	switch b {
	case "", bindOff:
		return 0
	case bindNetwork:
		return 1
	case bindAddress:
		return 2
	}
	return -1
}

// tighter returns the stricter of two bindings, "" for none.
func tighter(a, b string) string {
	if bindRank(b) > bindRank(a) {
		a = b
	}
	if a == bindOff {
		return ""
	}
	return a
}

// parseIdle reads session_idle: "off" (or "0") for no limit, else a duration of at least minIdle.
func parseIdle(s string) (time.Duration, bool) {
	switch strings.TrimSpace(s) {
	case "off", "0", "":
		return 0, true
	}
	d, err := parseDuration(s)
	if err != nil || d < minIdle {
		return 0, false
	}
	return d, true
}

// bindPrefix is the part of an address a binding keeps: the whole IPv4 address or its /24, the /64 of an IPv6
// address (privacy addresses change inside it, so an exact IPv6 address would end sessions every few hours). An
// IPv4-mapped IPv6 address counts as IPv4. ok is false for an unknown or unparsable address: nothing matches it.
func bindPrefix(bind, ip string) (netip.Prefix, bool) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	bits := 64
	if a.Is4() {
		bits = 32
		if bind == bindNetwork {
			bits = 24
		}
	}
	p, err := a.Prefix(bits)
	return p, err == nil
}

// sameBound: is ip inside what bind keeps of anchor.
func sameBound(bind, anchor, ip string) bool {
	pa, ok1 := bindPrefix(bind, anchor)
	pb, ok2 := bindPrefix(bind, ip)
	return ok1 && ok2 && pa == pb
}

// boundTo is how the views name what a session is bound to: the address, or the network in CIDR form.
func boundTo(bind, anchor string) string {
	p, ok := bindPrefix(bind, anchor)
	if !ok {
		return anchor
	}
	if p.Addr().Is4() && p.Bits() == 32 {
		return p.Addr().String()
	}
	return p.String()
}

// sessionGuard is what the settings bind every session to, and what a mismatch does.
type sessionGuard struct {
	Bind     string        // off, network or address
	Country  bool          // the knock's country
	Browser  bool          // the knock's exact User-Agent
	Mismatch string        // end or refuse
	Idle     time.Duration // 0: no idle limit
}

// where a browser is: what a bound session is compared with.
type where struct {
	IP, Country, UA string
}

// mismatch tells why a browser at w may not use a session anchored at anchor with its own binding bind; "" when it
// may. The reasons are what session.ended carries.
func (g sessionGuard) mismatch(bind string, anchor, w where) string {
	if b := tighter(g.Bind, bind); b != "" && !sameBound(b, anchor.IP, w.IP) {
		return "address changed"
	}
	if g.Country && anchor.Country != "" && !strings.EqualFold(anchor.Country, cleanText(w.Country, 8)) {
		return "country changed"
	}
	if g.Browser && anchor.UA != cleanText(w.UA, maxUALen) {
		return "browser changed"
	}
	return ""
}
