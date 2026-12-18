package api_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func names(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, tool := range list.Tools {
		out = append(out, tool.Name)
	}
	slices.Sort(out)
	return out
}

func sorted(list []string) []string {
	list = slices.Clone(list)
	slices.Sort(list)
	return list
}

func (d *daemon) restNames(auth string) []string {
	d.t.Helper()
	var out struct{ Tools []struct{ Name string } }
	if code := d.call("GET", "/api/v1/tools", auth, nil, &out); code != 200 {
		d.t.Fatalf("the tools: %d", code)
	}
	var list []string
	for _, tool := range out.Tools {
		list = append(list, tool.Name)
	}
	return list
}

type keyOut struct {
	ID    string
	Tools any
}

// keyMade makes a key in a workspace as auth, with a tool set (nil for the default), and answers the status,
// the key and its secret.
func (d *daemon) keyMade(auth, ws string, set any) (int, keyOut, string) {
	d.t.Helper()
	in := map[string]any{"name": "k"}
	if set != nil {
		in["tools"] = set
	}
	var out struct {
		Key    keyOut
		Secret string
	}
	code := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", auth, in, &out)
	return code, out.Key, out.Secret
}

func TestCoreKeyCannotCallFullTools(t *testing.T) {
	d := start(t, t.TempDir(), false)
	code, k, secret := d.keyMade(d.owner.Token(), "default", nil)
	if code != 201 || k.Tools != "core" {
		t.Fatalf("a new key: %d %+v", code, k)
	}
	cs := d.agent(secret, "worker-1")
	core := names(t, cs)
	if slices.Contains(core, "browser_select") || slices.Contains(core, "browser_evaluate") || !slices.Contains(core, "browser_navigate") || !slices.Contains(core, "browser_hover") {
		t.Errorf("core offers %v", core)
	}
	if ins := cs.InitializeResult().Instructions; !strings.Contains(ins, "Your key has the core tools") || !strings.Contains(ins, " select,") {
		t.Errorf("a core key is not told what full adds: %q", ins)
	}
	if rest := d.restNames(secret); !slices.Equal(sorted(rest), core) {
		t.Errorf("REST lists %v, MCP %v", rest, core)
	}
	all := d.restNames(d.owner.Token())
	if !slices.Contains(all, "browser_select") || len(all) <= len(core) {
		t.Errorf("the owner has %v", all)
	}
	if l := d.login(); !slices.Equal(d.restNames(l.Value), all) {
		t.Error("the owner's login does not have every tool")
	}

	id := sessionOf(t, tool(t, cs, false, "browser_navigate", map[string]any{"url": "shop.test/start"}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_select", Arguments: map[string]any{"ref": "e2", "values": []string{"a"}}}); err == nil && !res.IsError {
		t.Error("a core key chose an option over MCP")
	}
	var refused struct {
		Error struct{ Code, Message string }
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/browser_select", secret, map[string]any{"ref": "e2", "values": []string{"a"}}, &refused); code != 403 ||
		refused.Error.Code != "not_in_tool_set" || !strings.Contains(refused.Error.Message, "browser_select") {
		t.Errorf("a core key chose an option over REST: %d %+v", code, refused)
	}
	var res struct{ IsError bool }
	if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/browser_select", d.owner.Token(), map[string]any{"ref": "e2", "values": []string{"a"}}, &res); code != 200 {
		t.Errorf("the owner's choice: %d", code)
	}

	var changed keyOut
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, d.owner.Token(), map[string]any{"tools": "full"}, &changed); code != 200 || changed.Tools != "full" {
		t.Fatalf("a change to full: %d %+v", code, changed)
	}
	if got := names(t, cs); !slices.Equal(got, sorted(all)) {
		t.Errorf("after the change the key is offered %v", got)
	}
	tool(t, cs, false, "browser_hover", map[string]any{"ref": "e2"})

	// A list: those tools and no other.
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, d.owner.Token(), map[string]any{"tools": []string{"browser_snapshot", "browser_navigate"}}, &changed); code != 200 {
		t.Fatalf("a change to a list: %d", code)
	}
	if got := names(t, cs); !slices.Equal(got, []string{"browser_navigate", "browser_snapshot"}) {
		t.Errorf("a list offers %v", got)
	}
	for _, bad := range []any{"most", []string{}, []string{"browser_nope"}, 3} {
		if code := d.call("PATCH", "/api/v1/keys/"+k.ID, d.owner.Token(), map[string]any{"tools": bad}, &refused); code != 400 || refused.Error.Code != "bad_field" {
			t.Errorf("the set %v: %d %+v", bad, code, refused)
		}
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, d.owner.Token(), map[string]any{"name": "x"}, &refused); code != 400 {
		t.Errorf("a change of another member: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/k_nowhere", d.owner.Token(), map[string]any{"tools": "core"}, &refused); code != 404 {
		t.Errorf("a key that is not there: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, secret, map[string]any{"tools": "full"}, &refused); code != 403 {
		t.Errorf("a key changed its own set: %d", code)
	}
	var st struct{ Keys []keyOut }
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st); code != 200 || len(st.Keys) != 1 ||
		!slices.Equal(toStrings(st.Keys[0].Tools), []string{"browser_navigate", "browser_snapshot"}) {
		t.Errorf("the state's keys: %d %+v", code, st.Keys)
	}
}

