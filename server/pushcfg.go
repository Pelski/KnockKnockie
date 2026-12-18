package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Push credentials can come from the configuration (then they are fixed, like every setting set that way) or be
// uploaded in the console. The uploaded ones live in their own file, push.json, mode 0600, next to the other state;
// no API ever returns them, only what identifies them (key id, project id).

type apnsCreds struct {
	Key         string `json:"key"`
	KeyID       string `json:"keyId"`
	TeamID      string `json:"teamId"`
	BundleID    string `json:"bundleId"`
	Environment string `json:"environment"`
}

type fcmCreds struct {
	ServiceAccount string `json:"serviceAccount"`
}

type pushFile struct {
	Version int        `json:"version"`
	APNs    *apnsCreds `json:"apns,omitempty"`
	FCM     *fcmCreds  `json:"fcm,omitempty"`
}

var (
	reAPNsID  = regexp.MustCompile(`^[A-Za-z0-9]{10}$`)
	reBundle  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,153}[A-Za-z0-9])?$`)
	errNoPush = errors.New("no push registration")
)

type pushStore struct {
	cfg    *config
	log    *logger
	pusher *pusher
	path   string

	mu    sync.Mutex // serialises changes; creds is read under it
	creds pushFile
}

func newPushStore(cfg *config, log *logger, p *pusher) *pushStore {
	return &pushStore{cfg: cfg, log: log, pusher: p, path: filepath.Join(cfg.StateDir, "push.json")}
}

// load reads push.json (absent is fine) and brings the providers in line. A damaged file stops the start: silently
// running without notifications is worse than a clear error.
func (ps *pushStore) load() error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	b, err := os.ReadFile(ps.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(b, &ps.creds); err != nil {
			return fmt.Errorf("%s is damaged (%v): restore it or remove it and upload the push credentials again", ps.path, err)
		}
	}
	return ps.rebuildLocked()
}

// rebuildLocked makes the providers from the configuration and, for what it does not set, the uploaded credentials.
func (ps *pushStore) rebuildLocked() error {
	provs, err := buildProviders(ps.cfg)
	if err != nil {
		return err
	}
	if provs["apns"] == nil && ps.creds.APNs != nil {
		c := *ps.cfg
		c.APNsKey, c.APNsKeyID, c.APNsTeamID, c.APNsBundleID, c.APNsEnvironment = ps.creds.APNs.Key, ps.creds.APNs.KeyID, ps.creds.APNs.TeamID, ps.creds.APNs.BundleID, ps.creds.APNs.Environment
		a, err := newAPNs(&c)
		if err != nil {
			return fmt.Errorf("uploaded APNs key: %w", err)
		}
		provs["apns"] = a
	}
	if provs["fcm"] == nil && ps.creds.FCM != nil {
		c := *ps.cfg
		c.FCMServiceAccount = ps.creds.FCM.ServiceAccount
		f, err := newFCM(&c)
		if err != nil {
			return fmt.Errorf("uploaded FCM service account: %w", err)
		}
		provs["fcm"] = f
	}
	ps.pusher.setProviders(provs)
	return nil
}

func (ps *pushStore) saveLocked() error {
	if ps.creds.APNs == nil && ps.creds.FCM == nil {
		if err := os.Remove(ps.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	ps.creds.Version = 1
	b, err := json.Marshal(ps.creds)
	if err != nil {
		return err
	}
	return writeFileAtomic(ps.path, b)
}

type pushProviderView struct {
	Configured  bool    `json:"configured"`
	Source      *string `json:"source"` // "config" (fixed) or "console"
	Fixed       bool    `json:"fixed"`
	KeyID       *string `json:"keyId,omitempty"`
	TeamID      *string `json:"teamId,omitempty"`
	BundleID    *string `json:"bundleId,omitempty"`
	Environment *string `json:"environment,omitempty"`
	ProjectID   *string `json:"projectId,omitempty"`
	ClientEmail *string `json:"clientEmail,omitempty"`
}

type pushStatus struct {
	APNs pushProviderView `json:"apns"`
	FCM  pushProviderView `json:"fcm"`
}

// status says what is configured and where it came from; the credentials themselves never leave.
func (ps *pushStore) status() pushStatus {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	var out pushStatus
	cfg := ps.cfg
	switch {
	case cfg.APNsKey != "":
		out.APNs = pushProviderView{Configured: true, Source: strPtr("config"), Fixed: true, KeyID: strPtr(cfg.APNsKeyID), TeamID: strPtr(cfg.APNsTeamID), BundleID: strPtr(cfg.APNsBundleID), Environment: strPtr(cfg.APNsEnvironment)}
	case ps.creds.APNs != nil:
		c := ps.creds.APNs
		out.APNs = pushProviderView{Configured: true, Source: strPtr("console"), KeyID: strPtr(c.KeyID), TeamID: strPtr(c.TeamID), BundleID: strPtr(c.BundleID), Environment: strPtr(c.Environment)}
	}
	switch {
	case cfg.FCMServiceAccount != "":
		out.FCM = pushProviderView{Configured: true, Source: strPtr("config"), Fixed: true}
		if sa, err := parseServiceAccount(cfg.FCMServiceAccount); err == nil {
			out.FCM.ProjectID, out.FCM.ClientEmail = strPtr(sa.ProjectID), strPtr(sa.ClientEmail)
		}
	case ps.creds.FCM != nil:
		out.FCM = pushProviderView{Configured: true, Source: strPtr("console")}
		if sa, err := parseServiceAccount(ps.creds.FCM.ServiceAccount); err == nil {
			out.FCM.ProjectID, out.FCM.ClientEmail = strPtr(sa.ProjectID), strPtr(sa.ClientEmail)
		}
	}
	return out
}

// validate returns the problems with uploaded APNs details, by field.
func (c *apnsCreds) validate() map[string]string {
	bad := map[string]string{}
	c.Key, c.KeyID, c.TeamID, c.BundleID = strings.TrimSpace(c.Key), strings.TrimSpace(c.KeyID), strings.TrimSpace(c.TeamID), strings.TrimSpace(c.BundleID)
	if c.Environment == "" {
		c.Environment = "production"
	}
	if _, err := parseP8(c.Key); err != nil {
		bad["key"] = "not an APNs authentication key (.p8): " + err.Error()
	}
	if !reAPNsID.MatchString(c.KeyID) {
		bad["keyId"] = "the key id is 10 letters and digits"
	}
	if !reAPNsID.MatchString(c.TeamID) {
		bad["teamId"] = "the team id is 10 letters and digits"
	}
	if !reBundle.MatchString(c.BundleID) {
		bad["bundleId"] = "not a bundle id (for example com.example.knockie)"
	}
	if c.Environment != "production" && c.Environment != "sandbox" {
		bad["environment"] = "production or sandbox"
	}
	return bad
}

func (ps *pushStore) setAPNs(c apnsCreds) (map[string]string, error) {
	if bad := c.validate(); len(bad) > 0 {
		return bad, nil
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.cfg.APNsKey != "" {
		return nil, errFixed
	}
	old := ps.creds.APNs
	ps.creds.APNs = &c
	if err := ps.commitLocked(func() { ps.creds.APNs = old }); err != nil {
		return nil, err
	}
	ps.log.log("push_credentials_set", "provider", "apns", "keyId", c.KeyID)
	return nil, nil
}

func (ps *pushStore) setFCM(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	sa, err := parseServiceAccount(raw)
	if err != nil {
		return map[string]string{"serviceAccount": "not a Firebase service account file: " + err.Error()}, nil
	}
	if sa.TokenURI != fcmTokenURI { // the server will post a signed assertion there: never to an address a file names
		return map[string]string{"serviceAccount": "token_uri must be " + fcmTokenURI}, nil
	}
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.cfg.FCMServiceAccount != "" {
		return nil, errFixed
	}
	old := ps.creds.FCM
	ps.creds.FCM = &fcmCreds{ServiceAccount: raw}
	if err := ps.commitLocked(func() { ps.creds.FCM = old }); err != nil {
		return nil, err
	}
	ps.log.log("push_credentials_set", "provider", "fcm")
	return nil, nil
}

func (ps *pushStore) remove(provider string) error {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	switch provider {
	case "apns":
		if ps.cfg.APNsKey != "" {
			return errFixed
		}
		old := ps.creds.APNs
		ps.creds.APNs = nil
		if err := ps.commitLocked(func() { ps.creds.APNs = old }); err != nil {
			return err
		}
	case "fcm":
		if ps.cfg.FCMServiceAccount != "" {
			return errFixed
		}
		old := ps.creds.FCM
		ps.creds.FCM = nil
		if err := ps.commitLocked(func() { ps.creds.FCM = old }); err != nil {
			return err
		}
	}
	ps.log.log("push_credentials_removed", "provider", provider)
	return nil
}

// commitLocked writes the file and rebuilds the providers; on failure it undoes the change so memory and disk agree.
func (ps *pushStore) commitLocked(undo func()) error {
	if err := ps.saveLocked(); err != nil {
		undo()
		return err
	}
	if err := ps.rebuildLocked(); err != nil {
		undo()
		_ = ps.saveLocked()
		_ = ps.rebuildLocked()
		return err
	}
	return nil
}

// pushTestResult is the provider's real answer to a test notification.
type pushTestResult struct {
	OK       bool   `json:"ok"`
	Provider string `json:"provider"`
	Answer   string `json:"answer"`
}

// sendTest sends a test notification to one paired phone through its provider and reports what the provider said.
func (p *pusher) sendTest(ctx context.Context, deviceID string) (pushTestResult, error) {
	tgt, ok := p.st.pushTargetFor(deviceID)
	if !ok {
		return pushTestResult{}, errNoPush
	}
	res := pushTestResult{Provider: tgt.Reg.Provider}
	prov := p.provider(tgt.Reg.Provider)
	if prov == nil {
		res.Answer = "This server has no " + providerLabel(tgt.Reg.Provider) + " credentials, so it cannot reach this phone"
		return res, nil
	}
	name := p.cfg.ServerName
	if name == "" {
		name = "KnockKnockie"
	}
	now := p.now()
	m := pushMessage{
		Test: true, DeviceID: tgt.DeviceID, Title: "Test notification", Body: "This came from " + name + ". Notifications work.",
		CreatedAt: now, ExpiresAt: now.Add(pushTimeout),
	}
	c, cancel := context.WithTimeout(ctx, pushTimeout)
	defer cancel()
	switch err := prov.send(c, tgt, m); {
	case err == nil:
		res.OK, res.Answer = true, providerLabel(tgt.Reg.Provider)+" accepted the notification"
	case errors.Is(err, errDeadToken):
		p.st.dropPush(tgt.DeviceID, tgt.Reg.Token)
		res.Answer = providerLabel(tgt.Reg.Provider) + " says this phone's registration is no longer valid; open the app once so it registers again"
	default:
		res.Answer = providerLabel(tgt.Reg.Provider) + ": " + errText(err)
	}
	p.log.log("push_test", "provider", tgt.Reg.Provider, "device", tgt.DeviceID, "ok", res.OK)
	return res, nil
}

func providerLabel(p string) string {
	switch p {
	case "apns":
		return "APNs"
	case "fcm":
		return "FCM"
	}
	return p
}
