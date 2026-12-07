package api_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type madeKey struct {
	Key struct {
		ID, Kind, WorkspaceID, Role string
		ExpiresAt, OldSecretUntil   int64
		Tools                       any
	}
	Secret string
}

func (d *daemon) makeKey(auth, ws string, in map[string]any, want int) madeKey {
	d.t.Helper()
	var out madeKey
	if code := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", auth, in, &out); code != want {
		d.t.Fatalf("a key %v in %s: %d, want %d", in, ws, code, want)
	}
	return out
}

func (d *daemon) mcpStatus(key string) (int, string) {
	d.t.Helper()
	req, _ := http.NewRequest("POST", d.url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	var b strings.Builder
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		b.WriteString(sc.Text())
	}
	return res.StatusCode, b.String()
}

// A view key reads the state, the sessions, the log and the pictures, and may make a view link; it is refused
// every tool on REST and MCP, and opening or closing a session or making a profile, before any of it runs.
func TestViewKeyReadsAndCallsNothing(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	id := d.openIn(owner, "default", map[string]string{})
	view := d.makeKey(owner, "default", map[string]any{"name": "board", "role": "view"}, 201)
	if view.Key.Role != "view" {
		t.Errorf("the view key says %+v", view.Key)
	}
	if control := d.makeKey(owner, "default", map[string]any{"name": "agent"}, 201); control.Key.Role != "control" {
		t.Errorf("a key without a role: %+v", control.Key)
	}
	d.makeKey(owner, "default", map[string]any{"name": "x", "role": "view", "tools": "full"}, 400)
	d.makeKey(owner, "default", map[string]any{"name": "x", "role": "admin"}, 400)

	before, _ := d.st.LastEventID()
	for _, name := range []string{"browser_navigate", "browser_snapshot", "browser_close", "browser_open"} {
		var out struct {
			Error struct{ Code, Message string }
		}
		if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/"+name, view.Secret, map[string]any{"url": "https://shop.test/"}, &out); code != 403 || out.Error.Code != "view_role" || !strings.Contains(out.Error.Message, "view key") {
			t.Errorf("%s by a view key: %d %+v", name, code, out)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"POST", "/api/v1/workspaces/default/sessions"},
		{"DELETE", "/api/v1/sessions/" + id},
		{"POST", "/api/v1/workspaces/default/profiles"},
	} {
		var out struct{ Error struct{ Code string } }
		if code := d.call(c.method, c.path, view.Secret, map[string]any{"name": "shop"}, &out); code != 403 || out.Error.Code != "view_role" {
			t.Errorf("%s %s by a view key: %d %+v", c.method, c.path, code, out)
		}
	}
	for _, path := range []string{"/api/v1/workspaces/default/keys", "/api/v1/workspaces/default/webhooks"} {
		if code := d.call("POST", path, view.Secret, map[string]any{"name": "x", "url": "https://hook.test/"}, nil); code != 403 {
			t.Errorf("POST %s by a view key: %d", path, code)
		}
	}
	if after, _ := d.st.LastEventID(); after != before {
		t.Error("a refused call of a view key reached the log")
	}
	if code, body := d.mcpStatus(view.Secret); code != 403 || !strings.Contains(body, "view key") {
		t.Errorf("MCP with a view key: %d %s", code, body)
	}

	// What it may.
	if s := d.state(view.Secret); len(s.Sessions) != 1 || s.Sessions[0].ID != id || len(s.Keys) != 0 {
		t.Errorf("the state of a view key: %+v", s)
	}
	for _, path := range []string{"/api/v1/sessions", "/api/v1/workspaces/default/sessions", "/api/v1/workspaces/default/events", "/api/v1/sessions/" + id + "/events", "/api/v1/workspaces/default/profiles", "/api/v1/workspaces/default"} {
		if code := d.call("GET", path, view.Secret, nil, nil); code != 200 {
			t.Errorf("GET %s by a view key: %d", path, code)
		}
	}
	var listed struct{ Tools []any }
	if code := d.call("GET", "/api/v1/tools", view.Secret, nil, &listed); code != 200 || len(listed.Tools) != 0 {
		t.Errorf("the tools of a view key: %d %d", code, len(listed.Tools))
	}
	live, _, err := d.socket("/api/v1/sessions/"+id+"/live?width=480", view.Secret)
	if err != nil {
		t.Fatalf("the live socket of a view key: %v", err)
	}
	picture(t, live, "the live socket of a view key")
	live.CloseNow()
	v := d.view(view.Secret, id, nil)
	byOwner := d.view(owner, id, nil)
	if code := d.call("GET", "/api/v1/sessions/"+id+"/views", view.Secret, nil, nil); code != 200 {
		t.Errorf("a view key lists the links: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+id+"/views/"+byOwner.View.ID, view.Secret, nil, nil); code != 404 {
		t.Errorf("a view key ends the owner's link: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+id+"/views/"+v.View.ID, view.Secret, nil, nil); code != 204 {
		t.Errorf("a view key ends its own link: %d", code)
	}

	// Its set cannot be changed: it has none.
	if code := d.call("PATCH", "/api/v1/keys/"+view.Key.ID, owner, map[string]any{"tools": "full"}, nil); code != 400 {
		t.Errorf("a tool set for a view key: %d", code)
	}
}

// An app may make view keys of its workspaces, and is itself never a view key.
func TestViewRoleAndApps(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	if code := d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": "board", "role": "view"}, nil); code != 400 {
		t.Errorf("an app key with the view role: %d", code)
	}
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "project")
	view := d.makeKey(app.Secret, ws.ID, map[string]any{"name": "board", "role": "view"}, 201)
	id := d.openIn(app.Secret, ws.ID, map[string]string{})
	if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/browser_snapshot", view.Secret, map[string]any{}, nil); code != 403 {
		t.Errorf("a tool by an app's view key: %d", code)
	}
	if s := d.state(view.Secret); len(s.Sessions) != 1 {
		t.Errorf("the state of an app's view key: %+v", s)
	}
}

