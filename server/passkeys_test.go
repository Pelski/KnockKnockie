package main

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ---- CBOR encoding for the tests ----

func cbHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 1<<8:
		return []byte{major<<5 | 24, byte(n)}
	case n < 1<<16:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	case n < 1<<32:
		return binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n))
	}
	return binary.BigEndian.AppendUint64([]byte{major<<5 | 27}, n)
}

func cbInt(i int64) []byte {
	if i >= 0 {
		return cbHead(0, uint64(i))
	}
	return cbHead(1, uint64(-1-i))
}
func cbBytes(b []byte) []byte { return append(cbHead(2, uint64(len(b))), b...) }
func cbText(s string) []byte  { return append(cbHead(3, uint64(len(s))), s...) }
func cbMap(kv ...[]byte) []byte {
	out := cbHead(5, uint64(len(kv)/2))
	for _, x := range kv {
		out = append(out, x...)
	}
	return out
}
func cbArray(items ...[]byte) []byte {
	out := cbHead(4, uint64(len(items)))
	for _, x := range items {
		out = append(out, x...)
	}
	return out
}

// ---- a software authenticator ----

type softKey struct {
	t          testing.TB
	alg        int
	priv       crypto.Signer
	credID     []byte
	userHandle []byte
	count      uint32
}

func newSoftKey(t testing.TB, alg int) *softKey {
	t.Helper()
	k := &softKey{t: t, alg: alg, credID: randBytes(32)}
	var err error
	switch alg {
	case algES256:
		k.priv, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	case algEdDSA:
		_, k.priv, err = ed25519.GenerateKey(rand.Reader)
	case algRS256:
		k.priv, err = rsa.GenerateKey(rand.Reader, 2048)
	}
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func (k *softKey) cose() []byte {
	switch pub := k.priv.Public().(type) {
	case *ecdsa.PublicKey:
		return cbMap(cbInt(1), cbInt(2), cbInt(3), cbInt(algES256), cbInt(-1), cbInt(1),
			cbInt(-2), cbBytes(pub.X.FillBytes(make([]byte, 32))), cbInt(-3), cbBytes(pub.Y.FillBytes(make([]byte, 32))))
	case ed25519.PublicKey:
		return cbMap(cbInt(1), cbInt(1), cbInt(3), cbInt(algEdDSA), cbInt(-1), cbInt(6), cbInt(-2), cbBytes(pub))
	case *rsa.PublicKey:
		return cbMap(cbInt(1), cbInt(3), cbInt(3), cbInt(algRS256), cbInt(-1), cbBytes(pub.N.Bytes()), cbInt(-2), cbBytes([]byte{1, 0, 1}))
	}
	panic("key")
}

// record is the stored form, for tests that need a passkey without running the ceremony.
func (k *softKey) record(name, rpID string, now time.Time) *passkey {
	key, err := parseCOSEKey(k.cose())
	if err != nil {
		k.t.Fatal(err)
	}
	return &passkey{ID: passkeyIDOf(k.credID), CredentialID: b64.EncodeToString(k.credID), UserHandle: b64.EncodeToString([]byte("u")), Name: name,
		PublicKey: b64.EncodeToString(k.cose()), Alg: k.alg, RPID: rpID, CreatedAt: now, key: key}
}

func (k *softKey) sign(data []byte) []byte {
	var sig []byte
	var err error
	switch k.alg {
	case algEdDSA:
		sig, err = k.priv.Sign(rand.Reader, data, crypto.Hash(0))
	default:
		sum := sha256.Sum256(data)
		sig, err = k.priv.Sign(rand.Reader, sum[:], crypto.SHA256)
	}
	if err != nil {
		k.t.Fatal(err)
	}
	return sig
}

// tweak is what a test changes about an honest ceremony.
type tweak struct {
	origin      string // the origin the browser reports (default: the right one)
	rpID        string // the relying party the authenticator signs for
	typ         string
	challenge   []byte
	flags       *byte
	count       *uint32
	crossOrigin bool
	wrongKey    *softKey // sign with another key
	attestation []byte   // replace the attestation object
	credID      []byte   // report another credential id
}

func flags(f byte) *byte { return &f }

func authenticatorData(rpID string, fl byte, count uint32, attested []byte) []byte {
	sum := sha256.Sum256([]byte(rpID))
	out := append(sum[:], fl)
	out = binary.BigEndian.AppendUint32(out, count)
	return append(out, attested...)
}

func decodeOptions(t testing.TB, rec *httptest.ResponseRecorder) (string, map[string]any, []byte) {
	t.Helper()
	if rec.Code != 200 {
		t.Fatalf("options: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID        string
		PublicKey map[string]any
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	ch, err := b64.DecodeString(out.PublicKey["challenge"].(string))
	if err != nil || len(ch) != 32 {
		t.Fatalf("challenge %q", out.PublicKey["challenge"])
	}
	return out.ID, out.PublicKey, ch
}

func clientDataJSON(typ string, challenge []byte, origin string, cross bool) []byte {
	m := map[string]any{"type": typ, "challenge": b64.EncodeToString(challenge), "origin": origin}
	if cross {
		m["crossOrigin"] = true
	}
	b, _ := json.Marshal(m)
	return b
}

// create answers navigator.credentials.create for the options the server sent.
func (k *softKey) create(opts map[string]any, origin string, tw tweak) map[string]any {
	ch, _ := b64.DecodeString(opts["challenge"].(string))
	rpID := opts["rp"].(map[string]any)["id"].(string)
	if tw.challenge != nil {
		ch = tw.challenge
	}
	if tw.origin != "" {
		origin = tw.origin
	}
	if tw.rpID != "" {
		rpID = tw.rpID
	}
	typ := "webauthn.create"
	if tw.typ != "" {
		typ = tw.typ
	}
	fl := byte(flagUP | flagUV | flagAT)
	if tw.flags != nil {
		fl = *tw.flags | flagAT
	}
	attested := append(make([]byte, 16), 0, byte(len(k.credID)))
	attested = append(append(attested, k.credID...), k.cose()...)
	ad := authenticatorData(rpID, fl, k.count, attested)
	att := cbMap(cbText("fmt"), cbText("none"), cbText("attStmt"), cbMap(), cbText("authData"), cbBytes(ad))
	if tw.attestation != nil {
		att = tw.attestation
	}
	id := k.credID
	if tw.credID != nil {
		id = tw.credID
	}
	return map[string]any{"id": b64.EncodeToString(id), "rawId": b64.EncodeToString(id), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64.EncodeToString(clientDataJSON(typ, ch, origin, tw.crossOrigin)), "attestationObject": b64.EncodeToString(att)}}
}

// get answers navigator.credentials.get; the authenticator counts up unless the test says otherwise.
func (k *softKey) get(opts map[string]any, origin string, tw tweak) map[string]any {
	ch, _ := b64.DecodeString(opts["challenge"].(string))
	rpID := opts["rpId"].(string)
	if tw.challenge != nil {
		ch = tw.challenge
	}
	if tw.origin != "" {
		origin = tw.origin
	}
	if tw.rpID != "" {
		rpID = tw.rpID
	}
	typ := "webauthn.get"
	if tw.typ != "" {
		typ = tw.typ
	}
	fl := byte(flagUP | flagUV)
	if tw.flags != nil {
		fl = *tw.flags
	}
	k.count++
	count := k.count
	if tw.count != nil {
		count = *tw.count
	}
	ad := authenticatorData(rpID, fl, count, nil)
	cd := clientDataJSON(typ, ch, origin, tw.crossOrigin)
	sum := sha256.Sum256(cd)
	signer := k
	if tw.wrongKey != nil {
		signer = tw.wrongKey
	}
	sig := signer.sign(append(append([]byte{}, ad...), sum[:]...))
	return map[string]any{"id": b64.EncodeToString(k.credID), "rawId": b64.EncodeToString(k.credID), "type": "public-key", "response": map[string]any{
		"clientDataJSON": b64.EncodeToString(cd), "authenticatorData": b64.EncodeToString(ad), "signature": b64.EncodeToString(sig)}}
}

// ---- driving the console ----

const consoleOrigin = "https://console.example.com"

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func csrfOf(t testing.TB, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct{ CSRF string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.CSRF == "" {
		t.Fatalf("no csrf in %d %s", rec.Code, rec.Body.String())
	}
	return out.CSRF
}

// pkSession is a signed-in browser of a test.
type pkSession struct {
	cookie *http.Cookie
	csrf   string
}

func (s pkSession) o(extra ...func(*uiOpts)) uiOpts {
	o := uiOpts{https: true, cookie: s.cookie, csrf: s.csrf}
	for _, f := range extra {
		f(&o)
	}
	return o
}

func withBody(b any) func(*uiOpts) { return func(o *uiOpts) { o.body = b } }

func (e *env) sessionFrom(rec *httptest.ResponseRecorder) pkSession {
	e.t.Helper()
	if rec.Code != 200 {
		e.t.Fatalf("sign-in: %d %s", rec.Code, rec.Body.String())
	}
	c := cookieNamed(rec, "__Host-kk_ui")
	if c == nil {
		e.t.Fatal("no session cookie")
	}
	return pkSession{c, csrfOf(e.t, rec)}
}

// keySignIn signs in with an admin key: the session that has to register a passkey.
func (e *env) keySignIn(token string) pkSession {
	e.t.Helper()
	return e.sessionFrom(e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": token}}))
}

// addPasskey runs a whole registration for the session and returns the answer of its second call.
func (e *env) addPasskey(s pkSession, k *softKey, name string, tw tweak) *httptest.ResponseRecorder {
	e.t.Helper()
	id, opts, _ := decodeOptions(e.t, e.uiDo("POST", "/ui/passkey/register/begin", s.o(withBody(map[string]any{"name": name}))))
	return e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(map[string]any{"id": id, "credential": k.create(opts, consoleOrigin, tw)})))
}

// signIn runs a whole passkey sign-in.
func (e *env) signIn(k *softKey, tw tweak) *httptest.ResponseRecorder {
	e.t.Helper()
	id, opts, _ := decodeOptions(e.t, e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true}))
	return e.uiDo("POST", "/ui/passkey/login/finish", uiOpts{https: true, body: map[string]any{"id": id, "credential": k.get(opts, consoleOrigin, tw)}})
}

