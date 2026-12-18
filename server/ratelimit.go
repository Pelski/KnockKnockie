package main

import (
	"sort"
	"sync"
	"time"
)

// windowLimiter counts events per key in fixed windows. The table is bounded: expired keys go first, then the oldest,
// so a flood of distinct keys cannot grow memory.
type windowLimiter struct {
	mu     sync.Mutex
	now    func() time.Time
	limit  int
	window time.Duration
	max    int
	m      map[string]*bucket
}

type bucket struct {
	start time.Time
	n     int
}

func newWindowLimiter(now func() time.Time, limit int, window time.Duration, maxKeys int) *windowLimiter {
	return &windowLimiter{now: now, limit: limit, window: window, max: maxKeys, m: map[string]*bucket{}}
}

// slot returns the live bucket of key, creating it; the caller holds mu.
func (l *windowLimiter) slot(key string) *bucket {
	now := l.now()
	b := l.m[key]
	if b != nil && now.Sub(b.start) < l.window {
		return b
	}
	if b == nil && len(l.m) >= l.max {
		l.evict(now)
	}
	if b == nil {
		b = &bucket{}
		l.m[key] = b
	}
	b.start, b.n = now, 0
	return b
}

// evict makes room: expired keys go first; when the table is still nearly full the oldest eighth goes too. Doing it
// in batches keeps the cost per new key small even under a flood of distinct keys.
func (l *windowLimiter) evict(now time.Time) {
	for k, b := range l.m {
		if now.Sub(b.start) >= l.window {
			delete(l.m, k)
		}
	}
	target := l.max - l.max/8
	if len(l.m) <= target {
		return
	}
	starts := make([]time.Time, 0, len(l.m))
	for _, b := range l.m {
		starts = append(starts, b.start)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	cut := starts[len(l.m)-target-1]
	for k, b := range l.m {
		if len(l.m) <= target {
			break
		}
		if !b.start.After(cut) {
			delete(l.m, k)
		}
	}
}

// allow counts one event and reports whether it is within the limit.
func (l *windowLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.slot(key)
	b.n++
	return b.n <= l.limit
}

// blocked reports whether the limit is already used up, without counting.
func (l *windowLimiter) blocked(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.m[key]; b != nil && l.now().Sub(b.start) < l.window {
		return b.n >= l.limit
	}
	return false
}

// add counts one event (used for failures).
func (l *windowLimiter) add(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.slot(key).n++
}

func (l *windowLimiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.m)
}

// nonceCache remembers the nonces of accepted requests for the signature window, so a captured request cannot be
// replayed. Only requests with a valid signature are stored, so strangers cannot fill it.
type nonceCache struct {
	mu  sync.Mutex
	now func() time.Time
	ttl time.Duration
	max int
	m   map[string]time.Time
}

func newNonceCache(now func() time.Time, ttl time.Duration, max int) *nonceCache {
	return &nonceCache{now: now, ttl: ttl, max: max, m: map[string]time.Time{}}
}

// add records the nonce; false when it was seen already, or when the cache is full of live entries.
func (c *nonceCache) add(key string) (fresh, full bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if until, ok := c.m[key]; ok && now.Before(until) {
		return false, false
	}
	if len(c.m) >= c.max {
		for k, until := range c.m {
			if !now.Before(until) {
				delete(c.m, k)
			}
		}
		if len(c.m) >= c.max {
			return false, true
		}
	}
	c.m[key] = now.Add(c.ttl)
	return true, false
}
