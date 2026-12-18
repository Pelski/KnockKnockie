package main

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// errDeadToken tells the dispatcher that the provider will never deliver to this token again.
var errDeadToken = errors.New("push token is no longer valid")

// pushMessage is one knock as the providers see it: texts already rendered, data for the notification action.
type pushMessage struct {
	RequestID, Challenge, Code, Host, IP, Country string
	UserAgent, Path, DeviceID                     string
	CreatedAt, ExpiresAt                          time.Time
	Title, Body                                   string
	Server                                        string // public API URL, may be empty
	AppID, AppName                                string
	Test                                          bool // a test notification: no knock data, nothing to approve
}

type pushTarget struct {
	DeviceID string
	Reg      pushReg
}

// provider delivers to one device registration (APNs, FCM).
type provider interface {
	send(ctx context.Context, tgt pushTarget, m pushMessage) error
}

const (
	pushQueue   = 256
	pushWorkers = 4
	pushTimeout = 20 * time.Second
)

// pusher sends a notification for every new request, once, to every device that may approve. Failures are logged
// and never reach the visitor; tokens the provider says are dead are forgotten.
type pusher struct {
	pmu       sync.RWMutex
	providers map[string]provider // by registration provider name (replaced as a whole, under pmu)
	cfg       *config
	st        *store
	log       *logger
	now       func() time.Time

	q  chan request
	wg sync.WaitGroup
}

func newPusher(cfg *config, st *store, log *logger, providers map[string]provider) *pusher {
	return &pusher{providers: providers, cfg: cfg, st: st, log: log, now: st.now, q: make(chan request, pushQueue)}
}

// enabled reports whether anything can be delivered at all.
func (p *pusher) enabled() bool {
	p.pmu.RLock()
	defer p.pmu.RUnlock()
	return len(p.providers) > 0
}

func (p *pusher) provider(name string) provider {
	p.pmu.RLock()
	defer p.pmu.RUnlock()
	return p.providers[name]
}

// providerNames lists the providers that can deliver, sorted.
func (p *pusher) providerNames() []string {
	p.pmu.RLock()
	defer p.pmu.RUnlock()
	out := make([]string, 0, len(p.providers))
	for k := range p.providers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (p *pusher) setProviders(m map[string]provider) {
	p.pmu.Lock()
	p.providers = m
	p.pmu.Unlock()
}

// start runs the workers until ctx ends.
func (p *pusher) start(ctx context.Context) {
	for i := 0; i < pushWorkers; i++ {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case r := <-p.q:
					p.deliver(ctx, r)
				}
			}
		}()
	}
}

func (p *pusher) wait() { p.wg.Wait() }

// notify queues a request; it never blocks the gate. A full queue drops the push (and says so).
func (p *pusher) notify(r request) {
	if !p.enabled() {
		return
	}
	select {
	case p.q <- r:
	default:
		p.log.log("push_dropped", "request", r.ID, "reason", "queue full")
	}
}

// fillTemplate replaces {name} placeholders in one pass, so a value that looks like a placeholder stays text.
// errText is an error without the URL a transport error carries: webhook URLs can hold secrets and APNs URLs hold the
// device token.
func errText(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

func fillTemplate(t string, vars map[string]string) string {
	pairs := make([]string, 0, 2*len(vars))
	for k, v := range vars {
		pairs = append(pairs, "{"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(t)
}

// compose renders the configured title and body. Empty segments between " · " are dropped, so a request with no
// known client or country does not leave dangling separators.
func (p *pusher) compose(r request) (title, body string) {
	where := r.IP
	if r.Country != "" {
		where += " (" + r.Country + ")"
	}
	vars := map[string]string{
		"host": r.Host, "app": r.AppName, "code": r.Code, "client": clientOf(r.UserAgent).label(), "ip": r.IP, "country": r.Country, "where": where,
	}
	title = strings.TrimSpace(fillTemplate(p.st.eff().PushTitle, vars))
	var parts []string
	for _, seg := range strings.Split(fillTemplate(p.st.eff().PushBody, vars), " · ") {
		if seg = strings.TrimSpace(seg); seg != "" {
			parts = append(parts, seg)
		}
	}
	return title, strings.Join(parts, " · ")
}

func (p *pusher) deliver(ctx context.Context, r request) {
	title, body := p.compose(r)
	m := pushMessage{
		RequestID: r.ID, Challenge: r.Challenge, Code: r.Code, Host: r.Host, IP: r.IP, Country: r.Country,
		UserAgent: r.UserAgent, Path: r.Path, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Title: title, Body: body,
		Server: p.cfg.PublicURL, AppID: r.AppID, AppName: r.AppName,
	}
	for _, tgt := range p.st.pushTargets() {
		prov := p.provider(tgt.Reg.Provider)
		if prov == nil {
			continue
		}
		if !r.ExpiresAt.After(p.now()) {
			return // nobody can answer it any more
		}
		mm := m
		mm.DeviceID = tgt.DeviceID
		c, cancel := context.WithTimeout(ctx, pushTimeout)
		err := prov.send(c, tgt, mm)
		cancel()
		switch {
		case err == nil:
			p.log.log("push_sent", "provider", tgt.Reg.Provider, "device", tgt.DeviceID, "request", r.ID)
		case errors.Is(err, errDeadToken):
			p.st.dropPush(tgt.DeviceID, tgt.Reg.Token)
		default:
			p.log.log("push_failed", "provider", tgt.Reg.Provider, "device", tgt.DeviceID, "request", r.ID, "error", errText(err))
		}
	}
}

// buildProviders makes the configured providers.
func buildProviders(cfg *config) (map[string]provider, error) {
	provs := map[string]provider{}
	if cfg.APNsKey != "" {
		a, err := newAPNs(cfg)
		if err != nil {
			return nil, err
		}
		provs["apns"] = a
	}
	if cfg.FCMServiceAccount != "" {
		f, err := newFCM(cfg)
		if err != nil {
			return nil, err
		}
		provs["fcm"] = f
	}
	return provs, nil
}
