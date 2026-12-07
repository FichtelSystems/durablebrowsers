package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestReplaySteps(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, err := s.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.NextStep("s_a"); err != nil || n != 1 {
		t.Fatalf("the first step's number: %d %v", n, err)
	}
	for n := 1; n <= 3; n++ {
		st := Step{SessionID: "s_a", N: n, Tool: "browser_click", Args: "ref=e2", At: int64(1000 * n), Before: "0001-b.jpg"}
		if err := s.AddStep(ws.ID, st, 100); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddStep(ws.ID, Step{SessionID: "s_a", N: 2, Tool: "browser_click", At: 5}, 0); err == nil {
		t.Error("a step's number was taken twice")
	}
	if err := s.FinishStep("s_a", 2, "0002-a.jpg", 3, 400); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStep("s_a", 9, "0009-a.jpg", 0, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("finishing a step that is not there: %v", err)
	}
	r, err := s.Replay("s_a")
	if err != nil || r.WorkspaceID != ws.ID || r.Steps != 3 || r.Bytes != 700 || r.StartedAt != 1000 || r.LastAt != 3000 || r.SavedAt != 0 {
		t.Fatalf("the replay: %+v %v", r, err)
	}
	if n, _ := s.NextStep("s_a"); n != 4 {
		t.Errorf("the next step's number: %d", n)
	}
	page, err := s.Steps("s_a", 1, 1)
	if err != nil || len(page) != 1 || page[0].N != 2 || page[0].After != "0002-a.jpg" || page[0].Clip != 3 || page[0].Args != "ref=e2" {
		t.Fatalf("the second step: %+v %v", page, err)
	}
	if old, _ := s.UnsavedBefore(ws.ID, 3001); len(old) != 1 || old[0].SessionID != "s_a" {
		t.Errorf("unsaved before: %+v", old)
	}
	if err := s.SaveReplay("s_a", 4000); err != nil {
		t.Fatal(err)
	}
	if old, _ := s.UnsavedBefore(ws.ID, 3001); len(old) != 0 {
		t.Errorf("a saved replay is listed as unsaved: %+v", old)
	}
	if err := s.DeleteReplay("s_a", true); !errors.Is(err, ErrNotFound) {
		t.Errorf("a saved replay deleted as unsaved: %v", err)
	}
	if err := s.DeleteReplay("s_a", false); err != nil {
		t.Fatal(err)
	}
	if steps, _ := s.Steps("s_a", 0, 10); len(steps) != 0 {
		t.Errorf("the steps outlived their replay: %+v", steps)
	}
	if _, err := s.Replay("s_a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the replay after its delete: %v", err)
	}
}
