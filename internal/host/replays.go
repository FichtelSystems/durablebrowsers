package host

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const RuleReplayDelete = "replayDelete"

func (h *Host) ReplayDir(sessionID string) string {
	return filepath.Join(h.cfg.DataDir, "replays", sessionID)
}

// ErrReplayLive is a delete of the replay of a session that still runs: its recorder writes into the
// folder, and a delete would take its new pictures.
var ErrReplayLive = errors.New("the session runs and records into this replay: pause or close it first")

// An imported replay (`r_…`) has no session and is never live.
func (h *Host) DeleteReplay(sessionID string) error {
	if x, err := h.cfg.Store.Session(sessionID); err == nil && (x.State == store.StateLive || x.State == store.StateStarting) {
		return ErrReplayLive
	}
	if err := h.cfg.Store.DeleteReplay(sessionID, false); err != nil {
		return err
	}
	if dir := h.ReplayDir(sessionID); h.cfg.RemoveAll(dir) != nil {
		go h.removeHeld(dir)
	}
	return nil
}

// sweepReplays runs at the start: what a crash or a kill leaves of the files of an import or an export
// (replays/.incoming), and the folder of an import that never got its rows (replays/r_*).
func (h *Host) sweepReplays() {
	root := filepath.Join(h.cfg.DataDir, "replays")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		switch {
		case e.Name() == ".incoming":
			if left, err := os.ReadDir(path); err == nil {
				for _, f := range left {
					_ = os.RemoveAll(filepath.Join(path, f.Name()))
				}
			}
		case e.IsDir() && strings.HasPrefix(e.Name(), "r_"):
			if _, err := h.cfg.Store.Replay(e.Name()); errors.Is(err, store.ErrNotFound) {
				if h.cfg.RemoveAll(path) != nil {
					go h.removeHeld(path)
				}
			}
		}
	}
}

func (s *sweep) replayDelete(ws store.Workspace, d settings.Duration) error {
	if d.Never() {
		return nil
	}
	h := s.h
	old, err := h.cfg.Store.UnsavedBefore(ws.ID, s.now-time.Duration(d).Milliseconds()+1)
	if err != nil {
		return err
	}
	for _, r := range old {
		a := Act{Rule: RuleReplayDelete, WorkspaceID: ws.ID, SessionID: r.SessionID,
			Text: "deleted the replay of " + r.SessionID + ": nobody saved it and its last step was " + d.String() + " ago"}
		s.act(a, func(*Act) bool {
			if err := h.cfg.Store.DeleteReplay(r.SessionID, true); err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					h.cfg.Log.Error("janitor: delete a replay", "session", r.SessionID, "err", err)
				}
				return false
			}
			if dir := h.ReplayDir(r.SessionID); h.cfg.RemoveAll(dir) != nil {
				go h.removeHeld(dir)
			}
			return true
		})
	}
	return nil
}
