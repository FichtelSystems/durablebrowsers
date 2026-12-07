package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestMigrationOfTheCDPCapability(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:19])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_one', 'workspace', 'ws_one', 'one', x'0102', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, role, created_at) VALUES ('k_view', 'workspace', 'ws_one', 'board', x'04', 'view', 1)`,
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
	for _, id := range []string{"k_one", "k_view", "k_app"} {
		if k, err := s.Key(id); err != nil || k.CDP {
			t.Errorf("%s after the step: cdp %v %v", id, k.CDP, err)
		}
	}

	if err := s.CreateKey(Key{ID: "k_door", WorkspaceID: "ws_one", Name: "door", CDP: true, Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Fatal(err)
	}
	if k, err := s.Key("k_door"); err != nil || !k.CDP {
		t.Errorf("a key made with the door: %+v %v", k, err)
	}
	if err := s.CreateKey(Key{ID: "k_appdoor", Kind: KeyApp, Name: "app", CDP: true, Hash: []byte("h2"), CreatedAt: Now()}); err != nil {
		t.Errorf("an app key with the door: %v", err)
	}
	if err := s.CreateKey(Key{ID: "k_viewdoor", WorkspaceID: "ws_one", Name: "board", Role: RoleView, CDP: true, Hash: []byte("h3"), CreatedAt: Now()}); err == nil {
		t.Error("a view key was stored with the door")
	}

	k, err := s.UpdateKey("k_door", func(k *Key) error { k.CDP = false; return nil })
	if err != nil || k.CDP {
		t.Fatalf("taking the door away: %+v %v", k, err)
	}
	if k, _ := s.Key("k_door"); k.CDP {
		t.Error("the door is still stored")
	}
	if _, err := s.UpdateKey("k_view", func(k *Key) error { k.CDP = true; return nil }); err == nil {
		t.Error("a view key was given the door")
	}
	if k, _ := s.Key("k_view"); k.CDP {
		t.Error("a view key holds the door")
	}
	if _, err := s.UpdateKey("k_none", func(k *Key) error { k.CDP = true; return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key that is not there: %v", err)
	}
}