func (e *env) reauth(s pkSession, k *softKey, tw tweak) *httptest.ResponseRecorder {
	e.t.Helper()
	id, opts, _ := decodeOptions(e.t, e.uiDo("POST", "/ui/passkey/reauth/begin", s.o()))
	return e.uiDo("POST", "/ui/passkey/reauth/finish", s.o(withBody(map[string]any{"id": id, "credential": k.get(opts, consoleOrigin, tw)})))
}

func (e *env) stateCode(s pkSession) int {
	return e.uiDo("GET", "/api/v1/state", uiOpts{https: true, cookie: s.cookie}).Code
}

func errorCode(rec *httptest.ResponseRecorder) string {
	var out struct{ Error string }
	json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Error
}

// resetLimits forgets the failed sign-ins so a table of bad ceremonies is not stopped by the rate limit.
func (e *env) restoreLimits() {
	e.rt.ui.signins = newWindowLimiter(e.clk.Now, e.cfg.PairAttempts, e.cfg.PairWindow, maxLimiterKey)
	e.rt.ui.begins = newWindowLimiter(e.clk.Now, 60, time.Minute, maxLimiterKey)
}

func (e *env) resetLimits() {
	e.rt.ui.signins = newWindowLimiter(e.clk.Now, 1000, time.Minute, 100)
	e.rt.ui.begins = newWindowLimiter(e.clk.Now, 1000, time.Minute, 100)
}

// consolePasskeyEnv has an admin key and one registered passkey (a signed-in session and its authenticator).
func consolePasskeyEnv(t *testing.T, alg int) (*env, pkSession, *softKey, string) {
	e := firstRunEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	s := e.keySignIn(admin)
	k := newSoftKey(t, alg)
	rec := e.addPasskey(s, k, "Laptop", tweak{})
	if rec.Code != 200 {
		t.Fatalf("first passkey: %d %s", rec.Code, rec.Body.String())
	}
	return e, e.sessionFrom(rec), k, admin
}

// ---- CBOR ----

func TestCBORDecodesWhatAttestationsHold(t *testing.T) {
	v, err := cborDecode(cbMap(cbInt(1), cbInt(2), cbInt(-1), cbBytes([]byte{1, 2}), cbText("fmt"), cbText("none"), cbText("list"), cbArray(cbInt(300), cbInt(-70000), []byte{0xf5}, []byte{0xf4}, []byte{0xf6})))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[any]any)
	if m[int64(1)] != int64(2) || !bytes.Equal(m[int64(-1)].([]byte), []byte{1, 2}) || m["fmt"] != "none" {
		t.Errorf("%v", m)
	}
	l := m["list"].([]any)
	if l[0] != int64(300) || l[1] != int64(-70000) || l[2] != true || l[3] != false || l[4] != nil {
		t.Errorf("%v", l)
	}
	// every integer width, and the prefix form that tells how much it read
	for _, n := range []uint64{0, 23, 24, 255, 256, 65535, 65536, 1<<32 - 1, 1 << 32} {
		if v, err := cborDecode(cbHead(0, n)); err != nil || v != int64(n) {
			t.Errorf("%d: %v %v", n, v, err)
		}
	}
	_, n, err := cborDecodePrefix(append(cbText("ab"), 0xff, 0xff))
	if err != nil || n != 3 {
		t.Errorf("prefix: %d %v", n, err)
	}
}

func TestCBORRefusesMalformedAndOversizedInput(t *testing.T) {
	deep := func(n int) []byte {
		var b []byte
		for i := 0; i < n; i++ {
			b = append(b, 0x81) // an array of one
		}
		return append(b, 0x00)
	}
	huge := append(cbHead(2, 1<<40), 1, 2, 3)
	cases := map[string][]byte{
		"empty":                 {},
		"truncated head":        {0x19, 0x01},
		"truncated bytes":       {0x44, 1, 2},
		"truncated text":        {0x63, 'a'},
		"indefinite bytes":      {0x5f, 0x41, 0x01, 0xff},
		"indefinite array":      {0x9f, 0x01, 0xff},
		"indefinite map":        {0xbf, 0x01, 0x02, 0xff},
		"indefinite text":       {0x7f, 0x61, 'a', 0xff},
		"reserved info 28":      {0x1c},
		"tag":                   {0xc1, 0x01},
		"float":                 {0xfb, 0, 0, 0, 0, 0, 0, 0, 0},
		"simple value":          {0xf0},
		"undefined":             {0xf7},
		"bad utf-8":             {0x62, 0xc3, 0x28},
		"duplicate key":         cbMap(cbInt(1), cbInt(1), cbInt(1), cbInt(2)),
		"bytes as map key":      cbMap(cbBytes([]byte{1}), cbInt(1)),
		"array as map key":      cbMap(cbArray(), cbInt(1)),
		"map missing a value":   {0xa1, 0x01},
		"array claims too many": {0x98, 0x40, 0x01},
		"length beyond input":   huge,
		"integer too large":     cbHead(0, 1<<63),
		"negative too large":    cbHead(1, 1<<63),
		"trailing data":         {0x01, 0x02},
		"too deep":              deep(cborMaxDepth + 2),
		"too many in an array":  append(cbHead(4, cborMaxItems+1), bytes.Repeat([]byte{0}, cborMaxItems+1)...),
		"too many in a map":     append(cbHead(5, cborMaxItems+1), bytes.Repeat([]byte{0}, 2*(cborMaxItems+1))...),
		"too long":              append(cbHead(2, cborMaxInput), make([]byte, cborMaxInput)...),
	}
	for name, in := range cases {
		if v, err := cborDecode(in); err == nil {
			t.Errorf("%s: accepted as %v", name, v)
		}
	}
	if _, err := cborDecode(deep(cborMaxDepth)); err != nil {
		t.Errorf("nesting at the limit: %v", err)
	}
	// many small items spread over containers hit the total limit, not memory
	var wide []byte
	for i := 0; i < 20; i++ {
		wide = append(wide, append(cbHead(4, cborMaxItems), bytes.Repeat([]byte{0}, cborMaxItems)...)...)
	}
	if _, err := cborDecode(append(cbHead(4, 20), wide...)); err == nil {
		t.Error("an input of thousands of items was accepted")
	}
}

