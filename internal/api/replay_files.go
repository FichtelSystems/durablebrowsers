package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/replayfile"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const maxReplays = 500

type replaysJSON struct {
	Replays []replayJSON `json:"replays"`
}

type replayPatch struct {
	Name  *string `json:"name,omitempty" doc:"up to 80 printing characters, \"\" for none"`
	Saved *bool   `json:"saved,omitempty" doc:"true keeps the replay past replayDelete, false gives it up to the rule again"`
}

// listReplays answers a workspace's replays.
func (s *Server) listReplays(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	rows, err := s.Store.Replays(ws.ID, maxReplays)
	if err != nil {
		failWith(w, err)
		return
	}
	out := replaysJSON{Replays: []replayJSON{}}
	for _, rp := range rows {
		out.Replays = append(out.Replays, replayOut(rp))
	}
	writeJSON(w, http.StatusOK, out)
}

// patchReplay saves or names a replay.
func (s *Server) patchReplay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in replayPatch
	if !body(w, r, &in) {
		return
	}
	if in.Name == nil && in.Saved == nil {
		fail(w, http.StatusBadRequest, "bad_request", "name, saved or both")
		return
	}
	rp, err := s.Store.Replay(id)
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "this session has no replay")
		return
	}
	if in.Name != nil {
		if err := replayfile.ValidName(*in.Name); err != nil {
			failField(w, "name", err.Error())
			return
		}
		if err := s.Store.RenameReplay(id, *in.Name); err != nil {
			failWith(w, err)
			return
		}
	}
	if in.Saved != nil && *in.Saved != (rp.SavedAt != 0) {
		at := int64(0)
		if *in.Saved {
			at = store.Now()
		}
		if err := s.Store.SaveReplay(id, at); err != nil {
			failWith(w, err)
			return
		}
	}
	rp, err = s.Store.Replay(id)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, replayOut(rp))
}

// deleteReplay deletes a replay, saved or not.
func (s *Server) deleteReplay(w http.ResponseWriter, r *http.Request) {
	if err := s.Host.DeleteReplay(r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "this session has no replay")
			return
		}
		if errors.Is(err, host.ErrReplayLive) {
			fail(w, http.StatusConflict, "in_use", err.Error())
			return
		}
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// exportReplay answers a replay as a file.
func (s *Server) exportReplay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rp, err := s.Store.Replay(id)
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "this session has no replay")
		return
	}
	// One file at a time, an export as an import: each is up to 512 MB on disk.
	if !s.importing.TryLock() {
		fail(w, http.StatusTooManyRequests, "busy", "another replay file is being made or read: try again when it is done")
		return
	}
	defer s.importing.Unlock()
	rows, err := s.Store.Steps(id, 0, replayfile.MaxSteps+1)
	if err != nil {
		failWith(w, err)
		return
	}
	meta := replayfile.Meta{Name: rp.Name, StartedAt: rp.StartedAt, LastAt: rp.LastAt}
	for _, st := range rows {
		fs := replayfile.Step{
			N: st.N, Tool: st.Tool, Args: st.Args, Tab: st.Tab, URLBefore: st.URLBefore, URLAfter: st.URLAfter, At: st.At, Millis: st.Millis,
			Failed: st.Failed, Width: st.Width, Height: st.Height, Before: st.Before, After: st.After, Clip: st.Clip, Held: st.Held,
		}
		if st.Elements != "" {
			_ = json.Unmarshal([]byte(st.Elements), &fs.Elements)
		}
		meta.Steps = append(meta.Steps, fs)
	}
	tmp, err := os.CreateTemp(s.incoming(), ".export-*")
	if err != nil {
		failWith(w, err)
		return
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	if err := replayfile.Write(tmp, meta, os.DirFS(s.Host.ReplayDir(id)), store.Now()); err != nil {
		var inv *replayfile.Invalid
		switch {
		case errors.Is(err, replayfile.ErrTooLarge):
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "this replay is beyond what a replay file holds: "+err.Error())
		case errors.As(err, &inv):
			fail(w, http.StatusUnprocessableEntity, "not_exportable", "this replay cannot be made into a file that imports: "+inv.Why)
		default:
			failWith(w, err)
		}
		return
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		failWith(w, err)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		failWith(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "replay-"+id+".dbreplay"))
	w.Header().Set("Content-Length", fmt.Sprint(size))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = io.Copy(w, tmp)
}

