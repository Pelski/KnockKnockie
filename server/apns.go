package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apnsProduction = "https://api.push.apple.com"
	apnsSandbox    = "https://api.sandbox.push.apple.com"
	// Apple refuses tokens older than an hour and a refresh more often than every 20 minutes.
	apnsTokenLife = 50 * time.Minute
)

// parseP8 reads an APNs authentication key (PKCS#8 PEM, P-256).
func parseP8(s string) (*ecdsa.PrivateKey, error) {
	blk, _ := pem.Decode([]byte(s))
	if blk == nil {
		return nil, fmt.Errorf("not a PEM file (expected the contents of the AuthKey_XXXX.p8 file)")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("not a PKCS#8 key: %v", err)
	}
	ec, ok := k.(*ecdsa.PrivateKey)
	if !ok || ec.Curve.Params().Name != "P-256" {
		return nil, fmt.Errorf("not a P-256 key")
	}
	return ec, nil
}

// signES256 signs a JWT signing input with a P-256 key: raw r||s, base64url.
func signES256(key *ecdsa.PrivateKey, input string) (string, error) {
	h := sha256.Sum256([]byte(input))
	r, s, err := ecdsa.Sign(rand.Reader, key, h[:])
	if err != nil {
		return "", err
	}
	sig := append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	return b64.EncodeToString(sig), nil
}

type apns struct {
	key                     *ecdsa.PrivateKey
	keyID, teamID, bundleID string
	defaultEnv              string
	client                  *http.Client
	production, sandbox     string // base URLs, replaceable in tests
	now                     func() time.Time

	mu      sync.Mutex
	token   string
	tokenAt time.Time
}

func newAPNs(cfg *config) (*apns, error) {
	k, err := parseP8(cfg.APNsKey)
	if err != nil {
		return nil, err
	}
	return &apns{
		key: k, keyID: cfg.APNsKeyID, teamID: cfg.APNsTeamID, bundleID: cfg.APNsBundleID, defaultEnv: cfg.APNsEnvironment,
		client:     &http.Client{Timeout: pushTimeout, Transport: &http.Transport{ForceAttemptHTTP2: true, TLSHandshakeTimeout: 10 * time.Second, MaxIdleConns: 2, IdleConnTimeout: 90 * time.Second}, CheckRedirect: noRedirect},
		production: apnsProduction, sandbox: apnsSandbox, now: time.Now,
	}, nil
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// jwt returns the cached provider token, minting a new one when it is older than apnsTokenLife.
func (a *apns) jwt(force bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if !force && a.token != "" && now.Sub(a.tokenAt) < apnsTokenLife {
		return a.token, nil
	}
	hdr, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": a.keyID})
	claims, _ := json.Marshal(map[string]any{"iss": a.teamID, "iat": now.Unix()})
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(claims)
	sig, err := signES256(a.key, input)
	if err != nil {
		return "", err
	}
	a.token, a.tokenAt = input+"."+sig, now
	return a.token, nil
}

func apnsPayload(m pushMessage) ([]byte, error) {
	if m.Test { // a plain alert: the app has nothing to decide about it
		return json.Marshal(map[string]any{"aps": map[string]any{"alert": map[string]string{"title": m.Title, "body": m.Body}, "sound": "default"}})
	}
	knock := map[string]string{
		"requestId": m.RequestID, "challenge": m.Challenge, "code": m.Code, "host": m.Host, "ip": m.IP,
		"expiresAt": iso(m.ExpiresAt), "deviceId": m.DeviceID, "appId": m.AppID, "appName": m.AppName,
	}
	if m.Server != "" {
		knock["server"] = m.Server
	}
	return json.Marshal(map[string]any{
		"aps": map[string]any{
			"alert":     map[string]string{"title": m.Title, "body": m.Body},
			"sound":     "default",
			"category":  "knock",
			"thread-id": m.Host,
		},
		"knock": knock,
	})
}

func (a *apns) send(ctx context.Context, tgt pushTarget, m pushMessage) error {
	payload, err := apnsPayload(m)
	if err != nil {
		return err
	}
	base := a.production
	env := tgt.Reg.Environment
	if env == "" {
		env = a.defaultEnv
	}
	if env == "sandbox" {
		base = a.sandbox
	}
	for attempt := 0; attempt < 2; attempt++ {
		tok, err := a.jwt(attempt > 0)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/3/device/"+tgt.Reg.Token, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("authorization", "bearer "+tok)
		req.Header.Set("apns-topic", a.bundleID)
		req.Header.Set("apns-push-type", "alert")
		req.Header.Set("apns-priority", "10")
		req.Header.Set("apns-expiration", strconv.FormatInt(m.ExpiresAt.Unix(), 10))
		// A test notification belongs to no request, and APNs refuses an empty collapse id (400 InvalidCollapseId).
		if m.RequestID != "" {
			req.Header.Set("apns-collapse-id", m.RequestID)
		}
		req.Header.Set("content-type", "application/json")
		resp, err := a.client.Do(req)
		if err != nil {
			return err
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return nil
		}
		var e struct {
			Reason string `json:"reason"`
		}
		json.Unmarshal(body, &e)
		switch {
		case resp.StatusCode == http.StatusGone, e.Reason == "Unregistered", e.Reason == "BadDeviceToken", e.Reason == "DeviceTokenNotForTopic":
			return errDeadToken
		case e.Reason == "ExpiredProviderToken" && attempt == 0:
			continue // mint a fresh token once
		}
		return fmt.Errorf("apns answered %d %s", resp.StatusCode, strings.TrimSpace(e.Reason))
	}
	return fmt.Errorf("apns refused the provider token")
}
