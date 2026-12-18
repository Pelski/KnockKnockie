package main

import (
	"encoding/json"
	"io"
	"os"
	"sync"
	"time"
)

// logger writes one JSON object per line. Callers must never pass cookies, tickets, session tokens, signatures,
// pairing tokens or secrets.
type logger struct {
	mu  sync.Mutex
	out io.Writer
	now func() time.Time
}

func newLogger(out io.Writer, now func() time.Time) *logger {
	if out == nil {
		out = os.Stdout
	}
	return &logger{out: out, now: now}
}

func (l *logger) log(event string, kv ...any) {
	m := map[string]any{"ts": l.now().UTC().Format(time.RFC3339), "event": event, "svc": "knockknockie"}
	for i := 0; i+1 < len(kv); i += 2 {
		if k, ok := kv[i].(string); ok {
			m[k] = kv[i+1]
		}
	}
	b, err := json.Marshal(m)
	if err != nil {
		return
	}
	b = append(b, '\n')
	l.mu.Lock()
	l.out.Write(b)
	l.mu.Unlock()
}

// logLimiter lets at most n lines a minute through, so a flood of bad requests cannot flood the log.
type logLimiter struct {
	mu    sync.Mutex
	n     int
	start time.Time
	count int
}

func (l *logLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.start) >= time.Minute {
		l.start, l.count = now, 0
	}
	l.count++
	return l.count <= l.n
}
