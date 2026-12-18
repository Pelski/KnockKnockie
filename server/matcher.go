package main

import (
	"net/netip"
	"strings"
)

// hostMatches reports whether host (lowercase, no port) matches a pattern: labels compare exactly, a label "*" matches
// one label, a lone "*" matches everything, and a leading "*." matches any number (at least one) of leading labels,
// so *.example.com covers a.example.com and a.b.example.com but not example.com.
func hostMatches(pattern, host string) bool {
	if pattern == "*" {
		return true
	}
	p := strings.Split(pattern, ".")
	h := strings.Split(host, ".")
	if len(p) > 1 && p[0] == "*" {
		rest := p[1:]
		if len(h) <= len(rest) {
			return false
		}
		return labelsMatch(rest, h[len(h)-len(rest):])
	}
	return len(p) == len(h) && labelsMatch(p, h)
}

func labelsMatch(p, h []string) bool {
	for i := range p {
		if p[i] != "*" && p[i] != h[i] {
			return false
		}
	}
	return true
}

func matchesAny(patterns []string, host string) bool {
	for _, p := range patterns {
		if hostMatches(p, host) {
			return true
		}
	}
	return false
}

// inNetworks reports whether the (normalised) address is inside one of the prefixes.
func inNetworks(nets []netip.Prefix, ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}
