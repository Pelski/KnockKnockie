package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

const stateVersion = 1

var stateFiles = []struct {
	bit  uint8
	name string
}{{fDevices, "devices.json"}, {fSessions, "sessions.json"}, {fRequests, "requests.json"}, {fEntries, "entries.json"}, {fKeys, "keys.json"}, {fHooks, "webhooks.json"}, {fPasskeys, "passkeys.json"}}

type devicesFile struct {
	Version int       `json:"version"`
	Devices []*device `json:"devices"`
}
type sessionsFile struct {
	Version  int        `json:"version"`
	Sessions []*session `json:"sessions"`
}
type requestsFile struct {
	Version  int        `json:"version"`
	Requests []*request `json:"requests"`
}
type keysFile struct {
	Version int       `json:"version"`
	Keys    []*apiKey `json:"keys"`
}
type hooksFile struct {
	Version  int        `json:"version"`
	Webhooks []*hookRec `json:"webhooks"`
}
type entriesFile struct {
	Version int        `json:"version"`
	Entries []*attempt `json:"entries"`
}

// marshal renders one state file from the live state; the caller holds s.mu.
func (s *store) marshal(bit uint8) ([]byte, error) {
	switch bit {
	case fDevices:
		f := devicesFile{Version: stateVersion, Devices: make([]*device, 0, len(s.devices))}
		for _, d := range s.devices {
			f.Devices = append(f.Devices, d)
		}
		sort.Slice(f.Devices, func(i, j int) bool { return f.Devices[i].ID < f.Devices[j].ID })
		return json.Marshal(f)
	case fSessions:
		f := sessionsFile{Version: stateVersion, Sessions: make([]*session, 0, len(s.sessions))}
		for _, x := range s.sessions {
			f.Sessions = append(f.Sessions, x)
		}
		sort.Slice(f.Sessions, func(i, j int) bool { return f.Sessions[i].ID < f.Sessions[j].ID })
		return json.Marshal(f)
	case fRequests:
		f := requestsFile{Version: stateVersion, Requests: make([]*request, 0, len(s.reqs))}
		for _, r := range s.reqs {
			f.Requests = append(f.Requests, r)
		}
		sort.Slice(f.Requests, func(i, j int) bool { return f.Requests[i].ID < f.Requests[j].ID })
		return json.Marshal(f)
	case fKeys:
		f := keysFile{Version: stateVersion, Keys: make([]*apiKey, 0, len(s.keys))}
		for _, k := range s.keys {
			f.Keys = append(f.Keys, k)
		}
		sort.Slice(f.Keys, func(i, j int) bool { return f.Keys[i].ID < f.Keys[j].ID })
		return json.Marshal(f)
	case fHooks:
		f := hooksFile{Version: stateVersion, Webhooks: make([]*hookRec, 0, len(s.hooks))}
		for _, h := range s.hooks {
			f.Webhooks = append(f.Webhooks, h)
		}
		sort.Slice(f.Webhooks, func(i, j int) bool { return f.Webhooks[i].ID < f.Webhooks[j].ID })
		return json.Marshal(f)
	case fPasskeys:
		f := passkeysFile{Version: stateVersion, Passkeys: make([]*passkey, 0, len(s.passkeys))}
		for _, p := range s.passkeys {
			f.Passkeys = append(f.Passkeys, p)
		}
		sort.Slice(f.Passkeys, func(i, j int) bool { return f.Passkeys[i].ID < f.Passkeys[j].ID })
		return json.Marshal(f)
	default:
		f := entriesFile{Version: stateVersion, Entries: make([]*attempt, 0, len(s.attempts))}
		for _, a := range s.attempts {
			f.Entries = append(f.Entries, a)
		}
		sort.Slice(f.Entries, func(i, j int) bool { return f.Entries[i].ID < f.Entries[j].ID })
		return json.Marshal(f)
	}
}

