package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientIsPerProject(t *testing.T) {
	s, ws := fresh(t)
	one := Actor{KeyID: "k", Client: "claude-code", Agent: "claude-code", ProjectID: "pj_one"}
	two := Actor{KeyID: "k", Client: "claude-code", Agent: "claude-code", ProjectID: "pj_two"}
	none := Actor{KeyID: "k", Client: "claude-code"}
	for _, c := range []struct {
		by Actor
		id string
	}{{one, "s_one"}, {two, "s_two"}, {none, "s_none"}} {
		if err := s.SetCurrent(ws.ID, c.by, c.id, 100); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		by Actor
		id string
	}{{one, "s_one"}, {two, "s_two"}, {none, "s_none"}} {
		if got, err := s.Client(ws.ID, c.by); err != nil || got.SessionID != c.id || got.ProjectID != c.by.ProjectID {
			t.Errorf("project %q: %+v %v, want %s", c.by.ProjectID, got, err, c.id)
		}
	}
	if err := s.Called(ws.ID, two, 900, 300, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearCurrent(ws.ID, none, "s_none"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Client(ws.ID, one); got.SessionID != "s_one" || got.LastCallAt != 100 {
		t.Errorf("the first project after the others moved: %+v", got)
	}
	if got, _ := s.Client(ws.ID, two); got.SessionID != "" || got.LastCallAt != 900 {
		t.Errorf("the second project after a late call: %+v", got)
	}
	if got, _ := s.Client(ws.ID, none); got.SessionID != "" {
		t.Errorf("no project after its release: %+v", got)
	}
}

func TestMigrationKeysClientsByProject(t *testing.T) {
	step := -1
	for i, m := range migrations {
		if strings.Contains(m, "CREATE TABLE clients_new") {
			step = i
		}
	}
	if step < 0 {
		t.Fatal("no step keys clients by project")
	}
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:step])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, created_at) VALUES ('ws_one', 'default', 7)`,
		`INSERT INTO clients (workspace_id, key_id, label, project_id, agent, session_id, last_call_at) VALUES ('ws_one', 'k', 'claude-code', 'pj_one', 'claude-code', 's_one', 50)`,
		`INSERT INTO clients (workspace_id, key_id, label, agent, session_id, last_call_at) VALUES ('ws_one', 'k', 'http', '', 's_two', 60)`,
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
	kept := Actor{KeyID: "k", Client: "claude-code", ProjectID: "pj_one"}
	if c, err := s.Client("ws_one", kept); err != nil || c.SessionID != "s_one" || c.LastCallAt != 50 || c.Agent != "claude-code" {
		t.Errorf("the row with a project: %+v %v", c, err)
	}
	if c, err := s.Client("ws_one", Actor{KeyID: "k", Client: "http"}); err != nil || c.SessionID != "s_two" {
		t.Errorf("the row without one: %+v %v", c, err)
	}
	if _, err := s.Client("ws_one", Actor{KeyID: "k", Client: "claude-code"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("the same key and label with no project: %v", err)
	}
	other := Actor{KeyID: "k", Client: "claude-code", ProjectID: "pj_two"}
	if err := s.SetCurrent("ws_one", other, "s_three", 70); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Client("ws_one", kept); c.SessionID != "s_one" {
		t.Errorf("a second project took the first one's row: %+v", c)
	}
}
