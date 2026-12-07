package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestKeyToolSets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:15])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_old', 'workspace', 'ws_one', 'old', x'01', 1)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_app', 'app', NULL, 'app', x'02', 1)`,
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

	for _, id := range []string{"k_old", "k_app"} {
		if k, err := s.Key(id); err != nil || k.Tools != "full" {
			t.Errorf("%s after migration 16: %q %v, want full", id, k.Tools, err)
		}
	}
	if err := s.CreateKey(Key{ID: "k_new", WorkspaceID: "ws_one", Name: "new", Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.Key("k_new"); k.Tools != "core" {
		t.Errorf("a new key without a set has %q, want core", k.Tools)
	}
	if err := s.CreateKey(Key{ID: "k_list", WorkspaceID: "ws_one", Name: "list", Tools: "browser_open,browser_hover", Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Fatal(err)
	}
	if k, _ := s.Key("k_list"); k.Tools != "browser_open,browser_hover" {
		t.Errorf("a key made with a list has %q", k.Tools)
	}

	k, err := s.UpdateKeyTools("k_new", func(k Key) (string, error) {
		if k.Tools != "core" {
			t.Errorf("the change got %q, want core", k.Tools)
		}
		return "full", nil
	})
	if err != nil || k.Tools != "full" {
		t.Errorf("UpdateKeyTools: %+v %v", k, err)
	}
	refused := errors.New("no")
	if _, err := s.UpdateKeyTools("k_new", func(Key) (string, error) { return "", refused }); !errors.Is(err, refused) {
		t.Errorf("a refused change: %v", err)
	}
	if k, _ := s.Key("k_new"); k.Tools != "full" {
		t.Errorf("a refused change wrote %q", k.Tools)
	}
	if err := s.RevokeKey("k_new"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateKeyTools("k_new", func(Key) (string, error) { return "core", nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("a revoked key's set changed: %v", err)
	}
	if _, err := s.UpdateKeyTools("k_nowhere", func(Key) (string, error) { return "core", nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key that is not there: %v", err)
	}
}
