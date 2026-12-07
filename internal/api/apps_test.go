package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type appKeyOut struct {
	Key struct {
		ID, Kind, WorkspaceID, Name string
		Limits                      *struct{ MaxWorkspaces, MaxSessions, MaxLive int }
	}
	Secret string
}

func (d *daemon) appKey(name string, limits map[string]int) appKeyOut {
	d.t.Helper()
	var out appKeyOut
	if code := d.call("POST", "/api/v1/app-keys", d.owner.Token(), map[string]any{"name": name, "limits": limits}, &out); code != 201 || out.Secret == "" {
		d.t.Fatalf("an app key: %d", code)
	}
	return out
}

type managed struct {
	ID, Name  string
	ManagedBy *struct{ ID, Name string }
}

func (d *daemon) workspace(auth, name string) managed {
	d.t.Helper()
	var ws managed
	if code := d.call("POST", "/api/v1/workspaces", auth, map[string]string{"name": name}, &ws); code != 201 {
		d.t.Fatalf("workspace %s: %d", name, code)
	}
	return ws
}

func (d *daemon) openIn(auth, ws string, in map[string]string) string {
	d.t.Helper()
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/"+ws+"/sessions", auth, in, &x); code != 201 {
		d.t.Fatalf("a session in %s: %d", ws, code)
	}
	return x.ID
}

