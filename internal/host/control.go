package host

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// It is the owner's setting, kept in memory beside the session: a sleep and a wake keep it (it is
// about the session, not its runtime), a close forgets it, and so does a stop of the daemon, which
// starts every session on DefaultControl again: control taken by hand is not something a restart should
// leave locked. By default only the agent works in a page and the owner watches.
const (
	ControlBoth  = "both"
	ControlYou   = "you"
	ControlAgent = "agent"

	DefaultControl = ControlAgent
)

var ErrOwnerControl = errors.New("the owner has control of this session")

type ControlError struct {
	Session string
	Waited  time.Duration
}

func (e *ControlError) Error() string {
	if e.Waited <= 0 {
		return "the owner has control of this session: this call has no wait; call again with a wait, or ask the owner to give control back"
	}
	return fmt.Sprintf("the owner has control of this session: waited %s and the owner did not give it back; call again with a longer wait, or ask the owner to give control back", e.Waited.Round(time.Millisecond))
}

func (e *ControlError) Unwrap() error { return ErrOwnerControl }

func ValidControl(c string) bool {
	return c == ControlBoth || c == ControlYou || c == ControlAgent
}

type controlState struct {
	mode    string
	changed chan struct{}
}

func (h *Host) Control(sessionID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c := h.control[sessionID]; c != nil {
		return c.mode
	}
	return DefaultControl
}

func (h *Host) SetControl(scope Scope, sessionID, mode string) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	if !ValidControl(mode) {
		return fmt.Errorf("control is %q, %q or %q", ControlBoth, ControlYou, ControlAgent)
	}
	x, err := h.cfg.Store.Session(sessionID)
	if err != nil {
		return err
	}
	if x.State == store.StateClosed {
		return fmt.Errorf("session %s: %w", sessionID, ErrClosed)
	}
	h.mu.Lock()
	c := h.control[sessionID]
	switch {
	case c == nil && mode == DefaultControl:
		h.mu.Unlock()
		return nil
	case c == nil:
		h.control[sessionID] = &controlState{mode: mode, changed: make(chan struct{})}
	case c.mode == mode:
		h.mu.Unlock()
		return nil
	default:
		c.mode = mode
		close(c.changed)
		if mode == DefaultControl {
			delete(h.control, sessionID)
		} else {
			c.changed = make(chan struct{})
		}
	}
	hooks := make([]func(string), 0, len(h.controlHooks[sessionID]))
	for _, fn := range h.controlHooks[sessionID] {
		hooks = append(hooks, fn)
	}
	h.mu.Unlock()
	for _, fn := range hooks {
		fn(mode)
	}
	h.cfg.OnChange()
	return nil
}

func (h *Host) onControl(sessionID string, fn func(mode string)) (off func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.controlHooks == nil {
		h.controlHooks = map[string]map[int]func(string){}
	}
	if h.controlHooks[sessionID] == nil {
		h.controlHooks[sessionID] = map[int]func(string){}
	}
	h.nextHook++
	n := h.nextHook
	h.controlHooks[sessionID][n] = fn
	return func() {
		h.mu.Lock()
		delete(h.controlHooks[sessionID], n)
		if len(h.controlHooks[sessionID]) == 0 {
			delete(h.controlHooks, sessionID)
		}
		h.mu.Unlock()
	}
}

func (h *Host) forgetControl(sessionID string) {
	h.mu.Lock()
	c := h.control[sessionID]
	delete(h.control, sessionID)
	h.mu.Unlock()
	if c != nil {
		close(c.changed)
	}
}

// awaitControl holds an agent's call while the owner has control, for at most the wait its context
// carries (WaitOf), and takes no turn of the session meanwhile: the owner's input must get through.
func (h *Host) awaitControl(ctx context.Context, sessionID string, by store.Actor) (time.Duration, error) {
	if by.KeyID == "" {
		return 0, nil
	}
	start := time.Now()
	var expired <-chan time.Time
	for {
		h.mu.Lock()
		c := h.control[sessionID]
		var changed chan struct{}
		if c != nil && c.mode == ControlYou {
			changed = c.changed
		}
		h.mu.Unlock()
		if changed == nil {
			return time.Since(start), nil
		}
		if expired == nil {
			d := WaitOf(ctx)
			if d <= 0 {
				return 0, &ControlError{Session: sessionID}
			}
			t := time.NewTimer(d)
			defer t.Stop()
			expired = t.C
		}
		select {
		case <-changed:
		case <-expired:
			return time.Since(start), &ControlError{Session: sessionID, Waited: time.Since(start)}
		case <-ctx.Done():
			return time.Since(start), context.Cause(ctx)
		}
	}
}
