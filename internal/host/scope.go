package host

import (
	"errors"
	"fmt"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type Scope struct {
	all  bool
	one  string
	some func(workspaceID string) bool
}

func Everywhere() Scope { return Scope{all: true} }

func InWorkspace(workspaceID string) Scope { return Scope{one: workspaceID} }

func Within(reaches func(workspaceID string) bool) Scope { return Scope{some: reaches} }

func (s Scope) Reaches(workspaceID string) bool {
	switch {
	case s.all:
		return true
	case workspaceID == "":
		return false
	case s.some != nil:
		return s.some(workspaceID)
	default:
		return s.one == workspaceID
	}
}

var ErrNoSession = fmt.Errorf("no such session: %w", store.ErrNotFound)

// Session is the session id names, if the scope reaches its workspace; ErrNoSession otherwise.
func (h *Host) Session(s Scope, sessionID string) (store.Session, error) {
	x, err := h.cfg.Store.Session(sessionID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !s.Reaches(x.WorkspaceID)) {
		return store.Session{}, ErrNoSession
	}
	return x, err
}

func (h *Host) reach(s Scope, sessionID string) error {
	if s.all {
		return nil
	}
	_, err := h.Session(s, sessionID)
	return err
}