// persist writes the files in mask, each atomically. Marshalling and writing happen under saveMu so an older
// snapshot can never overwrite a newer one. A failed write leaves the file marked dirty for the next try. The
// revocations kept in memory (removed devices and keys, ended sessions) are forgotten only when no file they touched
// waits for the disk any more, not when the first of those files is written.
func (s *store) persist(mask uint8) error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	var first error
	defer func() { s.saveFailing.Store(first != nil) }()
	for _, f := range stateFiles {
		if mask&f.bit == 0 {
			continue
		}
		s.mu.Lock()
		s.dirty &^= f.bit
		s.pending &^= f.bit // an urgent change marked from here on keeps the file pending
		s.inflight |= f.bit
		data, err := s.marshal(f.bit)
		s.mu.Unlock()
		if err == nil {
			err = writeFileAtomic(filepath.Join(s.dir, f.name), data)
		}
		s.mu.Lock()
		s.inflight &^= f.bit
		if err == nil {
			s.settle()
		} else {
			s.dirty |= f.bit
			s.pending |= f.bit
		}
		s.mu.Unlock()
		if err != nil {
			s.log.log("state_error", "file", f.name, "error", err.Error())
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// saveIfNeeded writes the files that changed since they were last written.
func (s *store) saveIfNeeded() error {
	s.mu.Lock()
	mask := s.dirty
	s.mu.Unlock()
	if mask == 0 {
		return nil
	}
	return s.persist(mask)
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	fail := func(e error) error {
		tmp.Close()
		os.Remove(name)
		return e
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(err)
	}
	if err := tmp.Sync(); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return err
	}
	// make the rename itself durable
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// setAside moves an unreadable file out of the way so it can be inspected, never silently overwritten.
func (s *store) setAside(path string, cause error) error {
	bad := path + ".corrupt-" + strconv.FormatInt(s.now().Unix(), 10)
	if err := os.Rename(path, bad); err != nil {
		return fmt.Errorf("%s is unreadable (%v) and cannot be set aside: %w", filepath.Base(path), cause, err)
	}
	s.log.log("state_corrupt", "file", filepath.Base(path), "error", cause.Error(), "movedTo", filepath.Base(bad))
	return nil
}

func readState(path string, v any, version func() int) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot read %s: %w", filepath.Base(path), err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return true, err
	}
	if version() != stateVersion {
		return true, fmt.Errorf("unsupported state version %d", version())
	}
	return true, nil
}

