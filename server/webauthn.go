package main

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"unicode/utf8"
)

// WebAuthn, the part that needs no state: a minimal CBOR reader, COSE public keys, and the checks of a registration
// (attestation object, "none" attestation) and an assertion (signature over authenticatorData || SHA-256(clientDataJSON)).
// Standard library only. Every input here comes from a browser and is hostile until verified.

// ---- CBOR ----

// The decoder reads what an attestation object and a COSE key hold: unsigned and negative integers, byte and text strings,
// arrays and maps, and the simple values true, false and null. Everything else (tags, floats, indefinite lengths,
// other simple values) is refused. It is bounded: input size, nesting, items per container and items in all.
const (
	cborMaxInput = 64 << 10
	cborMaxDepth = 6
	cborMaxItems = 128 // in one array or map
	cborMaxNodes = 1024
)

var errCBOR = errors.New("malformed CBOR")

type cborDec struct {
	b     []byte
	pos   int
	nodes int
}

// cborDecode reads one item that fills the whole input.
func cborDecode(b []byte) (any, error) {
	v, n, err := cborDecodePrefix(b)
	if err != nil {
		return nil, err
	}
	if n != len(b) {
		return nil, fmt.Errorf("%w: trailing data", errCBOR)
	}
	return v, nil
}

// cborDecodePrefix reads the first item and says how many bytes it took. Integers are int64, strings are string,
// byte strings []byte, arrays []any, maps map[any]any (keys: int64 or string, no duplicates).
func cborDecodePrefix(b []byte) (any, int, error) {
	if len(b) > cborMaxInput {
		return nil, 0, fmt.Errorf("%w: too long", errCBOR)
	}
	d := &cborDec{b: b}
	v, err := d.item(0)
	if err != nil {
		return nil, 0, err
	}
	return v, d.pos, nil
}

func (d *cborDec) take(n uint64) ([]byte, error) {
	if n > uint64(len(d.b)-d.pos) {
		return nil, fmt.Errorf("%w: truncated", errCBOR)
	}
	out := d.b[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return out, nil
}

// head reads the initial byte and its argument.
func (d *cborDec) head() (major byte, arg uint64, err error) {
	hb, err := d.take(1)
	if err != nil {
		return 0, 0, err
	}
	major, info := hb[0]>>5, hb[0]&0x1f
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info == 24:
		x, err := d.take(1)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(x[0]), nil
	case info == 25:
		x, err := d.take(2)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(binary.BigEndian.Uint16(x)), nil
	case info == 26:
		x, err := d.take(4)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(binary.BigEndian.Uint32(x)), nil
	case info == 27:
		x, err := d.take(8)
		if err != nil {
			return 0, 0, err
		}
		return major, binary.BigEndian.Uint64(x), nil
	}
	return 0, 0, fmt.Errorf("%w: indefinite length or reserved value", errCBOR) // 28-30 reserved, 31 indefinite
}

