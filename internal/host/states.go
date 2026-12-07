package host

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A browser_state export is a file of login cookies in the data folder, in states/<workspace>/.

const RuleStateDelete = "stateDelete"

const StateKeep = 7 * 24 * time.Hour

func (h *Host) StatesDir(workspaceID string) string {
	return filepath.Join(h.cfg.DataDir, "states", workspaceID)
}

func (h *Host) stateFiles(workspaceID string, now int64) (names []string, sizes []int64, expired []bool) {
	entries, err := os.ReadDir(h.StatesDir(workspaceID))
	if err != nil {
		return nil, nil, nil
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		names = append(names, e.Name())
		sizes = append(sizes, info.Size())
		expired = append(expired, now-info.ModTime().UnixMilli() >= StateKeep.Milliseconds())
	}
	return names, sizes, expired
}

func (h *Host) statesSize(workspaceID string, now int64) int64 {
	_, sizes, expired := h.stateFiles(workspaceID, now)
	var total int64
	for i, n := range sizes {
		if !expired[i] {
			total += n
		}
	}
	return total
}

func (s *sweep) statesExpire(ws store.Workspace) {
	names, _, expired := s.h.stateFiles(ws.ID, s.now)
	var due []string
	for i, n := range names {
		if expired[i] {
			due = append(due, n)
		}
	}
	if len(due) == 0 {
		return
	}
	s.act(Act{Rule: RuleStateDelete, WorkspaceID: ws.ID, Text: fmt.Sprintf("deleted %d exported states: older than 7d", len(due))},
		func(a *Act) bool {
			n := 0
			for _, name := range due {
				if os.Remove(filepath.Join(s.h.StatesDir(ws.ID), name)) == nil {
					n++
				}
			}
			a.Text = fmt.Sprintf("deleted %d exported states: older than 7d", n)
			return n > 0
		})
}
