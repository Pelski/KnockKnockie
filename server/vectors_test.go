package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The vectors are copied into both apps' tests: the server must accept exactly what they were made from.
func TestVectors(t *testing.T) {
	v := loadVectors(t)
	pub, raw, err := parsePublicKey(v.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if keyIDOf(raw) != v.KeyID || vectorSigner(t).id != v.KeyID || vectorSigner(t).pub != v.PublicKey {
		t.Fatal("key id or the private test key does not match the public key")
	}
	kinds := map[string]bool{}
	for _, c := range v.Cases {
		kinds[c.Kind] = true
		built := vectorMessage(t, c.Kind, c.Parts)
		if built != c.Message {
			t.Errorf("%s: message builder gives %q, vector says %q", c.Name, built, c.Message)
		}
		if strings.HasSuffix(c.Message, "\n") {
			t.Errorf("%s: trailing newline", c.Name)
		}
		if !verifySig(pub, c.Message, c.Signature) {
			t.Errorf("%s: signature does not verify", c.Name)
		}
		if verifySig(pub, c.Message+"x", c.Signature) || verifySig(pub, c.Message, strings.Repeat("A", 86)) {
			t.Errorf("%s: verification accepts garbage", c.Name)
		}
		if s, ok := v.HighS[c.Name]; ok && !verifySig(pub, c.Message, s) {
			t.Errorf("%s: the high-s form must verify too", c.Name)
		}
	}
	for _, k := range []string{"api", "pair", "decision", "end", "end_all", "pass"} {
		if !kinds[k] {
			t.Errorf("no vector for %s", k)
		}
	}
	if len(v.HighS) < 2 {
		t.Error("high-s vectors missing")
	}
}

func partString(t *testing.T, p map[string]any, k string) string {
	s, ok := p[k].(string)
	if !ok {
		t.Fatalf("part %s is not a string: %v", k, p[k])
	}
	return s
}

// optString is a part that may be absent ("").
func optString(p map[string]any, k string) string {
	s, _ := p[k].(string)
	return s
}

func partInt(t *testing.T, p map[string]any, k string) int64 {
	f, ok := p[k].(float64)
	if !ok {
		t.Fatalf("part %s is not a number: %v", k, p[k])
	}
	return int64(f)
}

func vectorMessage(t *testing.T, kind string, p map[string]any) string {
	switch kind {
	case "api":
		sum := sha256.Sum256([]byte(partString(t, p, "body")))
		return apiMessage(partString(t, p, "keyId"), partInt(t, p, "timestamp"), partString(t, p, "nonce"), partString(t, p, "method"), partString(t, p, "path"), hex.EncodeToString(sum[:]))
	case "pair":
		return pairMessage(partString(t, p, "keyId"), partString(t, p, "token"))
	case "decision":
		return decisionMessage(partString(t, p, "requestId"), partString(t, p, "challenge"), partString(t, p, "decision"), partInt(t, p, "ttlSeconds"),
			partString(t, p, "scope"), partString(t, p, "appId"), partString(t, p, "host"), partString(t, p, "ip"), partString(t, p, "code"), optString(p, "bind"))
	case "end":
		return endMessage(partString(t, p, "sessionId"), partString(t, p, "challenge"))
	case "undo":
		return undoMessage(partString(t, p, "requestId"), partString(t, p, "challenge"))
	case "end_grant":
		return endGrantMessage(partString(t, p, "sessionId"), partString(t, p, "challenge"), partString(t, p, "appId"))
	case "end_all":
		return endAllMessage(partInt(t, p, "timestamp"))
	case "pass":
		return passMessage(partString(t, p, "keyId"), partInt(t, p, "timestamp"), partString(t, p, "host"))
	}
	t.Fatalf("unknown kind %s", kind)
	return ""
}

// The header values in the vectors are what a client puts on the wire; the server must parse them.
func TestVectorHeadersAreAcceptedByTheServer(t *testing.T) {
	v := loadVectors(t)
	e := newEnv(t)
	// pair the vector key (the test environment already did: its phone is the vector key)
	for _, c := range v.Cases {
		switch c.Kind {
		case "api":
			parts := strings.Split(c.Header, ".")
			if len(parts) != 5 || parts[1] != v.KeyID || parts[3] != partString(t, c.Parts, "nonce") || parts[4] != c.Signature {
				t.Errorf("%s: header %q", c.Name, c.Header)
			}
			// the request of the vector, with the clock at the vector's time, passes authentication
			e.clk.t = timeUnix(partInt(t, c.Parts, "timestamp"))
			e.rt.api.nonce = newNonceCache(e.clk.Now, nonceLife, 100)
			body := partString(t, c.Parts, "body")
			req := httptest.NewRequest(partString(t, c.Parts, "method"), partString(t, c.Parts, "path"), strings.NewReader(body))
			req.RemoteAddr = "198.51.100.200:5000"
			req.Header.Set("X-KK-Auth", c.Header)
			req.Header.Set("Content-Type", "application/json")
			rec := e.do(req)
			if rec.Code == 401 {
				t.Errorf("%s: the server refused the vector's own request", c.Name)
			}
			if c.Name == "api_get" && rec.Code != 200 {
				t.Errorf("api_get: %d", rec.Code)
			}
		case "pass":
			e.pair(randomSigner(t), "x", "ios", false) // noise
			// the pass header of the vector verifies for the vector key when that key may pass the host
			d := mustDevice(t, e, e.phone)
			e.rt.st.mu.Lock()
			e.rt.st.byKey[d.KeyID].PassHosts = []string{"api.example.com"}
			e.rt.st.mu.Unlock()
			if !e.rt.gate.passValid(c.Header, "api.example.com", timeUnix(partInt(t, c.Parts, "timestamp"))) {
				t.Errorf("pass vector rejected")
			}
			if e.rt.gate.passValid(c.Header, "other.example.com", timeUnix(partInt(t, c.Parts, "timestamp"))) {
				t.Errorf("pass vector accepted for another host")
			}
		}
	}
}

func TestVectorDots(t *testing.T) {
	v := loadVectors(t)
	if len(v.Dots) == 0 {
		t.Fatal("no dots vectors")
	}
	for _, d := range v.Dots {
		got := dotCells(d.RequestID, d.Code)
		if len(got) != len(d.Cells) {
			t.Fatalf("%s: %d digits", d.Code, len(got))
		}
		for i := range got {
			if len(got[i]) != int(d.Code[i]-'0') {
				t.Errorf("code %s digit %d: %d lit cells", d.Code, i, len(got[i]))
			}
			seen := map[int]bool{}
			for k, c := range got[i] {
				if c != d.Cells[i][k] || c < 0 || c > 8 || seen[c] {
					t.Errorf("code %s digit %d: cells %v, want %v", d.Code, i, got[i], d.Cells[i])
				}
				seen[c] = true
			}
		}
	}
	// the dots of a request never change, and differ between requests
	a, b := dotCells("id-1", "47"), dotCells("id-1", "47")
	c := dotCells("id-2", "47")
	if mustJSON(a) != mustJSON(b) || mustJSON(a) == mustJSON(c) {
		t.Error("dots must be fixed per request and vary between requests")
	}
	if len(dotCells("x", "00")[0]) != 0 || len(dotCells("x", "99")[1]) != 9 {
		t.Error("0 lights nothing, 9 lights everything")
	}
}

func TestSignaturesBothHalvesOfS(t *testing.T) {
	s := randomSigner(t)
	_, _, _ = parsePublicKey(s.pub)
	pub, _, _ := parsePublicKey(s.pub)
	msg := "kk-end-all-v1\n" + strconv.Itoa(testStart)
	for _, high := range []bool{false, true} {
		for i := 0; i < 5; i++ {
			if !verifySig(pub, msg, s.signForm(msg, true, high)) {
				t.Fatalf("high=%v rejected", high)
			}
		}
	}
	for name, sig := range map[string]string{"short": "AAAA", "not base64": "!!!!", "empty": "", "long": strings.Repeat("A", 90), "zeros": strings.Repeat("A", 86)} {
		if verifySig(pub, msg, sig) {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestParsePublicKeyRejects(t *testing.T) {
	s := randomSigner(t)
	raw, _ := b64.DecodeString(s.pub)
	for name, in := range map[string]string{
		"empty": "", "short": b64.EncodeToString(raw[:64]), "compressed": b64.EncodeToString(append([]byte{2}, raw[1:33]...)),
		"wrong prefix": b64.EncodeToString(append([]byte{5}, raw[1:]...)), "padded": s.pub + "=", "long": b64.EncodeToString(append(raw, 0)),
		"standard alphabet": strings.NewReplacer("-", "+", "_", "/").Replace(s.pub) + "=",
	} {
		if _, _, err := parsePublicKey(in); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, err := parsePublicKey(s.pub); err != nil {
		t.Fatal(err)
	}
}
