package store

import (
	"errors"
	"testing"
)

// A read that began before a write never keeps what it read.
func TestRowCacheDoesNotKeepAReadThatRacedAWrite(t *testing.T) {
	var c rowCache[string]
	for _, write := range []struct {
		name string
		do   func()
	}{
		{"del of the row", func() { c.del("a") }},
		{"del of another row", func() { c.del("b") }},
		{"drop", c.drop},
	} {
		_, token, ok := c.get("a")
		if ok {
			t.Fatalf("%s: cached before a read", write.name)
		}
		write.do() // the write comes between the miss and the put
		c.put("a", "old", token)
		if _, _, ok := c.get("a"); ok {
			t.Errorf("%s: a read from before the write was kept", write.name)
		}
		_, token, _ = c.get("a")
		c.put("a", "new", token)
		if v, _, ok := c.get("a"); !ok || v != "new" {
			t.Errorf("%s: a read after the write was not kept", write.name)
		}
		c.del("a")
	}
}

// A row that was read is served again without a query, and every write that changes it shows in the next read.
func TestReadsOfRowsSeeEveryWrite(t *testing.T) {
	s := openTest(t)
	ws, err := s.CreateWorkspace("w", "")
	if err != nil {
		t.Fatal(err)
	}
	wsRead := func(id string) (Workspace, error) { return s.Workspace(id) }
	warmWs := func(id string) {
		t.Helper()
		if _, err := wsRead(id); err != nil {
			t.Fatal(err)
		}
	}

	warmWs(ws.ID)
	if _, err := s.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return `{"light":{"on":true}}`, nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := wsRead(ws.ID); got.Settings != `{"light":{"on":true}}` {
		t.Errorf("settings after an update: %s", got.Settings)
	}
	warmWs(ws.ID)
	if _, err := s.UpdateWorkspace(ws.ID, "renamed", func(s string) (string, error) { return s, nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := wsRead(ws.ID); got.Name != "renamed" {
		t.Errorf("name after a rename: %s", got.Name)
	}

	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	op, err := s.CreateProfile(other.ID, "op", "{}")
	if err != nil {
		t.Fatal(err)
	}
	warmWs(other.ID)
	if _, err := s.Profile(op.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := wsRead(other.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted workspace: %v", err)
	}
	if got, err := s.Profile(op.ID); err != nil || got.TrashedAt == 0 {
		t.Errorf("the profile of a deleted workspace: %+v %v", got, err)
	}

	app := Key{ID: "k_app", Kind: KeyApp, Name: "app", Hash: []byte("h"), CreatedAt: Now()}
	if err := s.CreateKey(app); err != nil {
		t.Fatal(err)
	}
	managed, err := s.CreateManagedWorkspace("managed", app.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := wsRead(managed.ID); got.ManagedBy != app.ID {
		t.Fatalf("managed by %q", got.ManagedBy)
	}
	if err := s.RevokeKey(app.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := wsRead(managed.ID); got.ManagedBy != "" {
		t.Errorf("managed by %q after the revoke", got.ManagedBy)
	}

	p, err := s.CreateProfile(ws.ID, "p", "{}")
	if err != nil {
		t.Fatal(err)
	}
	pRead := func() Profile {
		t.Helper()
		got, err := s.Profile(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	pRead()
	if _, err := s.UpdateProfile(p.ID, "q", func(s string) (string, error) { return s, nil }); err != nil {
		t.Fatal(err)
	}
	if got := pRead(); got.Name != "q" {
		t.Errorf("profile name after an update: %s", got.Name)
	}
	if err := s.TouchProfile(p.ID, 42); err != nil {
		t.Fatal(err)
	}
	if got := pRead(); got.LastUsedAt != 42 {
		t.Errorf("profile last use after a touch: %d", got.LastUsedAt)
	}
	if err := s.TrashProfile(p.ID, 9); err != nil {
		t.Fatal(err)
	}
	if got := pRead(); got.TrashedAt != 9 {
		t.Errorf("profile after the trash: %d", got.TrashedAt)
	}
	if _, err := s.RestoreProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if got := pRead(); got.TrashedAt != 0 {
		t.Errorf("profile after the restore: %d", got.TrashedAt)
	}
	if err := s.TrashProfile(p.ID, 10); err != nil {
		t.Fatal(err)
	}
	pRead()
	if err := s.PurgeProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Profile(p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a purged profile: %v", err)
	}

	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Name: "n", Kind: "browser", State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	by := Actor{KeyID: "k", Client: "c"}
	for _, step := range []struct {
		what  string
		do    func() error
		check func(Session) bool
	}{
		{"page", func() error { return s.SetPage(x.ID, "https://a.example/", "A") }, func(x Session) bool { return x.URL == "https://a.example/" && x.Title == "A" }},
		{"touch", func() error { return s.Touch(x.ID, 77, "act", by) }, func(x Session) bool { return x.LastUsedAt == 77 && x.LastAction == "act" && x.By == by }},
		{"state", func() error { return s.SetState(x.ID, StateHibernated, "r") }, func(x Session) bool { return x.State == StateHibernated && x.Reason == "r" }},
		{"holder", func() error { return s.SetHolder(x.ID, by) }, func(x Session) bool { return x.KeyID == "k" }},
		{"keep", func() error { return s.SetKeep(x.ID, true) }, func(x Session) bool { return x.Keep }},
		{"motion", func() error { return s.SetMotion(x.ID, "off") }, func(x Session) bool { return x.Motion == "off" }},
		{"viewport", func() error { return s.SetViewport(x.ID, "800x600") }, func(x Session) bool { return x.Viewport == "800x600" }},
		{"light", func() error { return s.SetLight(x.ID, `{"on":true}`) }, func(x Session) bool { return x.Light == `{"on":true}` }},
		{"close", func() error { return s.SetStateAt(x.ID, StateClosed, "done", 5) }, func(x Session) bool { return x.State == StateClosed && x.ClosedAt == 5 }},
	} {
		if _, err := s.Session(x.ID); err != nil { // cached now
			t.Fatal(step.what, err)
		}
		if err := step.do(); err != nil {
			t.Fatal(step.what, err)
		}
		got, err := s.Session(x.ID)
		if err != nil || !step.check(got) {
			t.Errorf("session after %s: %+v %v", step.what, got, err)
		}
	}
	if _, err := s.DeleteSession(x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(x.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted session: %v", err)
	}
	y, err := s.CreateSession(Session{WorkspaceID: ws.ID, Name: "y", Kind: "browser", State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(y.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(y.ID); err == nil {
		t.Error("a closed store answered a session from what it had read")
	}
	if _, err := s.Workspace(ws.ID); err == nil {
		t.Error("a closed store answered a workspace from what it had read")
	}
}
