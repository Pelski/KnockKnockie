package main

import (
	"context"
	"fmt"
	"io"
	stdlog "log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const (
	maxGateConns = 1000
	maxAPIConns  = 1000
)

// limitListener bounds the number of open connections, so a flood of idle ones cannot exhaust file descriptors.
type limitListener struct {
	net.Listener
	sem chan struct{}
}

func newLimitListener(l net.Listener, n int) net.Listener {
	return &limitListener{Listener: l, sem: make(chan struct{}, n)}
}

func (l *limitListener) Accept() (net.Conn, error) {
	l.sem <- struct{}{}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &limitConn{Conn: c, release: func() { <-l.sem }}, nil
}

type limitConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// runtime holds the parts of a running server; tests build it directly.
type runtime struct {
	cfg    *config
	log    *logger
	st     *store
	gate   *gate
	api    *api
	pusher *pusher
	admin  *admin
	hooks  *webhooks
	integ  *integ
	ui     *ui
	lock   *os.File
	push   *pushStore
	setup  *setupToken
}

// newRuntime builds everything that does not listen: state (loaded), pages, gate, API, push, admin.
func newRuntime(cfg *config, log *logger, now func() time.Time) (*runtime, error) {
	lock, ticketKey, err := openStateDir(cfg.StateDir, log)
	if err != nil {
		return nil, err
	}
	first := firstStart(cfg.StateDir)
	st := newStore(cfg, now, log, cfg.StateDir)
	if err := st.load(); err != nil {
		lock.Close()
		return nil, err
	}
	if err := st.set.load(); err != nil {
		lock.Close()
		return nil, err
	}
	st.set.onSet = st.hub.poke
	provs, err := buildProviders(cfg)
	if err != nil {
		lock.Close()
		return nil, err
	}
	rt := &runtime{cfg: cfg, log: log, st: st, lock: lock}
	rt.pusher = newPusher(cfg, st, log, provs)
	rt.push = newPushStore(cfg, log, rt.pusher)
	if err := rt.push.load(); err != nil {
		lock.Close()
		return nil, err
	}
	rt.gate = newGate(cfg, st, log, ticketKey)
	rt.gate.onNew = rt.pusher.notify
	rt.api = newAPI(cfg, st, log)
	rt.admin = newAdmin(cfg, st, log, rt.pusher)
	rt.hooks = newWebhooks(st, log)
	st.emit = rt.hooks.emit
	rt.integ = &integ{a: rt.api, adm: rt.admin, st: st, cfg: cfg, log: log, hooks: rt.hooks}
	rt.api.integ = rt.integ
	rt.admin.integ = rt.integ
	rt.ui = newUI(cfg, st, rt.integ, log)
	rt.setup = newSetupToken(cfg, st, log, first)
	rt.ui.setupTok, rt.gate.setup = rt.setup, rt.setup
	rt.admin.recov, rt.gate.recov = rt.ui.recov, rt.ui.recov
	rt.integ.push, rt.integ.gate = rt.push, rt.gate
	return rt, nil
}

func (rt *runtime) close() {
	rt.st.persist(fDevices | fSessions | fRequests | fEntries)
	rt.lock.Close()
}

func httpServer(h http.Handler, ctx context.Context, header, read, write time.Duration, maxHeader int) *http.Server {
	return &http.Server{
		Handler: h, ReadHeaderTimeout: header, ReadTimeout: read, WriteTimeout: write, IdleTimeout: 60 * time.Second,
		MaxHeaderBytes: maxHeader, ErrorLog: stdlog.New(io.Discard, "", 0),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
}

// serve runs the server until SIGINT/SIGTERM.
func serve(cfg *config, warns []string) error {
	log := newLogger(os.Stdout, time.Now)
	rt, err := newRuntime(cfg, log, time.Now)
	if err != nil {
		return err
	}
	defer rt.close()
	for _, w := range warns {
		log.log("config_warning", "message", w)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	gateLn, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("gate listener: %w", err)
	}
	gateSrv := httpServer(rt.gate, ctx, 5*time.Second, 10*time.Second, 10*time.Second, 64<<10)
	errc := make(chan error, 4)
	go func() { errc <- gateSrv.Serve(newLimitListener(gateLn, maxGateConns)) }()
	servers := []*http.Server{gateSrv}

	if cfg.APIListen != "" {
		apiLn, err := net.Listen("tcp", cfg.APIListen)
		if err != nil {
			return fmt.Errorf("api listener: %w", err)
		}
		apiSrv := httpServer(rt.api, ctx, 5*time.Second, 15*time.Second, 15*time.Second, 16<<10)
		go func() { errc <- apiSrv.Serve(newLimitListener(apiLn, maxAPIConns)) }()
		servers = append(servers, apiSrv)
	}

	if cfg.AdminListen != "" {
		uiLn, err := net.Listen("tcp", cfg.AdminListen)
		if err != nil {
			return fmt.Errorf("admin listener: %w", err)
		}
		uiSrv := httpServer(rt.ui, ctx, 5*time.Second, 15*time.Second, 15*time.Second, 16<<10)
		go func() { errc <- uiSrv.Serve(newLimitListener(uiLn, maxAPIConns)) }()
		servers = append(servers, uiSrv)
	}

	adminSrv, err := rt.admin.listen(ctx, cfg.socketPath())
	if err != nil {
		return fmt.Errorf("admin socket: %w", err)
	}
	go func() { errc <- <-adminSrv.err }()
	defer adminSrv.close()

	rt.pusher.start(ctx)
	rt.hooks.start(ctx)
	go rt.housekeeping(ctx)

	rt.setup.announce(os.Stderr)
	providers := rt.pusher.providerNames()
	log.log("start", "version", version, "listen", cfg.Listen, "api", cfg.APIListen, "admin", cfg.AdminListen, "domain", cfg.CookieDomain,
		"proxySecret", cfg.ProxySecret != "", "push", providers)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(sctx); err != nil {
			s.Close()
		}
	}
	log.log("stop")
	return nil
}

// housekeeping sweeps expired state every 2 s and writes changed files every 5 s.
func (rt *runtime) housekeeping(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			rt.st.sweep()
			if n++; n%3 == 0 {
				rt.st.saveIfNeeded()
			}
		}
	}
}
