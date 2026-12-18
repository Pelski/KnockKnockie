package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"testing"
)

// TestWriteVectors regenerates testdata/vectors.json. It is skipped unless KK_WRITE_VECTORS=1: the file is
// committed and copied into both apps' tests, so it only changes on purpose. The messages here are built with
// plain string formatting, independently of crypto.go, which TestVectors then checks against the file.
func TestWriteVectors(t *testing.T) {
	if os.Getenv("KK_WRITE_VECTORS") != "1" {
		t.Skip("set KK_WRITE_VECTORS=1 to regenerate testdata/vectors.json")
	}
	// A fixed, public test key: the private scalar is derived from a published phrase. Never use it for anything real.
	seed := sha256.Sum256([]byte("knockknockie public test vector key v1"))
	c := elliptic.P256()
	d := new(big.Int).SetBytes(seed[:])
	d.Mod(d, new(big.Int).Sub(c.Params().N, big.NewInt(1)))
	d.Add(d, big.NewInt(1))
	x, y := c.ScalarBaseMult(d.FillBytes(make([]byte, 32)))
	priv := &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: c, X: x, Y: y}, D: d}
	pubRaw := elliptic.Marshal(c, x, y)
	keyID := hex.EncodeToString(func() []byte { h := sha256.Sum256(pubRaw); return h[:] }())[:16]

	sign := func(msg string, high bool) string {
		h := sha256.Sum256([]byte(msg))
		for {
			r, s, err := ecdsa.Sign(rand.Reader, priv, h[:])
			if err != nil {
				t.Fatal(err)
			}
			half := new(big.Int).Rsh(c.Params().N, 1)
			isHigh := s.Cmp(half) > 0
			if isHigh != high {
				s = new(big.Int).Sub(c.Params().N, s) // the other, equally valid half
			}
			_ = r
			return b64.EncodeToString(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
		}
	}

	const (
		reqID     = "0b0f6c1e-5a55-4c7e-9d0a-3f1f2a6f9b11"
		challenge = "q83vEjRWeJCrze8SNFZ4kA"
		sessID    = "7d3c1f52-0f3e-4f0c-8a67-2f1f1c1c9a01"
		sessChal  = "AQIDBAUGBwgJCgsMDQ4PEA"
		nonce     = "AAECAwQFBgcICQoLDA0ODw"
		token     = "7WQ3H6N2K9XTA4B8VYZ0C1DFGM"
		ts        = int64(1765740000)
	)
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	type vcase struct {
		Name      string         `json:"name"`
		Kind      string         `json:"kind"`
		Parts     map[string]any `json:"parts"`
		Message   string         `json:"message"`
		Signature string         `json:"signature"`
		Header    string         `json:"header,omitempty"`
	}
	var cases []vcase
	add := func(name, kind string, parts map[string]any, msg string) vcase {
		v := vcase{Name: name, Kind: kind, Parts: parts, Message: msg, Signature: sign(msg, false)}
		cases = append(cases, v)
		return v
	}
	highS := map[string]string{}
	withHigh := func(v vcase) { highS[v.Name] = sign(v.Message, true) }

	body := `{"requestId":"` + reqID + `","decision":"approve","ttlSeconds":3600,"signature":"x"}`
	v := add("api_get", "api", map[string]any{"keyId": keyID, "timestamp": ts, "nonce": nonce, "method": "GET", "path": "/v1/state", "body": ""},
		fmt.Sprintf("kk-api-v1\n%s\n%d\n%s\nGET\n/v1/state\n%s", keyID, ts, nonce, sum("")))
	cases[len(cases)-1].Header = fmt.Sprintf("v1.%s.%d.%s.%s", keyID, ts, nonce, v.Signature)
	withHigh(v)
	v = add("api_post", "api", map[string]any{"keyId": keyID, "timestamp": ts, "nonce": nonce, "method": "POST", "path": "/v1/decisions?x=1", "body": body},
		fmt.Sprintf("kk-api-v1\n%s\n%d\n%s\nPOST\n/v1/decisions?x=1\n%s", keyID, ts, nonce, sum(body)))
	cases[len(cases)-1].Header = fmt.Sprintf("v1.%s.%d.%s.%s", keyID, ts, nonce, v.Signature)
	add("pair", "pair", map[string]any{"keyId": keyID, "token": token},
		fmt.Sprintf("kk-pair-v1\n%s\n%s", keyID, token))
	dec := func(name, decision string, ttl int64, scope, appID, host, ip, code string) vcase {
		return add(name, "decision", map[string]any{"requestId": reqID, "challenge": challenge, "decision": decision, "ttlSeconds": ttl, "scope": scope, "appId": appID, "host": host, "ip": ip, "code": code},
			fmt.Sprintf("kk-decision-v1\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s\n%s", reqID, challenge, decision, ttl, scope, appID, host, ip, code))
	}
	v = dec("approve_app", "approve", 28800, "app", "stats.example.com", "stats.example.com", "198.51.100.7", "47")
	withHigh(v)
	dec("approve_all", "approve", 3600, "all", "grafana", "stats.example.com", "198.51.100.7", "47")
	dec("approve_named_app", "approve", 3600, "app", "grafana", "stats.example.com", "198.51.100.7", "47")
	dec("deny", "deny", 0, "app", "stats.example.com", "stats.example.com", "198.51.100.7", "47")
	dec("approve_ipv6", "approve", 3600, "app", "id.example.com", "id.example.com", "2001:db8:8012:1010::82", "08")
	// an approval bound to the visitor's address or network: v2, the binding last
	decBind := func(name string, ttl int64, scope, appID, host, ip, code, bind string) vcase {
		return add(name, "decision", map[string]any{"requestId": reqID, "challenge": challenge, "decision": "approve", "ttlSeconds": ttl, "scope": scope, "appId": appID, "host": host, "ip": ip, "code": code, "bind": bind},
			fmt.Sprintf("kk-decision-v2\n%s\n%s\napprove\n%d\n%s\n%s\n%s\n%s\n%s\n%s", reqID, challenge, ttl, scope, appID, host, ip, code, bind))
	}
	decBind("approve_bind_address", 3600, "app", "grafana", "stats.example.com", "198.51.100.7", "47", "address")
	decBind("approve_bind_network_ipv6", 28800, "all", "id.example.com", "id.example.com", "2001:db8:8012:1010::82", "08", "network")
	add("end", "end", map[string]any{"sessionId": sessID, "challenge": sessChal},
		fmt.Sprintf("kk-end-v1\n%s\n%s", sessID, sessChal))
	add("end_grant", "end_grant", map[string]any{"sessionId": sessID, "challenge": sessChal, "appId": "grafana"},
		fmt.Sprintf("kk-end-grant-v1\n%s\n%s\ngrafana", sessID, sessChal))
	add("end_grant_all", "end_grant", map[string]any{"sessionId": sessID, "challenge": sessChal, "appId": "*"},
		fmt.Sprintf("kk-end-grant-v1\n%s\n%s\n*", sessID, sessChal))
	add("undo", "undo", map[string]any{"requestId": reqID, "challenge": challenge},
		fmt.Sprintf("kk-undo-v1\n%s\n%s", reqID, challenge))
	add("end_all", "end_all", map[string]any{"timestamp": ts},
		fmt.Sprintf("kk-end-all-v1\n%d", ts))
	v = add("pass", "pass", map[string]any{"keyId": keyID, "timestamp": ts, "host": "api.example.com"},
		fmt.Sprintf("kk-pass-v1\n%s\n%d\napi.example.com", keyID, ts))
	cases[len(cases)-1].Header = fmt.Sprintf("v1.%s.%d.%s", keyID, ts, v.Signature)

	type dots struct {
		RequestID string  `json:"requestId"`
		Code      string  `json:"code"`
		Cells     [][]int `json:"cells"`
	}
	var dd []dots
	for _, code := range []string{"47", "08", "90", "31"} {
		dd = append(dd, dots{reqID, code, dotCells(reqID, code)})
	}
	out := map[string]any{
		"description": "Public test vectors. privateKey is a TEST key (hex scalar) derived from a published phrase; never use it for anything real. publicKey is X9.63 uncompressed, base64url without padding. Signatures are raw r||s, base64url without padding. highS holds the high-s form of the named case's signature; both forms must verify.",
		"publicKey":   b64.EncodeToString(pubRaw), "keyId": keyID, "privateKey": hex.EncodeToString(d.FillBytes(make([]byte, 32))),
		"cases": cases, "highS": highS, "dots": dd,
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("testdata/vectors.json", append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}
