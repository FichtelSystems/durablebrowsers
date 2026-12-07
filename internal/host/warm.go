package host

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// It is no second kind of browser: it is the pool's own, the one the next session goes to, with the
// same guard, the same place in the memory reading (Memory counts every browser of the pool, used or
// not) and the same end with the daemon (endPool; the job object if the daemon is killed). A keeper
// (keepWarm) looks after it, in a goroutine of its own, started by StartWarm once the daemon serves: a
// daemon's start never waits for a browser.

const (
	warmEvery    = time.Minute
	warmRetry    = 5 * time.Second
	warmRetryMax = 5 * time.Minute
	// warmShortLife: a shared browser that ends on its own sooner than this after its start counts as a
	// failed start (a Chrome that crashes at once is not started again and again).
	warmShortLife = 30 * time.Second
)

const whyWarmOff = "no session uses it and warmBrowser is off"

type warmState struct {
	on atomic.Bool
	// cost is what the warm browser held, in bytes, when the memory budget last ended it (ApplyBudget); 0
	// before.
	cost atomic.Uint64

	mu        sync.Mutex
	kick      chan struct{}
	asks      chan chan struct{}
	done      chan struct{}
	look      Timer
	fails     int
	notBefore time.Time
	mine      *aging
}

func (h *Host) SetWarm(on bool) {
	h.warm.on.Store(on)
	if !on {
		h.endIdleShared(nil)
	}
	h.pokeWarm()
}

func (h *Host) Warm() bool { return h.warm.on.Load() }

// It returns at once: the first browser starts in the keeper's goroutine.
func (h *Host) StartWarm() {
	if h.isStopped() {
		return
	}
	h.warm.mu.Lock()
	if h.warm.kick != nil {
		h.warm.mu.Unlock()
		return
	}
	kick, asks, done := make(chan struct{}, 1), make(chan chan struct{}), make(chan struct{})
	h.warm.kick, h.warm.asks, h.warm.done = kick, asks, done
	h.warm.look = h.cfg.Clock.AfterFunc(warmEvery, h.warmTick)
	h.warm.mu.Unlock()
	go h.keepWarm(kick, asks, done)
	h.pokeWarm()
}

func (h *Host) stopWarm() {
	h.warm.mu.Lock()
	done := h.warm.done
	if h.warm.look != nil {
		h.warm.look.Stop()
	}
	h.warm.mu.Unlock()
	if done == nil {
		return
	}
	h.pokeWarm()
	<-done
}

func (h *Host) isStopped() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stopped
}

func (h *Host) pokeWarm() {
	h.warm.mu.Lock()
	kick := h.warm.kick
	h.warm.mu.Unlock()
	if kick == nil {
		return
	}
	select {
	case kick <- struct{}{}:
	default:
	}
}

func (h *Host) warmTick() {
	h.pokeWarm()
	if h.isStopped() {
		return
	}
	h.warm.mu.Lock()
	h.warm.look = h.cfg.Clock.AfterFunc(warmEvery, h.warmTick)
	h.warm.mu.Unlock()
}

func (h *Host) keepWarm(kick <-chan struct{}, asks <-chan chan struct{}, done chan<- struct{}) {
	defer close(done)
	for {
		var reply chan struct{}
		select {
		case <-kick:
		case reply = <-asks:
		}
		stop := h.warmLook()
		if reply != nil {
			close(reply)
		}
		if stop {
			return
		}
	}
}

func (h *Host) warmLook() (stop bool) {
	if h.isStopped() {
		return true
	}
	if !h.warm.on.Load() {
		h.endIdleShared(nil)
		return false
	}
	h.warm.mu.Lock()
	wait := h.warm.notBefore
	h.warm.mu.Unlock()
	if err := h.keepOne(!h.cfg.Clock.Now().Before(wait)); err != nil {
		h.cfg.Log.Warn("the warm browser did not start", "err", err)
		h.warmFailed()
	}
	return false
}

func (h *Host) lookNow() bool {
	h.warm.mu.Lock()
	asks, done := h.warm.asks, h.warm.done
	h.warm.mu.Unlock()
	if asks == nil {
		return false
	}
	reply := make(chan struct{})
	select {
	case asks <- reply:
	case <-done:
		return false
	}
	select {
	case <-reply:
		return true
	case <-done:
		return false
	}
}

