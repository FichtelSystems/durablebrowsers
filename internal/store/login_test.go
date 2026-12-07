package store

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSetPageKeepsNoLogin(t *testing.T) {
	s := openTest(t)
	ws, err := s.CreateWorkspace("w", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindBrowser, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetPage(x.ID, "http://name:fakepw@[::1]:8080/a@b?q=c@d", "T"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Session(x.ID)
	if err != nil || got.URL != "http://[::1]:8080/a@b?q=c@d" {
		t.Errorf("the row: %q, %v", got.URL, err)
	}
	if err := s.SaveTab(x.ID, SavedTab{Tab: `{"url":"http://name:fakepw@host.test/x","title":"T","scrollY":5}`, SavedAt: 1}); err != nil {
		t.Fatal(err)
	}
	tab, err := s.SavedTab(x.ID)
	if err != nil || strings.Contains(tab.Tab, "fakepw") || !strings.Contains(tab.Tab, `"scrollY":5`) || !strings.Contains(tab.Tab, `"url":"http://host.test/x"`) {
		t.Errorf("the saved tab: %q, %v", tab.Tab, err)
	}
	if err := s.SaveTab(x.ID, SavedTab{Tab: `{"url":"http://host.test/x","position":1,"others":[{"url":"http://name:fakepw@host.test/y","scrollY":9},{"url":"http://host.test/z"}]}`, SavedAt: 2}); err != nil {
		t.Fatal(err)
	}
	tab, err = s.SavedTab(x.ID)
	if err != nil || strings.Contains(tab.Tab, "fakepw") || !strings.Contains(tab.Tab, `"scrollY":9,"url":"http://host.test/y"`) || !strings.Contains(tab.Tab, `"position":1`) {
		t.Errorf("the saved tabs: %q, %v", tab.Tab, err)
	}
}

func TestGoStepsMatchOneMigrationEach(t *testing.T) {
	for text := range goSteps {
		n := 0
		for _, m := range migrations {
			if m == text {
				n++
			}
		}
		if n != 1 {
			t.Errorf("a Go step's statement %q is %d steps of migrations, want one", text, n)
		}
	}
}

func TestMigrationStripsLogins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	before := slices.Index(migrations, stripLoginsStep)
	if before < 0 {
		t.Fatal("no step strips logins")
	}
	s, err := open(path, migrations[:before])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, created_at) VALUES ('ws_one', 'default', 1)`,
		`INSERT INTO sessions (id, workspace_id, name, kind, state, url, created_at, last_used_at) VALUES ('s_login', 'ws_one', 'a', 'browser', 'hibernated', 'https://name:fakepw@host.test/p?x=a@b', 1, 1)`,
		`INSERT INTO sessions (id, workspace_id, name, kind, state, url, created_at, last_used_at) VALUES ('s_plain', 'ws_one', 'b', 'browser', 'hibernated', 'https://host.test/a@b', 1, 1)`,
		`INSERT INTO saved_tabs (session_id, tab, saved_at) VALUES ('s_login', '{"url":"https://name:fakepw@host.test/p","title":"T","scrollY":7,"origin":"https://host.test"}', 1)`,
		`INSERT INTO saved_tabs (session_id, tab, saved_at) VALUES ('s_plain', 'not json @', 1)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[string]string{"s_login": "https://host.test/p?x=a@b", "s_plain": "https://host.test/a@b"} {
		if x, err := s.Session(id); err != nil || x.URL != want {
			t.Errorf("%s: %q, %v; want %q", id, x.URL, err, want)
		}
	}
	tab, err := s.SavedTab("s_login")
	if err != nil || strings.Contains(tab.Tab, "fakepw") || !strings.Contains(tab.Tab, `"scrollY":7`) || !strings.Contains(tab.Tab, `"url":"https://host.test/p"`) {
		t.Errorf("the saved tab: %q, %v", tab.Tab, err)
	}
	if tab, err := s.SavedTab("s_plain"); err != nil || tab.Tab != "not json @" {
		t.Errorf("a tab that is no JSON changed: %q, %v", tab.Tab, err)
	}
}
