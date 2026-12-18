package main

import "sync"

// hub tells open event streams that something changed. A signal is one slot deep, so bursts coalesce.
type hub struct {
	mu    sync.Mutex
	subs  map[*sub]struct{}
	byDev map[string]int
}

type sub struct {
	deviceID string
	ch       chan struct{}
	done     chan struct{} // closed when the device is removed
	once     sync.Once
}

func newHub() *hub { return &hub{subs: map[*sub]struct{}{}, byDev: map[string]int{}} }

// poke wakes every stream without blocking.
func (h *hub) poke() {
	h.mu.Lock()
	for s := range h.subs {
		select {
		case s.ch <- struct{}{}:
		default:
		}
	}
	h.mu.Unlock()
}

// subscribe registers a stream unless a cap is reached.
func (h *hub) subscribe(deviceID string, perDevice, total int) *sub {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) >= total || h.byDev[deviceID] >= perDevice {
		return nil
	}
	s := &sub{deviceID: deviceID, ch: make(chan struct{}, 1), done: make(chan struct{})}
	h.subs[s] = struct{}{}
	h.byDev[deviceID]++
	return s
}

func (h *hub) unsubscribe(s *sub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.subs[s]; !ok {
		return
	}
	delete(h.subs, s)
	if h.byDev[s.deviceID]--; h.byDev[s.deviceID] <= 0 {
		delete(h.byDev, s.deviceID)
	}
}

// kick ends every stream of a device (it was unpaired).
func (h *hub) kick(deviceID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for s := range h.subs {
		if s.deviceID == deviceID {
			s.once.Do(func() { close(s.done) })
		}
	}
}

func (h *hub) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}