func TestCOSEKeysAreChecked(t *testing.T) {
	for _, alg := range []int{algES256, algEdDSA, algRS256} {
		if _, err := parseCOSEKey(newSoftKey(t, alg).cose()); err != nil {
			t.Errorf("alg %d: %v", alg, err)
		}
	}
	k := newSoftKey(t, algES256)
	off := cbMap(cbInt(1), cbInt(2), cbInt(3), cbInt(algES256), cbInt(-1), cbInt(1), cbInt(-2), cbBytes(bytes.Repeat([]byte{1}, 32)), cbInt(-3), cbBytes(bytes.Repeat([]byte{2}, 32)))
	for name, raw := range map[string][]byte{
		"a point off the curve": off,
		"not a map":             cbArray(),
		"no algorithm":          cbMap(cbInt(1), cbInt(2)),
		"an unsupported alg":    cbMap(cbInt(1), cbInt(2), cbInt(3), cbInt(-35)),
		"a short coordinate":    cbMap(cbInt(1), cbInt(2), cbInt(3), cbInt(algES256), cbInt(-1), cbInt(1), cbInt(-2), cbBytes([]byte{1}), cbInt(-3), cbBytes([]byte{2})),
		"the wrong curve":       cbMap(cbInt(1), cbInt(2), cbInt(3), cbInt(algES256), cbInt(-1), cbInt(2)),
		"a mismatched kty":      cbMap(cbInt(1), cbInt(1), cbInt(3), cbInt(algES256)),
		"a tiny RSA key":        cbMap(cbInt(1), cbInt(3), cbInt(3), cbInt(algRS256), cbInt(-1), cbBytes([]byte{0xff, 1, 2, 3}), cbInt(-2), cbBytes([]byte{1, 0, 1})),
		"trailing bytes":        append(k.cose(), 0),
	} {
		if _, err := parseCOSEKey(raw); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestAuthenticatorDataIsParsedStrictly(t *testing.T) {
	k := newSoftKey(t, algES256)
	attested := append(append(append(make([]byte, 16), 0, byte(len(k.credID))), k.credID...), k.cose()...)
	good := authenticatorData("example.com", flagUP|flagUV|flagAT, 7, attested)
	if a, err := parseAuthData(good, true); err != nil || a.signCount != 7 || !bytes.Equal(a.credID, k.credID) {
		t.Fatalf("%v %v", a, err)
	}
	ext := authenticatorData("example.com", flagUP|flagUV|flagAT|flagED, 7, append(append([]byte{}, attested...), cbMap(cbText("credProtect"), cbInt(2))...))
	if _, err := parseAuthData(ext, true); err != nil {
		t.Errorf("extensions: %v", err)
	}
	for name, in := range map[string][]byte{
		"short":                     good[:30],
		"missing credential data":   good[:37],
		"truncated credential id":   good[:37+18+4],
		"truncated key":             good[:len(good)-3],
		"trailing bytes":            append(append([]byte{}, good...), 0),
		"zero length credential id": authenticatorData("example.com", flagUP|flagUV|flagAT, 0, append(make([]byte, 16), 0, 0)),
	} {
		if _, err := parseAuthData(in, true); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// an assertion carries no attested credential data
	if _, err := parseAuthData(good, false); err == nil {
		t.Error("credential data in an assertion")
	}
	if _, err := parseAuthData(authenticatorData("example.com", flagUP|flagUV, 1, []byte{1}), false); err == nil {
		t.Error("trailing byte in an assertion")
	}
}

// ---- the ceremonies ----

func TestFirstRunKeyThenPasskeyThenPasskeyOnly(t *testing.T) {
	for name, alg := range map[string]int{"ES256": algES256, "EdDSA": algEdDSA, "RS256": algRS256} {
		t.Run(name, func(t *testing.T) {
			e := firstRunEnv(t)
			token, _ := e.rt.setup.issue()

			// the public sign-in info says there is no passkey yet
			if rec := e.uiDo("GET", "/ui/signin", uiOpts{https: true}); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"passkeys":false}` {
				t.Errorf("signin info: %d %s", rec.Code, rec.Body.String())
			}

			// the setup link signs in as a key session: the admin key is shown, and nothing else of the console opens
			rec := e.setupPost(token, uiOpts{https: true})
			s := e.sessionFrom(rec)
			if !strings.Contains(rec.Body.String(), `"passkeyRequired":true`) || !strings.Contains(rec.Body.String(), `"key":"kk_`) {
				t.Fatalf("setup answer: %s", rec.Body.String())
			}
			for _, path := range []string{"/api/v1/state", "/api/v1/settings", "/api/v1/keys", "/ui/passkeys"} {
				if r := e.uiDo("GET", path, uiOpts{https: true, cookie: s.cookie}); r.Code != 403 || errorCode(r) != "passkey_required" {
					t.Errorf("%s before a passkey: %d %s", path, r.Code, r.Body.String())
				}
			}
			for _, path := range []string{"/ui/pairing", "/ui/preview", "/ui/passkey/reauth/begin"} {
				if r := e.uiDo("POST", path, s.o(withBody(map[string]any{}))); r.Code != 403 || errorCode(r) != "passkey_required" {
					t.Errorf("%s before a passkey: %d %s", path, r.Code, r.Body.String())
				}
			}
			if r := e.uiDo("GET", "/ui/session", uiOpts{https: true, cookie: s.cookie}); r.Code != 200 || !strings.Contains(r.Body.String(), `"passkeyRequired":true`) || strings.Contains(r.Body.String(), "admin") {
				t.Errorf("the session says what is missing and nothing else: %d %s", r.Code, r.Body.String())
			}

			// the options follow the requirements
			id, opts, _ := decodeOptions(t, e.uiDo("POST", "/ui/passkey/register/begin", s.o(withBody(map[string]any{"name": "Laptop"}))))
			rp := opts["rp"].(map[string]any)
			sel := opts["authenticatorSelection"].(map[string]any)
			if rp["id"] != "console.example.com" || opts["attestation"] != "none" || sel["userVerification"] != "required" || sel["residentKey"] != "preferred" {
				t.Errorf("options: %v", opts)
			}
			var algs []int
			for _, p := range opts["pubKeyCredParams"].([]any) {
				algs = append(algs, int(p.(map[string]any)["alg"].(float64)))
			}
			if len(algs) != 3 || algs[0] != algES256 || algs[1] != algEdDSA || algs[2] != algRS256 {
				t.Errorf("algorithms %v", algs)
			}
			k := newSoftKey(t, alg)
			rec = e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(map[string]any{"id": id, "credential": k.create(opts, consoleOrigin, tweak{})})))
			s2 := e.sessionFrom(rec)
			if !strings.Contains(rec.Body.String(), `"scopes":["admin","approve"]`) || strings.Contains(rec.Body.String(), "passkeyRequired") {
				t.Errorf("registered: %s", rec.Body.String())
			}
			// the privilege changed, so the session did: the old cookie is dead, the new one opens the console
			if e.stateCode(s) != 401 {
				t.Error("the key session survived")
			}
			if e.stateCode(s2) != 200 {
				t.Error("the passkey session does not open the console")
			}
			if info := e.uiDo("GET", "/ui/signin", uiOpts{https: true}); strings.TrimSpace(info.Body.String()) != `{"passkeys":true}` {
				t.Errorf("signin info: %s", info.Body.String())
			}

			// it is stored: 0600, public key only
			path := filepath.Join(e.dir, "passkeys.json")
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
				t.Fatalf("passkeys.json: %v %v", st, err)
			}
			data, _ := os.ReadFile(path)
			if !strings.Contains(string(data), `"name":"Laptop"`) || strings.Contains(string(data), "privateKey") {
				t.Errorf("file: %s", data)
			}

			// sign out, sign in with the passkey
			if r := e.uiDo("POST", "/ui/logout", s2.o()); r.Code != 200 {
				t.Fatal(r.Code)
			}
			if e.stateCode(s2) != 401 {
				t.Error("logout")
			}
			rec = e.signIn(k, tweak{})
			s3 := e.sessionFrom(rec)
			if e.stateCode(s3) != 200 {
				t.Error("a passkey sign-in does not open the console")
			}
			// the console is admin and may decide
			if r := e.uiDo("GET", "/api/v1/keys", uiOpts{https: true, cookie: s3.cookie}); r.Code != 200 {
				t.Errorf("keys: %d", r.Code)
			}

			// API keys no longer sign in to the console, valid or not, and nothing says which
			_, admin := e.newKey("script", scopeAdmin)
			for _, key := range []string{admin, "kk_" + strings.Repeat("0", 12) + "_" + strings.Repeat("A", 43), ""} {
				if r := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": key}}); r.Code != 403 || errorCode(r) != "passkey_only" {
					t.Errorf("key sign-in with a passkey present: %d %s", r.Code, r.Body.String())
				}
			}
			// ... but the key still works as an API key, on the console listener and the app API
			req := httptest.NewRequest("GET", "/api/v1/keys", nil)
			req.RemoteAddr = "127.0.0.1:1"
			req.Header.Set(secretHdr, testSecret)
			req.Header.Set("Authorization", "Bearer "+admin)
			bearer := httptest.NewRecorder()
			e.rt.ui.ServeHTTP(bearer, req)
			if bearer.Code != 200 {
				t.Errorf("bearer on the console listener: %d", bearer.Code)
			}
			if code, _ := e.errorOf("GET", "/v1/status", nil); code == 0 { // the app API still answers its own routes
				t.Error("app API")
			}
			if strings.Contains(e.logbuf.String(), token) || strings.Contains(e.logbuf.String(), s3.cookie.Value) {
				t.Error("a secret is in the log")
			}
		})
	}
}

