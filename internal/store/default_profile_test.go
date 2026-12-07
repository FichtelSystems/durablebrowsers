package store

import (
	"path/filepath"
	"testing"
)

func TestMigrationOfTheDefaultProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:23]) // the steps before 24, which adds it
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', '', 7)`,
		`INSERT INTO keys (id, kind, workspace_id, name, hash, created_at) VALUES ('k_one', 'workspace', 'ws_one', 'one', x'0102', 1)`,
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
	if k, err := s.Key("k_one"); err != nil || k.DefaultProfile != "" {
		t.Fatalf("a key after the step: %+v %v", k, err)
	}
	if err := s.CreateKey(Key{ID: "k_two", WorkspaceID: "ws_one", Name: "two", DefaultProfile: "proj", Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Fatal(err)
	}
	if k, err := s.Key("k_two"); err != nil || k.DefaultProfile != "proj" {
		t.Errorf("a key made with one: %+v %v", k, err)
	}
	k, err := s.UpdateKey("k_two", func(k *Key) error { k.DefaultProfile = "other"; return nil })
	if err != nil || k.DefaultProfile != "other" {
		t.Fatalf("changed: %+v %v", k, err)
	}
	if k, _ = s.UpdateKey("k_two", func(k *Key) error { k.DefaultProfile = ""; return nil }); k.DefaultProfile != "" {
		t.Errorf("taken away: %+v", k)
	}
}
