package main

import (
	"encoding/hex"
	"strings"
	"unicode/utf8"
)

const maxPathBytes = 2048

// isPlain: written as it is in the normal form (unreserved characters and the sub-delimiters a pattern may hold).
func isPlain(b byte) bool {
	return isUnreserved(b) || strings.IndexByte("!$&'()+,=:@", b) >= 0
}

// upperEscapes writes the hex digits of every escape in upper case, the only difference allowed between a raw path and
// its normal form.
func upperEscapes(raw string) string {
	if !strings.Contains(raw, "%") {
		return raw
	}
	b := []byte(raw)
	for i := 0; i+2 < len(b); i++ {
		if b[i] == '%' {
			if _, ok := unhex(b[i+1]); ok {
				if _, ok2 := unhex(b[i+2]); ok2 {
					b[i+1], b[i+2] = upperHex(b[i+1]), upperHex(b[i+2])
					i += 2
				}
			}
		}
	}
	return string(b)
}

func upperHex(c byte) byte {
	if c >= 'a' && c <= 'f' {
		return c - 'a' + 'A'
	}
	return c
}

func isUnreserved(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '.' || b == '_' || b == '~'
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// normalizePath returns the normal form of a raw request path (without query or fragment) and whether the raw path is
// ambiguous: one that different parties along the way could read as different paths.
//
// The normal form decodes escapes of unreserved characters and of the sub-delimiters ! $ & ' ( ) + , = : @, writes every
// other byte (non-ASCII, space, *, ", <, >, {, } ...) as %XX in upper case, removes dot segments and collapses empty
// segments. THE RULE: a path is unambiguous only when its raw form already is its normal form (the case of the hex digits
// of an escape aside). So a path with a "." or ".." segment, an empty interior segment, an escape that could have been
// written plainly (%64ocs, %2B), a raw byte that should be an escape (/café, a space, {) never matches a rule through its
// path and never belongs to an app narrower than its host: whoever routes it by its raw prefix, by its cleaned form or
// by case would send it somewhere the gate did not look. Besides, a path is ambiguous when it
//   - does not start with "/", is longer than 2048 bytes or is not valid UTF-8;
//   - holds a control character, a backslash or a semicolon (path parameters are read differently by different servers);
//   - holds an invalid percent escape, or one that decodes to "/", "\", NUL or a control character;
//   - holds a "#" or "?" (a fragment or query that a proxy passed on: servers differ in what they cut off);
//   - holds "%25" followed by two hex digits (a double-encoded character: a second decoder would see "%2e", "%2f", ...);
//   - decodes (all escapes) to bytes that are not valid UTF-8, which includes overlong forms such as %C0%AE.
//
// An ambiguous path is never matched by an allow rule through a path and never belongs to an app narrower than its host
// (policy.go); a rule without a path part still decides, because it covers every path.
func normalizePath(raw string) (norm string, ambiguous bool) {
	if raw == "" {
		return "/", false
	}
	norm, ambiguous = normalizeOnce(raw)
	if !ambiguous && !decodedIsUTF8(raw) {
		ambiguous = true
	}
	if !ambiguous && upperEscapes(raw) != norm {
		ambiguous = true // the raw path is not already in normal form: a router that does not clean it reads it differently
	}
	if !ambiguous {
		if again, amb2 := normalizeOnce(norm); amb2 || again != norm {
			ambiguous = true
		}
	}
	return norm, ambiguous
}

// decodedIsUTF8: the path with every escape decoded is valid UTF-8 (no overlong or lone continuation bytes).
func decodedIsUTF8(raw string) bool {
	if !strings.Contains(raw, "%") {
		return true
	}
	b := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] == '%' && i+2 < len(raw) {
			hi, ok1 := unhex(raw[i+1])
			lo, ok2 := unhex(raw[i+2])
			if ok1 && ok2 {
				b = append(b, hi<<4|lo)
				i += 2
				continue
			}
		}
		b = append(b, raw[i])
	}
	return utf8.Valid(b)
}

