package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationSeventeenKeepsEveryKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:16])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_one', 'workspace', 'ws_one', 'one', x'0102', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_app', 'app', NULL, 'app', x'03', 1)`,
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
	for _, id := range []string{"k_one", "k_app"} {
		k, err := s.Key(id)
		if err != nil || k.Role != RoleControl || k.ExpiresAt != 0 || k.PrevHash != nil || k.PrevUntil != 0 || !k.Valid(Now()) {
			t.Errorf("%s after migration 17: %+v %v", id, k, err)
		}
	}
	if err := s.CreateKey(Key{ID: "k_view", WorkspaceID: "ws_one", Name: "board", Role: RoleView, Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Errorf("a view key: %v", err)
	}
	if err := s.CreateKey(Key{ID: "k_appview", Kind: KeyApp, Name: "app", Role: RoleView, Hash: []byte("h"), CreatedAt: Now()}); err == nil {
		t.Error("an app key was stored with the view role")
	}
	if err := s.CreateKey(Key{ID: "k_odd", WorkspaceID: "ws_one", Name: "odd", Role: "admin", Hash: []byte("h"), CreatedAt: Now()}); err == nil {
		t.Error("a key was stored with a role that is none")
	}
}

func TestKeyExpiryAndRotation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, _ := s.CreateWorkspace("default", "")
	if err := s.CreateKey(Key{ID: "k_one", WorkspaceID: ws.ID, Name: "one", Hash: []byte("a"), ExpiresAt: 500, CreatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	k, _ := s.Key("k_one")
	if k.ExpiresAt != 500 || k.Valid(500) || !k.Valid(499) {
		t.Errorf("an end at 500: %+v", k)
	}
	if k, err = s.SetKeyExpiry("k_one", 0); err != nil || k.ExpiresAt != 0 || !k.Valid(1<<50) {
		t.Errorf("no end: %+v %v", k, err)
	}
	if k, err = s.RotateKey("k_one", []byte("b"), 900); err != nil || !bytes.Equal(k.Hash, []byte("b")) || !bytes.Equal(k.PrevHash, []byte("a")) || k.PrevUntil != 900 {
		t.Errorf("a rotation: %+v %v", k, err)
	}
	// The kept secret is forgotten by the grace it had, not by another.
	if err := s.ForgetPrevSecret("k_one", 899); err != nil {
		t.Fatal(err)
	}
	if k, _ = s.Key("k_one"); k.PrevHash == nil {
		t.Error("a kept secret was forgotten by another grace")
	}
	if err := s.ForgetPrevSecret("k_one", 900); err != nil {
		t.Fatal(err)
	}
	if k, _ = s.Key("k_one"); k.PrevHash != nil || k.PrevUntil != 0 {
		t.Errorf("a kept secret after its grace: %+v", k)
	}
	if k, err = s.RotateKey("k_one", []byte("c"), 0); err != nil || !bytes.Equal(k.Hash, []byte("c")) || k.PrevHash != nil || k.PrevUntil != 0 {
		t.Errorf("a rotation without a grace: %+v %v", k, err)
	}
	// Tools and end change in one step.
	if k, err = s.UpdateKey("k_one", func(k *Key) error { k.Tools, k.ExpiresAt = "full", 777; return nil }); err != nil || k.Tools != "full" || k.ExpiresAt != 777 {
		t.Errorf("UpdateKey: %+v %v", k, err)
	}
	refused := errors.New("refused")
	if _, err := s.UpdateKey("k_one", func(k *Key) error { k.Tools, k.ExpiresAt = "core", 1; return refused }); !errors.Is(err, refused) {
		t.Errorf("UpdateKey refused: %v", err)
	}
	if k, _ = s.Key("k_one"); k.Tools != "full" || k.ExpiresAt != 777 {
		t.Errorf("a refused UpdateKey wrote: %+v", k)
	}
	if err := s.RevokeKey("k_one"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetKeyExpiry("k_one", 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("an end for a revoked key: %v", err)
	}
	if _, err := s.RotateKey("k_one", []byte("d"), 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("a rotation of a revoked key: %v", err)
	}
}

// An export reads windows of ids oldest first, with its filters, and ends at the id it was given.
func TestExportEvents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range 2500 {
		ws, session := "ws_a", "s_a"
		if i%2 == 1 {
			ws, session = "ws_b", "s_b"
		}
		if err := s.AddEvent(Event{At: int64(1000 + i), WorkspaceID: ws, SessionID: session, Kind: EventLifecycle, Text: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	last, _ := s.LastEventID()
	read := func(q ExportQuery) []Event {
		var all []Event
		for reads := 0; ; reads++ {
			got, next, done, err := s.ExportEvents(q)
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, got...)
			if done {
				return all
			}
			if reads > 10 {
				t.Fatal("the export does not end")
			}
			q.After = next
		}
	}
	if got := read(ExportQuery{Through: last}); len(got) != 2500 || got[0].At != 1000 || got[2499].At != 3499 {
		t.Errorf("every event: %d", len(got))
	}
	got := read(ExportQuery{Through: last, Workspaces: []string{"ws_b"}, From: 1100, To: 1200})
	if len(got) != 50 {
		t.Errorf("a workspace and a time: %d", len(got))
	}
	for i, e := range got {
		if e.WorkspaceID != "ws_b" || e.At < 1100 || e.At >= 1200 || i > 0 && e.ID <= got[i-1].ID {
			t.Errorf("event %d: %+v", i, e)
		}
	}
	if got := read(ExportQuery{Through: last, SessionID: "s_a", To: 1010}); len(got) != 5 {
		t.Errorf("a session: %d", len(got))
	}
	if got := read(ExportQuery{Through: last, Workspaces: []string{}}); len(got) != 0 {
		t.Errorf("no workspace: %d", len(got))
	}
}

func TestExportStart(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if after, err := s.ExportStart(5); err != nil || after != 0 {
		t.Errorf("an empty log: %d %v", after, err)
	}
	minute := int64(60_000)
	for i := range 1000 { // one event a minute, ids 1 to 1000
		if err := s.AddEvent(Event{At: int64(i+1) * minute, WorkspaceID: "ws_a", Kind: EventLifecycle}); err != nil {
			t.Fatal(err)
		}
	}
	if after, err := s.ExportStart(500 * minute); err != nil || after != 439 {
		t.Errorf("since minute 500: %d %v", after, err)
	}
	if after, _ := s.ExportStart(1); after != 0 {
		t.Errorf("since before the log: %d", after)
	}
	if after, _ := s.ExportStart(5000 * minute); after != 1000 {
		t.Errorf("since after the log: %d", after)
	}
}
