package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (s *Server) exportEvents(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	q := r.URL.Query()
	var x store.ExportQuery
	for _, p := range []struct {
		name string
		into *int64
	}{{"since", &x.From}, {"until", &x.To}} {
		if v := q.Get(p.name); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n <= 0 {
				fail(w, http.StatusBadRequest, "bad_request", p.name+" is a time in Unix milliseconds")
				return
			}
			*p.into = n
		}
	}
	if x.From > 0 && x.To > 0 && x.To <= x.From {
		fail(w, http.StatusBadRequest, "bad_request", "until comes after since")
		return
	}
	switch {
	case q.Get("session") != "":
		sess, err := s.Store.Session(q.Get("session"))
		if err != nil || !id.may(sess.WorkspaceID) {
			fail(w, http.StatusNotFound, "not_found", "no such session")
			return
		}
		if ws := q.Get("workspace"); ws != "" {
			if got, err := s.Store.Workspace(ws); err != nil || got.ID != sess.WorkspaceID {
				fail(w, http.StatusNotFound, "not_found", "no such session in that workspace")
				return
			}
		}
		x.SessionID, x.Workspaces = sess.ID, []string{sess.WorkspaceID}
	case q.Get("workspace") != "":
		ws, err := s.Store.Workspace(q.Get("workspace"))
		if err != nil || !id.may(ws.ID) {
			fail(w, http.StatusNotFound, "not_found", "no such workspace")
			return
		}
		x.Workspaces = []string{ws.ID}
	case id.app():
		list, err := s.Store.ManagedWorkspaces(id.key.ID)
		if err != nil {
			failWith(w, err)
			return
		}
		x.Workspaces = []string{}
		for _, ws := range list {
			x.Workspaces = append(x.Workspaces, ws.ID)
		}
	}
	release, err := s.openStream(id)
	if errors.Is(err, errStreams) {
		fail(w, http.StatusServiceUnavailable, "busy", fmt.Sprintf("a caller has at most %d streams and exports open (an app with its workspaces' keys), the daemon %d: wait for one to end", maxStreams, maxStreamsAll))
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	defer release()
	last, err := s.Store.LastEventID()
	if err != nil {
		failWith(w, err)
		return
	}
	x.Through = last
	if x.From > 0 {
		// Not from the log's beginning: from about the first id of since.
		if x.After, err = s.Store.ExportStart(x.From); err != nil {
			failWith(w, err)
			return
		}
	}

	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson")
	h.Set("Content-Disposition", `attachment; filename="durablebrowsers-log.jsonl"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	enc := json.NewEncoder(w)
	cache := newNames()
	for {
		if r.Context().Err() != nil {
			return
		}
		events, next, done, err := s.Store.ExportEvents(x)
		if err != nil {
			// The status is sent: the last line says the file is cut.
			s.logError("export the log", err)
			_ = enc.Encode(map[string]any{"error": map[string]string{"code": "failed", "message": "the log could not be read to its end: this file is cut"}})
			return
		}
		for _, e := range events {
			if err := enc.Encode(s.eventOut(e, cache)); err != nil {
				return // the reader went away
			}
		}
		if flusher != nil && len(events) > 0 {
			flusher.Flush()
		}
		if done {
			return
		}
		x.After = next
	}
}
