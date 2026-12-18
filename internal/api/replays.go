package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	replayPage    = 100
	maxReplayPage = 500
)

var pictureName = regexp.MustCompile(`^[0-9]{4,9}-(b|a|c[0-9]{3,4})\.jpg$`)

type replayJSON struct {
	Session   string `json:"session"`
	Workspace string `json:"workspace"`
	StartedAt int64  `json:"startedAt"`
	LastAt    int64  `json:"lastAt"`
	SavedAt   int64  `json:"savedAt"`
	Steps     int    `json:"steps"`
	Bytes     int64  `json:"bytes"`
	Name      string `json:"name" doc:"the owner's, \"\" for none"`
}

func replayOut(rp store.Replay) replayJSON {
	return replayJSON{Session: rp.SessionID, Workspace: rp.WorkspaceID, StartedAt: rp.StartedAt, LastAt: rp.LastAt, SavedAt: rp.SavedAt, Steps: rp.Steps, Bytes: rp.Bytes, Name: rp.Name}
}

type stepJSON struct {
	N         int            `json:"n"`
	Tool      string         `json:"tool"`
	Args      string         `json:"args"`
	Tab       string         `json:"tab"`
	Elements  []page.Element `json:"elements"`
	URLBefore string         `json:"urlBefore"`
	URLAfter  string         `json:"urlAfter"`
	At        int64          `json:"at"`
	Millis    int64          `json:"millis"`
	Failed    bool           `json:"failed"`
	Width     int            `json:"width"`
	Height    int            `json:"height"`
	Before    string         `json:"before"`
	After     string         `json:"after"`
	Clip      []string       `json:"clip"`
	Held      string         `json:"held"`
}

type replayPageJSON struct {
	Replay replayJSON `json:"replay"`
	Steps  []stepJSON `json:"steps"`
	Next   string     `json:"next" doc:"the after of the next page, \"\" at the end"`
}

// replay answers a page of a session's steps.
func (s *Server) replay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rp, err := s.Store.Replay(id)
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "this session has no replay")
		return
	}
	after, limit := 0, replayPage
	for name, into := range map[string]*int{"after": &after, "limit": &limit} {
		if v := r.URL.Query().Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || (name == "limit" && n == 0) {
				fail(w, http.StatusBadRequest, "bad_request", name+" is a whole number, limit above 0")
				return
			}
			*into = n
		}
	}
	limit = min(limit, maxReplayPage)
	steps, err := s.Store.Steps(id, after, limit+1)
	if err != nil {
		failWith(w, err)
		return
	}
	next := ""
	if len(steps) > limit {
		steps = steps[:limit]
		next = strconv.Itoa(steps[len(steps)-1].N)
	}
	out := replayPageJSON{
		Replay: replayOut(rp),
		Steps:  []stepJSON{},
		Next:   next,
	}
	for _, st := range steps {
		out.Steps = append(out.Steps, stepOut(st))
	}
	writeJSON(w, http.StatusOK, out)
}

func stepOut(st store.Step) stepJSON {
	pic := func(name string) string {
		if name == "" {
			return ""
		}
		return "/api/v1/sessions/" + st.SessionID + "/replay/pictures/" + name
	}
	j := stepJSON{
		N: st.N, Tool: st.Tool, Args: st.Args, Tab: st.Tab, Elements: []page.Element{}, URLBefore: st.URLBefore, URLAfter: st.URLAfter,
		At: st.At, Millis: st.Millis, Failed: st.Failed, Width: st.Width, Height: st.Height,
		Before: pic(st.Before), After: pic(st.After), Clip: []string{}, Held: st.Held,
	}
	if st.Elements != "" {
		_ = json.Unmarshal([]byte(st.Elements), &j.Elements)
	}
	for i := 1; i <= st.Clip; i++ {
		j.Clip = append(j.Clip, pic(fmt.Sprintf("%04d-c%03d.jpg", st.N, i)))
	}
	return j
}

func (s *Server) sessionPicture(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	b, err := s.Host.Picture(caller(r).scope(), x.ID)
	switch {
	case errors.Is(err, host.ErrNoPicture):
		fail(w, http.StatusNotFound, "not_found", "this session has no picture yet")
		return
	case err != nil:
		failWith(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// Never from a cache: it is the newest one.
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(b)
}

// keptPicture answers a picture a tool kept, by its id.
func (s *Server) keptPicture(w http.ResponseWriter, r *http.Request) {
	b, _, _, err := s.Host.Shot(caller(r).scope(), r.PathValue("id"))
	switch {
	case errors.Is(err, host.ErrNoShot):
		fail(w, http.StatusNotFound, "not_found", "no such picture")
		return
	case err != nil:
		failWith(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// An id never names a second picture.
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}

// replayPicture answers one picture of a session's replay.
func (s *Server) replayPicture(w http.ResponseWriter, r *http.Request) {
	id, name := r.PathValue("id"), r.PathValue("name")
	if !pictureName.MatchString(name) {
		fail(w, http.StatusNotFound, "not_found", "no such picture")
		return
	}
	if _, err := s.Store.Replay(id); err != nil {
		fail(w, http.StatusNotFound, "not_found", "this session has no replay")
		return
	}
	b, err := os.ReadFile(filepath.Join(s.Host.ReplayDir(id), name))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "no such picture")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// A picture's name is never written twice.
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	_, _ = w.Write(b)
}
