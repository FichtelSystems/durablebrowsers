package api

import (
	"context"
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type workspacesJSON struct {
	Workspaces []workspaceJSON `json:"workspaces"`
}

func (s *Server) listWorkspaces(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.Workspaces()
	if err != nil {
		failWith(w, err)
		return
	}
	out := workspacesJSON{Workspaces: []workspaceJSON{}}
	managers := map[string]*managerJSON{}
	for _, ws := range all {
		if caller(r).may(ws.ID) {
			out.Workspaces = append(out.Workspaces, s.workspaceOf(ws, managers))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// keysJSON is a list of keys, never a secret.
type keysJSON struct {
	Keys []keyJSON `json:"keys"`
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	s.keysWhere(w, func(k store.Key) bool { return k.Kind == store.KeyWorkspace && k.WorkspaceID == ws.ID })
}

func (s *Server) listAppKeys(w http.ResponseWriter, r *http.Request) {
	s.keysWhere(w, func(k store.Key) bool { return k.Kind == store.KeyApp })
}

func (s *Server) keysWhere(w http.ResponseWriter, keep func(store.Key) bool) {
	all, err := s.Store.Keys()
	if err != nil {
		failWith(w, err)
		return
	}
	out := keysJSON{Keys: []keyJSON{}}
	for _, k := range all {
		if keep(k) {
			out.Keys = append(out.Keys, keyOut(k))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	if x, ok := s.session(w, r); ok {
		writeJSON(w, http.StatusOK, s.sessionOut(x, newNames()))
	}
}

func (s *Server) wakeSession(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	by, err := s.Tools.Actor(caller(r).caller(x.WorkspaceID))
	if err != nil {
		failWith(w, err)
		return
	}
	err = s.Host.Call(r.Context(), caller(r).scope(), x.ID, "wake", by, func(context.Context, *page.Page, host.Seen) error { return nil })
	if err != nil {
		failWith(w, err)
		return
	}
	if fresh, err := s.Store.Session(x.ID); err == nil {
		x = fresh
	}
	writeJSON(w, http.StatusOK, s.sessionOut(x, newNames()))
}
