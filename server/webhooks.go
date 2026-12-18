package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Webhooks tell other software what the gate does. Every delivery is signed (HMAC-SHA256 over timestamp + "." + body),
// has a 5 s timeout, never follows a redirect, and is retried for at most 10 minutes. Only an administrator can set a
// URL, and even then the connection refuses link-local and cloud-metadata addresses, checked on the address actually
// connected to (so a name that resolves there later does not help).

const (
	hookQueue       = 1000
	hookWorkers     = 4
	hookTimeout     = 5 * time.Second
	hookRetryWindow = 10 * time.Minute
	hookLogKeep     = 20
	hookMaxURL      = 500
)

var hookEvents = []string{
	"request.created", "request.decided", "request.expired", "request.undone", "session.created", "session.ended", "device.paired", "device.removed",
}

// hookRetryDelays are the waits before the 2nd..6th attempt.
var hookRetryDelays = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second, 2 * time.Minute, 5 * time.Minute}

type delivery struct {
	ID      string `json:"id"`
	Event   string `json:"event"`
	At      string `json:"at"`
	Status  int    `json:"status"` // HTTP status, 0 when there was no response
	OK      bool   `json:"ok"`
	Attempt int    `json:"attempt"`
	Error   string `json:"error,omitempty"`
}

type hookJob struct {
	hookID  string
	id      string
	event   string
	body    []byte
	attempt int
	first   time.Time
}

type webhooks struct {
	st    *store
	log   *logger
	now   func() time.Time
	https *http.Client
	plain *http.Client

	q           chan hookJob
	outstanding atomic.Int32
	ctx         context.Context
	wg          sync.WaitGroup
	delays      []time.Duration
	after       func(d time.Duration, f func()) // time.AfterFunc; tests replace it

	mu   sync.Mutex
	logs map[string][]delivery
}

func newWebhooks(st *store, log *logger) *webhooks {
	return &webhooks{
		st: st, log: log, now: st.now, https: newHookClient(false), plain: newHookClient(true), q: make(chan hookJob, hookQueue),
		delays: hookRetryDelays, ctx: context.Background(), logs: map[string][]delivery{},
		after: func(d time.Duration, f func()) { time.AfterFunc(d, f) },
	}
}

var (
	errHookAddr  = errors.New("address not allowed for a webhook")
	errHookPlain = errors.New("plain http is only allowed to loopback and private addresses")
)

// blockedHookIP: addresses no webhook may reach, whoever configured it.
func blockedHookIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, p := range metadataPrefixes {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

var metadataPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.100.100.200/32"), // Alibaba Cloud
	netip.MustParsePrefix("192.0.0.192/32"),     // Oracle Cloud (old)
	netip.MustParsePrefix("fd00:ec2::/32"),      // AWS (IPv6)
}

func privateOrLoopback(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate()
}

func newHookClient(plainHTTP bool) *http.Client {
	d := &net.Dialer{
		Timeout: hookTimeout,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return errHookAddr
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || blockedHookIP(ip) {
				return errHookAddr
			}
			if plainHTTP && !privateOrLoopback(ip) {
				return errHookPlain
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:       hookTimeout,
		CheckRedirect: noRedirect,
		Transport: &http.Transport{
			Proxy: nil, DialContext: d.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: hookTimeout,
			ResponseHeaderTimeout: hookTimeout, MaxResponseHeaderBytes: 16 << 10,
		},
	}
}

// validateHookURL checks what can be checked without connecting.
func validateHookURL(raw string) error {
	if raw == "" || len(raw) > hookMaxURL {
		return fmt.Errorf("url: 1-%d characters", hookMaxURL)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return errors.New("url: not a URL with a host")
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return errors.New("url: must be https (or http to a loopback or private address)")
	}
	if u.User != nil {
		return errors.New("url: no user name or password in the URL; the secret signs every delivery")
	}
	if u.Fragment != "" {
		return errors.New("url: no fragment")
	}
	for _, c := range raw {
		if c <= 0x20 || c == 0x7f {
			return errors.New("url: no spaces or control characters")
		}
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		if blockedHookIP(ip) {
			return errors.New("url: link-local and cloud metadata addresses are refused")
		}
		if u.Scheme == "http" && !privateOrLoopback(ip) {
			return errors.New("url: plain http is only allowed to loopback and private addresses; use https")
		}
	}
	return nil
}

func validHookEvents(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, errors.New("events: at least one of " + fmt.Sprint(hookEvents))
	}
	have := map[string]bool{}
	for _, e := range in {
		ok := false
		for _, v := range hookEvents {
			ok = ok || e == v
		}
		if !ok {
			return nil, fmt.Errorf("events: %q is not one of %v", e, hookEvents)
		}
		have[e] = true
	}
	var out []string
	for _, v := range hookEvents {
		if have[v] {
			out = append(out, v)
		}
	}
	return out, nil
}

func newHookSecret() string { return "whsec_" + base64.RawURLEncoding.EncodeToString(randBytes(32)) }

func validHookSecret(s string) bool { return len(s) >= 16 && len(s) <= 200 && validTokenish(s) }

