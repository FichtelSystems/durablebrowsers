package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type cloneIn struct {
	Name string `json:"name"`
}

func (s *Server) cloneProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	var in cloneIn
	if !body(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !nameOK(name) {
		failField(w, "name", "a name of 1 to 60 characters")
		return
	}
	c, err := s.Host.CloneProfile(r.Context(), p.ID, name)
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	s.profileReply(w, http.StatusCreated, c)
}

// resetProfile empties a profile's folder: its logins are gone.
func (s *Server) resetProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	if err := s.Host.ResetProfile(r.Context(), p.ID, "its profile was reset by "+caller(r).caller(p.WorkspaceID).String()); err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	s.profileReply(w, http.StatusOK, p)
}

// runningSession is the session a profile's browser runs for, or the answer that none does: cookies are read
// from a browser that runs, never from one this route starts.
func (s *Server) runningSession(w http.ResponseWriter, p store.Profile) (store.Session, bool) {
	x, ok := s.Host.ProfileSession(p.ID)
	if !ok {
		fail(w, http.StatusConflict, "not_running", "no browser runs on this profile: open it to log in, or wake its session, then ask again")
		return store.Session{}, false
	}
	return x, true
}

func handsFail(w http.ResponseWriter, err error) {
	if errors.Is(err, host.ErrNotLive) || errors.Is(err, host.ErrInterrupted) {
		fail(w, http.StatusConflict, "not_running", "no browser runs on this profile: open it to log in, or wake its session, then ask again")
		return
	}
	failWith(w, err)
}

type exportedJSON struct {
	File        string `json:"file"`
	WorkspaceID string `json:"workspaceId"`
}

func (s *Server) exportProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	x, ok := s.runningSession(w, p)
	if !ok {
		return
	}
	var file string
	err := s.Host.Hands(r.Context(), caller(r).scope(), x.ID, "", func(ctx context.Context, pg *page.Page) error {
		var err error
		file, err = s.Tools.ExportState(ctx, p.WorkspaceID, pg)
		return err
	})
	if err != nil {
		handsFail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, exportedJSON{File: file, WorkspaceID: p.WorkspaceID})
}

const maxProfileCookies = 500

type cookieJSON struct {
	Name     string  `json:"name"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	Secure   bool    `json:"secure"`
	HTTPOnly bool    `json:"httpOnly"`
	SameSite string  `json:"sameSite"`
	Value    *string `json:"value,omitempty"` // only with ?values=1
}

type cookiesJSON struct {
	Cookies []cookieJSON `json:"cookies"`
	Total   int          `json:"total" doc:"every cookie, also those past the first 500"`
}

func (s *Server) profileCookies(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	x, ok := s.runningSession(w, p)
	if !ok {
		return
	}
	values := r.URL.Query().Get("values") == "1"
	var list []page.Cookie
	err := s.Host.Hands(r.Context(), caller(r).scope(), x.ID, "", func(ctx context.Context, pg *page.Page) error {
		var err error
		list, err = pg.Cookies(ctx)
		return err
	})
	if err != nil {
		handsFail(w, err)
		return
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Domain != list[j].Domain {
			return list[i].Domain < list[j].Domain
		}
		return list[i].Name < list[j].Name
	})
	total := len(list)
	if total > maxProfileCookies {
		list = list[:maxProfileCookies]
	}
	out := make([]cookieJSON, 0, len(list))
	for _, c := range list {
		j := cookieJSON{Name: c.Name, Domain: c.Domain, Path: c.Path, Expires: c.Expires, Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: c.SameSite}
		if values {
			v := c.Value
			j.Value = &v
		}
		out = append(out, j)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, cookiesJSON{Cookies: out, Total: total})
}
