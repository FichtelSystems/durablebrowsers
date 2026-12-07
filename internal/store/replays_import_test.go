package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestReplayNamedListedAndAdded(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, err := s.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	steps := []Step{{N: 1, Tool: "browser_click", At: 10}, {N: 2, Tool: "browser_click", At: 20}}
	if err := s.AddReplay(Replay{SessionID: "r_a", WorkspaceID: ws.ID, StartedAt: 10, LastAt: 20, SavedAt: 99, Bytes: 5, Name: "first"}, steps); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReplay(Replay{SessionID: "r_b", WorkspaceID: ws.ID, StartedAt: 30, LastAt: 40}, steps[:1]); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReplay(Replay{SessionID: "r_c", WorkspaceID: other.ID, StartedAt: 1, LastAt: 1}, steps[:1]); err != nil {
		t.Fatal(err)
	}
	if err := s.AddReplay(Replay{SessionID: "r_d", WorkspaceID: ws.ID}, []Step{steps[0], steps[0]}); err == nil {
		t.Error("a replay with a step number twice was added")
	}
	if _, err := s.Replay("r_d"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the refused replay: %v", err)
	}
	list, err := s.Replays(ws.ID, 10)
	if err != nil || len(list) != 2 || list[0].SessionID != "r_b" || list[1].Name != "first" || list[1].Steps != 2 || list[1].SavedAt != 99 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := s.RenameReplay("r_b", "second"); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.Replay("r_b"); r.Name != "second" {
		t.Errorf("name: %q", r.Name)
	}
	if err := s.RenameReplay("r_none", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("renaming none: %v", err)
	}
}
