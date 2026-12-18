//go:build e2e

package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"testing"
)

// A software authenticator (ES256, user verification always on) for the tests that need a signed-in console: the
// console opens only after a passkey exists, so a test registers one as a browser would.

func cborHead(major byte, n int) []byte {
	if n < 24 {
		return []byte{major<<5 | byte(n)}
	}
	return []byte{major<<5 | 24, byte(n)}
}
func cborInt(i int) []byte {
	if i >= 0 {
		return cborHead(0, i)
	}
	return cborHead(1, -1-i)
}
func cborBytes(b []byte) []byte { return append(cborHead(2, len(b)), b...) }
func cborText(s string) []byte  { return append(cborHead(3, len(s)), s...) }
func cborMap(kv ...[]byte) []byte {
	out := cborHead(5, len(kv)/2)
	for _, x := range kv {
		out = append(out, x...)
	}
	return out
}

type passkey struct {
	key    *ecdsa.PrivateKey
	credID []byte
	count  uint32
}

func newPasskey(t *testing.T) *passkey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 32)
	rand.Read(id)
	return &passkey{key: k, credID: id}
}

func (p *passkey) authData(rpID string, flags byte, attested []byte) []byte {
	sum := sha256.Sum256([]byte(rpID))
	out := append(sum[:], flags)
	out = binary.BigEndian.AppendUint32(out, p.count)
	return append(out, attested...)
}

type creationOptions struct {
	ID        string `json:"id"`
	PublicKey struct {
		Challenge string `json:"challenge"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
	} `json:"publicKey"`
}

// registerPasskey runs the registration the console asks for after an admin key signs in, and returns the new session's
// CSRF token (registering replaces the session).
func (c *consoleClient) registerPasskey(t *testing.T, csrf string) (string, *passkey) {
	t.Helper()
	r := c.write("POST", "/ui/passkey/register/begin", csrf, map[string]string{"name": "e2e"})
	if r.Code != 200 {
		t.Fatalf("passkey begin: %d %s", r.Code, r.Body)
	}
	var opts creationOptions
	json.Unmarshal([]byte(r.Body), &opts)
	ch, err := b64.DecodeString(opts.PublicKey.Challenge)
	if err != nil {
		t.Fatal(err)
	}
	p := newPasskey(t)
	x, y := p.key.X.FillBytes(make([]byte, 32)), p.key.Y.FillBytes(make([]byte, 32))
	cose := cborMap(cborInt(1), cborInt(2), cborInt(3), cborInt(-7), cborInt(-1), cborInt(1), cborInt(-2), cborBytes(x), cborInt(-3), cborBytes(y))
	attested := append(append(make([]byte, 16), 0, byte(len(p.credID))), p.credID...)
	attested = append(attested, cose...)
	ad := p.authData(opts.PublicKey.RP.ID, 0x45, attested) // user present, verified, attested credential data
	att := cborMap(cborText("fmt"), cborText("none"), cborText("attStmt"), cborMap(), cborText("authData"), cborBytes(ad))
	cd, _ := json.Marshal(map[string]string{"type": "webauthn.create", "challenge": b64.EncodeToString(ch), "origin": c.origin})
	fin := c.write("POST", "/ui/passkey/register/finish", csrf, map[string]any{"id": opts.ID, "credential": map[string]any{
		"id": b64.EncodeToString(p.credID), "rawId": b64.EncodeToString(p.credID), "type": "public-key",
		"response": map[string]string{"clientDataJSON": b64.EncodeToString(cd), "attestationObject": b64.EncodeToString(att)}}})
	if fin.Code != 200 {
		t.Fatalf("passkey finish: %d %s", fin.Code, fin.Body)
	}
	var sess struct{ CSRF string }
	json.Unmarshal([]byte(fin.Body), &sess)
	if sess.CSRF == "" {
		t.Fatalf("no session after the passkey: %s", fin.Body)
	}
	return sess.CSRF, p
}
