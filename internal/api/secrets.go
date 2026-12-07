package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The routes of a workspace's secrets (web/API.md, "Secrets").

// secretBox is the box, or a 501 when the daemon keeps none.
func (s *Server) secretBox(w http.ResponseWriter) (*secrets.Box, bool) {
	if s.Secrets == nil {
		fail(w, http.StatusNotImplemented, "failed", "this daemon keeps no secrets")
		return nil, false
	}
	return s.Secrets, true
}

func (s *Server) listSecrets(w http.ResponseWriter, r *http.Request) {
	box, ok := s.secretBox(w)
	if !ok {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	list, err := box.List(ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, secretsJSON{Secrets: list, Sealing: box.Sealing()})
}

// secretsJSON is the names of a workspace's secrets, never a value.
type secretsJSON struct {
	Secrets []secrets.Info `json:"secrets"`
	Sealing string         `json:"sealing" doc:"how the values are sealed on this machine: dpapi, or file"`
}

// madeSecretJSON is a secret as a list shows it, after a change.
type madeSecretJSON struct {
	Secret  secrets.Info `json:"secret"`
	Created bool         `json:"created"`
}

// secretIn is the body of putSecret.
type secretIn struct {
	Sites *[]string `json:"sites"`
	Value *string   `json:"value"`
	Code  *string   `json:"code"`
	Kind  *string   `json:"kind"`
}

// putSecret makes a secret or changes one: sites, value and code (a seed of one-time codes) are each changed
// when they are in the body; "" takes the value or the code away.
func (s *Server) putSecret(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	box, ok := s.secretBox(w)
	if !ok {
		return
	}
	var in secretIn
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	inf, created, err := box.Set(ws.ID, r.PathValue("name"), secrets.Change{Sites: in.Sites, Value: in.Value, Seed: in.Code, Kind: in.Kind})
	var inv *secrets.Invalid
	switch {
	case errors.As(err, &inv):
		failField(w, inv.Field, inv.Want)
		return
	case errors.Is(err, store.ErrLimit):
		fail(w, http.StatusConflict, "limit", fmt.Sprintf("a workspace has at most %d secrets: delete one first", store.MaxSecrets))
		return
	case err != nil:
		failWith(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, madeSecretJSON{Secret: inf, Created: created})
}

func (s *Server) deleteSecret(w http.ResponseWriter, r *http.Request) {
	box, ok := s.secretBox(w)
	if !ok {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	err := box.Delete(ws.ID, r.PathValue("name"))
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "no such secret")
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
