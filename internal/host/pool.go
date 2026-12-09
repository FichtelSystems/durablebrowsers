package host

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const DefaultSharedContexts = 10

func (h *Host) sharedBrowser(workspaceID string) (Browser, *aging, error) {
	var idle []*aging
	defer func() {
		for _, a := range idle {
			h.endShared(a)
		}
	}()
	h.sharedMu.Lock()
	defer h.sharedMu.Unlock()
	var best *aging
	least := 0
	for _, a := range slices.Clone(h.pool) {
		select {
		case <-a.browser.Exited():
			h.forgetShared(a)
			continue
		default:
		}
		if why := h.dueWhy(a, workspaceID, ""); why != "" {
			if h.drainLocked(a, why) {
				idle = append(idle, a)
			}
			continue
		}
		h.rec.mu.Lock()
		n := a.users
		h.rec.mu.Unlock()
		if n < h.cfg.SharedContexts && (best == nil || n < least) {
			best, least = a, n
		}
	}
	if best != nil {
		h.join(best)
		h.pokeWarm()
		return best.browser, best, nil
	}
	age, err := h.launchShared()
	if err != nil {
		return nil, nil, err
	}
	h.join(age)
	h.pokeWarm()
	return age.browser, age, nil
}

// The caller holds h.sharedMu: no two starts launch one for one place.
func (h *Host) launchShared() (*aging, error) {
	dir := filepath.Join(h.cfg.DataDir, "pool", store.NewID("", 8))
	b, err := h.cfg.Launch(dir)
	if errors.Is(err, chrome.ErrNoAnswer) {
		// The first Chrome of an install that starts while none of it runs swaps in an update that waited
		// (chrome.Install.Pending), starts itself again without the pipe and ends: once more, on a folder of
		// its own, runs the new one. What the first left there is ended and goes with the folder.
		h.cfg.Log.Info("a shared browser did not answer; once more", "err", err)
		go func(dir string) {
			if _, err := h.cfg.EndHolders(dir); err != nil {
				h.cfg.Log.Warn("end what holds a shared browser's folder", "folder", dir, "err", err)
			}
			h.removeHeld(dir)
		}(dir)
		dir = filepath.Join(h.cfg.DataDir, "pool", store.NewID("", 8))
		b, err = h.cfg.Launch(dir)
	}
	if err != nil {
		return nil, err
	}
	gctx, gcancel := context.WithTimeout(context.Background(), endWait)
	defer gcancel()
	if err := h.guard(gctx, b, h.sharedOf(b)); err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), endWait)
		defer cancel()
		_ = b.Close(ctx)
		go h.removeHeld(dir)
		return nil, err
	}
	age := h.newAging(b)
	age.shared, age.dir = true, dir
	h.pool = append(h.pool, age)
	h.watchShared(age)
	return age, nil
}

// The caller holds h.sharedMu.
func (h *Host) unpool(a *aging) {
	h.pool = slices.DeleteFunc(h.pool, func(p *aging) bool { return p == a })
}

// The caller holds h.sharedMu.
func (h *Host) forgetShared(a *aging) {
	h.unpool(a)
	h.ctxs.dropBrowser(a.browser)
	h.rec.mu.Lock()
	a.ended = true // never drained, never ended again by its last user
	h.rec.mu.Unlock()
	go h.removeHeld(a.dir)
}

// endPool ends, at the stop, every shared browser that takes new sessions, side by side: each has
// endWait to write its cookies.
func (h *Host) endPool() {
	h.sharedMu.Lock()
	pool := h.pool
	h.pool = nil
	h.rec.mu.Lock()
	for _, a := range pool {
		a.closing = true
	}
	h.rec.mu.Unlock()
	h.sharedMu.Unlock()
	var wg sync.WaitGroup
	for _, a := range pool {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), endWait)
			defer cancel()
			_ = a.browser.Close(ctx)
			h.ctxs.dropBrowser(a.browser)
			_ = os.RemoveAll(a.dir)
		})
	}
	wg.Wait()
}

func (h *Host) SharedBrowsers() []int {
	h.sharedMu.Lock()
	defer h.sharedMu.Unlock()
	h.rec.mu.Lock()
	defer h.rec.mu.Unlock()
	n := make([]int, len(h.pool))
	for i, a := range h.pool {
		n[i] = a.users
	}
	return n
}