// keepOne forgets the shared browsers that ended, drains the ones that are due for recycling by the
// defaults (one nobody uses ends at once, one with sessions ends with its last), ends the unused ones
// beyond the one it keeps, and with start makes sure the pool has a browser with room, started and
// primed under h.sharedMu: a session that comes meanwhile waits for it and gets it ready.
func (h *Host) keepOne(start bool) error {
	var idle []*aging
	defer func() {
		for _, a := range idle {
			h.endShared(a)
		}
	}()
	h.sharedMu.Lock()
	defer h.sharedMu.Unlock()
	room := false
	for _, a := range slices.Clone(h.pool) {
		select {
		case <-a.browser.Exited():
			h.forgetShared(a)
			continue
		default:
		}
		if why := h.dueWhy(a, "", ""); why != "" {
			if h.drainLocked(a, why) {
				idle = append(idle, a)
			}
			continue
		}
		h.rec.mu.Lock()
		n := a.users
		h.rec.mu.Unlock()
		if n < h.cfg.SharedContexts {
			room = true
		}
	}
	idle = append(idle, h.spareLocked(1, whySpare)...)
	h.warm.mu.Lock()
	if m := h.warm.mine; m != nil && slices.Contains(h.pool, m) && h.now()-m.born >= warmShortLife.Milliseconds() {
		h.warm.fails = 0
	}
	h.warm.mu.Unlock()
	// Checked again under the lock: turned off or stopped since the poke, or the memory too near its
	// budget for a browser nobody asked for yet.
	if room || !start || !h.warm.on.Load() || h.isStopped() || h.nearBudget() {
		return nil
	}
	a, err := h.launchShared()
	if err != nil {
		return err
	}
	h.warm.mu.Lock()
	h.warm.mine = a
	h.warm.mu.Unlock()
	h.prime(a)
	return nil
}

const (
	whySpare       = "no session uses it, and another one is kept ready"
	whyBudgetSpare = "no session uses it, and the daemon is over its memory budget"
)

// The caller holds h.sharedMu.
func (h *Host) spareLocked(keep int, why string) []*aging {
	var unused []*aging
	h.rec.mu.Lock()
	for _, a := range h.pool {
		if a.users <= 0 {
			unused = append(unused, a)
		}
	}
	h.rec.mu.Unlock()
	var ended []*aging
	for _, a := range unused[:max(0, len(unused)-keep)] {
		if h.drainLocked(a, why) {
			ended = append(ended, a)
		}
	}
	return ended
}

func (h *Host) endSpare(keep int, why string) int {
	h.sharedMu.Lock()
	ended := h.spareLocked(keep, why)
	h.sharedMu.Unlock()
	for _, a := range ended {
		h.endShared(a)
	}
	return len(ended)
}

// nearBudget reports whether the last memory reading, with what the warm browser held when the budget
// last ended it (warmState.cost), is at or above the level the budget brings the use down to
// (budgetLow tenths of it): a warm browser started then would be ended at the next reading.
func (h *Host) nearBudget() bool {
	b := h.MemoryBudget()
	return b > 0 && h.Memory().Total+h.warm.cost.Load() >= b/10*budgetLow
}

// prime opens and ends one context with a blank tab in a kept browser that just started: Chrome's
// first context of a browser took about three times as long as the ones after it (seen 694 ms, then
// 160 to 260 ms), and the first session should not be the one that pays for it.
func (h *Host) prime(a *aging) {
	ctx, cancel := context.WithTimeout(context.Background(), endWait)
	defer cancel()
	root := a.browser.CDP().Browser()
	var c struct {
		ID string `json:"browserContextId"`
	}
	if err := root.Call(ctx, "Target.createBrowserContext", map[string]any{"disposeOnDetach": false}, &c); err != nil {
		return
	}
	_ = root.Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": c.ID}, nil)
	_ = root.Call(ctx, "Target.disposeBrowserContext", map[string]any{"browserContextId": c.ID}, nil)
}

func (h *Host) warmFailed() {
	h.warm.mu.Lock()
	defer h.warm.mu.Unlock()
	h.warm.fails++
	wait := warmRetry
	for i := 1; i < h.warm.fails && wait < warmRetryMax; i++ {
		wait *= 2
	}
	wait = min(wait, warmRetryMax)
	h.warm.notBefore = h.cfg.Clock.Now().Add(wait)
	h.cfg.Clock.AfterFunc(wait, h.pokeWarm)
}

// watchShared pokes the keeper when a shared browser ends, asked or not: a crash of the kept browser
// is replaced without waiting for a session to find it gone.
func (h *Host) watchShared(a *aging) {
	h.warm.mu.Lock()
	kick := h.warm.kick
	h.warm.mu.Unlock()
	if kick == nil {
		return
	}
	go func() {
		<-a.browser.Exited()
		h.rec.mu.Lock()
		asked := a.draining || a.closing
		h.rec.mu.Unlock()
		if !asked && !h.isStopped() {
			h.cfg.Log.Warn("a shared browser ended on its own")
			h.warm.mu.Lock()
			mine := h.warm.mine == a
			h.warm.mu.Unlock()
			if mine && h.now()-a.born < warmShortLife.Milliseconds() {
				h.warmFailed()
			}
		}
		h.pokeWarm()
	}()
}

func (h *Host) endIdleShared(only *aging) {
	var idle []*aging
	h.sharedMu.Lock()
	for _, a := range slices.Clone(h.pool) {
		if only != nil && a != only {
			continue
		}
		h.rec.mu.Lock()
		n := a.users
		h.rec.mu.Unlock()
		if n <= 0 && h.drainLocked(a, whyWarmOff) {
			idle = append(idle, a)
		}
	}
	h.sharedMu.Unlock()
	for _, a := range idle {
		h.endShared(a)
	}
}