func TestAppKeySeesOnlyWhatItMade(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", map[string]int{"maxLive": 3})
	if app.Key.Kind != "app" || app.Key.WorkspaceID != "" || app.Key.Limits == nil || app.Key.Limits.MaxLive != 3 || app.Key.Limits.MaxWorkspaces == 0 {
		t.Errorf("the app key: %+v", app.Key)
	}
	mine := d.workspace(app.Secret, "p1")
	if mine.ManagedBy == nil || mine.ManagedBy.ID != app.Key.ID || mine.ManagedBy.Name != "softpipe" {
		t.Errorf("the app's workspace: %+v", mine)
	}
	var worker struct {
		Key    struct{ ID, Kind, WorkspaceID string }
		Secret string
	}
	if code := d.call("POST", "/api/v1/workspaces/"+mine.ID+"/keys", app.Secret, map[string]string{"name": "worker"}, &worker); code != 201 ||
		worker.Key.Kind != "workspace" || worker.Key.WorkspaceID != mine.ID {
		t.Fatalf("a key of the app's workspace: %d %+v", code, worker.Key)
	}
	own := d.openIn(app.Secret, mine.ID, map[string]string{"profile": "shop"})

	// What is not its: the owner's workspace and another app's.
	other := d.appKey("other", nil)
	theirs := d.workspace(other.Secret, "q1")
	ownerKey := d.key("claude")
	for _, ws := range []string{"default", theirs.ID} {
		w, err := d.st.Workspace(ws)
		if err != nil {
			t.Fatal(err)
		}
		x := d.openIn(owner, w.ID, map[string]string{"profile": "gitlab"})
		p, err := d.st.EnsureProfile(w.ID, "gitlab")
		if err != nil {
			t.Fatal(err)
		}
		pj, err := d.st.EnsureProject(w.ID, "/src/x", "x", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			method, path string
			body         any
		}{
			{"GET", "/api/v1/workspaces/" + w.ID, nil},
			{"GET", "/api/v1/workspaces/" + w.Name, nil},
			{"PATCH", "/api/v1/workspaces/" + w.ID, map[string]string{"name": "mine-now"}},
			{"DELETE", "/api/v1/workspaces/" + w.ID, nil},
			{"POST", "/api/v1/workspaces/" + w.ID + "/keys", map[string]string{"name": "x"}},
			{"POST", "/api/v1/workspaces/" + w.ID + "/sessions", map[string]string{}},
			{"GET", "/api/v1/workspaces/" + w.ID + "/profiles", nil},
			{"GET", "/api/v1/workspaces/" + w.ID + "/profiles?trashed=1", nil},
			{"POST", "/api/v1/workspaces/" + w.ID + "/profiles", map[string]string{"name": "x"}},
			{"PATCH", "/api/v1/profiles/" + p.ID, map[string]string{"name": "x"}},
			{"DELETE", "/api/v1/profiles/" + p.ID, nil},
			{"POST", "/api/v1/profiles/" + p.ID + "/restore", nil},
			{"GET", "/api/v1/workspaces/" + w.ID + "/events", nil},
			{"GET", "/api/v1/sessions/" + x + "/events", nil},
			{"GET", "/api/v1/projects/" + pj.ID + "/events", nil},
			{"POST", "/api/v1/sessions/" + x + "/tools/browser_snapshot", map[string]string{}},
			{"DELETE", "/api/v1/sessions/" + x, nil},
		} {
			if code := d.call(c.method, c.path, app.Secret, c.body, nil); code != 404 {
				t.Errorf("the app: %s %s: %d, want 404", c.method, c.path, code)
			}
		}
		if got, _ := d.st.Session(x); got.State == store.StateClosed {
			t.Errorf("the app closed a session of %s", w.Name)
		}
	}
	ownerKeyID := strings.Split(ownerKey, "_")[1]
	for _, id := range []string{"k_" + ownerKeyID, other.Key.ID, app.Key.ID} {
		if code := d.call("DELETE", "/api/v1/keys/"+id, app.Secret, nil, nil); code != 404 {
			t.Errorf("the app revokes key %s: %d, want 404", id, code)
		}
	}

	// The owner's routes are not an app's.
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/v1/app-keys", `{"name": "child"}`},
		{"PATCH", "/api/v1/app-keys/" + app.Key.ID, `{"limits": {"maxLive": 100}}`},
		{"POST", "/api/v1/owner/socket-ticket", `{"socket": "state"}`},
		{"GET", "/api/v1/owner/logins", ``},
		{"DELETE", "/api/v1/owner/logins", ``},
		{"POST", "/api/v1/owner/ticket", ``},
		{"POST", "/api/v1/hibernate", ``},
		{"POST", "/api/v1/quit", ``},
		{"GET", "/api/v1/daemon", ``},
	} {
		var body any
		if c.body != "" {
			body = json.RawMessage(c.body)
		}
		if code := d.call(c.method, c.path, app.Secret, body, nil); code != 403 {
			t.Errorf("the app: %s %s: %d, want 403", c.method, c.path, code)
		}
	}
	for _, k := range []string{ownerKey, worker.Secret} {
		if code := d.call("POST", "/api/v1/workspaces", k, map[string]string{"name": "x"}, nil); code != 403 {
			t.Errorf("a workspace key makes a workspace: %d", code)
		}
		if code := d.call("POST", "/api/v1/app-keys", k, map[string]string{"name": "x"}, nil); code != 403 {
			t.Errorf("a workspace key makes an app key: %d", code)
		}
	}

	var st struct {
		Workspaces []managed
		Sessions   []struct{ ID, WorkspaceID string }
		Keys       []struct{ ID, Kind string }
	}
	if code := d.call("GET", "/api/v1/state", app.Secret, nil, &st); code != 200 {
		t.Fatalf("the app's state: %d", code)
	}
	if len(st.Workspaces) != 1 || st.Workspaces[0].ID != mine.ID || st.Workspaces[0].ManagedBy == nil || st.Workspaces[0].ManagedBy.Name != "softpipe" {
		t.Errorf("the app's workspaces: %+v", st.Workspaces)
	}
	if len(st.Sessions) != 1 || st.Sessions[0].ID != own {
		t.Errorf("the app's sessions: %+v", st.Sessions)
	}
	if len(st.Keys) != 1 || st.Keys[0].ID != worker.Key.ID {
		t.Errorf("the app's keys: %+v", st.Keys)
	}
	// The owner sees who manages what.
	if code := d.call("GET", "/api/v1/state", owner, nil, &st); code != 200 {
		t.Fatal(code)
	}
	for _, w := range st.Workspaces {
		switch {
		case w.Name == "default" && w.ManagedBy != nil, w.Name == "q1" && (w.ManagedBy == nil || w.ManagedBy.Name != "other"):
			t.Errorf("the owner's state names the wrong manager: %+v", w)
		}
	}
	// The state socket, opened with the app's bearer, says the same.
	conn, code, err := d.socket("/api/v1/state/socket", app.Secret)
	if err != nil {
		t.Fatalf("the app's state socket: %d %v", code, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, data, err := conn.Read(ctx)
	cancel()
	conn.Close(websocket.StatusNormalClosure, "")
	var msg struct {
		State struct{ Workspaces []managed }
	}
	if err != nil || json.Unmarshal(data, &msg) != nil || len(msg.State.Workspaces) != 1 || msg.State.Workspaces[0].ID != mine.ID {
		t.Errorf("the app's state socket: %s %v", data, err)
	}

	var detail managed
	if code := d.call("GET", "/api/v1/workspaces/p1", app.Secret, nil, &detail); code != 200 || detail.ManagedBy == nil || detail.ManagedBy.ID != app.Key.ID {
		t.Errorf("the app reads its workspace: %d %+v", code, detail)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/"+mine.ID, app.Secret, map[string]any{"settings": map[string]any{"motion": "off"}}, nil); code != 200 {
		t.Errorf("the app changes its workspace: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+own+"/tools/browser_snapshot", app.Secret, map[string]string{}, nil); code != 200 {
		t.Errorf("the app calls a tool on its session: %d", code)
	}
	if code := d.call("GET", "/api/v1/sessions/"+own+"/events", app.Secret, nil, nil); code != 200 {
		t.Errorf("the app reads its session's log: %d", code)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+mine.ID+"/profiles", app.Secret, nil, nil); code != 200 {
		t.Errorf("the app lists its profiles: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/keys/"+worker.Key.ID, app.Secret, nil, nil); code != 204 {
		t.Errorf("the app revokes its workspace's key: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/workspaces/"+mine.ID, app.Secret, nil, nil); code != 204 {
		t.Errorf("the app deletes its workspace: %d", code)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+mine.ID, app.Secret, nil, nil); code != 404 {
		t.Errorf("the app reads its deleted workspace: %d", code)
	}

	// An app key opens no MCP session: it names no workspace.
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	if cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint: d.url + "/mcp", HTTPClient: &http.Client{Transport: bearer{app.Secret, ""}}, DisableStandaloneSSE: true,
	}, nil); err == nil {
		cs.Close()
		t.Error("an app key connected to MCP")
	}
}

// An app's limits hold over all its workspaces together, and a refusal says which limit it is.
func TestAppLimitHoldsAcrossItsWorkspaces(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", map[string]int{"maxWorkspaces": 2, "maxSessions": 2})
	a := d.workspace(app.Secret, "a")
	b := d.workspace(app.Secret, "b")
	var refused struct {
		Error struct{ Code, Message string }
	}
	if code := d.call("POST", "/api/v1/workspaces", app.Secret, map[string]string{"name": "c"}, &refused); code != 503 ||
		refused.Error.Code != "busy" || !strings.Contains(refused.Error.Message, "maxWorkspaces") {
		t.Errorf("a third workspace: %d %+v", code, refused)
	}
	d.openIn(app.Secret, a.ID, map[string]string{})
	d.openIn(app.Secret, b.ID, map[string]string{})
	if code := d.call("POST", "/api/v1/workspaces/"+a.ID+"/sessions", app.Secret, map[string]string{}, &refused); code != 503 ||
		refused.Error.Code != "busy" || !strings.Contains(refused.Error.Message, "maxSessions") {
		t.Errorf("a third session over two workspaces: %d %+v", code, refused)
	}
	if code := d.call("POST", "/api/v1/workspaces/"+b.ID+"/sessions", d.owner.Token(), map[string]string{}, nil); code != 503 {
		t.Errorf("the owner over the app's limit: %d", code)
	}
	var k appKeyOut
	if code := d.call("PATCH", "/api/v1/app-keys/"+app.Key.ID, d.owner.Token(), map[string]any{"limits": map[string]any{"maxSessions": 3}}, &k.Key); code != 200 ||
		k.Key.Limits == nil || k.Key.Limits.MaxSessions != 3 || k.Key.Limits.MaxWorkspaces != 2 {
		t.Errorf("a raised limit: %d %+v", code, k.Key)
	}
	d.openIn(app.Secret, a.ID, map[string]string{})
	var bad struct{ Error struct{ Code, Field string } }
	if code := d.call("PATCH", "/api/v1/app-keys/"+app.Key.ID, d.owner.Token(), map[string]any{"limits": map[string]any{"maxLive": -1}}, &bad); code != 400 || bad.Error.Field != "limits.maxLive" {
		t.Errorf("a wrong limit: %d %+v", code, bad)
	}
}

func TestRevokedAppLeavesItsWorkspacesToTheOwner(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	var worker struct{ Secret string }
	if code := d.call("POST", "/api/v1/workspaces/"+ws.ID+"/keys", app.Secret, map[string]string{"name": "w"}, &worker); code != 201 {
		t.Fatal(code)
	}
	x := d.openIn(worker.Secret, ws.ID, map[string]string{})
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke the app: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", app.Secret, nil, nil); code != 401 {
		t.Errorf("a revoked app key: %d", code)
	}
	var detail managed
	if code := d.call("GET", "/api/v1/workspaces/"+ws.ID, d.owner.Token(), nil, &detail); code != 200 || detail.ManagedBy != nil {
		t.Errorf("the workspace of a revoked app: %d %+v", code, detail)
	}
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_snapshot", worker.Secret, map[string]string{}, nil); code != 200 {
		t.Errorf("a key of a revoked app's workspace: %d", code)
	}
}