func (d *cborDec) item(depth int) (any, error) {
	if depth > cborMaxDepth {
		return nil, fmt.Errorf("%w: nested too deeply", errCBOR)
	}
	if d.nodes++; d.nodes > cborMaxNodes {
		return nil, fmt.Errorf("%w: too many items", errCBOR)
	}
	major, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > 1<<63-1 {
			return nil, fmt.Errorf("%w: integer out of range", errCBOR)
		}
		return int64(arg), nil
	case 1:
		if arg > 1<<63-1 {
			return nil, fmt.Errorf("%w: integer out of range", errCBOR)
		}
		return -1 - int64(arg), nil
	case 2:
		x, err := d.take(arg)
		if err != nil {
			return nil, err
		}
		return append([]byte{}, x...), nil
	case 3:
		x, err := d.take(arg)
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(x) {
			return nil, fmt.Errorf("%w: text is not UTF-8", errCBOR)
		}
		return string(x), nil
	case 4:
		if arg > cborMaxItems || arg > uint64(len(d.b)-d.pos) { // every item takes a byte at least
			return nil, fmt.Errorf("%w: array too long", errCBOR)
		}
		out := make([]any, 0, int(arg))
		for i := uint64(0); i < arg; i++ {
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		if arg > cborMaxItems || arg*2 > uint64(len(d.b)-d.pos) {
			return nil, fmt.Errorf("%w: map too long", errCBOR)
		}
		out := make(map[any]any, int(arg))
		for i := uint64(0); i < arg; i++ {
			k, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, fmt.Errorf("%w: map key is neither an integer nor text", errCBOR)
			}
			if _, dup := out[k]; dup {
				return nil, fmt.Errorf("%w: duplicate map key", errCBOR)
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	case 7:
		switch arg {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22:
			return nil, nil
		}
	}
	return nil, fmt.Errorf("%w: unsupported type", errCBOR)
}

// ---- COSE public keys ----

// The algorithms the console offers and accepts: COSE identifiers.
const (
	algES256 = -7
	algEdDSA = -8
	algRS256 = -257
)

// coseKey is a parsed credential public key.
type coseKey struct {
	alg int
	pub crypto.PublicKey // *ecdsa.PublicKey, ed25519.PublicKey or *rsa.PublicKey
}

func cborInt(m map[any]any, k int64) (int64, bool) {
	v, ok := m[k].(int64)
	return v, ok
}

func cborBytes(m map[any]any, k int64) ([]byte, bool) {
	v, ok := m[k].([]byte)
	return v, ok
}

// parseCOSEKey reads a COSE_Key (RFC 9052) of one of the three supported kinds and checks it is a usable public key.
func parseCOSEKey(raw []byte) (*coseKey, error) {
	v, err := cborDecode(raw)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, errors.New("COSE key is not a map")
	}
	kty, _ := cborInt(m, 1)
	alg, hasAlg := cborInt(m, 3)
	if !hasAlg {
		return nil, errors.New("COSE key has no algorithm")
	}
	switch {
	case alg == algES256 && kty == 2:
		if crv, _ := cborInt(m, -1); crv != 1 {
			return nil, errors.New("COSE key: ES256 needs curve P-256")
		}
		x, okx := cborBytes(m, -2)
		y, oky := cborBytes(m, -3)
		if !okx || !oky || len(x) != 32 || len(y) != 32 {
			return nil, errors.New("COSE key: bad P-256 point")
		}
		point := append(append([]byte{4}, x...), y...)
		if _, err := ecdh.P256().NewPublicKey(point); err != nil { // refuses a point that is not on the curve
			return nil, errors.New("COSE key: the point is not on the curve")
		}
		return &coseKey{alg: int(alg), pub: &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}}, nil
	case alg == algEdDSA && kty == 1:
		if crv, _ := cborInt(m, -1); crv != 6 {
			return nil, errors.New("COSE key: EdDSA needs curve Ed25519")
		}
		x, ok := cborBytes(m, -2)
		if !ok || len(x) != ed25519.PublicKeySize {
			return nil, errors.New("COSE key: bad Ed25519 key")
		}
		return &coseKey{alg: int(alg), pub: ed25519.PublicKey(append([]byte{}, x...))}, nil
	case alg == algRS256 && kty == 3:
		n, okn := cborBytes(m, -1)
		e, oke := cborBytes(m, -2)
		if !okn || !oke || len(n) == 0 || n[0] == 0 || len(e) == 0 || len(e) > 4 {
			return nil, errors.New("COSE key: bad RSA key")
		}
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if bits := pub.N.BitLen(); bits < 2048 || bits > 4096 || pub.E < 3 || pub.E%2 == 0 {
			return nil, errors.New("COSE key: RSA modulus must be 2048 to 4096 bits with an odd exponent")
		}
		return &coseKey{alg: int(alg), pub: pub}, nil
	}
	return nil, fmt.Errorf("COSE key: algorithm %d is not supported", alg)
}

// verify checks sig over data with the key's algorithm.
func (k *coseKey) verify(data, sig []byte) bool {
	switch k.alg {
	case algES256:
		sum := sha256.Sum256(data)
		return ecdsa.VerifyASN1(k.pub.(*ecdsa.PublicKey), sum[:], sig)
	case algEdDSA:
		return ed25519.Verify(k.pub.(ed25519.PublicKey), data, sig)
	case algRS256:
		sum := sha256.Sum256(data)
		return rsa.VerifyPKCS1v15(k.pub.(*rsa.PublicKey), crypto.SHA256, sum[:], sig) == nil
	}
	return false
}

// ---- authenticator data and client data ----

const (
	flagUP = 0x01 // user present
	flagUV = 0x04 // user verified
	flagAT = 0x40 // attested credential data follows
	flagED = 0x80 // extensions follow
)

// authData is authenticatorData (WebAuthn 6.1).
type authData struct {
	rpIDHash  [32]byte
	flags     byte
	signCount uint32
	// the attested credential data, when flagAT is set
	credID  []byte
	coseRaw []byte
}