func TestAppKeyToolSets(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")

	code, k, secret := d.keyMade(app.Secret, ws.ID, "full")
	if code != 201 || k.Tools != "full" {
		t.Fatalf("an app's full key: %d %+v", code, k)
	}
	if code, made, _ := d.keyMade(app.Secret, ws.ID, nil); code != 201 || made.Tools != "core" {
		t.Errorf("an app's key without a set: %d %+v", code, made)
	}
	cs := d.agent(secret, "worker")
	if got := names(t, cs); !slices.Contains(got, "browser_hover") {
		t.Errorf("the app's full key is offered %v", got)
	}

	var changed keyOut
	only := []string{"browser_navigate", "browser_snapshot", "browser_hover"}
	if code := d.call("PATCH", "/api/v1/keys/"+app.Key.ID, owner, map[string]any{"tools": only}, &changed); code != 200 {
		t.Fatalf("narrowing the app: %d %+v", code, changed)
	}
	if got := names(t, cs); !slices.Equal(got, sorted(only)) {
		t.Errorf("the app's key after the app was narrowed: %v", got)
	}
	var refused struct {
		Error struct{ Code, Message string }
	}
	if code, _, _ := d.keyMade(app.Secret, ws.ID, "core"); code != 400 {
		t.Errorf("an app gave a key tools it lacks: %d", code)
	}
	if code, made, _ := d.keyMade(app.Secret, ws.ID, nil); code != 201 || !slices.Equal(toStrings(made.Tools), only) {
		t.Errorf("an app's key without a set, when the app lacks core: %d %+v", code, made)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, app.Secret, map[string]any{"tools": []string{"browser_click"}}, &refused); code != 400 || !strings.Contains(refused.Error.Message, "browser_click") {
		t.Errorf("an app widened its key: %d %+v", code, refused)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, app.Secret, map[string]any{"tools": []string{"browser_navigate"}}, &changed); code != 200 {
		t.Errorf("an app narrowed its key: %d", code)
	}
	// An app changes neither its own set nor the owner's keys.
	if code := d.call("PATCH", "/api/v1/keys/"+app.Key.ID, app.Secret, map[string]any{"tools": "full"}, &refused); code != 404 {
		t.Errorf("an app changed its own set: %d", code)
	}
	_, ownerKey, _ := d.keyMade(owner, "default", nil)
	if code := d.call("PATCH", "/api/v1/keys/"+ownerKey.ID, app.Secret, map[string]any{"tools": "full"}, &refused); code != 404 {
		t.Errorf("an app changed the owner's key: %d", code)
	}
	// The app's own REST calls hold to its set.
	x := d.openIn(app.Secret, ws.ID, map[string]string{})
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_click", app.Secret, map[string]any{"ref": "e1"}, &refused); code != 403 {
		t.Errorf("the app clicked outside its set: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+app.Key.ID, owner, map[string]any{"tools": nil}, &changed); code != 200 || changed.Tools != "full" {
		t.Errorf("an app key's default back: %d %+v", code, changed)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.ID, owner, map[string]any{"tools": nil}, &changed); code != 200 || changed.Tools != "core" {
		t.Errorf("a workspace key's default back: %d %+v", code, changed)
	}
}