func TestExistingDeploymentKeySignsInOnceAndMustRegister(t *testing.T) {
	e := newEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	_, read := e.newKey("watcher", scopeRead)
	// a key without admin cannot start a passkey registration, so it cannot sign in
	if r := e.uiDo("POST", "/ui/login", uiOpts{https: true, body: map[string]string{"key": read}}); r.Code != 401 {
		t.Errorf("read key: %d", r.Code)
	}
	s := e.keySignIn(admin)
	if e.stateCode(s) != 403 {
		t.Error("the console opened before a passkey")
	}
	// a second key session while none has a passkey is fine, and when one registers, the other is over
	s2 := e.keySignIn(admin)
	k := newSoftKey(t, algES256)
	if rec := e.addPasskey(s, k, "", tweak{}); rec.Code != 200 {
		t.Fatalf("register: %d %s", rec.Code, rec.Body.String())
	}
	if r := e.uiDo("GET", "/ui/session", uiOpts{https: true, cookie: s2.cookie}); r.Code != 401 {
		t.Errorf("a key session outlived the first passkey: %d", r.Code)
	}
	if list := e.rt.st.listPasskeys(); len(list) != 1 || list[0].Name != defaultPKName {
		t.Errorf("passkeys: %v", list)
	}
}

func TestRegistrationRefusesWhatDoesNotVerify(t *testing.T) {
	good := newSoftKey(t, algES256)
	other := newSoftKey(t, algES256)
	cases := map[string]tweak{
		"another origin":                   {origin: "https://evil.example.com"},
		"the http origin":                  {origin: "http://console.example.com"},
		"another relying party":            {rpID: "example.com"},
		"another challenge":                {challenge: bytes.Repeat([]byte{7}, 32)},
		"user verification absent":         {flags: flags(flagUP)},
		"user presence absent":             {flags: flags(flagUV)},
		"a get for a create":               {typ: "webauthn.get"},
		"a cross-origin frame":             {crossOrigin: true},
		"another credential id":            {credID: bytes.Repeat([]byte{9}, 32)},
		"garbage attestation":              {attestation: []byte{0xff, 0xff}},
		"an attestation that is not a map": {attestation: cbArray()},
		"no authenticator data":            {attestation: cbMap(cbText("fmt"), cbText("none"), cbText("attStmt"), cbMap())},
	}
	_ = other
	for name, tw := range cases {
		t.Run(name, func(t *testing.T) {
			e := firstRunEnv(t)
			_, admin := e.newKey("console", scopeAdmin)
			s := e.keySignIn(admin)
			rec := e.addPasskey(s, good, "x", tw)
			if rec.Code != 400 {
				t.Fatalf("%d %s", rec.Code, rec.Body.String())
			}
			if e.rt.st.passkeyCount() != 0 || e.stateCode(s) != 403 {
				t.Error("a passkey that did not verify was stored")
			}
		})
	}
}

