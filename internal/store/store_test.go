package store

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fresh(t *testing.T) (*Store, Workspace) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ws, err := s.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	return s, ws
}

// Whoever writes, a second one is refused.
func TestOneOpenSessionPerProfileAndName(t *testing.T) {
	s, ws := fresh(t)
	p, err := s.EnsureProfile(ws.ID, "gitlab")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.EnsureProfile(ws.ID, "gitlab"); err != nil || again.ID != p.ID {
		t.Fatalf("the same profile twice: %+v %v", again, err)
	}
	on := Session{WorkspaceID: ws.ID, ProfileID: p.ID, Kind: KindBrowser, State: StateStarting}
	first, err := s.CreateSession(on)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSession(on); !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), "profile") {
		t.Errorf("a second open session on the profile: %v", err)
	}
	for _, state := range []string{StateHibernated, StateFailed} {
		if err := s.SetState(first.ID, state, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.CreateSession(on); !errors.Is(err, ErrExists) {
			t.Errorf("a second session while the first is %s: %v", state, err)
		}
	}
	if err := s.SetState(first.ID, StateClosed, "done"); err != nil {
		t.Fatal(err)
	}
	if x, _ := s.Session(first.ID); x.ClosedAt == 0 {
		t.Error("a closed session has no time of closing")
	}
	if _, err := s.CreateSession(on); err != nil {
		t.Errorf("a session on the profile after the first closed: %v", err)
	}

	named := Session{WorkspaceID: ws.ID, Name: "checkout", Kind: KindTab, State: StateStarting}
	if _, err := s.CreateSession(named); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSession(named); !errors.Is(err, ErrExists) || !strings.Contains(err.Error(), "checkout") {
		t.Errorf("a second open session of one name: %v", err)
	}
	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	named.WorkspaceID = other.ID
	if _, err := s.CreateSession(named); err != nil {
		t.Errorf("the same name in another workspace: %v", err)
	}
	for range 3 {
		if _, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindTab, State: StateStarting}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSessionFieldsAreWrittenApart(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Kind: KindTab, State: StateStarting})
	if err != nil {
		t.Fatal(err)
	}
	b := Actor{KeyID: "k_b", Client: "b", Agent: "codex", ProjectID: "pj_b"}
	if err := s.SetHolder(x.ID, b); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(x.ID, StateLive, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPage(x.ID, "https://a.test/", "A"); err != nil {
		t.Fatal(err)
	}
	if err := s.Touch(x.ID, 42, "browser_click e1", b); err != nil {
		t.Fatal(err)
	}
	if err := s.Touch(x.ID, 43, "", Actor{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMotion(x.ID, "off"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Session(x.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := x
	want.KeyID, want.Client, want.Agent, want.ProjectID, want.State, want.URL, want.Title, want.LastUsedAt, want.LastAction = "k_b", "b", "codex", "pj_b", StateLive, "https://a.test/", "A", 43, "browser_click e1"
	want.By, want.ByAt = b, 42 // a touch that names nobody keeps who called last
	want.Motion = "off"
	if got != want {
		t.Errorf("the session is\n%+v, want\n%+v", got, want)
	}
}

func TestProjectsAndClients(t *testing.T) {
	s, ws := fresh(t)
	p, err := s.EnsureProject(ws.ID, "/src/shop", "shop", "")
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.EnsureProject(ws.ID, "/src/shop", "storefront", "https://git.test/storefront.git")
	if err != nil || again.ID != p.ID || again.Remote != "https://git.test/storefront.git" || again.Name != "storefront" {
		t.Errorf("the same path again: %+v %v, want %s with the remote and its name", again, err, p.ID)
	}
	if kept, _ := s.EnsureProject(ws.ID, "/src/shop", "shop", "https://elsewhere.test/x.git"); kept.Remote != "https://git.test/storefront.git" || kept.Name != "storefront" {
		t.Errorf("a remote replaced the one the project had: %q", kept.Remote)
	}
	if other, _ := s.EnsureProject(ws.ID, "/src/docs", "docs", ""); other.ID == p.ID {
		t.Error("two paths share a project")
	}
	var indexes int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'sessions_project'`).Scan(&indexes); err != nil || indexes != 0 {
		t.Errorf("an index of sessions by project: %d %v", indexes, err)
	}

	a := Actor{KeyID: "k_a", Client: "a", Agent: "claude-code", ProjectID: p.ID}
	if _, err := s.Client(ws.ID, a); !errors.Is(err, ErrNotFound) {
		t.Errorf("a client before its first call: %v", err)
	}
	if err := s.SetCurrent(ws.ID, a, "s_one", 100); err != nil {
		t.Fatal(err)
	}
	if err := s.Called(ws.ID, a, 200, 50, ""); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Client(ws.ID, a); err != nil || c.SessionID != "s_one" || c.LastCallAt != 200 || c.ProjectID != p.ID || c.Agent != "claude-code" {
		t.Errorf("after a call in time: %+v %v", c, err)
	}
	if err := s.Called(ws.ID, a, 900, 300, ""); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Client(ws.ID, a); c.SessionID != "" || c.LastCallAt != 900 {
		t.Errorf("after a call too late: %+v", c)
	}
	_ = s.SetCurrent(ws.ID, a, "s_two", 950)
	if err := s.ClearCurrent(ws.ID, a, "s_one"); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Client(ws.ID, a); c.SessionID != "s_two" {
		t.Errorf("clearing another session cleared the current one: %+v", c)
	}
	_ = s.ClearCurrent(ws.ID, a, "s_two")
	if c, _ := s.Client(ws.ID, a); c.SessionID != "" {
		t.Errorf("after the release: %+v", c)
	}
}

func TestExistsMeansANameIsTaken(t *testing.T) {
	s, ws := fresh(t)
	if _, err := s.CreateWorkspace("default", ""); !errors.Is(err, ErrExists) {
		t.Errorf("a workspace name twice: %v", err)
	}
	k := Key{ID: "k_one", WorkspaceID: ws.ID, Name: "one", Hash: []byte("h"), CreatedAt: Now()}
	if err := s.CreateKey(k); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateKey(k); !errors.Is(err, ErrExists) {
		t.Errorf("a key id twice: %v", err)
	}
	k.ID, k.WorkspaceID = "k_two", "ws_nowhere"
	if err := s.CreateKey(k); err == nil || errors.Is(err, ErrExists) {
		t.Errorf("a key for a workspace that is not there: %v", err)
	}
	if _, err := s.CreateSession(Session{WorkspaceID: "ws_nowhere", Kind: KindTab, State: StateStarting}); err == nil || errors.Is(err, ErrExists) || strings.Contains(err.Error(), "no free session id") {
		t.Errorf("a session for a workspace that is not there: %v", err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Name: "one", Kind: KindTab, State: StateStarting})
	if err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO sessions (id, workspace_id, name, kind, state, created_at, last_used_at) VALUES (?, ?, ?, 'tab', 'starting', 0, 0)`
	_, err = s.db.Exec(insert, x.ID, ws.ID, "")
	if columns, ok := taken(err); !ok || columns != "sessions.id" {
		t.Errorf("an id that is taken reads as %q, %v: %v", columns, ok, err)
	}
	_, err = s.db.Exec(insert, "s_other", ws.ID, "one")
	if columns, ok := taken(err); !ok || columns != "sessions.workspace_id, sessions.name" {
		t.Errorf("a name that is taken reads as %q, %v: %v", columns, ok, err)
	}
}

func TestMigrationTwoKeepsTheSessionUsedLast(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:1])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	ws := Workspace{ID: "ws_one"}
	p := Profile{ID: "p_one"}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, created_at) VALUES ('ws_one', 'default', 1)`,
		`INSERT INTO profiles (id, workspace_id, name, mode, created_at) VALUES ('p_one', 'ws_one', 'gitlab', 'full', 1)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	add := func(id, profile, name string, used int64) {
		t.Helper()
		_, err := s.db.Exec(`INSERT INTO sessions (id, workspace_id, profile_id, name, kind, state, created_at, last_used_at) VALUES (?, ?, ?, ?, 'browser', 'hibernated', 1, ?)`, id, ws.ID, profile, name, used)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("s_old", p.ID, "", 10)
	add("s_new", p.ID, "", 20)
	add("s_n1", "", "checkout", 30)
	add("s_n2", "", "checkout", 5)
	s.Close()

	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"s_old": StateClosed, "s_new": StateHibernated, "s_n1": StateHibernated, "s_n2": StateClosed} {
		x, err := s.Session(id)
		if err != nil || x.State != want || (want == StateClosed && x.ClosedAt == 0) {
			t.Errorf("session %s after migration 2: %s at %d, %v; want %s", id, x.State, x.ClosedAt, err, want)
		}
	}
	if _, err := s.CreateSession(Session{WorkspaceID: ws.ID, ProfileID: p.ID, Kind: KindBrowser, State: StateStarting}); !errors.Is(err, ErrExists) {
		t.Errorf("a second open session on the profile after migration 2: %v", err)
	}
}

func TestMigrationRebuildsATable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateKey(Key{ID: "k_one", WorkspaceID: ws.ID, Name: "one", Hash: []byte("h"), CreatedAt: Now()}); err != nil {
		t.Fatal(err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	rebuild := `CREATE TABLE workspaces_new (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		managed_by TEXT NOT NULL DEFAULT '',
		settings TEXT NOT NULL DEFAULT '{}',
		narrowing TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		deleted_at INTEGER NOT NULL DEFAULT 0,
		note TEXT NOT NULL DEFAULT ''
	);
	INSERT INTO workspaces_new (id, name, managed_by, settings, narrowing, created_at, deleted_at) SELECT id, name, managed_by, settings, narrowing, created_at, deleted_at FROM workspaces;
	DROP TABLE workspaces;
	ALTER TABLE workspaces_new RENAME TO workspaces;
	CREATE UNIQUE INDEX workspaces_name ON workspaces (name) WHERE deleted_at = 0;`
	steps := append(append([]string{}, migrations...), rebuild)
	if s, err = open(path, steps); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Key("k_one"); err != nil {
		t.Errorf("the key after the rebuild: %v", err)
	}
	if _, err := s.Session(x.ID); err != nil {
		t.Errorf("the session after the rebuild: %v", err)
	}
	if err := s.CreateKey(Key{ID: "k_two", WorkspaceID: "ws_nowhere", Name: "two", Hash: []byte("h"), CreatedAt: Now()}); err == nil {
		t.Error("after the migration a key was stored for a workspace that is not there")
	}
	s.Close()

	orphan := `DELETE FROM workspaces;`
	if _, err := open(path, append(steps, orphan)); err == nil || !strings.Contains(err.Error(), "refer to nothing") {
		t.Errorf("a migration that orphans rows: %v", err)
	}
	if s, err = open(path, steps); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.Workspaces(); len(all) != 1 {
		t.Errorf("%d workspaces after the refused migration", len(all))
	}
	s.Close()

	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "older than the data") {
		t.Errorf("an older binary on newer data: %v", err)
	}
}

func TestWorkspaceRenameSettingsDelete(t *testing.T) {
	s, ws := fresh(t)
	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	set := func(v string) func(string) (string, error) { return func(string) (string, error) { return v, nil } }
	if _, err := s.UpdateWorkspace(other.ID, "default", set(`{"motion":"off"}`)); !errors.Is(err, ErrExists) {
		t.Errorf("a rename onto a name that is taken: %v", err)
	}
	if got, _ := s.Workspace(other.ID); got.Settings != "{}" {
		t.Errorf("a refused rename changed the settings: %s", got.Settings)
	}
	if _, err := s.UpdateWorkspace(other.ID, "shop", func(string) (string, error) { return "", errors.New("wrong") }); err == nil {
		t.Error("a change that failed was stored")
	}
	if w, err := s.UpdateWorkspace(other.ID, "shop", set(`{"motion":"off"}`)); err != nil || w.Name != "shop" {
		t.Fatalf("a rename with settings: %+v %v", w, err)
	}
	if got, err := s.Workspace("shop"); err != nil || got.ID != other.ID || got.Settings != `{"motion":"off"}` {
		t.Errorf("the workspace after rename and settings: %+v %v", got, err)
	}
	k := Key{ID: "k_shop", WorkspaceID: other.ID, Name: "shop", Hash: []byte("h"), CreatedAt: Now()}
	if err := s.CreateKey(k); err != nil {
		t.Fatal(err)
	}
	p, err := s.EnsureProfile(other.ID, "gitlab")
	if err != nil {
		t.Fatal(err)
	}

	if err := s.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Workspace(other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted workspace by id: %v", err)
	}
	if all, _ := s.Workspaces(); len(all) != 1 || all[0].ID != ws.ID {
		t.Errorf("the workspaces after a delete: %+v", all)
	}
	if got, _ := s.Key(k.ID); got.RevokedAt == 0 {
		t.Error("a key of a deleted workspace is not revoked")
	}
	if got, _ := s.Profile(p.ID); got.TrashedAt == 0 {
		t.Error("a profile of a deleted workspace is not in the trash")
	}
	if err := s.DeleteWorkspace(other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a workspace deleted twice: %v", err)
	}
	if _, err := s.UpdateWorkspace(other.ID, "again", set("{}")); !errors.Is(err, ErrNotFound) {
		t.Errorf("a rename of a deleted workspace: %v", err)
	}
	if err := s.CreateKey(Key{ID: "k_late", WorkspaceID: other.ID, Name: "late", Hash: []byte("h"), CreatedAt: Now()}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a key for a deleted workspace: %v", err)
	}
	again, err := s.CreateWorkspace("shop", "")
	if err != nil {
		t.Fatalf("the name of a deleted workspace: %v", err)
	}
	if _, err := s.db.Exec(`UPDATE profiles SET workspace_id = ? WHERE id = ?`, again.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if fresh, err := s.EnsureProfile(again.ID, "gitlab"); err != nil || fresh.ID == p.ID {
		t.Errorf("a profile named like one in the trash: %+v %v", fresh, err)
	}

	if err := s.DeleteWorkspace(again.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(ws.ID); !errors.Is(err, ErrLastWorkspace) {
		t.Errorf("deleting the last workspace: %v", err)
	}
	if _, err := s.Workspace(ws.ID); err != nil {
		t.Errorf("the last workspace after a refused delete: %v", err)
	}
}

func TestMigrationThreeKeepsWhatRefersToThem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:2])
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES ('ws_one', 'default', 'k_app', 7)`,
		`INSERT INTO keys (id, workspace_id, name, hash, created_at) VALUES ('k_one', 'ws_one', 'one', x'00', 1)`,
		`INSERT INTO profiles (id, workspace_id, name, mode, created_at, last_used_at) VALUES ('p_one', 'ws_one', 'gitlab', 'full', 1, 9)`,
		`INSERT INTO sessions (id, workspace_id, profile_id, kind, state, created_at, last_used_at) VALUES ('s_one', 'ws_one', 'p_one', 'browser', 'hibernated', 1, 1)`,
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
	if w, err := s.Workspace("default"); err != nil || w.ManagedBy != "k_app" || w.CreatedAt != 7 || w.Settings != "{}" {
		t.Errorf("the workspace after migration 3: %+v %v", w, err)
	}
	if p, err := s.Profile("p_one"); err != nil || p.Name != "gitlab" || p.LastUsedAt != 9 || p.TrashedAt != 0 {
		t.Errorf("the profile after migration 3: %+v %v", p, err)
	}
	if _, err := s.Key("k_one"); err != nil {
		t.Errorf("the key after migration 3: %v", err)
	}
	if x, err := s.SessionOnProfile("p_one"); err != nil || x.ID != "s_one" {
		t.Errorf("the session after migration 3: %+v %v", x, err)
	}
	if err := s.CreateKey(Key{ID: "k_two", WorkspaceID: "ws_nowhere", Name: "two", Hash: []byte("h"), CreatedAt: Now()}); err == nil {
		t.Error("after migration 3 a key was stored for a workspace that is not there")
	}
}

func TestLogins(t *testing.T) {
	s, _ := fresh(t)
	now := Now()
	for _, l := range []Login{
		{ID: "l_a", Hash: []byte("a"), MadeBy: "page", CreatedAt: now - 2, EndsAt: now + 60_000},
		{ID: "l_b", Hash: []byte("b"), MadeBy: "window", CreatedAt: now - 1, EndsAt: now + 60_000},
		{ID: "l_old", Hash: []byte("c"), MadeBy: "page", CreatedAt: now - 10, EndsAt: now - 1},
	} {
		if err := s.CreateLogin(l); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateLogin(Login{ID: "l_a", Hash: []byte("x"), MadeBy: "page", EndsAt: now}); !errors.Is(err, ErrExists) {
		t.Errorf("a login id twice: %v", err)
	}
	list, err := s.Logins(now)
	if err != nil || len(list) != 2 || list[0].ID != "l_b" || list[1].ID != "l_a" {
		t.Fatalf("the logins: %+v %v", list, err)
	}
	if err := s.TouchLogin("l_a", now+5); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeLogin("l_a"); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeLogin("l_a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a login revoked twice: %v", err)
	}
	if err := s.RevokeLogin("l_old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a login past its end revoked: %v", err)
	}
	l, err := s.Login("l_a")
	if err != nil || l.LastUsedAt != now+5 || l.RevokedAt == 0 || l.Valid(now) {
		t.Errorf("the revoked login: %+v %v", l, err)
	}
	if list, _ := s.Logins(now); len(list) != 1 || list[0].ID != "l_b" || !list[0].Valid(now) {
		t.Errorf("the logins after a revoke: %+v", list)
	}

	if err := s.CreateLogin(Login{ID: "l_c", Hash: []byte("d"), MadeBy: "page", CreatedAt: now, EndsAt: now + 60_000}); err != nil {
		t.Fatal(err)
	}
	ids, err := s.RevokeAllLogins()
	if err != nil || len(ids) != 2 || !slices.Contains(ids, "l_b") || !slices.Contains(ids, "l_c") {
		t.Errorf("revoke all: %v %v", ids, err)
	}
	if list, _ := s.Logins(Now()); len(list) != 0 {
		t.Errorf("logins after revoking all: %+v", list)
	}

	if err := s.PruneLogins(now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login("l_old"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a login that ended before the cut is kept: %v", err)
	}
	if _, err := s.Login("l_b"); err != nil {
		t.Errorf("a login revoked after the cut is gone: %v", err)
	}
	if err := s.PruneLogins(Now() + 1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Login("l_b"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a login revoked before the cut is kept: %v", err)
	}
}

func TestSavedTabs(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindBrowser, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavedTab(x.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a session that never slept has a saved tab: %v", err)
	}
	for _, want := range []SavedTab{{Tab: `{"url":"https://a.test/"}`, SavedAt: 5}, {Tab: `{"url":"https://b.test/"}`, SavedAt: 7}} {
		if err := s.SaveTab(x.ID, want); err != nil {
			t.Fatal(err)
		}
		if got, err := s.SavedTab(x.ID); err != nil || got != want {
			t.Errorf("saved tab %+v, %v; want %+v", got, err, want)
		}
	}
	if err := s.ForgetTab(x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavedTab(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a forgotten tab: %v", err)
	}

	if err := s.SaveTab(x.ID, SavedTab{Tab: `{}`, SavedAt: 9}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(x.ID, StateHibernated, "idle"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavedTab(x.ID); err != nil {
		t.Errorf("a hibernated session lost its tab: %v", err)
	}
	if err := s.SetState(x.ID, StateClosed, "over"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SavedTab(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a closed session keeps its tab: %v", err)
	}
	if got, _ := s.Session(x.ID); got.State != StateClosed || got.ClosedAt == 0 {
		t.Errorf("closed: %s at %d", got.State, got.ClosedAt)
	}
}
