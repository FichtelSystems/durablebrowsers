package host

import (
	"errors"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// idleRecheck is how often a session of a workspace that never puts sessions to sleep looks again: its
// setting may change.
const idleRecheck = time.Minute

func (h *Host) idleFor(workspaceID string) time.Duration {
	d := settings.Default().Retention.IdleHibernate
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil {
			d = w.Retention.IdleHibernate
		}
	}
	if d.Never() {
		return 0
	}
	return time.Duration(d)
}

func (h *Host) armIdle(id string, rt *runtime, wait time.Duration) {
	if wait <= 0 {
		wait = idleRecheck
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live[id] != rt || h.stopped {
		return
	}
	if rt.idle != nil {
		rt.idle.Stop()
	}
	rt.idle = h.cfg.Clock.AfterFunc(wait, func() { h.idle(id, rt) })
}

func (h *Host) idleState(id string, rt *runtime) (due bool, wait, idle time.Duration, gone bool) {
	idle = h.idleFor(rt.workspaceID)
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case h.live[id] != rt || h.stopped:
		return false, 0, idle, true
	case idle == 0:
		return false, idleRecheck, idle, false
	case h.handoffOpenLocked(id):
		return false, idle, idle, false
	case rt.viewers > 0:
		return false, idle, idle, false
	}
	left := time.Duration(rt.lastUse+idle.Milliseconds()-h.now()) * time.Millisecond
	if left > 0 {
		return false, left, idle, false
	}
	return true, 0, idle, false
}

func (h *Host) idle(id string, rt *runtime) {
	due, wait, idle, gone := h.idleState(id, rt)
	if gone {
		return
	}
	if !due {
		h.armIdle(id, rt, wait)
		return
	}
	done, ok := h.joinClose()
	if !ok {
		return
	}
	defer done()
	unlock, ok := h.tryLock(id)
	if !ok {
		h.armIdle(id, rt, idle)
		return
	}
	defer unlock()
	if due, wait, _, gone = h.idleState(id, rt); gone {
		return
	} else if !due {
		h.armIdle(id, rt, wait)
		return
	}
	if idleChecked != nil {
		idleChecked()
	}
	reason := "nobody used it for " + settings.Duration(idle).String()
	switch err := h.closeTurn(id, true, reason, store.Actor{}, true); {
	case errors.Is(err, errNotIdle):
		h.armIdle(id, rt, idle)
	case err != nil:
		h.cfg.Log.Error("put an idle session to sleep", "session", id, "err", err)
	}
}

var idleChecked func()

func (h *Host) tryLock(id string) (unlock func(), ok bool) {
	h.mu.Lock()
	t := h.hold(id)
	h.mu.Unlock()
	select {
	case t.sem <- struct{}{}:
		return func() { <-t.sem; h.drop(id, t) }, true
	default:
		h.drop(id, t)
		return nil, false
	}
}