func TestChallengesAreSingleUseBoundAndExpire(t *testing.T) {
	e := firstRunEnv(t)
	_, admin := e.newKey("console", scopeAdmin)
	s := e.keySignIn(admin)
	k := newSoftKey(t, algEdDSA)

	// replayed: the second use of an answer is refused, and so is a stored copy of a good one
	id, opts, _ := decodeOptions(t, e.uiDo("POST", "/ui/passkey/register/begin", s.o()))
	body := map[string]any{"id": id, "credential": k.create(opts, consoleOrigin, tweak{})}
	// another session cannot finish this challenge
	other := e.keySignIn(admin)
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", other.o(withBody(body))); rec.Code != 400 || errorCode(rec) != "challenge_expired" {
		t.Errorf("another session: %d %s", rec.Code, rec.Body.String())
	}
	// ... and that attempt used it up
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(body))); rec.Code != 400 {
		t.Errorf("a challenge another session touched: %d", rec.Code)
	}

	// expired after five minutes
	id, opts, _ = decodeOptions(t, e.uiDo("POST", "/ui/passkey/register/begin", s.o()))
	e.clk.Advance(challengeTTL + time.Second)
	e.keySignIn(admin) // sessions idle out at 15 minutes; this one is still fine
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(map[string]any{"id": id, "credential": k.create(opts, consoleOrigin, tweak{})}))); rec.Code != 400 || errorCode(rec) != "challenge_expired" {
		t.Errorf("expired: %d %s", rec.Code, rec.Body.String())
	}
	// an unknown id
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(map[string]any{"id": "nope", "credential": k.create(opts, consoleOrigin, tweak{})}))); rec.Code != 400 {
		t.Errorf("unknown id: %d", rec.Code)
	}
	// after all that, the honest ceremony works
	if rec := e.addPasskey(s, k, "ok", tweak{}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	e.resetLimits()

	// a sign-in answer is used once
	id, opts, _ = decodeOptions(t, e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true}))
	login := map[string]any{"id": id, "credential": k.get(opts, consoleOrigin, tweak{})}
	if rec := e.uiDo("POST", "/ui/passkey/login/finish", uiOpts{https: true, body: login}); rec.Code != 200 {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.uiDo("POST", "/ui/passkey/login/finish", uiOpts{https: true, body: login}); rec.Code != 401 {
		t.Errorf("replayed sign-in: %d", rec.Code)
	}
	// a login challenge is not a reauth or a registration challenge
	id, opts, _ = decodeOptions(t, e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true}))
	s2 := e.sessionFrom(e.signIn(k, tweak{}))
	if rec := e.uiDo("POST", "/ui/passkey/reauth/finish", s2.o(withBody(map[string]any{"id": id, "credential": k.get(opts, consoleOrigin, tweak{})}))); rec.Code != 401 {
		t.Errorf("a login challenge used for reauth: %d", rec.Code)
	}
	// an expired sign-in challenge
	id, opts, _ = decodeOptions(t, e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true}))
	e.clk.Advance(challengeTTL + time.Second)
	if rec := e.uiDo("POST", "/ui/passkey/login/finish", uiOpts{https: true, body: map[string]any{"id": id, "credential": k.get(opts, consoleOrigin, tweak{})}}); rec.Code != 401 {
		t.Errorf("expired sign-in: %d", rec.Code)
	}
	// the table of challenges stays bounded
	for i := 0; i < maxChallenges+50; i++ {
		e.rt.ui.chal.put(&challenge{kind: "login"})
	}
	e.rt.ui.chal.mu.Lock()
	n := len(e.rt.ui.chal.m)
	e.rt.ui.chal.mu.Unlock()
	if n > maxChallenges {
		t.Errorf("%d challenges kept", n)
	}
}