func validTokenish(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// start runs the workers until ctx ends.
func (w *webhooks) start(ctx context.Context) {
	w.ctx = ctx
	for i := 0; i < hookWorkers; i++ {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-w.q:
					w.run(j)
				}
			}
		}()
	}
}

func (w *webhooks) wait() { w.wg.Wait() }

type envelope struct {
	ID    string `json:"id"`
	Event string `json:"event"`
	At    string `json:"at"`
	Data  any    `json:"data"`
}

// emit queues one event for every webhook that wants it. It never blocks (the store calls it under its lock) and
// never fails the action that raised the event.
func (w *webhooks) emit(event string, data any) {
	hooks := w.st.hookSnapshot()
	var body []byte
	id := ""
	for _, h := range hooks {
		wants := false
		for _, e := range h.Events {
			wants = wants || e == event
		}
		if !wants {
			continue
		}
		if body == nil {
			id = newUUID()
			b, err := json.Marshal(envelope{ID: id, Event: event, At: iso(w.now()), Data: data})
			if err != nil {
				w.log.log("webhook_error", "hookEvent", event, "error", err.Error())
				return
			}
			body = b
		}
		w.enqueue(hookJob{hookID: h.ID, id: id, event: event, body: body, first: w.now()})
	}
}

func (w *webhooks) enqueue(j hookJob) {
	if w.outstanding.Add(1) > hookQueue {
		w.outstanding.Add(-1)
		w.log.log("webhook_dropped", "webhook", j.hookID, "hookEvent", j.event, "reason", "queue full")
		return
	}
	select {
	case w.q <- j:
	default:
		w.outstanding.Add(-1)
		w.log.log("webhook_dropped", "webhook", j.hookID, "hookEvent", j.event, "reason", "queue full")
	}
}

// run makes one attempt and schedules the next when it failed.
func (w *webhooks) run(j hookJob) {
	h, ok := w.st.hookByID(j.hookID)
	if !ok { // removed since: nothing more is sent
		w.outstanding.Add(-1)
		return
	}
	j.attempt++
	d := w.attempt(h, j)
	w.record(h.ID, d)
	if d.OK {
		w.outstanding.Add(-1)
		return
	}
	i := j.attempt - 1
	if i >= len(w.delays) || w.now().Add(w.delays[i]).Sub(j.first) > hookRetryWindow || w.ctx.Err() != nil {
		w.log.log("webhook_failed", "webhook", h.ID, "hookEvent", j.event, "attempts", j.attempt)
		w.outstanding.Add(-1)
		return
	}
	w.after(w.delays[i], func() {
		select {
		case w.q <- j:
		default:
			w.outstanding.Add(-1)
			w.log.log("webhook_dropped", "webhook", j.hookID, "hookEvent", j.event, "reason", "queue full")
		}
	})
}

// attempt sends one signed POST. The error text never holds the URL.
func (w *webhooks) attempt(h hookRec, j hookJob) delivery {
	d := delivery{ID: j.id, Event: j.event, At: iso(w.now()), Attempt: j.attempt}
	client := w.https
	if u, err := url.Parse(h.URL); err == nil && u.Scheme == "http" {
		client = w.plain
	}
	ts := strconv.FormatInt(w.now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(h.Secret))
	mac.Write([]byte(ts + "."))
	mac.Write(j.body)
	req, err := http.NewRequestWithContext(w.ctx, http.MethodPost, h.URL, bytes.NewReader(j.body))
	if err != nil {
		d.Error = "bad URL"
		return d
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "KnockKnockie/"+version)
	req.Header.Set("X-KK-Timestamp", ts)
	req.Header.Set("X-KK-Event", j.event)
	req.Header.Set("X-KK-Delivery", j.id)
	req.Header.Set("X-KK-Signature", "v1="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := client.Do(req)
	if err != nil {
		d.Error = errText(err)
		return d
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	d.Status = resp.StatusCode
	d.OK = resp.StatusCode >= 200 && resp.StatusCode < 300
	if !d.OK {
		d.Error = "HTTP " + strconv.Itoa(resp.StatusCode)
	}
	return d
}

func (w *webhooks) record(id string, d delivery) {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := append(w.logs[id], d)
	if len(l) > hookLogKeep {
		l = l[len(l)-hookLogKeep:]
	}
	w.logs[id] = l
}

// deliveries returns the last results for one webhook, newest first.
func (w *webhooks) deliveries(id string) []delivery {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.logs[id]
	out := make([]delivery, 0, len(l))
	for i := len(l) - 1; i >= 0; i-- {
		out = append(out, l[i])
	}
	return out
}

// forget drops the log of a removed webhook.
func (w *webhooks) forget(id string) {
	w.mu.Lock()
	delete(w.logs, id)
	w.mu.Unlock()
}

// test sends one webhook.test event now, without retries, and returns the result.
func (w *webhooks) test(h hookRec) delivery {
	id := newUUID()
	body, _ := json.Marshal(envelope{ID: id, Event: "webhook.test", At: iso(w.now()), Data: map[string]string{"webhookId": h.ID}})
	d := w.attempt(h, hookJob{id: id, event: "webhook.test", body: body, attempt: 1})
	w.record(h.ID, d)
	return d
}