// load restores the state. A file that cannot be parsed is set aside and treated as empty; if the devices or the
// sessions file is damaged, no session is restored (nobody could end them), so the server starts closed, never open.
func (s *store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	var closed bool

	var df devicesFile
	if found, err := readState(filepath.Join(s.dir, "devices.json"), &df, func() int { return df.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "devices.json"), err); e != nil {
			return e
		}
		closed = true
		df = devicesFile{}
	}
	for _, d := range df.Devices {
		if d == nil {
			continue
		}
		pub, raw, err := parsePublicKey(d.PublicKey)
		if err != nil || keyIDOf(raw) != d.KeyID || d.ID == "" || s.byKey[d.KeyID] != nil {
			s.log.log("state_skipped", "file", "devices.json", "id", d.ID)
			continue
		}
		d.pub = pub
		if d.PassHosts == nil {
			d.PassHosts = []string{}
		}
		s.devices[d.ID] = d
		s.byKey[d.KeyID] = d
	}

	var sf sessionsFile
	if found, err := readState(filepath.Join(s.dir, "sessions.json"), &sf, func() int { return sf.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "sessions.json"), err); e != nil {
			return e
		}
		closed = true
		sf = sessionsFile{}
	}
	if closed && len(sf.Sessions) > 0 {
		s.log.log("state_closed", "reason", "devices or sessions file was damaged; no session is restored", "dropped", len(sf.Sessions))
		sf = sessionsFile{}
		s.dirty |= fSessions
	}
	for _, x := range sf.Sessions {
		if x == nil || x.ID == "" || x.TokenHash == "" || !now.Before(x.ExpiresAt) {
			continue
		}
		x.reportedAt = x.LastSeenAt
		s.sessions[x.ID] = x
		s.byToken[x.TokenHash] = x
	}

	var rf requestsFile
	if found, err := readState(filepath.Join(s.dir, "requests.json"), &rf, func() int { return rf.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "requests.json"), err); e != nil {
			return e
		}
		rf = requestsFile{}
	}
	for _, r := range rf.Requests {
		if r == nil || r.ID == "" || r.TicketHash == "" {
			continue
		}
		s.reqs[r.ID] = r
		s.byTicket[r.TicketHash] = r
		if r.State == "pending" && now.Before(r.ExpiresAt) {
			s.byIP[limitKey(r.IP)] = r
		}
	}

	var ef entriesFile
	if found, err := readState(filepath.Join(s.dir, "entries.json"), &ef, func() int { return ef.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "entries.json"), err); e != nil {
			return e
		}
		ef = entriesFile{}
	}
	for _, a := range ef.Entries {
		if a != nil && a.ID != "" {
			s.attempts[a.ID] = a
		}
	}
	var kf keysFile
	if found, err := readState(filepath.Join(s.dir, "keys.json"), &kf, func() int { return kf.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "keys.json"), err); e != nil {
			return e
		}
		kf = keysFile{} // no key works: closed, never open
		s.degraded = append(s.degraded, "keys.json was damaged and set aside: no API key works until new ones are made, and what the old keys approved has been taken back")
	}
	for _, k := range kf.Keys {
		if k != nil && len(k.ID) == keyIDLen && k.SecretHash != "" && len(s.keys) < maxKeys {
			s.keys[k.ID] = k
		}
	}
	var hf hooksFile
	if found, err := readState(filepath.Join(s.dir, "webhooks.json"), &hf, func() int { return hf.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "webhooks.json"), err); e != nil {
			return e
		}
		hf = hooksFile{}
		s.degraded = append(s.degraded, "webhooks.json was damaged and set aside: no webhook is delivered until they are added again")
	}
	for _, h := range hf.Webhooks {
		if h != nil && h.ID != "" && len(s.hooks) < maxHooks {
			s.hooks[h.ID] = h
		}
	}
	var pf passkeysFile
	if found, err := readState(filepath.Join(s.dir, "passkeys.json"), &pf, func() int { return pf.Version }); err != nil {
		if !found {
			return err
		}
		if e := s.setAside(filepath.Join(s.dir, "passkeys.json"), err); e != nil {
			return e
		}
		pf = passkeysFile{}
		s.degraded = append(s.degraded, "passkeys.json was damaged and set aside: no passkey exists, so the console signs in with an admin API key once and asks for a new passkey (or run knockknockie passkeys reset)")
	}
	for _, p := range pf.Passkeys {
		if p == nil || p.ID == "" || len(s.passkeys) >= maxPasskeys {
			continue
		}
		raw, err := b64.DecodeString(p.PublicKey)
		if err == nil {
			p.key, err = parseCOSEKey(raw)
		}
		if err != nil || p.key.alg != p.Alg || p.CredentialID == "" {
			s.log.log("state_skipped", "file", "passkeys.json", "id", p.ID)
			continue
		}
		s.passkeys[p.ID] = p
	}
	s.publishHooks()
	s.revokeOrphans()
	s.log.log("state_loaded", "devices", len(s.devices), "sessions", len(s.sessions), "requests", len(s.reqs), "entries", len(s.attempts))
	return nil
}

// openStateDir creates the directory (0700), takes an exclusive lock on it and loads the ticket key. The lock is held
// for the life of the process: two servers on one directory would overwrite each other's files.
func openStateDir(dir string, log *logger) (lock *os.File, ticketKey []byte, err error) {
	return openStateDirAs(dir, log, os.Geteuid())
}

