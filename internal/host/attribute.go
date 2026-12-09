package host

// The protocol does not say: a target has no process id, SystemInfo.getProcessInfo has no target, and
// a trace of the browser carries no frames (measured on Chrome 158: TracingStartedInBrowser is empty
// and no FrameCommittedInBrowser came, at 70 to 170 ms a trace).

import (
	"context"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const (
	burnFor       = 40 * time.Millisecond
	idleProbe     = 100 * time.Millisecond
	attributeWait = 10 * time.Second
	maxAttempts   = 5
	// maxBurn caps a burn that grows with each attempt: CPU time on Linux is counted in 10 ms ticks, where one
	// short burn may read as too little.
	maxBurn = 4 * burnFor
)

// burnOf is how long attempt n (from 1) burns: longer with each attempt that found nothing.
func burnOf(n int32) time.Duration {
	return min(burnFor*time.Duration(max(n, 1)), maxBurn)
}

func processCPU(ctx context.Context, b Browser) (map[int]float64, error) {
	var res struct {
		ProcessInfo []struct {
			Type    string  `json:"type"`
			ID      int     `json:"id"`
			CPUTime float64 `json:"cpuTime"`
		} `json:"processInfo"`
	}
	if err := b.CDP().Browser().Call(ctx, "SystemInfo.getProcessInfo", nil, &res); err != nil {
		return nil, err
	}
	out := map[int]float64{}
	for _, p := range res.ProcessInfo {
		if p.Type == "renderer" {
			out[p.ID] = p.CPUTime
		}
	}
	return out, nil
}

func (h *Host) attribute(rt *runtime, p *page.Page) {
	if rt.age == nil {
		return
	}
	if !rt.attributing.CompareAndSwap(false, true) {
		return
	}
	burn := burnFor
	if rt.renderer.Load() == 0 {
		burn = burnOf(rt.attempts.Add(1))
	}
	go func() {
		defer rt.attributing.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), attributeWait)
		defer cancel()
		select {
		case <-rt.done:
			return
		default:
		}
		if pid := h.findRenderer(ctx, rt.age, rt.browser, p, burn); pid != 0 {
			rt.renderer.Store(int64(pid))
		}
	}()
}

func (h *Host) findRenderer(ctx context.Context, a *aging, b Browser, p *page.Page, burn time.Duration) int {
	a.attrMu.Lock()
	defer a.attrMu.Unlock()
	s0, err := processCPU(ctx, b)
	if err != nil {
		return 0
	}
	t0 := time.Now()
	// A claimed renderer that ended is forgotten, so that its id may come again.
	for pid := range a.claimed {
		if _, ok := s0[pid]; !ok {
			delete(a.claimed, pid)
		}
	}
	candidates := 0
	for pid := range s0 {
		if !a.claimed[pid] {
			candidates++
		}
	}
	if candidates == 0 {
		return 0
	}
	select {
	case <-time.After(idleProbe):
	case <-ctx.Done():
		return 0
	}
	s1, err := processCPU(ctx, b)
	if err != nil {
		return 0
	}
	t1 := time.Now()
	if err := p.Burn(ctx, burn); err != nil {
		return 0
	}
	s2, err := processCPU(ctx, b)
	if err != nil {
		return 0
	}
	t2 := time.Now()
	best, bestMoved, second := 0, 0.0, 0.0
	for pid, mid := range s1 {
		first, ok0 := s0[pid]
		last, ok2 := s2[pid]
		if a.claimed[pid] || !ok0 || !ok2 {
			continue
		}
		idle := (mid - first) / t1.Sub(t0).Seconds()
		moved := last - mid - idle*t2.Sub(t1).Seconds()
		switch {
		case moved > bestMoved:
			best, bestMoved, second = pid, moved, bestMoved
		case moved > second:
			second = moved
		}
	}
	h.cfg.Log.Debug("renderer of a tab", "candidates", candidates, "burn", burn, "best", best, "moved", bestMoved, "next", second)
	if best == 0 || bestMoved < burn.Seconds()/2 || second*2 > bestMoved {
		return 0
	}
	if a.claimed == nil {
		a.claimed = map[int]bool{}
	}
	a.claimed[best] = true
	return best
}
