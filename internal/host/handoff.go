package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	HandoffDone      = "done"
	HandoffCancelled = "cancelled"
	HandoffClosed    = "closed"
	HandoffWaiting   = "waiting"
)

const MaxAsk = 200

const handoffKept = 10 * time.Minute

var ErrNoHandoff = errors.New("no hand-off is open on this session")

type Handoff struct {
	ID          string
	WorkspaceID string
	SessionID   string
	Client      string
	Ask         string // the caller's words, cut: never text of a page
	CreatedAt   int64
	WaitEndsAt  int64
}

type handoff struct {
	Handoff
	ended   chan struct{}
	how     string
	endedAt int64
}

func (hd *handoff) open() bool {
	select {
	case <-hd.ended:
		return false
	default:
		return true
	}
}

func (h *Host) handoffOpenLocked(sessionID string) bool {
	hd := h.handoffs[sessionID]
	return hd != nil && hd.open()
}

func cutAsk(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxAsk {
		s = string(r[:MaxAsk-1]) + "…"
	}
	return s
}

// The session must be open.
func (h *Host) RaiseHandoff(scope Scope, sessionID, ask string, by store.Actor) (Handoff, error) {
	if err := h.reach(scope, sessionID); err != nil {
		return Handoff{}, err
	}
	x, err := h.cfg.Store.Session(sessionID)
	if err != nil {
		return Handoff{}, err
	}
	if x.State == store.StateClosed {
		return Handoff{}, fmt.Errorf("session %s: %w", x.ID, ErrClosed)
	}
	h.mu.Lock()
	if h.handoffs == nil {
		h.handoffs = map[string]*handoff{}
	}
	now := h.now()
	if hd := h.handoffs[x.ID]; hd != nil && (hd.open() || now-hd.endedAt < handoffKept.Milliseconds()) {
		out := hd.Handoff
		h.mu.Unlock()
		return out, nil
	}
	hd := &handoff{ended: make(chan struct{}), Handoff: Handoff{
		ID: store.NewID("h_", 8), WorkspaceID: x.WorkspaceID, SessionID: x.ID, Client: by.Client, Ask: cutAsk(ask), CreatedAt: now,
	}}
	h.handoffs[x.ID] = hd
	out := hd.Handoff
	h.mu.Unlock()
	// The owner is asked to act in the page: a view-only pane would not let them.
	if h.Control(x.ID) == ControlAgent {
		_ = h.SetControl(scope, x.ID, ControlBoth)
	}
	_ = h.cfg.Store.AddEvent(store.Event{WorkspaceID: x.WorkspaceID, SessionID: x.ID, Kind: store.EventNeedsYou, Actor: actor(by.KeyID, by.Client),
		KeyID: by.KeyID, Client: by.Client, ProjectID: by.ProjectID, Agent: by.Agent, Item: out.ID, Text: "hand-off: a caller asks the owner to act in the page", State: x.State})
	h.cfg.OnChange()
	return out, nil
}

func (h *Host) AwaitHandoff(ctx context.Context, scope Scope, sessionID, id string, wait time.Duration) string {
	if h.reach(scope, sessionID) != nil {
		return HandoffClosed
	}
	h.mu.Lock()
	hd := h.handoffs[sessionID]
	if hd == nil || hd.ID != id {
		h.mu.Unlock()
		return HandoffClosed
	}
	timedOut := make(chan struct{})
	if hd.open() {
		hd.WaitEndsAt = h.now() + max(wait, 0).Milliseconds()
		if wait <= 0 {
			close(timedOut)
		} else {
			t := h.cfg.Clock.AfterFunc(wait, func() { close(timedOut) })
			defer t.Stop()
		}
	}
	ended := hd.ended
	h.mu.Unlock()
	h.cfg.OnChange()
	select {
	case <-ended:
	case <-timedOut:
	case <-ctx.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if hd.open() {
		return HandoffWaiting
	}
	if h.handoffs[sessionID] == hd {
		delete(h.handoffs, sessionID)
	}
	return hd.how
}

func (h *Host) EndHandoff(scope Scope, sessionID, how string) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	h.mu.Lock()
	hd := h.handoffs[sessionID]
	if hd == nil || !hd.open() {
		h.mu.Unlock()
		return ErrNoHandoff
	}
	hd.how, hd.endedAt = how, h.now()
	close(hd.ended)
	if rt := h.live[sessionID]; rt != nil {
		rt.lastUse = hd.endedAt
	}
	h.mu.Unlock()
	h.cfg.OnChange()
	return nil
}

// dropHandoff ends a session's hand-off because the session ended: a close, a sleep, a crash.
func (h *Host) dropHandoff(sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	hd := h.handoffs[sessionID]
	if hd == nil {
		return
	}
	if hd.open() {
		hd.how, hd.endedAt = HandoffClosed, h.now()
		close(hd.ended)
	}
	delete(h.handoffs, sessionID)
}

func (h *Host) Handoffs() []Handoff {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Handoff
	for _, hd := range h.handoffs {
		if hd.open() {
			out = append(out, hd.Handoff)
		}
	}
	slices.SortFunc(out, func(a, b Handoff) int {
		if a.CreatedAt != b.CreatedAt {
			return int(a.CreatedAt - b.CreatedAt)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
