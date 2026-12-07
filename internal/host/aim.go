package host

import "github.com/FichtelSystems/durablebrowsers/internal/page"

func (h *Host) tabsIn(scope Scope, sessionID string) (*page.Tabs, error) {
	if err := h.reach(scope, sessionID); err != nil {
		return nil, err
	}
	return h.tabsOf(sessionID)
}

func (h *Host) tabsOf(sessionID string) (*page.Tabs, error) {
	h.mu.Lock()
	rt := h.live[sessionID]
	h.mu.Unlock()
	if rt == nil {
		return nil, ErrNotLive
	}
	return rt.tabs, nil
}

// WatchAims calls fn before every step of an agent acts on an element of the session, until stop is
// called. fn must not block.
func (h *Host) WatchAims(scope Scope, sessionID string, fn func(page.Aim)) (stop func(), err error) {
	t, err := h.tabsIn(scope, sessionID)
	if err != nil {
		return nil, err
	}
	return t.WatchAims(fn), nil
}

// WatchRefs calls fn with a tab's page after each snapshot of it, until stop is called. fn must not
// block.
func (h *Host) WatchRefs(scope Scope, sessionID string, fn func(*page.Page)) (stop func(), err error) {
	t, err := h.tabsIn(scope, sessionID)
	if err != nil {
		return nil, err
	}
	return t.WatchRefs(fn), nil
}

func (h *Host) SelectedPage(scope Scope, sessionID string) (*page.Page, error) {
	t, err := h.tabsIn(scope, sessionID)
	if err != nil {
		return nil, err
	}
	return t.Selected(), nil
}
