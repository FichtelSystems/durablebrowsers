package store

import (
	"errors"
	"testing"
)

func TestPacksOnAndOff(t *testing.T) {
	s, ws := workflowStore(t)
	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	off, err := s.PacksOff(ws.ID)
	if err != nil || len(off) != 0 {
		t.Fatalf("a new workspace: %v %v", off, err)
	}
	if err := s.SetPackOn(ws.ID, "wikipedia", false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPackOn(ws.ID, "npm", true); err != nil {
		t.Fatal(err)
	}
	if off, _ := s.PacksOff(ws.ID); len(off) != 1 || !off["wikipedia"] {
		t.Fatalf("off: %v", off)
	}
	if off, _ := s.PacksOff(other.ID); len(off) != 0 {
		t.Fatalf("another workspace: %v", off)
	}
	if err := s.SetPackOn(ws.ID, "wikipedia", true); err != nil {
		t.Fatal(err)
	}
	if off, _ := s.PacksOff(ws.ID); len(off) != 0 {
		t.Fatalf("on again: %v", off)
	}
	if err := s.SetPackOn(other.ID, "npm", false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM site_packs WHERE workspace_id = ?`, other.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a deleted workspace's rows: %d %v", n, err)
	}
	if err := s.SetPackOn(other.ID, "npm", false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a deleted workspace: %v", err)
	}
}
