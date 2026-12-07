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

// An approval is a call that waits for the owner because a rule of its workspace covers its tool on
// the page's address (settings/approvals.go).

const (
	ApprovalApproved = "approved"
	ApprovalRefused  = "refused"
	ApprovalTimedOut = "timedout"
	ApprovalClosed   = "closed"
)

const MaxApprovalReason = 200

var ErrNoApproval = errors.New("no call waits for approval on this session")

// ErrStaleApproval is a decision for an approval that is not the one waiting on the session now.
var ErrStaleApproval = errors.New("that approval is not the one waiting on this session")

type Approval struct {
	ID          string
	WorkspaceID string
	SessionID   string
	Client      string
	Tool        string
	Address     string
	Rule        string
	What        string
	CreatedAt   int64
	WaitEndsAt  int64
}

type approval struct {
	Approval
	decided chan struct{}
	how     string
	reason  string
}

func (a *approval) open() bool {
	select {
	case <-a.decided:
		return false
	default:
		return true
	}
}

type Decision struct {
	How    string
	Reason string
}

// The session must be open: ErrNoSession or ErrClosed otherwise.
func (h *Host) RequestApproval(ctx context.Context, scope Scope, sessionID string, ap Approval, by store.Actor, wait time.Duration) (Decision, error) {
	if err := h.reach(scope, sessionID); err != nil {
		return Decision{}, err
	}
	x, err := h.cfg.Store.Session(sessionID)
	if err != nil {
		return Decision{}, err
	}
	if x.State == store.StateClosed {
		return Decision{}, fmt.Errorf("session %s: %w", x.ID, ErrClosed)
	}
	now := h.now()
	a := &approval{decided: make(chan struct{}), Approval: ap}
	a.ID, a.WorkspaceID, a.SessionID, a.Client, a.CreatedAt = store.NewID("a_", 8), x.WorkspaceID, x.ID, by.Client, now
	a.WaitEndsAt = now + max(wait, 0).Milliseconds()
	h.mu.Lock()
	if h.approvals == nil {
		h.approvals = map[string]*approval{}
	}
	h.approvals[x.ID] = a
	h.mu.Unlock()
	_ = h.cfg.Store.AddEvent(store.Event{WorkspaceID: x.WorkspaceID, SessionID: x.ID, Kind: store.EventNeedsYou, Actor: actor(by.KeyID, by.Client),
		KeyID: by.KeyID, Client: by.Client, ProjectID: by.ProjectID, Agent: by.Agent, Item: a.ID, Text: "approval: a call waits for the owner (" + a.Tool + ")", State: x.State})
	h.cfg.OnChange()

	timedOut := make(chan struct{})
	if wait <= 0 {
		close(timedOut)
	} else {
		t := h.cfg.Clock.AfterFunc(wait, func() { close(timedOut) })
		defer t.Stop()
	}
	select {
	case <-a.decided:
	case <-timedOut:
	case <-ctx.Done():
	}
	h.mu.Lock()
	if a.open() {
		a.how = ApprovalTimedOut
		close(a.decided)
	}
	if h.approvals[x.ID] == a {
		delete(h.approvals, x.ID)
	}
	d := Decision{How: a.how, Reason: a.reason}
	h.mu.Unlock()
	h.cfg.OnChange()
	return d, nil
}

// The decision names the approval it is for (its id, as the state showed it): ErrNoApproval when the
// session's call waits for none, ErrStaleApproval when the one that waits is another (the card the
// owner answered was of a call that gave up, and this is the caller's retry). by is who decided, for
// the log: "the owner", or an app's key id.
func (h *Host) DecideApproval(scope Scope, sessionID, id string, approve bool, reason, by string) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	h.mu.Lock()
	a := h.approvals[sessionID]
	switch {
	case a == nil || !a.open():
		h.mu.Unlock()
		return ErrNoApproval
	case a.ID != id:
		h.mu.Unlock()
		return ErrStaleApproval
	}
	a.how = ApprovalRefused
	if approve {
		a.how = ApprovalApproved
	}
	a.reason = cutReason(reason)
	text := "approval decided: " + a.how + " by " + by
	if a.reason != "" {
		text += ": " + a.reason
	}
	ev := store.Event{WorkspaceID: a.WorkspaceID, SessionID: a.SessionID, Kind: store.EventNeedsYou, Actor: by, Item: a.ID, Text: text}
	close(a.decided)
	h.mu.Unlock()
	_ = h.cfg.Store.AddEvent(ev)
	h.cfg.OnChange()
	return nil
}

func cutReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxApprovalReason {
		s = string(r[:MaxApprovalReason-1]) + "…"
	}
	return s
}

// dropApproval ends a session's approval because the session ended.
func (h *Host) dropApproval(sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if a := h.approvals[sessionID]; a != nil && a.open() {
		a.how = ApprovalClosed
		close(a.decided)
	}
}

func (h *Host) Approvals() []Approval {
	h.mu.Lock()
	defer h.mu.Unlock()
	var out []Approval
	for _, a := range h.approvals {
		if a.open() {
			out = append(out, a.Approval)
		}
	}
	slices.SortFunc(out, func(a, b Approval) int {
		if a.CreatedAt != b.CreatedAt {
			return int(a.CreatedAt - b.CreatedAt)
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}