// parseAuthData reads authenticatorData. wantAttested says whether a registration (attested credential data required)
// or an assertion (none allowed) is being read. Nothing may follow what the flags announce.
func parseAuthData(b []byte, wantAttested bool) (*authData, error) {
	if len(b) < 37 {
		return nil, errors.New("authenticator data is too short")
	}
	a := &authData{flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	copy(a.rpIDHash[:], b[:32])
	rest := b[37:]
	if (a.flags&flagAT != 0) != wantAttested {
		return nil, errors.New("attested credential data is missing or unexpected")
	}
	if a.flags&flagAT != 0 {
		if len(rest) < 18 {
			return nil, errors.New("attested credential data is too short")
		}
		idLen := int(binary.BigEndian.Uint16(rest[16:18]))
		if idLen == 0 || idLen > 1023 || len(rest) < 18+idLen {
			return nil, errors.New("bad credential id length")
		}
		a.credID = append([]byte{}, rest[18:18+idLen]...)
		rest = rest[18+idLen:]
		_, n, err := cborDecodePrefix(rest)
		if err != nil {
			return nil, err
		}
		a.coseRaw = append([]byte{}, rest[:n]...)
		rest = rest[n:]
	}
	if a.flags&flagED != 0 {
		v, n, err := cborDecodePrefix(rest)
		if err != nil {
			return nil, err
		}
		if _, ok := v.(map[any]any); !ok {
			return nil, errors.New("extensions are not a map")
		}
		rest = rest[n:]
	}
	if len(rest) != 0 {
		return nil, errors.New("authenticator data has trailing bytes")
	}
	return a, nil
}

// parseAttestationObject reads the CBOR attestation object and returns its authenticator data. The attestation
// statement is not evaluated: the console asks for "none" and a passkey proves itself by signing in, not by its maker.
func parseAttestationObject(b []byte) (*authData, error) {
	v, err := cborDecode(b)
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, errors.New("attestation object is not a map")
	}
	if _, ok := m["fmt"].(string); !ok {
		return nil, errors.New("attestation object has no format")
	}
	if _, ok := m["attStmt"].(map[any]any); !ok {
		return nil, errors.New("attestation object has no statement")
	}
	raw, ok := m["authData"].([]byte)
	if !ok {
		return nil, errors.New("attestation object has no authenticator data")
	}
	return parseAuthData(raw, true)
}

// clientData is what the browser signs in: the ceremony type, the challenge and the origin it ran on.
type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin *bool  `json:"crossOrigin"`
	TopOrigin   string `json:"topOrigin"`
}

// checkClientData parses clientDataJSON and checks the ceremony type, the challenge (constant time) and the origin
// (exact match against the allowed ones). A cross-origin ceremony (an iframe) is refused.
func checkClientData(raw []byte, typ string, challenge []byte, origins ...string) error {
	if len(raw) == 0 || len(raw) > 4096 {
		return errors.New("client data has a bad size")
	}
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return errors.New("client data is not JSON")
	}
	if cd.Type != typ {
		return errors.New("wrong ceremony type")
	}
	want := b64.EncodeToString(challenge)
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(want)) != 1 {
		return errors.New("wrong challenge")
	}
	ok := false
	for _, o := range origins {
		ok = ok || o != "" && cd.Origin == o
	}
	if !ok {
		return errors.New("wrong origin")
	}
	if cd.CrossOrigin != nil && *cd.CrossOrigin || cd.TopOrigin != "" {
		return errors.New("cross-origin ceremony")
	}
	return nil
}

// registration is what a verified credential creation yields.
type registration struct {
	credID []byte
	cose   []byte
	key    *coseKey
	signs  uint32
}

// verifyRegistration checks a credential creation answer: client data, attestation object, the relying party hash, user
// presence and verification, and a usable public key. credID is the id the browser reported (rawId).
func verifyRegistration(clientDataJSON, attestationObject, credID, challenge []byte, rpID string, origins ...string) (*registration, error) {
	if err := checkClientData(clientDataJSON, "webauthn.create", challenge, origins...); err != nil {
		return nil, err
	}
	ad, err := parseAttestationObject(attestationObject)
	if err != nil {
		return nil, err
	}
	if want := sha256.Sum256([]byte(rpID)); ad.rpIDHash != want {
		return nil, errors.New("wrong relying party")
	}
	if ad.flags&flagUP == 0 || ad.flags&flagUV == 0 {
		return nil, errors.New("the passkey was not verified by the user")
	}
	if !bytes.Equal(ad.credID, credID) {
		return nil, errors.New("credential id mismatch")
	}
	key, err := parseCOSEKey(ad.coseRaw)
	if err != nil {
		return nil, err
	}
	return &registration{credID: ad.credID, cose: ad.coseRaw, key: key, signs: ad.signCount}, nil
}

// verifyAssertion checks a sign-in answer made with key: client data, relying party hash, user presence and
// verification, and the signature over authenticatorData || SHA-256(clientDataJSON). It returns the signature counter.
func verifyAssertion(key *coseKey, clientDataJSON, authenticatorData, signature, challenge []byte, rpID string, origins ...string) (uint32, error) {
	if err := checkClientData(clientDataJSON, "webauthn.get", challenge, origins...); err != nil {
		return 0, err
	}
	ad, err := parseAuthData(authenticatorData, false)
	if err != nil {
		return 0, err
	}
	if want := sha256.Sum256([]byte(rpID)); ad.rpIDHash != want {
		return 0, errors.New("wrong relying party")
	}
	if ad.flags&flagUP == 0 || ad.flags&flagUV == 0 {
		return 0, errors.New("the passkey was not verified by the user")
	}
	sum := sha256.Sum256(clientDataJSON)
	signed := append(append([]byte{}, authenticatorData...), sum[:]...)
	if !key.verify(signed, signature) {
		return 0, errors.New("bad signature")
	}
	return ad.signCount, nil
}
