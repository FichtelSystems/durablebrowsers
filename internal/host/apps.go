package host

import (
	"context"
	"errors"
	"fmt"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type LimitError struct {
	App       string
	Workspace string
	Setting   string
	Used      int
	Limit     int
}

func (e *LimitError) Error() string {
	what := map[string]string{"maxWorkspaces": "workspaces", "maxSessions": "sessions that are not closed", "maxLive": "live browsers"}[e.Setting]
	switch {
	case e.App != "":
		return fmt.Sprintf("app %q has %d of its %d %s (its limit %s, over all its workspaces): close or hibernate one, or ask the owner to raise it",
			e.App, e.Used, e.Limit, what, e.Setting)
	case e.Workspace != "":
		return fmt.Sprintf("workspace %q has %d of its %d %s (its setting limits.%s): close or hibernate one, or raise the setting",
			e.Workspace, e.Used, e.Limit, what, e.Setting)
	}
	return fmt.Sprintf("the daemon's cap on %s is reached: close one, or ask the owner", what)
}

func (e *LimitError) Unwrap() error { return ErrBusy }

type app struct {
	id, name string
	limits   settings.App
}

func appID(a *app) string {
	if a == nil {
		return ""
	}
	return a.id
}

// The workspace is found by its id alone, never by a name that looks like one.
func (h *Host) appOf(workspaceID string) (*app, error) {
	ws, err := h.cfg.Store.Workspace(workspaceID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (ws.ID != workspaceID || ws.ManagedBy == "")) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	k, err := h.cfg.Store.Key(ws.ManagedBy)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (k.Kind != store.KeyApp || k.RevokedAt != 0)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &app{id: k.ID, name: k.Name, limits: settings.EffectiveApp(k.Limits)}, nil
}

func (h *Host) CreateWorkspace(name, appID string) (store.Workspace, error) {
	if appID == "" {
		return h.cfg.Store.CreateWorkspace(name, "")
	}
	k, err := h.cfg.Store.Key(appID)
	if err != nil {
		return store.Workspace{}, err
	}
	limits := settings.EffectiveApp(k.Limits)
	ws, err := h.cfg.Store.CreateManagedWorkspace(name, appID, limits.MaxWorkspaces)
	if errors.Is(err, store.ErrLimit) {
		n := limits.MaxWorkspaces
		if list, lerr := h.cfg.Store.ManagedWorkspaces(appID); lerr == nil {
			n = len(list)
		}
		return store.Workspace{}, &LimitError{App: k.Name, Setting: "maxWorkspaces", Used: n, Limit: limits.MaxWorkspaces}
	}
	return ws, err
}

func (h *Host) DeleteManagedWorkspace(workspaceID, reason string) (done <-chan struct{}, err error) {
	closeErr := h.DeleteWorkspace(workspaceID, reason)
	if closeErr != nil {
		if _, err := h.cfg.Store.Workspace(workspaceID); err == nil || !errors.Is(err, store.ErrNotFound) {
			return nil, closeErr
		}
	}
	trashed, err := h.cfg.Store.Profiles(workspaceID, true)
	ch := make(chan struct{})
	if err != nil {
		close(ch)
		return ch, errors.Join(closeErr, err)
	}
	go func() {
		defer close(ch)
		for _, p := range trashed {
			if err := h.PurgeProfile(context.Background(), p.ID); err != nil {
				h.cfg.Log.Error("purge a profile of a deleted app workspace", "profile", p.ID, "err", err)
			}
		}
		h.cfg.OnChange()
	}()
	return ch, closeErr
}

func (h *Host) LiveByApp() map[string]int {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]int{}
	for id := range h.live {
		if app := h.placed[id].app; app != "" {
			out[app]++
		}
	}
	return out
}
