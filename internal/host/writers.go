package host

import (
	"sync"
	"time"
)

const writeWait = 5 * time.Second

type writers struct {
	mu   sync.Mutex
	n    map[string]int
	idle chan struct{}
}

// Once the daemon stops, ok is false and nothing is written: Shutdown does not wait for a writer that
// began after it.
func (h *Host) BeginWrite(sessionID string) (end func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, false
	}
	w := &h.writers
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.n == nil {
		w.n = map[string]int{}
		w.idle = make(chan struct{})
	}
	w.n[sessionID]++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.n[sessionID]--; w.n[sessionID] <= 0 {
			delete(w.n, sessionID)
		}
		close(w.idle)
		w.idle = make(chan struct{})
	}, true
}

func (h *Host) waitWrites(sessionID string) {
	w := &h.writers
	deadline := time.After(writeWait)
	for {
		w.mu.Lock()
		busy := len(w.n) > 0
		if sessionID != "" {
			busy = w.n[sessionID] > 0
		}
		idle := w.idle
		w.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-idle:
		case <-deadline:
			return
		}
	}
}
