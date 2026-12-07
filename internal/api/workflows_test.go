package api_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type workflowOut struct {
	Format   int `json:"format"`
	Workflow struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Site    string   `json:"site"`
		Project string   `json:"project"`
		Version int      `json:"version"`
		Steps   int      `json:"steps"`
		Params  []string `json:"params"`
	} `json:"workflow"`
	Version struct {
		Version     int    `json:"version"`
		Client      string `json:"client"`
		Note        string `json:"note"`
		FromSession string `json:"fromSession"`
	} `json:"version"`
	Params []map[string]any  `json:"params"`
	Steps  []json.RawMessage `json:"steps"`
}

// A sign-in recorded in a session's replay is saved as a workflow over REST: the user name marked as a
// parameter, the password filled from a secret.
func TestWorkflowRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	owner := d.owner.Token()
	const user = "kettle-user-7731"
	call := func(name string, args map[string]any) {
		t.Helper()
		var res struct {
			Text    string `json:"text"`
			IsError bool   `json:"isError"`
		}
		if code := d.call("POST", "/api/v1/sessions/"+w.session+"/tools/"+name, owner, args, &res); code != 200 || res.IsError {
			t.Fatalf("%s: %d %+v", name, code, res)
		}
	}
	// The fake page's field is a text field: the secret is one for such.
	if code := d.call("PUT", "/api/v1/workspaces/"+w.ws+"/secrets/pw", owner, map[string]any{"kind": "text"}, nil); code != 200 {
		t.Fatalf("the secret's kind: %d", code)
	}
	call("browser_navigate", map[string]any{"url": "https://example.com/login"})
	call("browser_snapshot", map[string]any{})
	call("browser_type", map[string]any{"ref": "e1", "text": user, "clear": true})
	call("browser_fill_secret", map[string]any{"ref": "e1", "secret": "pw"})
	call("browser_click", map[string]any{"ref": "e2"})
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var rp replayOut
		if d.call("GET", "/api/v1/sessions/"+w.session+"/replay", owner, nil, &rp) == 200 && len(rp.Steps) == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the replay has not four steps")
		}
	}

	picks := []map[string]any{{"step": 1}, {"step": 2, "param": "user"}, {"step": 3}, {"step": 4}}
	in := map[string]any{"name": "sign-in", "project": w.project, "note": "first",
		"from":   map[string]any{"session": w.session, "steps": picks},
		"params": []map[string]any{{"name": "user", "about": "the account's user name"}}}
	var made workflowOut
	var raw json.RawMessage
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", w.callers["key"], in, nil); code != 404 {
		t.Errorf("a key saves from a session it does not hold: %d", code)
	}
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", w.callers["view"], in, nil); code != 403 {
		t.Errorf("a view key saves: %d", code)
	}
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, in, &raw); code != 201 {
		t.Fatalf("saved from the replay: %d %s", code, raw)
	}
	_ = json.Unmarshal(raw, &made)
	if made.Format != 1 || made.Workflow.Site != "example.com" || made.Workflow.Version != 1 || made.Workflow.Steps != 4 || made.Workflow.Project != w.project ||
		made.Version.FromSession != w.session || made.Version.Note != "first" || made.Version.Client != "owner" {
		t.Fatalf("the workflow: %s", raw)
	}
	if len(made.Params) != 1 || made.Params[0]["name"] != "user" || made.Params[0]["kind"] != "text" || made.Params[0]["about"] != "the account's user name" {
		t.Errorf("its parameters: %+v", made.Params)
	}
	for _, never := range []string{"w4lk-Secret-value", user} {
		if strings.Contains(string(raw), never) {
			t.Errorf("the workflow holds %q: %s", never, raw)
		}
	}
	if !strings.Contains(string(made.Steps[2]), `"secret":"pw"`) {
		t.Errorf("the fill keeps the secret's name: %s", made.Steps[2])
	}

	id := made.Workflow.ID
	// The same name on the same site and project is taken.
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, in, nil); code != 409 {
		t.Errorf("a name taken: %d", code)
	}
	// A typed step without a parameter or a value is refused, by its member.
	var bad struct{ Error struct{ Code, Field string } }
	in["name"], in["from"] = "other", map[string]any{"session": w.session, "steps": []map[string]any{{"step": 2}}}
	in["params"] = nil
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, in, &bad); code != 400 || bad.Error.Field != "from.steps.0.value" {
		t.Errorf("a typed step without a value: %d %+v", code, bad)
	}

	// A new version: the button moved; on a version that is not the newest any more it is refused.
	var steps []map[string]any
	for _, s := range made.Steps {
		var m map[string]any
		_ = json.Unmarshal(s, &m)
		steps = append(steps, m)
	}
	steps[3]["expect"] = map[string]any{"url": "https://example.com/home"}
	edit := map[string]any{"base": 1, "note": "expects the home page", "params": made.Params, "steps": steps}
	var v2 workflowOut
	if code := d.call("POST", "/api/v1/workflows/"+id+"/versions", owner, edit, &v2); code != 201 || v2.Version.Version != 2 || v2.Workflow.Version != 2 || v2.Version.Client != "owner" {
		t.Fatalf("version 2: %d %+v", code, v2)
	}
	if code := d.call("POST", "/api/v1/workflows/"+id+"/versions", owner, edit, &bad); code != 409 || bad.Error.Code != "stale" {
		t.Errorf("a version on an old one: %d %+v", code, bad)
	}
	var old workflowOut
	if code := d.call("GET", "/api/v1/workflows/"+id+"?version=1", w.callers["view"], nil, &old); code != 200 || old.Version.Version != 1 || strings.Contains(string(old.Steps[3]), "expect") {
		t.Errorf("version 1 as it was: %d %+v", code, old)
	}
	var versions struct {
		Versions []struct{ Version, Steps int }
	}
	if code := d.call("GET", "/api/v1/workflows/"+id+"/versions", w.callers["view"], nil, &versions); code != 200 || len(versions.Versions) != 2 || versions.Versions[0].Version != 2 {
		t.Errorf("versions: %d %+v", code, versions)
	}
	var list struct {
		Workflows []struct{ ID, Site, ProjectName string }
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/workflows?site=example.com", w.callers["view"], nil, &list); code != 200 || len(list.Workflows) != 2 || list.Workflows[0].ID != id || list.Workflows[0].ProjectName != "walk" {
		t.Errorf("the site's workflows, the project's first (the world has one of none): %d %+v", code, list)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+w.ws+"/workflows?site=Example.com/x", owner, nil, nil); code != 400 {
		t.Errorf("a site that is not one: %d", code)
	}

	// A secret's value is refused as a step's value or a default.
	bad = struct{ Error struct{ Code, Field string } }{}
	leak := map[string]any{"base": 2, "params": []map[string]any{{"name": "user", "kind": "text", "default": "w4lk-Secret-value"}}, "steps": steps}
	if code := d.call("POST", "/api/v1/workflows/"+id+"/versions", owner, leak, &bad); code != 400 || bad.Error.Field != "params.0.default" {
		t.Errorf("a secret's value as a default: %d %+v", code, bad)
	}

	// Another workspace's key finds none of it.
	if code := d.call("GET", "/api/v1/workflows/"+id, w.callers["otherKey"], nil, nil); code != 404 {
		t.Errorf("another workspace's key: %d", code)
	}
	// A key renames and deletes none; the owner does.
	if code := d.call("DELETE", "/api/v1/workflows/"+id, w.callers["key"], nil, nil); code != 403 {
		t.Errorf("a key deletes: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/workflows/"+id, owner, map[string]any{"name": "log in"}, nil); code != 200 {
		t.Errorf("renamed: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/workflows/"+id, owner, nil, nil); code != 204 {
		t.Errorf("deleted: %d", code)
	}
	if code := d.call("GET", "/api/v1/workflows/"+id, owner, nil, nil); code != 404 {
		t.Errorf("a deleted workflow: %d", code)
	}
}

func TestWorkflowFromAKeysOwnSession(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	key := w.callers["key"]
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/sessions", key, map[string]any{}, &x); code != 201 {
		t.Fatalf("a session of the key's: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_navigate", key, map[string]any{"url": "https://example.com/"}, nil); code != 200 {
		t.Fatalf("navigate: %d", code)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if st, err := d.st.Steps(x.ID, 0, 10); err == nil && len(st) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no step")
		}
	}
	in := map[string]any{"name": "home", "from": map[string]any{"session": x.ID, "steps": []map[string]any{{"step": 1}}}}
	var made workflowOut
	if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", key, in, &made); code != 201 || made.Workflow.Site != "example.com" {
		t.Fatalf("saved from its own session: %d %+v", code, made)
	}
	if code := d.call("DELETE", "/api/v1/workspaces/"+w.ws, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("delete the workspace: %d", code)
	}
	if code := d.call("GET", "/api/v1/workflows/"+made.Workflow.ID, d.owner.Token(), nil, nil); code != 404 {
		t.Errorf("a workflow of a deleted workspace: %d", code)
	}
}