// stateFileNames are what the server writes into its directory.
var stateFileNames = []string{"devices.json", "sessions.json", "requests.json", "entries.json", "keys.json", "webhooks.json", "passkeys.json", "settings.json", "push.json", "ticket.key"}

// openStateDirAs is openStateDir for the server user uid. Whoever can write in the directory can swap devices.json for
// their own key, so the directory must be ours and private:
//   - not owned by the server's user: refused, and never chmod'ed (it is not ours to change);
//   - open to group or others (it is ours): refused when it already holds state files (one may have been planted while
//     it was open: check them, chmod 700 yourself, start again); otherwise tightened to 0700 and the old mode logged.
func openStateDirAs(dir string, log *logger, uid int) (lock *os.File, ticketKey []byte, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	st, err := os.Stat(dir)
	if err != nil {
		return nil, nil, err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && int(sys.Uid) != uid {
		return nil, nil, fmt.Errorf("state directory %s is owned by uid %d, not by the user the server runs as (uid %d): it is not ours to trust or to change; point state_dir at a directory of this user", dir, sys.Uid, uid)
	}
	if mode := st.Mode().Perm(); mode&0o077 != 0 {
		for _, n := range stateFileNames {
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				return nil, nil, fmt.Errorf("state directory %s is open to others (mode %o) and already holds %s: it may have been tampered with while it was open; inspect it, run chmod 700 on it, and start again", dir, mode, n)
			}
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return nil, nil, fmt.Errorf("state directory %s is open to others (mode %o) and cannot be made private: %w", dir, mode, err)
		}
		log.log("state_dir_tightened", "dir", dir, "was", fmt.Sprintf("%o", mode), "now", "700")
	}
	// leftovers of a write that was interrupted
	if old, _ := filepath.Glob(filepath.Join(dir, ".tmp-*")); len(old) > 0 {
		for _, f := range old {
			os.Remove(f)
		}
	}
	lock, err = os.OpenFile(filepath.Join(dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, nil, fmt.Errorf("another knockknockie already uses %s", dir)
	}
	kp := filepath.Join(dir, "ticket.key")
	if b, err := os.ReadFile(kp); err == nil {
		if k, err := hex.DecodeString(string(b)); err == nil && len(k) == 32 {
			return lock, k, nil
		}
	}
	// No usable key: make one. Tickets issued before are void; pending requests wait for their browsers no more.
	k := randBytes(32)
	if err := writeFileAtomic(kp, []byte(hex.EncodeToString(k))); err != nil {
		lock.Close()
		return nil, nil, err
	}
	return lock, k, nil
}

// revokeOrphans takes back what an integration key approved when the key no longer exists (its record is gone or the
// file was damaged): nobody could revoke it any more. The caller holds s.mu.
func (s *store) revokeOrphans() {
	known := func(by string) bool {
		id, isKey := strings.CutPrefix(by, keyApproverTag)
		return !isKey || id == consoleKeyID || s.keys[id] != nil
	}
	for _, sess := range s.sessions {
		kept := sess.Grants[:0:0]
		for _, g := range sess.Grants {
			if known(g.ApprovedBy) {
				kept = append(kept, g)
			}
		}
		switch {
		case len(kept) == len(sess.Grants):
		case len(kept) == 0:
			delete(s.sessions, sess.ID)
			delete(s.byToken, sess.TokenHash)
			s.dirty |= fSessions
			s.log.log("session_ended", "id", sess.ID, "reason", "approver removed")
		default:
			sess.Grants = kept
			sess.ExpiresAt = sess.latest()
			s.dirty |= fSessions
		}
	}
	for _, r := range s.reqs {
		if r.State == "approved" && !r.Consumed && !r.Withdrawn && !known(r.DecidedBy) {
			r.Withdrawn = true
			s.dirty |= fRequests
		}
	}
}

// degradedList says what the server started without: damaged files that were set aside.
func (s *store) degradedList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]string{}, s.degraded...)
	if s.set != nil && s.set.degraded != "" {
		out = append(out, s.set.degraded)
	}
	return out
}
