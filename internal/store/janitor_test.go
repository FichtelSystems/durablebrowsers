package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationElevenKeepsWhatACallerKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:10])
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`INSERT INTO workspaces (id, name, created_at) VALUES ('ws', 'default', 1);
		INSERT INTO sessions (id, workspace_id, kind, state, reason, created_at, last_used_at) VALUES
			('s_kept', 'ws', 'browser', 'hibernated', 'closed by k_abc claude', 1, 1),
			('s_owner', 'ws', 'browser', 'hibernated', 'closed by the owner', 1, 1),
			('s_idle', 'ws', 'browser', 'hibernated', 'nobody used it for 10m', 1, 1),
			('s_stop', 'ws', 'browser', 'hibernated', 'the daemon stopped', 1, 1),
			('s_shut', 'ws', 'browser', 'closed', 'closed by k_abc claude', 1, 1)`)
	if err != nil {
		s.Close()
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[string]bool{"s_kept": true, "s_owner": true, "s_idle": false, "s_stop": false, "s_shut": false} {
		if x, err := s.Session(id); err != nil || x.Keep != want {
			t.Errorf("%s: keep %v, want %v (%v)", id, x.Keep, want, err)
		}
	}
	if err := s.SetKeep("s_idle", true); err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Session("s_idle"); !x.Keep {
		t.Error("keep was not written")
	}
}

func TestDeleteClosedSession(t *testing.T) {
	s, ws := fresh(t)
	gone, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	open, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindTab, State: StateHibernated})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{gone.ID, open.ID} {
		if err := s.AddEvent(Event{WorkspaceID: ws.ID, SessionID: id, Kind: EventLifecycle, Text: "opened"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.JanitorAct(ws.ID, gone.ID, "hibernatedClose", "closed "+gone.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(gone.ID, StateClosed, "done"); err != nil {
		t.Fatal(err)
	}
	x, _ := s.Session(gone.ID)
	if before, _ := s.ClosedBefore(ws.ID, x.ClosedAt); len(before) != 0 {
		t.Errorf("closed before its own close: %+v", before)
	}
	before, err := s.ClosedBefore(ws.ID, x.ClosedAt+1)
	if err != nil || len(before) != 1 || before[0].ID != gone.ID {
		t.Fatalf("closed before: %+v %v", before, err)
	}
	if other, _ := s.ClosedBefore("ws_other", x.ClosedAt+1); len(other) != 0 {
		t.Errorf("another workspace's: %+v", other)
	}
	n, err := s.DeleteSession(gone.ID)
	if err != nil || n != 1 {
		t.Fatalf("delete: %d %v", n, err)
	}
	if _, err := s.Session(gone.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the record stays: %v", err)
	}
	if got, _ := s.Events(gone.ID, 10); len(got) != 1 || got[0].Kind != EventJanitor {
		t.Errorf("what stays of its log: %+v", got)
	}
	if _, err := s.DeleteSession(open.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a session that is not closed: %v", err)
	}
	if _, err := s.Session(open.ID); err != nil {
		t.Errorf("the open session went: %v", err)
	}
}

func TestProfileByName(t *testing.T) {
	s, ws := fresh(t)
	p, err := s.EnsureProfile(ws.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.ProfileByName(ws.ID, "shop"); err != nil || got.ID != p.ID {
		t.Errorf("by name: %+v %v", got, err)
	}
	if err := s.TrashProfile(p.ID, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ProfileByName(ws.ID, "shop"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a profile in the trash: %v", err)
	}
}
