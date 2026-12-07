package store

import (
	"errors"
	"strings"
	"testing"
)

func TestSiteProfile(t *testing.T) {
	s, ws := workflowStore(t)
	other, err := s.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProfile(ws.ID, "gitlab", "")
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.CreateProfile(other.ID, "theirs", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteProfile(ws.ID, "git.example", theirs.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another workspace's profile: %v", err)
	}
	if err := s.SetSiteProfile(ws.ID, "git.example", "p_nothing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("no such profile: %v", err)
	}
	if err := s.SetSiteProfile(ws.ID, "git.example", p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteProfile(ws.ID, "git.example", theirs.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another workspace's profile over one: %v", err)
	}
	site, err := s.Site(ws.ID, "git.example")
	if err != nil || site.ProfileID != p.ID || site.ProfileName != "gitlab" || site.ProfileTrashed {
		t.Fatalf("site: %+v %v", site, err)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "shop.test"}, signIn()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "docs.test", Text: "read only"}); err != nil {
		t.Fatal(err)
	}
	list, err := s.Sites(ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, x := range list {
		names = append(names, x.Site)
	}
	if strings.Join(names, " ") != "docs.test git.example shop.test" || list[2].Workflows != 1 || list[0].Notes != 1 {
		t.Fatalf("sites: %+v", list)
	}
	if err := s.TrashProfile(p.ID, Now()); err != nil {
		t.Fatal(err)
	}
	if site, _ := s.Site(ws.ID, "git.example"); site.ProfileID != p.ID || !site.ProfileTrashed {
		t.Fatalf("trashed: %+v", site)
	}
	if err := s.PurgeProfile(p.ID); err != nil {
		t.Fatal(err)
	}
	if site, _ := s.Site(ws.ID, "git.example"); site.ProfileID != "" {
		t.Fatalf("purged: %+v", site)
	}
	if list, _ := s.Sites(ws.ID); len(list) != 2 {
		t.Fatalf("after the purge: %+v", list)
	}
	ours, err := s.CreateProfile(other.ID, "ours", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetSiteProfile(other.ID, "git.example", ours.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: other.ID, Site: "git.example", Text: "gone soon"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM sites WHERE workspace_id = ?1) + (SELECT count(*) FROM site_notes WHERE workspace_id = ?1)`, other.ID).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows of a deleted workspace: %d %v", rows, err)
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: other.ID, Site: "git.example", Text: "late"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a note in a deleted workspace: %v", err)
	}
	if err := s.SetSiteProfile(other.ID, "git.example", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a profile in a deleted workspace: %v", err)
	}
}

func TestSiteNotes(t *testing.T) {
	s, ws := workflowStore(t)
	for _, bad := range []string{"", "two\nlines", strings.Repeat("x", MaxNoteRunes+1)} {
		if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", Text: bad}); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", Text: strings.Repeat("ü", MaxNoteRunes)}); err != nil {
		t.Fatalf("280 characters: %v", err)
	}
	mine, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", ProjectID: "pj_mine", Text: "use the ci account"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", ProjectID: "pj_theirs", Text: "theirs"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.SiteNotes(ws.ID, "git.example", "pj_mine", false)
	if err != nil || len(got) != 2 || got[0].ID != mine.ID {
		t.Fatalf("for pj_mine: %+v %v", got, err)
	}
	if got, _ := s.SiteNotes(ws.ID, "git.example", "", false); len(got) != 1 {
		t.Fatalf("for no project: %+v", got)
	}
	if got, _ := s.SiteNotes(ws.ID, "git.example", "", true); len(got) != 3 {
		t.Fatalf("all: %+v", got)
	}
	for i := 0; i < 2; i++ {
		if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", Text: "more"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AddSiteNote(SiteNote{WorkspaceID: ws.ID, Site: "git.example", Text: "one too many"}); !errors.Is(err, ErrLimit) {
		t.Fatalf("a sixth note: %v", err)
	}
	if err := s.EditSiteNote(mine.ID, "use the bot account", "k_app"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.SiteNote(mine.ID); n.Text != "use the bot account" || n.ProjectID != "pj_mine" || n.KeyID != "k_app" {
		t.Fatalf("edited by an app: %+v", n)
	}
	if err := s.EditSiteNote(mine.ID, "use the ci account", ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.SiteNote(mine.ID); n.KeyID != "" {
		t.Fatalf("edited by the owner: %+v", n)
	}
	if err := s.DeleteSiteNote(mine.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSiteNote(mine.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("twice: %v", err)
	}
	if ps, _ := s.ProjectNotes("pj_theirs"); len(ps) != 1 {
		t.Fatalf("project notes: %+v", ps)
	}
}

func TestProjects(t *testing.T) {
	s, ws := workflowStore(t)
	p, err := s.EnsureProject(ws.ID, "C:/code/app", "app", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{StateLive, StateClosed, StateHibernated} {
		if _, err := s.CreateSession(Session{WorkspaceID: ws.ID, ProjectID: p.ID, Kind: "ephemeral", State: state}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: "ephemeral", State: StateLive}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "shop.test", ProjectID: p.ID}, signIn()); err != nil {
		t.Fatal(err)
	}
	list, err := s.Projects(ws.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("projects: %+v %v", list, err)
	}
	if got := list[0]; got.Open != 2 || got.Sessions != 3 || got.Workflows != 1 || got.Notes != 0 {
		t.Fatalf("summary: %+v", got)
	}
	xs, err := s.ProjectSessions(p.ID, 50)
	if err != nil || len(xs) != 3 || xs[2].State != StateClosed {
		t.Fatalf("sessions: %+v %v", xs, err)
	}
	if ws, _ := s.ProjectWorkflows(p.ID); len(ws) != 1 {
		t.Fatalf("workflows: %+v", ws)
	}
}

func TestSavedReplays(t *testing.T) {
	s, ws := workflowStore(t)
	for _, id := range []string{"s_saved1", "s_other1"} {
		if err := s.AddStep(ws.ID, Step{SessionID: id, N: 1, Tool: "browser_navigate", URLBefore: "about:blank", URLAfter: "https://git.example/", At: 1}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveReplay("s_saved1", 5); err != nil {
		t.Fatal(err)
	}
	if err := s.RenameReplay("s_saved1", "sign in"); err != nil {
		t.Fatal(err)
	}
	got, err := s.SavedReplays(ws.ID)
	if err != nil || len(got) != 1 || got[0].SessionID != "s_saved1" || got[0].Name != "sign in" || got[0].FirstAfter != "https://git.example/" || got[0].FirstBefore != "about:blank" {
		t.Fatalf("saved: %+v %v", got, err)
	}
}
