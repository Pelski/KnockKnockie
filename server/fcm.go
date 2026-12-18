package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fcmTokenURI is the only OAuth endpoint accepted for a service account uploaded in the console.
const fcmTokenURI = "https://oauth2.googleapis.com/token"

const fcmScope = "https://www.googleapis.com/auth/firebase.messaging"

type serviceAccount struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
	key         *rsa.PrivateKey
}

// parseServiceAccount reads a Firebase service account JSON file.
func parseServiceAccount(s string) (*serviceAccount, error) {
	var sa serviceAccount
	if err := json.Unmarshal([]byte(s), &sa); err != nil {
		return nil, fmt.Errorf("not valid JSON: %v", err)
	}
	if sa.ProjectID == "" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, fmt.Errorf("needs project_id, client_email and private_key")
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	if u, err := url.Parse(sa.TokenURI); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("token_uri must be an https URL")
	}
	if strings.ContainsAny(sa.ProjectID, "/?#% ") {
		return nil, fmt.Errorf("project_id is not valid")
	}
	blk, _ := pem.Decode([]byte(sa.PrivateKey))
	if blk == nil {
		return nil, fmt.Errorf("private_key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, fmt.Errorf("private_key is not PKCS#8: %v", err)
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("private_key is not an RSA key")
	}
	sa.key = rk
	return &sa, nil
}

type fcm struct {
	sa     *serviceAccount
	client *http.Client
	api    string // https://fcm.googleapis.com, replaceable in tests
	now    func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

func newFCM(cfg *config) (*fcm, error) {
	sa, err := parseServiceAccount(cfg.FCMServiceAccount)
	if err != nil {
		return nil, err
	}
	return &fcm{sa: sa, client: &http.Client{Timeout: pushTimeout, CheckRedirect: noRedirect}, api: "https://fcm.googleapis.com", now: time.Now}, nil
}

// accessToken returns the cached OAuth token, exchanging a signed RS256 assertion when it has (nearly) run out.
func (f *fcm) accessToken(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if f.token != "" && now.Before(f.expires.Add(-time.Minute)) {
		return f.token, nil
	}
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	claims, _ := json.Marshal(map[string]any{"iss": f.sa.ClientEmail, "scope": fcmScope, "aud": f.sa.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	input := b64.EncodeToString(hdr) + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.sa.key, crypto.SHA256, h[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {input + "." + b64.EncodeToString(sig)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oauth token endpoint answered %d", resp.StatusCode)
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", fmt.Errorf("oauth token endpoint sent no token")
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	f.token, f.expires = out.AccessToken, now.Add(time.Duration(out.ExpiresIn)*time.Second)
	return f.token, nil
}

// fcmData is the flat string map the Android app reads; the app builds the notification itself (data-only message).
func fcmData(m pushMessage) map[string]string {
	d := map[string]string{
		"requestId": m.RequestID, "challenge": m.Challenge, "code": m.Code, "host": m.Host, "ip": m.IP,
		"expiresAt": iso(m.ExpiresAt), "deviceId": m.DeviceID, "title": m.Title, "body": m.Body,
		"appId": m.AppID, "appName": m.AppName,
	}
	if m.Country != "" {
		d["country"] = m.Country
	}
	if m.Server != "" {
		d["server"] = m.Server
	}
	return d
}

func (f *fcm) send(ctx context.Context, tgt pushTarget, m pushMessage) error {
	tok, err := f.accessToken(ctx)
	if err != nil {
		return err
	}
	ttl := int64(m.ExpiresAt.Sub(f.now()) / time.Second)
	if ttl < 1 {
		ttl = 1
	}
	if m.Test { // a display message the system shows by itself: the app has nothing to decide about it
		payload, err := json.Marshal(map[string]any{"message": map[string]any{
			"token":        tgt.Reg.Token,
			"notification": map[string]string{"title": m.Title, "body": m.Body},
			"android":      map[string]any{"priority": "HIGH"},
		}})
		if err != nil {
			return err
		}
		return f.post(ctx, tok, payload)
	}
	payload, err := json.Marshal(map[string]any{"message": map[string]any{
		"token": tgt.Reg.Token,
		"data":  fcmData(m),
		"android": map[string]any{
			"priority":     "HIGH",
			"ttl":          strconv.FormatInt(ttl, 10) + "s",
			"collapse_key": m.RequestID,
		},
	}})
	if err != nil {
		return err
	}
	return f.post(ctx, tok, payload)
}

// post sends one prepared message and reads the answer.
func (f *fcm) post(ctx context.Context, tok string, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.api+"/v1/projects/"+url.PathEscape(f.sa.ProjectID)+"/messages:send", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return nil
	case resp.StatusCode == http.StatusNotFound, bytes.Contains(body, []byte("UNREGISTERED")),
		resp.StatusCode == http.StatusBadRequest && bytes.Contains(body, []byte("registration token")):
		return errDeadToken
	case resp.StatusCode == http.StatusUnauthorized:
		f.mu.Lock()
		f.token = "" // the cached token was refused: mint a new one next time
		f.mu.Unlock()
	}
	return fmt.Errorf("fcm answered %d", resp.StatusCode)
}
