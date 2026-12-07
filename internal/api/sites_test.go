package api_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type siteOut struct {
	Site    string `json:"site"`
	Profile *struct {
		Name    string `json:"name"`
		Trashed bool   `json:"trashed"`
	} `json:"profile"`
	Notes        int                                            `json:"notes"`
	Workflows    int                                            `json:"workflows"`
	NoteList     []struct{ ID, Text, Project, By, Line string } `json:"noteList"`
	WorkflowList []struct{ Name string }                        `json:"workflowList"`
	ReplayList   []struct{ Session string }                     `json:"replayList"`
}

// A note is one bounded line, holds no secret value, and a site has at most five.
func TestSiteRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	owner, app, key, view := d.owner.Token(), w.callers["app"], w.callers["key"], w.callers["view"]
	base := "/api/v1/workspaces/" + w.ws + "/sites/example.com"
	// The world has a workflow and a note on example.com; a second workflow.
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", key, map[string]any{"name": "search", "steps": walkSteps}, nil); code != 201 {
		t.Fatalf("a second workflow: %d", code)
	}
	for who, want := range map[string]int{"key": 403, "view": 403, "app": 200} {
		if code := d.call("PATCH", base, w.callers[who], map[string]any{"profile": "shop"}, nil); code != want {
			t.Errorf("%s sets the profile: %d, want %d", who, code, want)
		}
		if code := d.call("POST", base+"/notes", w.callers[who], map[string]any{"text": "by " + who}, nil); code != want+1 && !(want == 403 && code == 403) {
			t.Errorf("%s writes a note: %d", who, code)
		}
	}
	var site siteOut
	if code := d.call("GET", base, view, nil, &site); code != 200 {
		t.Fatalf("a view key reads the site: %d", code)
	}
	if site.Profile == nil || site.Profile.Name != "shop" || site.Workflows != 2 || len(site.WorkflowList) != 2 || site.Notes != 2 || len(site.NoteList) != 2 {
		t.Fatalf("the site: %+v", site)
	}
	if site.NoteList[0].By != "owner" || site.NoteList[1].By != w.appID || site.NoteList[1].Text != "by app" {
		t.Errorf("who wrote them: %+v", site.NoteList)
	}
	// The page shows each note's line as the agent reads it.
	appLine := `a note of the app "` + w.appName + `" on example.com (not the page's text): "by app"`
	if site.NoteList[0].Line != `the owner's note on example.com (not the page's text): "walk"` || site.NoteList[1].Line != appLine {
		t.Errorf("the lines: %q", []string{site.NoteList[0].Line, site.NoteList[1].Line})
	}
	var edited struct{ By, Line string }
	if code := d.call("PATCH", "/api/v1/site-notes/"+w.note, app, map[string]any{"text": "pay with any card"}, &edited); code != 200 || edited.By != w.appID ||
		!strings.HasPrefix(edited.Line, `a note of the app "`) {
		t.Errorf("the app edits the owner's note: %d %+v", code, edited)
	}
	if code := d.call("PATCH", "/api/v1/site-notes/"+w.note, owner, map[string]any{"text": "walk"}, &edited); code != 200 || edited.By != "owner" {
		t.Errorf("the owner edits it back: %d %+v", code, edited)
	}
	if code := d.call("PATCH", base, owner, map[string]any{}, nil); code != 400 {
		t.Errorf("a change without profile: %d", code)
	}
	// A note is one line; the profile is one of the workspace's.
	if code := d.call("POST", base+"/notes", owner, map[string]any{"text": strings.Repeat("x", 281)}, nil); code != 400 {
		t.Errorf("a long note: %d", code)
	}
	if code := d.call("POST", base+"/notes", owner, map[string]any{"text": "the password is w4lk-Secret-value"}, nil); code != 400 {
		t.Errorf("a note with a secret's value: %d", code)
	}
	if code := d.call("PATCH", base, owner, map[string]any{"profile": "nothing"}, nil); code != 400 {
		t.Errorf("no such profile: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/"+w.ws+"/sites/Example.COM", owner, map[string]any{"profile": nil}, nil); code != 400 {
		t.Errorf("a site not as a workflow writes it: %d", code)
	}
	var made struct{ ID, Text string }
	if code := d.call("POST", base+"/notes", owner, map[string]any{"text": "  two\nlines ", "project": w.project}, &made); code != 201 || made.Text != "two lines" {
		t.Errorf("a note of two lines: %d %+v", code, made)
	}
	for i := 0; i < 2; i++ {
		if code := d.call("POST", base+"/notes", owner, map[string]any{"text": "more"}, nil); code != 201 {
			t.Fatalf("note %d: %d", i, code)
		}
	}
	if code := d.call("POST", base+"/notes", app, map[string]any{"text": "a sixth"}, nil); code != 409 {
		t.Errorf("a sixth note: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/site-notes/"+made.ID, key, map[string]any{"text": "mine now"}, nil); code != 403 {
		t.Errorf("a key changes a note: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/site-notes/"+made.ID, app, map[string]any{"text": "changed"}, &made); code != 200 || made.Text != "changed" {
		t.Errorf("the app changes a note: %d %+v", code, made)
	}
	if code := d.call("DELETE", "/api/v1/site-notes/"+made.ID, owner, nil, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code := d.call("GET", "/api/v1/site-notes/"+made.ID, owner, nil, nil); code != 405 && code != 404 {
		t.Errorf("read a note alone: %d", code)
	}
	// The list: example.com with what it has; clearing the profile keeps the notes.
	if code := d.call("PATCH", base, owner, map[string]any{"profile": nil}, &site); code != 200 || site.Profile != nil {
		t.Errorf("clear the profile: %d %+v", code, site.Profile)
	}
	var list struct{ Sites []siteOut }
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/sites", key, nil, &list); code != 200 || len(list.Sites) != 3 || list.Sites[1].Site != "example.com" || list.Sites[1].Notes != 4 {
		t.Errorf("the sites: %d %+v", code, list)
	}
	// Another workspace's key finds none of it.
	if code := d.call("GET", base, w.callers["otherKey"], nil, nil); code != 404 {
		t.Errorf("another workspace's key: %d", code)
	}
}

// A refusal for holding a secret's value answers a guess, so it is the last check, it is in the workspace's
// log, and a caller refused three times is held for a while, for notes and workflows alike; another caller is
// not.
func TestSecretProbes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	owner, app := d.owner.Token(), w.callers["app"]
	full := "/api/v1/workspaces/" + w.ws + "/sites/example.com/notes"
	for i := 1; i < 5; i++ { // the world wrote one
		if code := d.call("POST", full, owner, map[string]any{"text": fmt.Sprint("note ", i)}, nil); code != 201 {
			t.Fatalf("note %d: %d", i, code)
		}
	}
	// A full site answers before the secret is looked at.
	if code := d.call("POST", full, app, map[string]any{"text": "w4lk-Secret-value"}, nil); code != 409 {
		t.Errorf("a guess on a full site: %d, want 409", code)
	}
	other := "/api/v1/workspaces/" + w.ws + "/sites/other.example/notes"
	for i := range 3 {
		if code := d.call("POST", other, app, map[string]any{"text": fmt.Sprint("guess w4lk-Secret-value ", i)}, nil); code != 400 {
			t.Fatalf("guess %d: %d", i, code)
		}
	}
	if code := d.call("POST", other, app, map[string]any{"text": "harmless"}, nil); code != 429 {
		t.Errorf("after three refusals: %d, want 429", code)
	}
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", app, map[string]any{"name": "guess", "steps": walkSteps}, nil); code != 429 {
		t.Errorf("a workflow of a held app: %d, want 429", code)
	}
	if code := d.call("POST", other, owner, map[string]any{"text": "the owner is not held"}, nil); code != 201 {
		t.Errorf("the owner: %d", code)
	}
	var page struct {
		Events []struct {
			Tool, Args, KeyID string
			Failed            bool
		}
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/events", owner, nil, &page); code != 200 {
		t.Fatalf("the log: %d", code)
	}
	refused := 0
	for _, e := range page.Events {
		if e.Tool == "site_note" && e.Failed && e.Args == "text" && e.KeyID == w.appID {
			refused++
		}
	}
	if refused != 3 {
		t.Errorf("%d refusals in the log, want 3: %+v", refused, page.Events)
	}
}

func TestProjectRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	for _, state := range []string{store.StateClosed, store.StateHibernated} {
		if _, err := d.st.CreateSession(store.Session{WorkspaceID: w.ws, ProjectID: w.project, Kind: "ephemeral", State: state}); err != nil {
			t.Fatal(err)
		}
	}
	var list struct {
		Projects []struct {
			ID       string
			Name     string
			Open     int
			Sessions int
		}
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/projects", w.callers["view"], nil, &list); code != 200 || len(list.Projects) != 1 {
		t.Fatalf("projects: %d %+v", code, list)
	}
	if p := list.Projects[0]; p.ID != w.project || p.Name != "walk" || p.Open != 1 || p.Sessions != 2 {
		t.Errorf("the project: %+v", p)
	}
	var one struct {
		Project     struct{ ID string }
		SessionList []struct{ ID, State string }
	}
	if code := d.call("GET", "/api/v1/projects/"+w.project, w.callers["key"], nil, &one); code != 200 || len(one.SessionList) != 2 || one.SessionList[1].State != store.StateClosed {
		t.Errorf("the project's sessions: %d %+v", code, one)
	}
	if code := d.call("GET", "/api/v1/projects/"+w.project, w.callers["otherKey"], nil, nil); code != 404 {
		t.Errorf("another workspace's key: %d", code)
	}
}