func normalizeOnce(raw string) (string, bool) {
	if raw == "" {
		return "/", false
	}
	ambiguous := false
	if raw[0] != '/' || len(raw) > maxPathBytes || !utf8.ValidString(raw) {
		return "/", true
	}
	if strings.HasPrefix(raw, "//") {
		ambiguous = true
	}
	var segs []string
	flushes := 0
	var rfc []string // the segments as an RFC 3986 reader keeps them while resolving dots: empty ones included
	var cur strings.Builder
	curEncoded := false // the current segment holds a percent escape
	trailing := false
	flush := func() {
		s := cur.String()
		flushes++
		switch {
		case s == "":
			if flushes > 1 {
				rfc = append(rfc, "")
			}
			cur.Reset()
			curEncoded = false
			return
		case s == "." || s == "..":
			if curEncoded {
				ambiguous = true // an encoded dot segment: resolved by some servers and kept by others
			}
			if s == ".." && len(rfc) > 0 {
				if rfc[len(rfc)-1] == "" {
					ambiguous = true // "/a//../b": an empty segment is a segment for some parsers and nothing for others
				}
				rfc = rfc[:len(rfc)-1]
			}
			if s == ".." && len(segs) > 0 {
				segs = segs[:len(segs)-1]
			}
		default:
			segs = append(segs, s)
			rfc = append(rfc, s)
		}
		cur.Reset()
		curEncoded = false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		switch {
		case c < 0x20 || c == 0x7f || c == '\\' || c == ';' || c == '#' || c == '?':
			ambiguous = true
			cur.WriteByte('_')
		case c == '/':
			flush()
			trailing = true
			continue
		case c == '%':
			if i+2 >= len(raw) { // fewer than two characters follow
				ambiguous = true
				cur.WriteByte('%')
				break
			}
			hi, ok1 := unhex(raw[i+1])
			lo, ok2 := unhex(raw[i+2])
			if !ok1 || !ok2 {
				ambiguous = true
				cur.WriteByte('%')
				break
			}
			b := hi<<4 | lo
			if b == '%' && i+4 < len(raw) {
				if _, d1 := unhex(raw[i+3]); d1 {
					if _, d2 := unhex(raw[i+4]); d2 {
						ambiguous = true // %25XX: double encoding
					}
				}
			}
			curEncoded = true
			switch {
			case b == '/' || b == '\\' || b == 0 || b < 0x20 || b == 0x7f || b == ';':
				ambiguous = true
				cur.WriteString("%" + strings.ToUpper(raw[i+1:i+3]))
			case isPlain(b):
				cur.WriteByte(b)
			default:
				cur.WriteString("%" + strings.ToUpper(raw[i+1:i+3]))
			}
			i += 2
		case isPlain(c):
			cur.WriteByte(c)
		default: // anything else is written as an escape in the normal form (non-ASCII, space, *, ", <, >, {, } ...)
			cur.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{c})))
		}
		trailing = false
	}
	// the last segment: a path ending in "/", "/." or "/.." is a directory
	last := cur.String()
	flush()
	if last == "." || last == ".." {
		trailing = true
	}
	out := "/" + strings.Join(segs, "/")
	if trailing && len(segs) > 0 {
		out += "/"
	}
	return out, ambiguous
}

// pathHasPrefix reports whether norm is the pattern path or lies below it, on a segment boundary. A pattern path of ""
// (or "/") covers every path.
func pathHasPrefix(norm, prefix string) bool {
	if prefix == "" || prefix == "/" {
		return true
	}
	return norm == prefix || strings.HasPrefix(norm, prefix+"/")
}

// pathHasPrefixFold is pathHasPrefix with letter case ignored: a request that matches a path pattern only this way is
// for a router that does not care about case (Caddy's path matchers, IIS, macOS) and for a gate that does.
func pathHasPrefixFold(norm, prefix string) bool {
	if prefix == "" || prefix == "/" {
		return true
	}
	if len(norm) < len(prefix) || !strings.EqualFold(norm[:len(prefix)], prefix) {
		return false
	}
	return len(norm) == len(prefix) || norm[len(prefix)] == '/'
}
