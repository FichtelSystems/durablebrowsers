package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// Step 30 adds a session's fork_of and changes no row.
func TestMigrationOfForks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:29]) // the steps before 30, which adds it
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO profiles (id, workspace_id, name, mode, created_at) VALUES ('p_one', 'ws_one', 'shop', 'full', 1)`,
		`INSERT INTO sessions (id, workspace_id, profile_id, kind, state, created_at, last_used_at) VALUES ('s_old', 'ws_one', 'p_one', 'browser', 'hibernated', 1, 1)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if x, err := s.Session("s_old"); err != nil || x.ForkOf != "" || x.ProfileID != "p_one" {
		t.Fatalf("a session after the step: %+v %v", x, err)
	}
	if p, err := s.Profile("p_one"); err != nil || p.Mode != ModeFull {
		t.Fatalf("a profile after the step: %+v %v", p, err)
	}
	for range 3 {
		x, err := s.CreateSession(Session{WorkspaceID: "ws_one", ForkOf: "p_one", Kind: KindTab, State: StateStarting})
		if err != nil {
			t.Fatalf("a fork beside the profile's own session: %v", err)
		}
		if got, err := s.Session(x.ID); err != nil || got.ForkOf != "p_one" || got.ProfileID != "" {
			t.Fatalf("a fork as stored: %+v %v", got, err)
		}
	}
	if _, err := s.CreateSession(Session{WorkspaceID: "ws_one", ProfileID: "p_one", Kind: KindBrowser, State: StateStarting}); !errors.Is(err, ErrExists) {
		t.Errorf("a second session of the profile itself: %v, want ErrExists", err)
	}
}

func TestProfileMode(t *testing.T) {
	s := openTest(t)
	ws, err := s.CreateWorkspace("modes", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProfileMode(ws.ID, "light-one", "", ModeLight)
	if err != nil || p.Mode != ModeLight {
		t.Fatalf("made light: %+v %v", p, err)
	}
	if _, err := s.CreateProfileMode(ws.ID, "odd", "", "heavy"); !errors.Is(err, ErrBadMode) {
		t.Errorf("an unknown mode: %v", err)
	}
	if p, err = s.SetProfileMode(p.ID, ModeFull); err != nil || p.Mode != ModeFull {
		t.Fatalf("set full: %+v %v", p, err)
	}
	if got, _ := s.Profile(p.ID); got.Mode != ModeFull {
		t.Errorf("read after the change: %q", got.Mode)
	}
	if _, err := s.SetProfileMode(p.ID, "half"); !errors.Is(err, ErrBadMode) {
		t.Errorf("an unknown mode: %v", err)
	}
	if err := s.TrashProfile(p.ID, Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProfileMode(p.ID, ModeLight); !errors.Is(err, ErrTrashed) {
		t.Errorf("a trashed profile: %v", err)
	}
	if _, err := s.SetProfileMode("p_none", ModeLight); !errors.Is(err, ErrNotFound) {
		t.Errorf("no profile: %v", err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindBrowser, State: StateStarting})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(x.ID); err != nil { // cached
		t.Fatal(err)
	}
	if err := s.SetKind(x.ID, KindTab); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Session(x.ID); got.Kind != KindTab {
		t.Errorf("kind after SetKind: %q", got.Kind)
	}
}