func TestOpenTakesAHiddenViewport(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.key("claude"), "worker")
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "browser_open" {
			schema, _ := json.Marshal(tool.InputSchema)
			if strings.Contains(string(schema), `"viewport"`) || !strings.Contains(string(schema), `"device"`) {
				t.Errorf("browser_open's schema: %s", schema)
			}
		}
	}
	answer := tool(t, cs, false, "browser_open", map[string]any{"viewport": map[string]any{"width": 500, "height": 700}})
	if !strings.Contains(answer, "viewport 500x700") {
		t.Errorf("browser_open with a viewport: %s", answer)
	}
}

// A key whose set shares no tool with its app's has none: MCP lists nothing, REST lists nothing and refuses
// every tool.
func TestKeyWithNoToolOfItsApp(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	code, k, secret := d.keyMade(app.Secret, ws.ID, []string{"browser_hover", "browser_snapshot"})
	if code != 201 {
		t.Fatalf("the app's key: %d %+v", code, k)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+app.Key.ID, owner, map[string]any{"tools": []string{"browser_navigate"}}, nil); code != 200 {
		t.Fatalf("narrowing the app: %d", code)
	}
	cs := d.agent(secret, "worker")
	if list, err := cs.ListTools(context.Background(), nil); err == nil && len(list.Tools) != 0 {
		t.Errorf("a key without a tool is offered %d", len(list.Tools))
	}
	if got := d.restNames(secret); len(got) != 0 {
		t.Errorf("REST lists %v for a key without a tool", got)
	}
	x := d.openIn(secret, ws.ID, map[string]string{})
	var refused struct {
		Error struct{ Code string }
	}
	for _, name := range []string{"browser_snapshot", "browser_navigate", "browser_hover"} {
		if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/"+name, secret, map[string]any{"url": "shop.test", "ref": "e1"}, &refused); code != 403 || refused.Error.Code != "not_in_tool_set" {
			t.Errorf("%s by a key without a tool: %d %+v", name, code, refused)
		}
	}

	// Revoked, the app leaves its workspaces and their keys to the owner.
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, owner, nil, nil); code != 204 {
		t.Fatalf("revoking the app: %d", code)
	}
	if got := names(t, cs); !slices.Equal(got, []string{"browser_hover", "browser_snapshot"}) {
		t.Errorf("after the app was revoked the key is offered %v", got)
	}
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_snapshot", secret, nil, nil); code != 200 {
		t.Errorf("a snapshot after the app was revoked: %d", code)
	}
}

func TestOpenSessionURLWithoutNavigate(t *testing.T) {
	d := start(t, t.TempDir(), false)
	_, k, secret := d.keyMade(d.owner.Token(), "default", []string{"browser_snapshot"})
	var x struct{ ID, URL string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", secret, map[string]string{"url": "shop.test/start"}, &x); code != 201 || !strings.Contains(x.URL, "shop.test/start") {
		t.Fatalf("a session with a url by a key without browser_navigate: %d %+v", code, x)
	}
	var refused struct {
		Error struct{ Code string }
	}
	if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_navigate", secret, map[string]any{"url": "shop.test/next"}, &refused); code != 403 {
		t.Errorf("the key navigated on its own: %d %+v", code, refused)
	}
	var events struct {
		Events []struct{ Tool, KeyID string }
	}
	d.call("GET", "/api/v1/sessions/"+x.ID+"/events", d.owner.Token(), nil, &events)
	found := false
	for _, e := range events.Events {
		found = found || (e.Tool == "browser_navigate" && e.KeyID == k.ID)
	}
	if !found {
		t.Errorf("the route's step is not in the log as the key's browser_navigate: %+v", events.Events)
	}
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, s := range list {
		str, _ := s.(string)
		out = append(out, str)
	}
	return out
}