// A key past its end is refused everywhere, as a revoked one is; the owner or its app may give it a new end,
// also after it passed; the end is checked at creation.
func TestExpiredKeyIsRefused(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.Clock = d.clock
	owner := d.owner.Token()
	now := d.clock.Now()
	d.makeKey(owner, "default", map[string]any{"name": "late", "expiresAt": now.Add(-time.Minute).UnixMilli()}, 400)
	k := d.makeKey(owner, "default", map[string]any{"name": "short", "expiresAt": now.Add(time.Hour).UnixMilli()}, 201)
	if k.Key.ExpiresAt != now.Add(time.Hour).UnixMilli() {
		t.Errorf("its end: %+v", k.Key)
	}
	if code := d.call("GET", "/api/v1/state", k.Secret, nil, nil); code != 200 {
		t.Errorf("before its end: %d", code)
	}
	d.clock.Advance(time.Hour)
	for _, path := range []string{"/api/v1/state", "/api/v1/sessions", "/api/v1/tools"} {
		if code := d.call("GET", path, k.Secret, nil, nil); code != 401 {
			t.Errorf("GET %s after its end: %d", path, code)
		}
	}
	if _, code, err := d.socket("/api/v1/state/socket", k.Secret); err == nil || code != 401 {
		t.Errorf("a socket after its end: %d %v", code, err)
	}
	var changed madeKey
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, &changed.Key); code != 200 {
		t.Fatalf("a new end: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", k.Secret, nil, nil); code != 200 {
		t.Errorf("after a new end: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": nil}, &changed.Key); code != 200 || changed.Key.ExpiresAt != 0 {
		t.Errorf("no end: %d %+v", code, changed.Key)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": 5}, nil); code != 400 {
		t.Errorf("an end in the past: %d", code)
	}
	if zero := d.makeKey(owner, "default", map[string]any{"name": "zero", "expiresAt": 0}, 201); zero.Key.ExpiresAt != 0 {
		t.Errorf("a key made with expiresAt 0: %+v", zero.Key)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": 0, "tools": "full"}, &changed.Key); code != 200 || changed.Key.ExpiresAt != 0 || changed.Key.Tools != "full" {
		t.Errorf("expiresAt 0 with tools: %d %+v", code, changed.Key)
	}

	// MCP reads the wall's clock: an end in the store that has passed is refused at the door.
	if code, _ := d.mcpStatus(k.Secret); code == 401 || code == 403 {
		t.Errorf("MCP before its end: %d", code)
	}
	if _, err := d.st.SetKeyExpiry(k.Key.ID, store.Now()-1); err != nil {
		t.Fatal(err)
	}
	if code, _ := d.mcpStatus(k.Secret); code != 401 {
		t.Errorf("MCP after its end: %d", code)
	}

	// An app sets the end of the keys of its workspaces, not of others.
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "project")
	its := d.makeKey(app.Secret, ws.ID, map[string]any{"name": "agent", "expiresAt": d.clock.Now().Add(time.Minute).UnixMilli()}, 201)
	if code := d.call("PATCH", "/api/v1/keys/"+its.Key.ID, app.Secret, map[string]any{"expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, nil); code != 200 {
		t.Errorf("an app sets the end of its key: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, app.Secret, map[string]any{"expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, nil); code != 404 {
		t.Errorf("an app sets the end of the owner's key: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+app.Key.ID, app.Secret, map[string]any{"expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, nil); code != 404 {
		t.Errorf("an app sets its own end: %d", code)
	}
	// An app key with an end stops at it too.
	short := struct {
		Key    struct{ ID string }
		Secret string
	}{}
	if code := d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": "brief", "expiresAt": d.clock.Now().Add(time.Minute).UnixMilli()}, &short); code != 201 {
		t.Fatalf("an app key with an end: %d", code)
	}
	d.clock.Advance(time.Minute)
	if code := d.call("GET", "/api/v1/state", short.Secret, nil, nil); code != 401 {
		t.Errorf("an app key after its end: %d", code)
	}
}

// During a rotation the old secret and the new one both work, then only the new one; the new secret is shown
// once and is of the same key.
func TestRotation(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.Clock = d.clock
	owner := d.owner.Token()
	k := d.makeKey(owner, "default", map[string]any{"name": "agent"}, 201)
	var rotated madeKey
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, map[string]any{"grace": "10m"}, &rotated); code != 200 {
		t.Fatalf("rotate: %d", code)
	}
	if rotated.Key.ID != k.Key.ID || rotated.Secret == "" || rotated.Secret == k.Secret || rotated.Key.OldSecretUntil != d.clock.Now().Add(10*time.Minute).UnixMilli() {
		t.Errorf("the rotation: %+v", rotated.Key)
	}
	for _, s := range []string{k.Secret, rotated.Secret} {
		if code := d.call("GET", "/api/v1/state", s, nil, nil); code != 200 {
			t.Errorf("a secret during the rotation: %d", code)
		}
		if code, _ := d.mcpStatus(s); code == 401 || code == 403 {
			t.Errorf("MCP with a secret during the rotation: %d", code)
		}
	}
	d.clock.Advance(10 * time.Minute)
	if code := d.call("GET", "/api/v1/state", k.Secret, nil, nil); code != 401 {
		t.Errorf("the old secret after the grace: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", rotated.Secret, nil, nil); code != 200 {
		t.Errorf("the new secret after the grace: %d", code)
	}

	var again madeKey
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, nil, &again); code != 200 || again.Key.OldSecretUntil != d.clock.Now().Add(time.Hour).UnixMilli() {
		t.Errorf("a rotation without a grace given: %d %+v", code, again.Key)
	}
	for _, bad := range []any{"8d", "-1h", "never", 5} {
		if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, map[string]any{"grace": bad}, nil); code != 400 {
			t.Errorf("a grace of %v: %d", bad, code)
		}
	}
	var third madeKey
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, map[string]any{"grace": "0m"}, &third); code != 200 || third.Key.OldSecretUntil != 0 {
		t.Errorf("a rotation with no grace: %d %+v", code, third.Key)
	}
	for _, s := range []string{rotated.Secret, again.Secret} {
		if code := d.call("GET", "/api/v1/state", s, nil, nil); code != 401 {
			t.Errorf("a replaced secret after a rotation without grace: %d", code)
		}
	}
	if code := d.call("GET", "/api/v1/state", third.Secret, nil, nil); code != 200 {
		t.Errorf("the newest secret: %d", code)
	}

	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "project")
	its := d.makeKey(app.Secret, ws.ID, map[string]any{"name": "agent"}, 201)
	if code := d.call("POST", "/api/v1/keys/"+its.Key.ID+"/rotate", app.Secret, nil, nil); code != 200 {
		t.Errorf("an app rotates its key: %d", code)
	}
	for _, other := range []string{k.Key.ID, app.Key.ID} {
		if code := d.call("POST", "/api/v1/keys/"+other+"/rotate", app.Secret, nil, nil); code != 404 {
			t.Errorf("an app rotates %s: %d", other, code)
		}
	}
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", third.Secret, nil, nil); code != 403 {
		t.Errorf("a workspace key rotates itself: %d", code)
	}
}

