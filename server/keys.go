package main

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Integration API keys. A key is "kk_<id>_<secret>": the id (12 hex characters) names the key and is not secret; the
// secret is 256 random bits. Only a hash of the secret is stored, so nobody can read a key back, the server's own
// state files included. The secret is shown once, at creation.

const (
	maxKeys        = 50
	keyIDLen       = 12
	keySecretLen   = 43 // 32 bytes, unpadded base64url
	keyTouchEvery  = time.Minute
	scopeRead      = "read"
	scopeRelay     = "relay"
	scopeApprove   = "approve"
	scopeAdmin     = "admin"
	maxKeyNameLen  = 60
	keyApproverTag = "key:"
)

var validScopes = []string{scopeRead, scopeRelay, scopeApprove, scopeAdmin}

type apiKey struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Scopes     []string  `json:"scopes"`
	SecretHash string    `json:"secretHash"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

// hasExact: the scope is listed (no implication).
func (k *apiKey) hasExact(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// has reports whether the key may do what scope allows; admin includes read, nothing else.
func (k *apiKey) has(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope || s == scopeAdmin && scope == scopeRead {
			return true
		}
	}
	return false
}

type keyView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Scopes     []string `json:"scopes"`
	CreatedAt  string   `json:"createdAt"`
	LastUsedAt *string  `json:"lastUsedAt"`
}

func (k *apiKey) view() keyView {
	return keyView{ID: k.ID, Name: k.Name, Scopes: append([]string{}, k.Scopes...), CreatedAt: iso(k.CreatedAt), LastUsedAt: isoPtr(k.LastUsedAt)}
}

// approverID is how an approval by this key is recorded (decidedBy, approvedBy).
func (k *apiKey) approverID() string { return keyApproverTag + k.ID }

func validKeyName(n string) bool {
	return n != "" && len(n) <= maxKeyNameLen && cleanName(n)
}

// checkScopes normalises a scope list (valid, unique, at least one, in a fixed order).
func checkScopes(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("scopes: at least one of %s", strings.Join(validScopes, ", "))
	}
	have := map[string]bool{}
	for _, s := range in {
		ok := false
		for _, v := range validScopes {
			ok = ok || s == v
		}
		if !ok {
			return nil, fmt.Errorf("scopes: %q is not one of %s", s, strings.Join(validScopes, ", "))
		}
		have[s] = true
	}
	var out []string
	for _, v := range validScopes {
		if have[v] {
			out = append(out, v)
		}
	}
	return out, nil
}

// parseKeyToken splits "kk_<id>_<secret>" and checks the shapes only.
func parseKeyToken(tok string) (id, secret string, ok bool) {
	rest, found := strings.CutPrefix(tok, "kk_")
	if !found || len(rest) != keyIDLen+1+keySecretLen || rest[keyIDLen] != '_' {
		return "", "", false
	}
	id, secret = rest[:keyIDLen], rest[keyIDLen+1:]
	if _, err := hex.DecodeString(id); err != nil || strings.ToLower(id) != id {
		return "", "", false
	}
	if b, err := base64.RawURLEncoding.DecodeString(secret); err != nil || len(b) != 32 {
		return "", "", false
	}
	return id, secret, true
}

// dummyHash is compared against when the id is unknown, so a wrong id and a wrong secret cost the same.
var dummyHash = sha256hex("no such key")

// authKey finds the key a bearer token names. The answer is the same for an unknown id, a wrong secret and a removed
// key; the comparison takes the same time.
func (s *store) authKey(tok string) (apiKey, bool) {
	id, secret, ok := parseKeyToken(tok)
	if !ok {
		return apiKey{}, false
	}
	hash := sha256hex(secret)
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.keys[id]
	want := dummyHash
	if k != nil {
		want = k.SecretHash
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) != 1 || k == nil {
		return apiKey{}, false
	}
	if now := s.now(); now.Sub(k.LastUsedAt) >= keyTouchEvery {
		k.LastUsedAt = now
		s.dirty |= fKeys // not urgent: the last-used time is informational
	}
	cp := *k
	cp.Scopes = append([]string{}, k.Scopes...)
	return cp, true
}

// keyByID returns a copy of a key (for a signed-in UI session, which holds the id and not the secret).
func (s *store) keyByID(id string) (apiKey, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := s.keys[id]
	if k == nil {
		return apiKey{}, false
	}
	cp := *k
	cp.Scopes = append([]string{}, k.Scopes...)
	return cp, true
}

// createKey makes a key and returns its token, the only time the secret exists outside a hash.
func (s *store) createKey(name string, scopes []string) (apiKey, string, error) {
	if !validKeyName(name) {
		return apiKey{}, "", fmt.Errorf("name: 1-%d characters without control characters", maxKeyNameLen)
	}
	scopes, err := checkScopes(scopes)
	if err != nil {
		return apiKey{}, "", err
	}
	secret := base64.RawURLEncoding.EncodeToString(randBytes(32))
	k := &apiKey{ID: hex.EncodeToString(randBytes(keyIDLen / 2)), Name: name, Scopes: scopes, SecretHash: sha256hex(secret), CreatedAt: s.now()}
	var full error
	werr := s.mutate(func() {
		if len(s.keys) >= maxKeys {
			full = fmt.Errorf("at most %d keys; remove one first", maxKeys)
			return
		}
		s.keys[k.ID] = k
		s.mark(fKeys, true)
		s.log.log("key_created", "id", k.ID, "scopes", strings.Join(scopes, ","))
	})
	if full != nil {
		return apiKey{}, "", full
	}
	if werr != nil {
		return apiKey{}, "", werr
	}
	return *k, "kk_" + k.ID + "_" + secret, nil
}

// removeKey deletes a key and takes back what it approved: sessions it let in and approvals nobody collected. The
// error is a failed write (the key could then come back after a restart).
func (s *store) removeKey(id string) (bool, error) {
	found := false
	err := s.mutate(func() {
		k := s.keys[id]
		if k == nil {
			found = s.removedKeys[id] // removed earlier but not yet durable: a retry still answers
			return
		}
		found = true
		s.removedKeys[id] = true
		delete(s.keys, id)
		s.mark(fKeys, true)
		s.revokeBy(keyApproverTag + id)
		s.log.log("key_removed", "id", id)
	})
	if found {
		s.hub.kick(keyApproverTag + id)
	}
	return found, err
}

func (s *store) listKeys() []keyView {
	s.mu.Lock()
	list := make([]*apiKey, 0, len(s.keys))
	for _, k := range s.keys {
		list = append(list, k)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].CreatedAt.Before(list[j].CreatedAt)
		}
		return list[i].ID < list[j].ID
	})
	out := make([]keyView, 0, len(list))
	for _, k := range list {
		out = append(out, k.view())
	}
	s.mu.Unlock()
	return out
}

// ---- webhook records ----

const maxHooks = 20

type hookRec struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Secret    string    `json:"secret"`
	Events    []string  `json:"events"`
	CreatedAt time.Time `json:"createdAt"`
}

// publishHooks makes the current list visible to the delivery engine without taking the store lock (events are
// raised while it is held). The caller holds s.mu.
func (s *store) publishHooks() {
	list := make([]hookRec, 0, len(s.hooks))
	for _, h := range s.hooks {
		list = append(list, *h)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	s.hookList.Store(&list)
}

func (s *store) hookSnapshot() []hookRec {
	if p := s.hookList.Load(); p != nil {
		return *p
	}
	return nil
}

func (s *store) listHooks() []hookRec {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]hookRec, 0, len(s.hooks))
	for _, h := range s.hooks {
		out = append(out, *h)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (s *store) hookByID(id string) (hookRec, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h := s.hooks[id]; h != nil {
		return *h, true
	}
	return hookRec{}, false
}

// putHook adds (id == "") or replaces a webhook; the record is already validated.
func (s *store) putHook(h hookRec) (hookRec, string, error) {
	code := ""
	err := s.mutate(func() {
		if h.ID == "" {
			if len(s.hooks) >= maxHooks {
				code = "too_many"
				return
			}
			h.ID, h.CreatedAt = newUUID(), s.now()
		} else if s.hooks[h.ID] == nil {
			code = "unknown_webhook"
			return
		} else {
			h.CreatedAt = s.hooks[h.ID].CreatedAt
		}
		cp := h
		s.hooks[h.ID] = &cp
		s.publishHooks()
		s.mark(fHooks, true)
		s.log.log("webhook_saved", "id", h.ID) // never the URL: it can be a capability
	})
	return h, code, err
}

func (s *store) removeHook(id string) (bool, error) {
	found := false
	err := s.mutate(func() {
		if s.hooks[id] == nil {
			return
		}
		found = true
		delete(s.hooks, id)
		s.publishHooks()
		s.mark(fHooks, true)
		s.log.log("webhook_removed", "id", id)
	})
	return found, err
}