func (s *Server) incoming() string {
	dir := filepath.Join(filepath.Dir(s.Host.ReplayDir("x")), ".incoming")
	_ = os.MkdirAll(dir, 0o700)
	return dir
}

// importReplay reads a file into a new, saved replay of a workspace.
func (s *Server) importReplay(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if !s.importing.TryLock() {
		fail(w, http.StatusTooManyRequests, "busy", "another replay is being imported: try again when it is done")
		return
	}
	defer s.importing.Unlock()
	tooLarge := func(why string) {
		fail(w, http.StatusRequestEntityTooLarge, "too_large", why)
	}
	if r.ContentLength > replayfile.MaxFile {
		tooLarge(fmt.Sprintf("a replay file is at most %d MB", replayfile.MaxFile>>20))
		return
	}
	tmp, err := os.CreateTemp(s.incoming(), ".import-*")
	if err != nil {
		failWith(w, err)
		return
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	size, err := io.Copy(tmp, http.MaxBytesReader(w, r.Body, replayfile.MaxFile))
	if err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			tooLarge(fmt.Sprintf("a replay file is at most %d MB", replayfile.MaxFile>>20))
			return
		}
		fail(w, http.StatusBadRequest, "bad_request", "the file did not arrive whole")
		return
	}
	now := store.Now()
	a, err := replayfile.Open(r.Context(), tmp, size, now)
	var inv *replayfile.Invalid
	switch {
	case r.Context().Err() != nil:
		return // the client went away: nobody reads an answer
	case errors.As(err, &inv):
		fail(w, http.StatusBadRequest, "bad_file", "not a replay file: "+inv.Why)
		return
	case errors.Is(err, replayfile.ErrTooLarge):
		tooLarge(err.Error())
		return
	case err != nil:
		failWith(w, err)
		return
	}
	// An id of its own: nothing the file names is used for a row or a path.
	id := store.NewID("r_", 8)
	dir := s.Host.ReplayDir(id)
	if err := a.Extract(dir); err != nil {
		failWith(w, err)
		return
	}
	rp := store.Replay{SessionID: id, WorkspaceID: ws.ID, StartedAt: a.Meta.StartedAt, LastAt: a.Meta.LastAt, SavedAt: now, Bytes: a.Bytes, Name: a.Meta.Name}
	rows := make([]store.Step, 0, len(a.Meta.Steps))
	for _, fs := range a.Meta.Steps {
		st := store.Step{
			SessionID: id, N: fs.N, Tool: fs.Tool, Args: fs.Args, Tab: fs.Tab, URLBefore: fs.URLBefore, URLAfter: fs.URLAfter, At: fs.At, Millis: fs.Millis,
			Failed: fs.Failed, Width: fs.Width, Height: fs.Height, Before: fs.Before, After: fs.After, Clip: fs.Clip, Held: fs.Held,
		}
		if len(fs.Elements) > 0 {
			b, err := json.Marshal(fs.Elements)
			if err != nil {
				_ = os.RemoveAll(dir)
				failWith(w, err)
				return
			}
			st.Elements = string(b)
		}
		rows = append(rows, st)
	}
	if err := s.Store.AddReplay(rp, rows); err != nil {
		_ = os.RemoveAll(dir)
		failWith(w, err)
		return
	}
	rp, err = s.Store.Replay(id)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, replayOut(rp))
}