func TestSignInRefusesWhatDoesNotVerify(t *testing.T) {
	e, _, k, _ := consolePasskeyEnv(t, algES256)
	impostor := newSoftKey(t, algES256)
	impostor.credID = k.credID // the same credential id, another private key
	cases := map[string]tweak{
		"another origin":           {origin: "https://evil.example.com"},
		"another relying party":    {rpID: "evil.example.com"},
		"another challenge":        {challenge: bytes.Repeat([]byte{7}, 32)},
		"user verification absent": {flags: flags(flagUP)},
		"user presence absent":     {flags: flags(flagUV)},
		"a create for a get":       {typ: "webauthn.create"},
		"a cross-origin frame":     {crossOrigin: true},
		"another key's signature":  {wrongKey: impostor},
	}
	for name, tw := range cases {
		e.resetLimits()
		rec := e.signIn(k, tw)
		if rec.Code != 401 || cookieNamed(rec, "__Host-kk_ui") != nil {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// a credential the server does not know
	e.resetLimits()
	if rec := e.signIn(newSoftKey(t, algES256), tweak{}); rec.Code != 401 {
		t.Errorf("unknown credential: %d", rec.Code)
	}
	// an honest sign-in still works after all of that (the refusals did not touch the counter)
	e.resetLimits()
	if rec := e.signIn(k, tweak{}); rec.Code != 200 {
		t.Errorf("honest: %d %s", rec.Code, rec.Body.String())
	}
	// all the refusals are the same answer
	a := e.signIn(k, tweak{origin: "https://evil.example.com"})
	b := e.signIn(newSoftKey(t, algES256), tweak{})
	if a.Body.String() != b.Body.String() || a.Code != b.Code {
		t.Errorf("different answers: %q %q", a.Body.String(), b.Body.String())
	}
}

func TestSignCountRollbackIsRefused(t *testing.T) {
	e, _, k, _ := consolePasskeyEnv(t, algEdDSA)
	count := func(n uint32) tweak { return tweak{count: &n} }
	if rec := e.signIn(k, count(5)); rec.Code != 200 {
		t.Fatalf("5: %d", rec.Code)
	}
	e.resetLimits()
	for name, n := range map[string]uint32{"the same value": 5, "a lower one": 2} {
		if rec := e.signIn(k, count(n)); rec.Code != 401 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := e.signIn(k, count(6)); rec.Code != 200 {
		t.Errorf("going on: %d", rec.Code)
	}
	// counters an authenticator does not keep stay zero and are accepted
	e2, _, k2, _ := consolePasskeyEnv(t, algES256)
	for i := 0; i < 3; i++ {
		if rec := e2.signIn(k2, count(0)); rec.Code != 200 {
			t.Errorf("zero counter, sign-in %d: %d", i, rec.Code)
		}
	}
	// the counter survives a restart
	e.rt.close()
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.close()
	list := rt.st.listPasskeys()
	if len(list) != 1 {
		t.Fatalf("after a restart: %v", list)
	}
	p, _ := rt.st.passkeyByID(list[0].ID)
	if p.SignCount != 6 {
		t.Errorf("sign count after a restart: %d", p.SignCount)
	}
	if err := rt.st.passkeyAsserted(p.ID, 6); err == nil {
		t.Error("a replay after a restart")
	}
}

func TestSignInFailuresAreRateLimitedButAHonestOneIsNever(t *testing.T) {
	e, _, k, _ := consolePasskeyEnv(t, algES256)
	limited := false
	for i := 0; i < e.cfg.PairAttempts+3; i++ {
		limited = limited || e.signIn(k, tweak{origin: "https://evil.example.com"}).Code == 429
	}
	if !limited {
		t.Error("failed passkey sign-ins are limited per address")
	}
	if rec := e.signIn(k, tweak{}); rec.Code != 200 {
		t.Errorf("an honest sign-in is never refused because of the count: %d", rec.Code)
	}
}

func TestAddingAPasskeyNeedsAFreshAssertion(t *testing.T) {
	e, s, k, _ := consolePasskeyEnv(t, algES256)
	second := newSoftKey(t, algEdDSA)
	// signing in just now counts
	if rec := e.addPasskey(s, second, "Phone", tweak{}); rec.Code != 201 {
		t.Fatalf("right after sign-in: %d %s", rec.Code, rec.Body.String())
	}
	// ... once: the next one needs another assertion
	third := newSoftKey(t, algES256)
	if rec := e.uiDo("POST", "/ui/passkey/register/begin", s.o()); rec.Code != 403 || errorCode(rec) != "reauth_required" {
		t.Errorf("a second add on one assertion: %d %s", rec.Code, rec.Body.String())
	}
	// an assertion that does not verify does not count
	e.resetLimits()
	if rec := e.reauth(s, k, tweak{flags: flags(flagUP)}); rec.Code != 401 {
		t.Errorf("reauth without verification: %d", rec.Code)
	}
	if rec := e.uiDo("POST", "/ui/passkey/register/begin", s.o()); rec.Code != 403 {
		t.Errorf("still not fresh: %d", rec.Code)
	}
	if rec := e.reauth(s, k, tweak{}); rec.Code != 200 {
		t.Fatalf("reauth: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.addPasskey(s, third, "Key", tweak{}); rec.Code != 201 {
		t.Errorf("after reauth: %d %s", rec.Code, rec.Body.String())
	}
	// freshness runs out
	if rec := e.reauth(s, k, tweak{}); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	e.clk.Advance(passkeyFresh + time.Second)
	e.clk.Advance(0)
	if rec := e.uiDo("POST", "/ui/passkey/register/begin", s.o()); rec.Code != 403 {
		// the session itself is still alive (idle limit is 15 minutes)
		t.Errorf("stale assertion: %d", rec.Code)
	}
	// the same credential cannot be added twice
	e.resetLimits()
	e.reauth(s, k, tweak{})
	id, opts, _ := decodeOptions(t, e.uiDo("POST", "/ui/passkey/register/begin", s.o()))
	if ex := opts["excludeCredentials"].([]any); len(ex) != 3 {
		t.Errorf("excludeCredentials: %v", ex)
	}
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", s.o(withBody(map[string]any{"id": id, "credential": second.create(opts, consoleOrigin, tweak{})}))); rec.Code != 409 {
		t.Errorf("a duplicate: %d %s", rec.Code, rec.Body.String())
	}
	if n := e.rt.st.passkeyCount(); n != 3 {
		t.Errorf("%d passkeys", n)
	}
}

func TestPasskeysAreListedRenamedAndRemovedButNeverTheLast(t *testing.T) {
	e, s, k, _ := consolePasskeyEnv(t, algES256)
	var list struct {
		Passkeys []passkeyView
	}
	get := func(s pkSession) {
		rec := e.uiDo("GET", "/ui/passkeys", uiOpts{https: true, cookie: s.cookie})
		if rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		list.Passkeys = nil
		json.Unmarshal(rec.Body.Bytes(), &list)
	}
	get(s)
	if len(list.Passkeys) != 1 || list.Passkeys[0].Name != "Laptop" || !list.Passkeys[0].Current {
		t.Fatalf("list: %+v", list)
	}
	first := list.Passkeys[0].ID
	if rec := e.uiDo("DELETE", "/ui/passkeys/"+first, s.o()); rec.Code != 409 || errorCode(rec) != "last_passkey" {
		t.Errorf("removing the last: %d %s", rec.Code, rec.Body.String())
	}
	if e.rt.st.passkeyCount() != 1 {
		t.Fatal("the last passkey was removed")
	}
	if rec := e.uiDo("DELETE", "/ui/passkeys/"+first, uiOpts{https: true, cookie: s.cookie}); rec.Code != 403 {
		t.Errorf("without the CSRF token: %d", rec.Code)
	}
	if rec := e.uiDo("PUT", "/ui/passkeys/"+first, s.o(withBody(map[string]any{"name": "Work laptop"}))); rec.Code != 200 {
		t.Errorf("rename: %d", rec.Code)
	}
	for _, bad := range []string{"", strings.Repeat("x", 61), "a<b"} {
		if rec := e.uiDo("PUT", "/ui/passkeys/"+first, s.o(withBody(map[string]any{"name": bad}))); rec.Code != 400 {
			t.Errorf("name %q: %d", bad, rec.Code)
		}
	}
	// add a second, then remove the first: the session that stood on it is over, the other signs in
	second := newSoftKey(t, algEdDSA)
	if rec := e.addPasskey(s, second, "Phone", tweak{}); rec.Code != 201 {
		t.Fatalf("second: %d", rec.Code)
	}
	get(s)
	if len(list.Passkeys) != 2 {
		t.Fatalf("list: %+v", list)
	}
	names := map[string]bool{list.Passkeys[0].Name: true, list.Passkeys[1].Name: true}
	if !names["Work laptop"] || !names["Phone"] {
		t.Fatalf("list: %+v", list)
	}
	if rec := e.uiDo("DELETE", "/ui/passkeys/nonesuch", s.o()); rec.Code != 404 {
		t.Errorf("unknown: %d", rec.Code)
	}
	if rec := e.uiDo("DELETE", "/ui/passkeys/"+first, s.o()); rec.Code != 200 {
		t.Fatalf("remove: %d", rec.Code)
	}
	if e.stateCode(s) != 401 {
		t.Error("a session outlived the passkey it signed in with")
	}
	e.resetLimits()
	if rec := e.signIn(k, tweak{}); rec.Code != 401 {
		t.Errorf("a removed passkey signs in: %d", rec.Code)
	}
	if rec := e.signIn(second, tweak{}); rec.Code != 200 {
		t.Errorf("the other passkey: %d", rec.Code)
	}
}

func TestPasskeysSurviveARestartAndADamagedFileIsSetAside(t *testing.T) {
	e, _, k, _ := consolePasskeyEnv(t, algRS256)
	e.rt.close()
	rt, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	e.rt = rt
	t.Cleanup(rt.close)
	if rec := e.signIn(k, tweak{}); rec.Code != 200 {
		t.Fatalf("after a restart: %d %s", rec.Code, rec.Body.String())
	}
	rt.close()
	if err := os.WriteFile(filepath.Join(e.dir, "passkeys.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt2, err := newRuntime(e.cfg, newLogger(e.logbuf, e.clk.Now), e.clk.Now)
	if err != nil {
		t.Fatal(err)
	}
	e.rt = rt2
	t.Cleanup(rt2.close)
	if d := rt2.st.degradedList(); len(d) != 1 || !strings.Contains(d[0], "passkeys.json") {
		t.Errorf("degraded: %v", d)
	}
	if m, _ := filepath.Glob(filepath.Join(e.dir, "passkeys.json.corrupt-*")); len(m) != 1 {
		t.Errorf("the damaged file was not kept: %v", m)
	}
	if rt2.st.passkeyCount() != 0 {
		t.Error("passkeys from a damaged file")
	}
}

func TestRelyingPartyFollowsConsoleURLAndLoopback(t *testing.T) {
	e := newEnv(t, func(c *config) { c.ConsoleURL = "https://console.example.com" })
	u := e.rt.ui
	req := func(host string, https bool, hdr map[string]string) *http.Request {
		r := httptest.NewRequest("POST", "/ui/passkey/login/begin", nil)
		r.Host, r.RemoteAddr = host, "127.0.0.1:5000"
		if https {
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Forwarded-For", "198.51.100.1")
		}
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		return r
	}
	// console_url decides, whatever host the request claims
	if rp, origin, ok := u.relyingParty(req("evil.example.com", true, map[string]string{"X-Forwarded-Host": "evil.example.com"})); !ok || rp != "console.example.com" || origin != consoleOrigin {
		t.Errorf("console_url: %q %q %v", rp, origin, ok)
	}
	// a browser on this machine at localhost
	if rp, origin, ok := u.relyingParty(req("localhost:8082", false, nil)); !ok || rp != "localhost" || origin != "http://localhost:8082" {
		t.Errorf("localhost: %q %q %v", rp, origin, ok)
	}
	// a bare IP address cannot be a relying party
	if _, _, ok := u.relyingParty(req("127.0.0.1:8082", false, nil)); ok {
		t.Error("an IP address was accepted as a relying party")
	}
	// without console_url the host the proxy reports is used
	e2 := newEnv(t)
	if rp, origin, ok := e2.rt.ui.relyingParty(req("console.example.com:8443", true, nil)); !ok || rp != "console.example.com" || origin != "https://console.example.com:8443" {
		t.Errorf("proxy host: %q %q %v", rp, origin, ok)
	}
	// the ceremony on a bare IP says why
	rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{})
	if rec.Code != 409 { // no passkey yet
		t.Errorf("begin without a passkey: %d", rec.Code)
	}
	if err := e.rt.st.addPasskey(newSoftKey(t, algES256).record("x", "localhost", e.clk.Now())); err != nil {
		t.Fatal(err)
	}
	if rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{}); rec.Code != 400 || errorCode(rec) != "passkey_host" {
		t.Errorf("begin on 127.0.0.1: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{host: "localhost:8082"}); rec.Code != 200 {
		t.Errorf("begin on localhost: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasskeyCeremoniesNeedHTTPSAndTheSameOrigin(t *testing.T) {
	e, s, _, _ := consolePasskeyEnv(t, algES256)
	if rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{body: map[string]string{}, headers: map[string]string{"X-Forwarded-For": "198.51.100.50", "X-Forwarded-Proto": "http"}}); rec.Code != 403 {
		t.Errorf("plain http through a proxy: %d", rec.Code)
	}
	if rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true, headers: map[string]string{"Origin": "https://evil.example.com"}}); rec.Code != 403 {
		t.Errorf("cross origin: %d", rec.Code)
	}
	if rec := e.uiDo("GET", "/ui/passkey/login/begin", uiOpts{https: true}); rec.Code != 405 {
		t.Errorf("GET: %d", rec.Code)
	}
	if rec := e.uiDo("POST", "/ui/passkey/register/begin", uiOpts{https: true, cookie: s.cookie}); rec.Code != 403 || errorCode(rec) != "csrf" {
		t.Errorf("no csrf: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.uiDo("POST", "/ui/passkey/register/begin", uiOpts{https: true}); rec.Code != 401 {
		t.Errorf("no session: %d", rec.Code)
	}
	// the app API and the gate do not have these routes
	for _, h := range []http.Handler{e.rt.api, e.rt.gate} {
		req := httptest.NewRequest("POST", "/ui/passkey/login/begin", nil)
		req.RemoteAddr = "198.51.100.9:1"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == 200 {
			t.Errorf("a public listener served a passkey route: %d", rec.Code)
		}
	}
}

// ---- recovery ----

// recoverLink runs `knockknockie passkeys reset` and returns the token in the printed link.
func recoverLink(t *testing.T, c *cliEnv, args ...string) (string, string) {
	t.Helper()
	code, out, errs := c.run(append([]string{"passkeys", "reset"}, args...)...)
	if code != 0 {
		t.Fatalf("reset: %d %s %s", code, out, errs)
	}
	i := strings.Index(out, "/recover#")
	if i < 0 {
		t.Fatalf("no link: %q", out)
	}
	tok := strings.Fields(out[i:])[0]
	return tok[strings.Index(tok, "#")+1:], out
}

func (e *env) recoverRegister(token string, k *softKey, tw tweak) *httptest.ResponseRecorder {
	e.t.Helper()
	rec := e.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": token, "name": "Recovered"}})
	if rec.Code != 200 {
		return rec
	}
	id, opts, _ := decodeOptions(e.t, rec)
	return e.uiDo("POST", "/ui/recover/finish", uiOpts{https: true, body: map[string]any{"token": token, "id": id, "credential": k.create(opts, consoleOrigin, tw)}})
}

func TestRecoveryLinkRegistersAPasskeyOnceAndKeepsTheOthers(t *testing.T) {
	c := newCLIEnv(t)
	e := c.env
	_, admin := e.newKey("console", scopeAdmin)
	s := e.keySignIn(admin)
	old := newSoftKey(t, algES256)
	if rec := e.addPasskey(s, old, "Lost phone", tweak{}); rec.Code != 200 {
		t.Fatal(rec.Code)
	}

	token, out := recoverLink(t, c)
	if !strings.Contains(out, "30 minutes") || !strings.Contains(out, "http://localhost:8082/recover#") {
		t.Errorf("the link and its terms: %q", out)
	}
	if strings.Contains(e.logbuf.String(), token) {
		t.Error("the recovery token is in the log")
	}
	// nothing is used up until a passkey is registered; a bad attempt leaves the link alone
	k := newSoftKey(t, algEdDSA)
	if rec := e.recoverRegister(token, k, tweak{origin: "https://evil.example.com"}); rec.Code != 400 {
		t.Fatalf("bad origin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.recoverRegister(token, k, tweak{flags: flags(flagUP)}); rec.Code != 400 {
		t.Fatalf("no verification: %d", rec.Code)
	}
	if e.rt.st.passkeyCount() != 1 {
		t.Fatal("a refused ceremony stored something")
	}
	rec := e.recoverRegister(token, k, tweak{})
	if rec.Code != 200 {
		t.Fatalf("recover: %d %s", rec.Code, rec.Body.String())
	}
	rs := e.sessionFrom(rec)
	if e.stateCode(rs) != 200 {
		t.Error("the recovered browser is not signed in")
	}
	// existing passkeys were kept (the default)
	if e.rt.st.passkeyCount() != 2 {
		t.Errorf("%d passkeys", e.rt.st.passkeyCount())
	}
	e.resetLimits()
	if rec := e.signIn(old, tweak{}); rec.Code != 200 {
		t.Errorf("the old passkey: %d", rec.Code)
	}
	// the link works once: begin and finish are refused with the same token, whatever the order
	for _, kk := range []*softKey{newSoftKey(t, algES256), k} {
		if rec := e.recoverRegister(token, kk, tweak{}); rec.Code != 403 || errorCode(rec) != "recover_unavailable" {
			t.Errorf("second use: %d %s", rec.Code, rec.Body.String())
		}
	}
	if e.rt.st.passkeyCount() != 2 {
		t.Error("a used link registered a passkey")
	}
	// two ceremonies begun on one link: the first to finish wins
	t2, _ := recoverLink(t, c)
	ka, kb := newSoftKey(t, algES256), newSoftKey(t, algEdDSA)
	begin := func(k *softKey) (string, map[string]any) {
		id, opts, _ := decodeOptions(t, e.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": t2}}))
		return id, opts
	}
	ida, oa := begin(ka)
	idb, ob := begin(kb)
	fin := func(id string, k *softKey, o map[string]any) int {
		return e.uiDo("POST", "/ui/recover/finish", uiOpts{https: true, body: map[string]any{"token": t2, "id": id, "credential": k.create(o, consoleOrigin, tweak{})}}).Code
	}
	if a, b := fin(ida, ka, oa), fin(idb, kb, ob); a != 200 || b != 403 {
		t.Errorf("two on one link: %d %d", a, b)
	}
	// a wrong token is refused and counted
	e.restoreLimits()
	if rec := e.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": "guess"}}); rec.Code != 403 {
		t.Errorf("a guess: %d", rec.Code)
	}
	limited := false
	for i := 0; i < 20 && !limited; i++ {
		limited = e.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": "guess"}}).Code == 429
	}
	if !limited {
		t.Error("guessing recovery tokens is rate limited")
	}
	// a challenge begun by the link cannot be used by a session, nor the reverse
	t3, _ := recoverLink(t, c)
	rid, ropts, _ := decodeOptions(t, e.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": t3}}))
	e.resetLimits()
	if rec := e.uiDo("POST", "/ui/passkey/register/finish", rs.o(withBody(map[string]any{"id": rid, "credential": newSoftKey(t, algES256).create(ropts, consoleOrigin, tweak{})}))); rec.Code != 400 {
		t.Errorf("recovery challenge in a session: %d", rec.Code)
	}
}

func TestRecoveryLinkExpires(t *testing.T) {
	c := newCLIEnv(t)
	token, _ := recoverLink(t, c)
	c.clk.Advance(recoveryTTL + time.Second)
	if rec := c.recoverRegister(token, newSoftKey(t, algES256), tweak{}); rec.Code != 403 {
		t.Errorf("expired: %d", rec.Code)
	}
	// begun in time, finished late
	token, _ = recoverLink(t, c)
	k := newSoftKey(t, algES256)
	id, opts, _ := decodeOptions(t, c.uiDo("POST", "/ui/recover/begin", uiOpts{https: true, body: map[string]any{"token": token}}))
	c.clk.Advance(recoveryTTL + time.Second)
	if rec := c.uiDo("POST", "/ui/recover/finish", uiOpts{https: true, body: map[string]any{"token": token, "id": id, "credential": k.create(opts, consoleOrigin, tweak{})}}); rec.Code != 403 {
		t.Errorf("finished late: %d", rec.Code)
	}
	if c.rt.st.passkeyCount() != 0 {
		t.Error("stored after the link expired")
	}
	// a new link replaces the one before
	first, _ := recoverLink(t, c)
	second, _ := recoverLink(t, c)
	if c.rt.ui.recov.valid(first) || !c.rt.ui.recov.valid(second) {
		t.Error("a new link must replace the old one")
	}
}

func TestRecoveryResetCanRemoveEveryPasskey(t *testing.T) {
	c := newCLIEnv(t)
	e := c.env
	_, admin := e.newKey("console", scopeAdmin)
	s := e.keySignIn(admin)
	old := newSoftKey(t, algES256)
	if rec := e.addPasskey(s, old, "Stolen laptop", tweak{}); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	s = e.sessionFrom(e.signIn(old, tweak{}))
	if e.stateCode(s) != 200 {
		t.Fatal("not signed in")
	}
	token, out := recoverLink(t, c, "--remove-all")
	if !strings.Contains(out, "removed 1 passkey") {
		t.Errorf("output: %q", out)
	}
	if e.rt.st.passkeyCount() != 0 {
		t.Fatal("not removed")
	}
	if e.stateCode(s) != 401 {
		t.Error("the stolen passkey's session survived")
	}
	if rec := e.uiDo("POST", "/ui/passkey/login/begin", uiOpts{https: true}); rec.Code != 409 {
		t.Errorf("sign-in with no passkey left: %d", rec.Code)
	}
	k := newSoftKey(t, algEdDSA)
	if rec := e.recoverRegister(token, k, tweak{}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if list := e.rt.st.listPasskeys(); len(list) != 1 || list[0].Name != "Recovered" {
		t.Errorf("%v", list)
	}
}

func TestCLIListsAndRemovesPasskeys(t *testing.T) {
	c := newCLIEnv(t)
	if code, out, _ := c.run("passkeys"); code != 0 || !strings.Contains(out, "no passkeys") {
		t.Errorf("empty: %d %q", code, out)
	}
	a, b := newSoftKey(t, algES256), newSoftKey(t, algEdDSA)
	for i, k := range []*softKey{a, b} {
		if err := c.rt.st.addPasskey(k.record([]string{"Laptop", "Phone"}[i], "console.example.com", c.clk.Now())); err != nil {
			t.Fatal(err)
		}
	}
	code, out, _ := c.run("passkeys")
	if code != 0 || !strings.Contains(out, "Laptop") || !strings.Contains(out, "Phone") || !strings.Contains(out, passkeyIDOf(a.credID)) {
		t.Errorf("list: %d %q", code, out)
	}
	if strings.Contains(out, a.record("", "", c.clk.Now()).PublicKey) || strings.Contains(out, b64.EncodeToString(a.credID)) {
		t.Error("the list shows key material")
	}
	if code, _, errs := c.run("passkeys", "remove", "nonesuch"); code != 1 || !strings.Contains(errs, "unknown_passkey") {
		t.Errorf("unknown: %d %q", code, errs)
	}
	if code, out, _ := c.run("passkeys", "remove", passkeyIDOf(a.credID)); code != 0 || !strings.Contains(out, "removed") {
		t.Errorf("remove: %d %q", code, out)
	}
	if c.rt.st.passkeyCount() != 1 {
		t.Error("not removed")
	}
	// the command line may remove the last one: it is the way back in
	if code, _, _ := c.run("passkeys", "remove", passkeyIDOf(b.credID)); code != 0 || c.rt.st.passkeyCount() != 0 {
		t.Error("the command line could not remove the last passkey")
	}
	if code, _, _ := c.run("passkeys", "bogus"); code != 2 {
		t.Errorf("bad subcommand: %d", code)
	}
	if code, _, _ := c.run("passkeys", "reset", "extra"); code != 2 {
		t.Errorf("extra argument: %d", code)
	}
}

func TestGateLetsOnlyTheRecoveryPageThroughWhileTheLinkIsOpen(t *testing.T) {
	e := firstRunEnv(t)
	b := e.browser("198.51.100.40")
	b.host = "console.example.com"
	token, _ := e.rt.ui.recov.issue()
	for _, c := range []struct {
		method, uri string
		want        int
	}{
		{"GET", "/recover", 200}, {"GET", "/ui/app.js", 200}, {"GET", "/ui/app.css", 200}, {"GET", "/ui/mark.svg", 200},
		{"POST", "/ui/recover/begin", 200}, {"POST", "/ui/recover/finish", 200},
		{"GET", "/", 403}, {"GET", "/guide", 403}, {"GET", "/passkeys", 403}, {"GET", "/api/v1/state", 403}, {"POST", "/ui/login", 403}, {"GET", "/ui/session", 403}, {"GET", "/ui/signin", 403},
		{"POST", "/ui/passkey/login/begin", 403}, {"GET", "/recover/", 403}, {"GET", "/recover/x", 403}, {"POST", "/recover", 403}, {"GET", "/ui/recover/begin", 403},
	} {
		if got := b.send(c.method, c.uri, nil); got.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.uri, got.Code, c.want)
		}
	}
	other := e.browser("198.51.100.40")
	if got := other.send("GET", "/recover", nil); got.Code != 403 {
		t.Errorf("another host: %d", got.Code)
	}
	// the window closes with the link's use
	e.rt.ui.recov.take(token)
	if got := b.send("GET", "/recover", nil); got.Code != 403 {
		t.Errorf("window closed: %d", got.Code)
	}
	// and it is not open at all without a console_url
	e2 := newEnv(t)
	e2.rt.ui.recov.issue()
	b2 := e2.browser("198.51.100.40")
	b2.host = "console.example.com"
	if got := b2.send("GET", "/recover", nil); got.Code != 403 {
		t.Errorf("no console_url: %d", got.Code)
	}
}

func TestConsoleSessionOfAPasskeyDecidesAsTheConsole(t *testing.T) {
	e, s, _, _ := consolePasskeyEnv(t, algES256)
	b := e.browser("198.51.100.77")
	req := b.knock("https://stats.example.com/x")
	rec := e.uiDo("POST", "/api/v1/decisions", s.o(withBody(map[string]any{"requestId": req.ID, "decision": "approve", "ttlSeconds": 3600, "scope": "app"})))
	if rec.Code != 200 {
		t.Fatalf("decide from the console: %d %s", rec.Code, rec.Body.String())
	}
	got := e.rt.st.reqByID(req.ID)
	if got == nil || got.DecidedBy != consoleActor {
		t.Fatalf("decidedBy: %+v", got)
	}
	// it is known by name, and a restart does not take the approval back
	if e.rt.st.approverNames()[consoleActor] != "Console" {
		t.Error("the console has no name in the history")
	}
	e.rt.st.mu.Lock()
	e.rt.st.revokeOrphans()
	e.rt.st.mu.Unlock()
	still := e.rt.st.reqByID(req.ID)
	if still == nil || still.Withdrawn {
		t.Error("an approval by the console was taken back as an orphan")
	}
}
