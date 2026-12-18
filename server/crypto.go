package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/big"
	"net/netip"
	"strconv"
	"strings"
	"unicode"
)

var b64 = base64.RawURLEncoding

// randBytes returns n bytes from crypto/rand; failing to get entropy is fatal.
func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error())
	}
	return b
}

func randToken() string { return b64.EncodeToString(randBytes(32)) }

func randChallenge() string { return b64.EncodeToString(randBytes(16)) }

func newUUID() string {
	b := randBytes(16)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func sha256hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// parsePublicKey decodes an X9.63 uncompressed P-256 point (base64url, no padding).
func parsePublicKey(s string) (*ecdsa.PublicKey, []byte, error) {
	raw, err := b64.DecodeString(s)
	if err != nil || b64.EncodeToString(raw) != s {
		return nil, nil, fmt.Errorf("public key is not base64url without padding")
	}
	if len(raw) != 65 || raw[0] != 4 {
		return nil, nil, fmt.Errorf("public key is not an uncompressed P-256 point")
	}
	x, y := elliptic.Unmarshal(elliptic.P256(), raw) //nolint:staticcheck // validates that the point is on the curve
	if x == nil {
		return nil, nil, fmt.Errorf("public key is not on the curve")
	}
	return &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, raw, nil
}

// keyIDOf is the first 16 lowercase hex characters of SHA-256 over the 65 public key bytes.
func keyIDOf(raw []byte) string {
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])[:16]
}

// verifySig checks a raw r||s ECDSA/SHA-256 signature (base64url, both halves of s accepted) over msg.
func verifySig(pub *ecdsa.PublicKey, msg, sig string) bool {
	raw, err := b64.DecodeString(sig)
	if err != nil || len(raw) != 64 {
		return false
	}
	h := sha256.Sum256([]byte(msg))
	return ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(raw[:32]), new(big.Int).SetBytes(raw[32:]))
}

func join(parts ...string) string { return strings.Join(parts, "\n") }

// The signed messages of the wire contract (spec section 1). Lines are joined with \n, no trailing newline.

func apiMessage(keyID string, ts int64, nonce, method, pathQuery, bodyHex string) string {
	return join("kk-api-v1", keyID, strconv.FormatInt(ts, 10), nonce, method, pathQuery, bodyHex)
}

func pairMessage(keyID, token string) string { return join("kk-pair-v1", keyID, token) }

// decisionMessage covers what the owner is shown: host, address and code come from the server's own record. An
// approval that binds the session to the visitor's address or network ("address", "network") is signed as v2, with
// the binding as the last line; without one the message is v1, as before.
func decisionMessage(requestID, challenge, decision string, ttl int64, scope, appID, host, ip, code, bind string) string {
	if bind != "" {
		return join("kk-decision-v2", requestID, challenge, decision, strconv.FormatInt(ttl, 10), scope, appID, host, ip, code, bind)
	}
	return join("kk-decision-v1", requestID, challenge, decision, strconv.FormatInt(ttl, 10), scope, appID, host, ip, code)
}

// endGrantMessage names the grant ("*" for the all-applications grant), so the signature ends that one grant.
func endGrantMessage(sessionID, challenge, appID string) string {
	return join("kk-end-grant-v1", sessionID, challenge, appID)
}

// undoMessage takes a refusal back: the request and its own challenge, so it cannot be replayed against another.
func undoMessage(requestID, challenge string) string { return join("kk-undo-v1", requestID, challenge) }

func endMessage(sessionID, challenge string) string { return join("kk-end-v1", sessionID, challenge) }

func endAllMessage(ts int64) string { return join("kk-end-all-v1", strconv.FormatInt(ts, 10)) }

func passMessage(keyID string, ts int64, host string) string {
	return join("kk-pass-v1", keyID, strconv.FormatInt(ts, 10), host)
}

// validHost accepts only lowercase hostname characters.
func validHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	for i := 0; i < len(h); i++ {
		c := h[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.') {
			return false
		}
	}
	return h[0] != '.' && h[0] != '-' && !strings.Contains(h, "..")
}

// normHost lowercases, drops a port and a trailing dot; "" when unusable.
func normHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if i := strings.LastIndexByte(h, ':'); i >= 0 {
		if strings.Contains(h[i+1:], "]") {
			return ""
		}
		h = h[:i]
	}
	h = strings.TrimSuffix(h, ".")
	if !validHost(h) {
		return ""
	}
	return h
}

// normIP returns the canonical address, or "unknown".
func normIP(s string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil || a.Zone() != "" {
		return "unknown" // a zone ("fe80::1%eth0") is free text from the sender
	}
	return a.Unmap().String()
}

// limitKey groups IPv6 addresses by /64 so a client cannot dodge limits by rotating inside its prefix.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return "unknown"
	}
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// truncRunes cuts s to n runes and replaces invalid UTF-8.
func truncRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= n {
		return s
	}
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// cleanText is truncRunes with control characters replaced by spaces: what a visitor's browser sent ends up on the
// owner's screen and in notifications.
func cleanText(s string, n int) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, truncRunes(s, n))
}

// Pairing tokens are 128 bits in Crockford base32: 26 characters, typed in groups of four.

const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func newPairToken() string {
	b := randBytes(16)
	n := new(big.Int).SetBytes(b)
	out := make([]byte, 26)
	mask := big.NewInt(31)
	for i := 25; i >= 0; i-- {
		out[i] = crockford[new(big.Int).And(n, mask).Int64()]
		n.Rsh(n, 5)
	}
	return string(out)
}

// normPairToken uppercases, drops separators and maps the look-alikes (O→0, I/L→1); "" when it cannot be a token.
func normPairToken(s string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(s) {
		switch {
		case c == '-' || c == ' ':
			continue
		case c == 'O':
			c = '0'
		case c == 'I' || c == 'L':
			c = '1'
		}
		if c > 127 || !strings.ContainsRune(crockford, c) {
			return ""
		}
		b.WriteRune(c)
	}
	if b.Len() != 26 || b.String()[0] > '7' {
		return ""
	}
	return b.String()
}

// groupToken formats a token for typing: groups of four joined by hyphens.
func groupToken(t string) string {
	var parts []string
	for len(t) > 4 {
		parts = append(parts, t[:4])
		t = t[4:]
	}
	if t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, "-")
}
