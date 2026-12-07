package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

func (d *daemon) doorKey(t *testing.T, in map[string]any) (string, int, errOut) {
	t.Helper()
	var out struct {
		Secret string `json:"secret"`
		Key    struct {
			ID  string `json:"id"`
			CDP bool   `json:"cdp"`
		} `json:"key"`
		errOut
	}
	code := d.call("POST", "/api/v1/workspaces/default/keys", d.owner.Token(), in, &out)
	return out.Secret, code, out.errOut
}

func cdpCall(t *testing.T, c *websocket.Conn, id int, session, method string, params any) map[string]any {
	t.Helper()
	m := map[string]any{"id": id, "method": method}
	if params != nil {
		m["params"] = params
	}
	if session != "" {
		m["sessionId"] = session
	}
	data, _ := json.Marshal(m)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("%s: %v", method, err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if n, ok := got["id"].(float64); ok && int(n) == id {
			return got
		}
	}
}

func TestCDPDoorOnTheAPI(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]string{}, &x); code != 201 {
		t.Fatalf("open: %d", code)
	}
	door := "/api/v1/sessions/" + x.ID + "/cdp"

	plain := d.key("plain")
	if _, code, err := d.socket(door, plain); code != 403 || err == nil {
		t.Errorf("a key without the capability: %d %v", code, err)
	}
	if _, code, out := d.doorKey(t, map[string]any{"name": "board", "role": "view", "cdp": true}); code != 400 || out.Error.Field != "cdp" {
		t.Errorf("a view key with the door: %d %+v", code, out)
	}
	view, code, _ := d.doorKey(t, map[string]any{"name": "board", "role": "view"})
	if code != 201 {
		t.Fatalf("a view key: %d", code)
	}
	if _, code, _ := d.socket(door, view); code != 403 {
		t.Errorf("a view key at the door: %d", code)
	}
	if _, code, _ := d.socket("/api/v1/sessions/s_none/cdp", owner); code != 404 {
		t.Errorf("the door of no session: %d", code)
	}

	var app struct {
		Secret string `json:"secret"`
		Key    struct {
			CDP bool `json:"cdp"`
		} `json:"key"`
	}
	if code := d.call("POST", "/api/v1/app-keys", owner, map[string]any{"name": "fanout", "cdp": true}, &app); code != 201 || !app.Key.CDP {
		t.Fatalf("an app key with the door: %d %+v", code, app)
	}
	if code := d.call("POST", "/api/v1/workspaces", app.Secret, map[string]string{"name": "apps"}, nil); code != 201 {
		t.Fatalf("the app's workspace: %d", code)
	}
	var refused errOut
	if code := d.call("POST", "/api/v1/workspaces/apps/keys", app.Secret, map[string]any{"name": "w", "cdp": true}, &refused); code != 400 || refused.Error.Field != "cdp" {
		t.Errorf("an app gave its key the door: %d %+v", code, refused)
	}

	key, code, _ := d.doorKey(t, map[string]any{"name": "playwright", "cdp": true})
	if code != 201 {
		t.Fatalf("a key with the door: %d", code)
	}
	var notWS errOut
	if code := d.call("GET", door, key, nil, &notWS); code != 426 || notWS.Error.Code != "upgrade_required" || d.h.DoorOpen(x.ID) {
		t.Errorf("a plain GET of the door: %d %+v", code, notWS)
	}
	c, code, err := d.socket(door, key)
	if err != nil || code != 101 {
		t.Fatalf("the door: %d %v", code, err)
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 24)
	got := cdpCall(t, c, 1, "", "Target.getTargets", nil)
	if infos, _ := got["result"].(map[string]any)["targetInfos"].([]any); len(infos) != 1 {
		t.Errorf("the door's targets: %v", got)
	}
	if got := cdpCall(t, c, 2, "", "Browser.close", nil); got["error"] == nil {
		t.Errorf("Browser.close through the door: %v", got)
	}

	// The session's turn is the door's.
	if _, code, _ := d.socket(door, key); code != 409 {
		t.Errorf("a second door: %d", code)
	}
	var res struct {
		Text    string `json:"text"`
		IsError bool   `json:"isError"`
	}
	d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_snapshot", plain, map[string]string{}, &res)
	if !res.IsError || !strings.Contains(res.Text, "CDP door is open") {
		t.Errorf("a tool call while the door is open: %+v", res)
	}

	var k struct{ Keys []struct{ ID, Name string } }
	d.call("GET", "/api/v1/state", owner, nil, &k)
	keyID := ""
	for _, kk := range k.Keys {
		if kk.Name == "playwright" {
			keyID = kk.ID
		}
	}
	var patched struct {
		CDP bool `json:"cdp"`
	}
	if code := d.call("PATCH", "/api/v1/keys/"+keyID, owner, map[string]any{"cdp": false}, &patched); code != 200 || patched.CDP {
		t.Fatalf("taking the door away: %d %+v", code, patched)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if code := websocket.CloseStatus(err); code != 4401 {
				t.Errorf("the door closed with %v (%v)", code, err)
			}
			break
		}
	}
	if _, code, _ := d.socket(door, key); code != 403 {
		t.Errorf("the door after the capability was taken: %d", code)
	}

	// The log has the door's opening and closing, and nothing of its calls.
	waitUntil(t, "the door's close in the log", func() bool {
		all, _ := d.pages("/api/v1/sessions/"+x.ID+"/events", owner, 50)
		for _, e := range all.Events {
			if e.Tool == "cdp_door" && strings.HasPrefix(e.Text, "closed: ") {
				return true
			}
		}
		return false
	})
	all, raw := d.pages("/api/v1/sessions/"+x.ID+"/events", owner, 50)
	var lines []string
	for _, e := range all.Events {
		if e.Tool == "cdp_door" {
			lines = append(lines, e.Text+" "+e.Args)
		}
	}
	if len(lines) != 2 || lines[0] != "closed: the key lost the cdp capability calls=2 refused=1" || lines[1] != "opened " {
		t.Errorf("the door's lines: %q", lines)
	}
	if strings.Contains(raw, "Target.getTargets") || strings.Contains(raw, "Browser.close") {
		t.Error("a call of the door is in the log")
	}

	// The owner may open it too, from a client that is no browser.
	oc, code, err := d.socket(door, owner)
	if err != nil || code != 101 {
		t.Fatalf("the owner's door: %d %v", code, err)
	}
	oc.Close(websocket.StatusNormalClosure, "")
	// A page of another origin may not.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	_, res2, err := websocket.Dial(ctx2, strings.Replace(d.url, "http", "ws", 1)+door, &websocket.DialOptions{HTTPHeader: http.Header{
		"Authorization": {"Bearer " + owner}, "Origin": {"https://evil.test"}}})
	if err == nil || res2 == nil || res2.StatusCode != 403 {
		t.Errorf("a door from another origin: %v", err)
	}
}

func TestCDPDoorEndsWithADeadClient(t *testing.T) {
	defer api.SetDoorPing(50*time.Millisecond, 100*time.Millisecond)()
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]string{}, &x); code != 201 {
		t.Fatalf("open: %d", code)
	}
	key, _, _ := d.doorKey(t, map[string]any{"name": "playwright", "cdp": true})
	c, code, err := d.socket("/api/v1/sessions/"+x.ID+"/cdp", key)
	if err != nil || code != 101 {
		t.Fatalf("the door: %d %v", code, err)
	}
	defer c.CloseNow()
	waitUntil(t, "the door to open", func() bool { return d.h.DoorOpen(x.ID) })
	// It never reads, so it answers no ping.
	waitUntil(t, "the door of a dead client to close", func() bool { return !d.h.DoorOpen(x.ID) })
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited 5 s for %s", what)
}
