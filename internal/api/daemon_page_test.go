package api_test

import "testing"

func TestDaemonPage(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var out struct {
		Page struct {
			Theme     string
			Workspace string
			Layouts   map[string]struct {
				Kind  string
				Panes []*string
				Focus int
				Auto  bool
			}
		}
	}
	patch := func(p any) int {
		out.Page.Theme, out.Page.Workspace, out.Page.Layouts = "", "", nil
		return d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"page": p}, &out)
	}
	lay := map[string]any{"kind": "4", "panes": []any{"s1", nil}, "focus": 1}
	if code := patch(map[string]any{"theme": "light", "workspace": "w1", "layouts": map[string]any{"w1": lay}}); code != 200 || out.Page.Theme != "light" || out.Page.Workspace != "w1" || out.Page.Layouts["w1"].Kind != "4" {
		t.Fatalf("set: %d %+v", code, out)
	}
	auto := map[string]any{"kind": "2", "panes": []any{"s1"}, "focus": 0, "auto": true}
	if code := patch(map[string]any{"layouts": map[string]any{"w2": auto}}); code != 200 || out.Page.Theme != "light" || len(out.Page.Layouts) != 2 || !out.Page.Layouts["w2"].Auto || out.Page.Layouts["w1"].Auto {
		t.Fatalf("merge: %d %+v", code, out)
	}
	// All workspaces is a choice of the rail with panes of its own.
	if code := patch(map[string]any{"workspace": "all", "layouts": map[string]any{"all": auto}}); code != 200 || out.Page.Workspace != "all" || !out.Page.Layouts["all"].Auto {
		t.Fatalf("all: %d %+v", code, out)
	}
	if code := patch(map[string]any{"workspace": "w1", "layouts": map[string]any{"all": nil}}); code != 200 || out.Page.Workspace != "w1" || len(out.Page.Layouts) != 2 {
		t.Fatalf("all again: %d %+v", code, out)
	}
	for _, bad := range []any{
		map[string]any{"theme": "blue"},
		map[string]any{"workspace": "../x"},
		map[string]any{"other": 1},
		map[string]any{"layouts": map[string]any{"w3": map[string]any{"kind": "5", "panes": []any{}, "focus": 0}}},
		"text",
	} {
		if code := patch(bad); code != 400 {
			t.Fatalf("%v: %d, want 400", bad, code)
		}
	}
	if code := d.call("GET", "/api/v1/daemon", owner, nil, &out); code != 200 || out.Page.Theme != "light" || len(out.Page.Layouts) != 2 {
		t.Fatalf("a refused patch changed it: %d %+v", code, out)
	}
	if code := d.call("PATCH", "/api/v1/daemon", d.key("agent"), map[string]any{"page": map[string]any{"theme": "dark"}}, nil); code != 403 {
		t.Fatalf("a key: %d, want 403", code)
	}
	if code := patch(map[string]any{"theme": nil, "layouts": map[string]any{"w1": nil}}); code != 200 || out.Page.Theme != "" || len(out.Page.Layouts) != 1 {
		t.Fatalf("unset: %d %+v", code, out)
	}
	if code := patch(nil); code != 200 || out.Page.Workspace != "" || len(out.Page.Layouts) != 0 {
		t.Fatalf("clear: %d %+v", code, out)
	}
}
