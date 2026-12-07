package store

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationTenKeepsEveryKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:9])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO keys (id, workspace_id, name, hash, created_at, last_used_at) VALUES ('k_one', 'ws_one', 'one', x'0102', 1, 5)`,
		`INSERT INTO keys (id, workspace_id, name, hash, created_at, revoked_at) VALUES ('k_gone', 'ws_one', 'gone', x'03', 2, 9)`,
		`INSERT INTO sessions (id, workspace_id, key_id, kind, state, created_at, last_used_at) VALUES ('s_one', 'ws_one', 'k_one', 'tab', 'hibernated', 1, 1)`,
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

	k, err := s.Key("k_one")
	if err != nil || k.Kind != KeyWorkspace || k.WorkspaceID != "ws_one" || k.Name != "one" || !bytes.Equal(k.Hash, []byte{1, 2}) ||
		k.CreatedAt != 1 || k.LastUsedAt != 5 || k.RevokedAt != 0 || k.Limits != "{}" {
		t.Errorf("the key after migration 10: %+v %v", k, err)
	}
	if k, err := s.Key("k_gone"); err != nil || k.RevokedAt != 9 || k.Kind != KeyWorkspace {
		t.Errorf("the revoked key after migration 10: %+v %v", k, err)
	}
	if list, _ := s.Keys(); len(list) != 1 || list[0].ID != "k_one" {
		t.Errorf("the keys after migration 10: %+v", list)
	}
	if x, err := s.Session("s_one"); err != nil || x.KeyID != "k_one" {
		t.Errorf("the session after migration 10: %+v %v", x, err)
	}
	if err := s.CreateKey(Key{ID: "k_two", WorkspaceID: "ws_nowhere", Name: "two", Hash: []byte("h"), CreatedAt: Now()}); err == nil {
		t.Error("after migration 10 a key was stored for a workspace that is not there")
	}
	if err := s.CreateKey(Key{ID: "k_app", Kind: KeyApp, Name: "app", Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Errorf("an app key after migration 10: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_x', 'app', 'ws_one', 'x', x'00', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_y', 'workspace', NULL, 'y', x'00', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, limits, created_at) VALUES ('k_z', 'workspace', 'ws_one', 'z', x'00', '{"maxLive":1}', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_w', 'other', NULL, 'w', x'00', 1)`,
	} {
		if _, err := s.db.Exec(q); err == nil {
			t.Errorf("the table took a key whose kind and workspace do not go together: %s", q)
		}
	}
}

func TestManagedWorkspaces(t *testing.T) {
	s, owned := fresh(t)
	app := Key{ID: "k_app", Kind: KeyApp, Name: "softpipe", Hash: []byte("h"), Limits: `{"maxWorkspaces":2}`, CreatedAt: Now()}
	if err := s.CreateKey(app); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Key(app.ID); err != nil || got.WorkspaceID != "" || got.Kind != KeyApp || got.Limits != `{"maxWorkspaces":2}` {
		t.Fatalf("the app key: %+v %v", got, err)
	}
	a, err := s.CreateManagedWorkspace("a", app.ID, 2)
	if err != nil || a.ManagedBy != app.ID {
		t.Fatalf("a managed workspace: %+v %v", a, err)
	}
	b, err := s.CreateManagedWorkspace("b", app.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateManagedWorkspace("c", app.ID, 2); !errors.Is(err, ErrLimit) {
		t.Errorf("a third workspace over a limit of two: %v", err)
	}
	if _, err := s.CreateManagedWorkspace("default", app.ID, 0); !errors.Is(err, ErrExists) {
		t.Errorf("a managed workspace of a name that is taken: %v", err)
	}
	if list, _ := s.ManagedWorkspaces(app.ID); len(list) != 2 || list[0].ID == list[1].ID || (list[0].ID != a.ID && list[0].ID != b.ID) || (list[1].ID != a.ID && list[1].ID != b.ID) {
		t.Errorf("the app's workspaces: %+v", list)
	}
	if err := s.DeleteWorkspace(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateManagedWorkspace("c", app.ID, 2); err != nil {
		t.Errorf("a deleted workspace does not free its place: %v", err)
	}

	k := Key{ID: "k_worker", WorkspaceID: a.ID, Name: "worker", Hash: []byte("h"), CreatedAt: Now()}
	if err := s.CreateManagedKey(k, app.ID); err != nil {
		t.Errorf("a key in the app's workspace: %v", err)
	}
	if err := s.CreateManagedKey(Key{ID: "k_steal", WorkspaceID: owned.ID, Name: "x", Hash: []byte("h"), CreatedAt: Now()}, app.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("an app's key in the owner's workspace: %v", err)
	}

	for _, ws := range []string{a.ID, a.ID, owned.ID} {
		if _, err := s.CreateSession(Session{WorkspaceID: ws, Kind: KindTab, State: StateLive}); err != nil {
			t.Fatal(err)
		}
	}
	c, err := s.Workspace("c")
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: c.ID, Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := s.AppOpenSessions(app.ID); err != nil || n != 3 {
		t.Errorf("the app's open sessions: %d %v", n, err)
	}
	if err := s.SetState(x.ID, StateClosed, ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.AppOpenSessions(app.ID); n != 2 {
		t.Errorf("a closed session still counts: %d", n)
	}

	// Limits change only on an app key.
	if _, err := s.UpdateKeyLimits(k.ID, func(string) (string, error) { return "{}", nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("limits on a workspace key: %v", err)
	}
	if got, err := s.UpdateKeyLimits(app.ID, func(string) (string, error) { return `{"maxLive":1}`, nil }); err != nil || got.Limits != `{"maxLive":1}` {
		t.Errorf("the app's limits: %+v %v", got, err)
	}

	if err := s.RevokeKey(app.ID); err != nil {
		t.Fatal(err)
	}
	if w, err := s.Workspace(a.ID); err != nil || w.ManagedBy != "" {
		t.Errorf("a workspace of a revoked app: %+v %v", w, err)
	}
	if got, _ := s.Key(k.ID); got.RevokedAt != 0 {
		t.Error("a key of a revoked app's workspace was revoked")
	}
	if list, _ := s.ManagedWorkspaces(app.ID); len(list) != 0 {
		t.Errorf("a revoked app still manages %+v", list)
	}
	if _, err := s.CreateManagedWorkspace("d", app.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("a workspace of a revoked app: %v", err)
	}
	if err := s.CreateManagedKey(Key{ID: "k_late", WorkspaceID: a.ID, Name: "late", Hash: []byte("h"), CreatedAt: Now()}, app.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key made by a revoked app: %v", err)
	}
}

func TestAnIDNeverFindsAName(t *testing.T) {
	s, _ := fresh(t)
	named, err := s.CreateWorkspace("ws_x", "")
	if err != nil {
		t.Fatal(err)
	}
	if w, err := s.Workspace("ws_x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a name like an id found %+v %v", w, err)
	}
	if w, err := s.Workspace(named.ID); err != nil || w.Name != "ws_x" {
		t.Errorf("by its id: %+v %v", w, err)
	}
}