func TestLogExport(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "project")
	def := d.wsID("default")
	for i := range 30 {
		at := int64(1_000_000 + i*1000)
		d.addEvent(def, store.Event{At: at, SessionID: "s_own", Kind: store.EventLifecycle, Text: "opened"})
		d.addEvent(ws.ID, store.Event{At: at, SessionID: "s_app", Kind: store.EventLifecycle, Text: "opened"})
	}
	export := func(auth, query string) (int, http.Header, []map[string]any) {
		t.Helper()
		req, _ := http.NewRequest("GET", d.url+"/api/v1/events/export"+query, nil)
		req.Header.Set("Authorization", "Bearer "+auth)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var lines []map[string]any
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			var e map[string]any
			if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
				t.Fatalf("a line that is not JSON: %q", sc.Text())
			}
			lines = append(lines, e)
		}
		return res.StatusCode, res.Header, lines
	}
	code, h, all := export(owner, "")
	if code != 200 || h.Get("Content-Type") != "application/x-ndjson" || !strings.Contains(h.Get("Content-Disposition"), "attachment") {
		t.Fatalf("the export: %d %v", code, h)
	}
	if len(all) < 60 {
		t.Errorf("the owner's export has %d lines", len(all))
	}
	for i := 1; i < len(all); i++ {
		if a, b := all[i-1]["id"].(string), all[i]["id"].(string); len(a) > len(b) || len(a) == len(b) && a >= b {
			t.Errorf("not oldest first at %d: %s then %s", i, a, b)
		}
	}
	if _, _, got := export(owner, "?workspace=default&since=1005000&until=1010000"); len(got) != 5 {
		t.Errorf("a workspace and a time: %d lines", len(got))
	}
	_, _, mine := export(app.Secret, "")
	if len(mine) != 30 {
		t.Errorf("the app's export: %d lines", len(mine))
	}
	for _, e := range mine {
		if e["workspaceId"] != ws.ID {
			t.Errorf("the app's export holds %v", e["workspaceId"])
		}
	}
	if code, _, _ := export(app.Secret, "?workspace=default"); code != 404 {
		t.Errorf("an app exports the owner's workspace: %d", code)
	}
	k := d.key("agent")
	if code, _, _ := export(k, ""); code != 403 {
		t.Errorf("a workspace key exports: %d", code)
	}
	for _, q := range []string{"?since=x", "?since=10&until=5", "?until=-1"} {
		if code, _, _ := export(owner, q); code != 400 {
			t.Errorf("an export with %s: %d", q, code)
		}
	}

	for range 8 {
		_, recs := d.stream(owner, "", "")
		<-recs // the cursor: the stream is counted
	}
	if code, _, _ := export(owner, ""); code != 503 {
		t.Errorf("an export beside 8 streams: %d", code)
	}
	if code, _, _ := export(app.Secret, ""); code != 200 {
		t.Errorf("an app's export beside the owner's 8 streams: %d", code)
	}
}
