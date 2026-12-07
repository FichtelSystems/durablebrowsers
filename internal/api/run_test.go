package api_test

import (
	"strings"
	"testing"
)

type runOut struct {
	OK      bool   `json:"ok"`
	Text    string `json:"text"`
	Session string `json:"session"`
	Version int    `json:"version"`
	Steps   int    `json:"steps"`
	Ran     int    `json:"ran"`
	Stopped *struct {
		Step   int    `json:"step"`
		Tool   string `json:"tool"`
		Looked string `json:"looked"`
		Why    string `json:"why"`
	} `json:"stopped"`
	Limit int64 `json:"limitMillis"`
}

func TestWorkflowRun(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	owner := d.owner.Token()
	loc := func(role, name string) map[string]any {
		return map[string]any{"v": 1, "role": role, "name": name, "nth": 1, "of": 1}
	}
	save := func(name, field string) string {
		t.Helper()
		var made workflowOut
		in := map[string]any{"name": name, "params": []map[string]any{{"name": "q", "kind": "text"}}, "steps": []map[string]any{
			{"tool": "browser_navigate", "value": "https://example.com/login"},
			{"tool": "browser_type", "locator": loc("textbox", field), "param": "q", "options": map[string]any{"clear": true}},
			{"tool": "browser_click", "locator": loc("button", "Go")},
		}}
		if code := d.call("POST", "/api/v1/workspaces/"+w.ws+"/workflows", owner, in, &made); code != 201 {
			t.Fatalf("save %s: %d", name, code)
		}
		return made.Workflow.ID
	}
	good := save("login", "Search")
	run := func(who, id string, in map[string]any, into *runOut) int {
		t.Helper()
		if into == nil {
			return d.call("POST", "/api/v1/workflows/"+id+"/run", who, in, nil)
		}
		return d.call("POST", "/api/v1/workflows/"+id+"/run", who, in, into)
	}

	var out runOut
	if code := run(owner, good, map[string]any{"session": w.session, "params": map[string]any{"q": "kettle"}}, &out); code != 200 || !out.OK || out.Ran != 3 || out.Steps != 3 || out.Version != 1 || out.Stopped != nil || out.Limit != 57000 || !strings.Contains(out.Text, "ran login: 3 steps in ") {
		t.Fatalf("run: %d %+v\n%s", code, out, out.Text)
	}
	// The workspace's own control key may run it too, on a session of the workspace.
	out = runOut{}
	if code := run(w.callers["key"], good, map[string]any{"session": w.session, "version": 1, "params": map[string]any{"q": "again"}}, &out); code != 200 || !out.OK {
		t.Errorf("a control key: %d %+v\n%s", code, out, out.Text)
	}
	// A view key runs nothing.
	if code := run(w.callers["view"], good, map[string]any{"session": w.session, "params": map[string]any{"q": "x"}}, nil); code != 403 {
		t.Errorf("a view key: %d", code)
	}
	// What is wrong with the call is not a run.
	for _, c := range []struct {
		name string
		in   map[string]any
		code int
	}{
		{"no session", map[string]any{"params": map[string]any{"q": "x"}}, 400},
		{"a session that is none", map[string]any{"session": "s_none", "params": map[string]any{"q": "x"}}, 404},
		{"no value", map[string]any{"session": w.session}, 400},
		{"an unknown parameter", map[string]any{"session": w.session, "params": map[string]any{"q": "x", "z": "y"}}, 400},
		{"a version that is none", map[string]any{"session": w.session, "version": 9, "params": map[string]any{"q": "x"}}, 404},
		{"a negative version", map[string]any{"session": w.session, "version": -1}, 400},
	} {
		if code := run(owner, good, c.in, nil); code != c.code {
			t.Errorf("%s: %d, want %d", c.name, code, c.code)
		}
	}

	var other, foreign struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces", owner, map[string]any{"name": "elsewhere-run"}, &other); code != 201 {
		t.Fatalf("a second workspace: %d", code)
	}
	if code := d.call("POST", "/api/v1/workspaces/"+other.ID+"/sessions", owner, map[string]any{}, &foreign); code != 201 {
		t.Fatalf("a session of the second workspace: %d", code)
	}
	if code := run(owner, good, map[string]any{"session": foreign.ID, "params": map[string]any{"q": "x"}}, nil); code != 404 {
		t.Errorf("the owner, a workflow of one workspace on a session of another: %d", code)
	}
	if steps, err := d.st.Steps(foreign.ID, 0, 10); err != nil || len(steps) != 0 {
		t.Errorf("the foreign session ran steps: %v %v", steps, err)
	}

	changed := save("login again", "Username")
	out = runOut{}
	if code := run(owner, changed, map[string]any{"session": w.session, "params": map[string]any{"q": "x"}}, &out); code != 200 || out.OK || out.Ran != 1 || out.Stopped == nil ||
		out.Stopped.Step != 2 || out.Stopped.Tool != "browser_type" || out.Stopped.Looked != `textbox "Username"` {
		t.Fatalf("changed: %d %+v\n%s", code, out, out.Text)
	}
	if !strings.Contains(out.Text, `textbox "Search"`) || !strings.Contains(out.Text, "the page:") {
		t.Errorf("the answer has no snapshot:\n%s", out.Text)
	}
}
