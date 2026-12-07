package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type managerJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) manager(next http.HandlerFunc) http.HandlerFunc {
	return s.auth(false, func(w http.ResponseWriter, r *http.Request) {
		if id := caller(r); !id.owner && !id.app() {
			fail(w, http.StatusForbidden, "forbidden", "only the owner or an app key may do this")
			return
		}
		next(w, r)
	})
}

func (s *Server) manages(app string) func(workspaceID string) bool {
	return func(workspaceID string) bool {
		ws, err := s.Store.Workspace(workspaceID)
		return err == nil && ws.ID == workspaceID && ws.ManagedBy == app
	}
}

func (s *Server) workspaceOf(ws store.Workspace, managers map[string]*managerJSON) workspaceJSON {
	out := workspaceJSON{ID: ws.ID, Name: ws.Name, CreatedAt: ws.CreatedAt}
	if ws.ManagedBy == "" {
		return out
	}
	m, ok := managers[ws.ManagedBy]
	if !ok {
		m = &managerJSON{ID: ws.ManagedBy}
		if k, err := s.Store.Key(ws.ManagedBy); err == nil {
			m.Name = k.Name
		}
		managers[ws.ManagedBy] = m
	}
	out.ManagedBy = m
	return out
}

type appKeyIn struct {
	Name      string          `json:"name"`
	Limits    json.RawMessage `json:"limits"`
	Tools     json.RawMessage `json:"tools"`
	Role      json.RawMessage `json:"role"`
	ExpiresAt json.RawMessage `json:"expiresAt"`
	CDP       json.RawMessage `json:"cdp"`
}

func (s *Server) createAppKey(w http.ResponseWriter, r *http.Request) {
	var in appKeyIn
	if !body(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !nameOK(name) {
		failField(w, "name", "a name of 1 to 60 characters")
		return
	}
	// An app key may open the door of the sessions of its workspaces when the owner grants it; the keys it makes
	// never get it from the app.
	door, ok := cdpOf(w, caller(r), store.RoleControl, in.CDP)
	if !ok {
		return
	}
	if role, ok := roleOf(w, in.Role); !ok {
		return
	} else if role != store.RoleControl {
		failField(w, "role", `an app key is "control": give a watcher a view key of a workspace`)
		return
	}
	ends, ok := s.expiry(w, in.ExpiresAt)
	if !ok {
		return
	}
	set := tools.SetFull
	if len(in.Tools) > 0 && string(in.Tools) != "null" {
		var err error
		if set, err = tools.ParseSet(in.Tools); err != nil {
			failField(w, "tools", err.Error())
			return
		}
	}
	limits := "{}"
	if len(in.Limits) > 0 {
		var err error
		if limits, _, err = settings.PatchApp("{}", in.Limits); err != nil {
			if !limitsFail(w, err) {
				failWith(w, err)
			}
			return
		}
	}
	k, secret, err := keys.MintAppKey(s.Store, store.Key{Name: name, Limits: limits, Tools: set, ExpiresAt: ends, CDP: door})
	if err != nil {
		failWith(w, err)
		return
	}
	noStore(w)
	s.Changed()
	writeJSON(w, http.StatusCreated, madeKeyJSON{Key: keyOut(k), Secret: secret})
}

type appKeyPatch struct {
	Limits json.RawMessage `json:"limits" doc:"a merge patch of maxWorkspaces, maxSessions, maxLive: null puts the default back"`
}

func (s *Server) patchAppKey(w http.ResponseWriter, r *http.Request) {
	var in map[string]json.RawMessage
	if !body(w, r, &in) {
		return
	}
	for member := range in {
		if member != "limits" {
			failField(w, member, `no such member: a change takes "limits"`)
			return
		}
	}
	k, err := s.Store.UpdateKeyLimits(r.PathValue("id"), func(stored string) (string, error) {
		raw, ok := in["limits"]
		if !ok {
			return stored, nil
		}
		next, _, err := settings.PatchApp(stored, raw)
		return next, err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "no such app key")
			return
		}
		if !limitsFail(w, err) {
			failWith(w, err)
		}
		return
	}
	// The calls in line wait under the limits as they are now.
	s.Host.LimitsChanged()
	s.Changed()
	writeJSON(w, http.StatusOK, keyOut(k))
}

func limitsFail(w http.ResponseWriter, err error) bool {
	var bad *settings.Error
	if !errors.As(err, &bad) {
		return false
	}
	field := "limits"
	if bad.Field != "limits" {
		field += "." + bad.Field
	}
	failField(w, field, bad.Want)
	return true
}

// workspaceNameFree refuses a name no caller may give a workspace: one that looks like an id (an id is looked
// up as an id only), and for an app the owner's "default".
func workspaceNameFree(w http.ResponseWriter, id who, name string) bool {
	switch {
	case strings.HasPrefix(name, "ws_"):
		failField(w, "name", `a name that does not start with "ws_": that is how ids look`)
		return false
	case id.app() && strings.EqualFold(name, "default"):
		failField(w, "name", `a name other than "default", which is the owner's`)
		return false
	}
	return true
}
