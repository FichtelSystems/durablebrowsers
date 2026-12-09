package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestRealOwnerLogsInThroughThePane is the proof of "Open to log in" on a real Chrome, driven as the page
// drives it: the owner opens a session on a profile, watches it on the live socket, signs in on the fixture
// site with clicks and keys sent over that socket, closes the session, and an agent's session on the profile
// is signed in.
func TestRealOwnerLogsInThroughThePane(t *testing.T) {
	d, site, cs := startReal(t, "agent-1")
	owner := d.owner.Token()

	var s sessionRow
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]any{"profile": "shop", "url": site.URL + "/login"}, &s); code != 201 {
		t.Fatalf("open: %d", code)
	}
	ownerHands(t, d, s.ID)
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if kind, frame, err := ws.Read(ctx); err != nil || kind != websocket.MessageBinary || len(frame) < 100 {
		t.Fatalf("no picture of the real page: %v %d %v", kind, len(frame), err)
	}
	send := func(m map[string]any) {
		t.Helper()
		data, _ := json.Marshal(m)
		if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		t.Helper()
		var res struct{ Text string }
		d.call("POST", "/api/v1/sessions/"+s.ID+"/tools/browser_snapshot", owner, map[string]any{}, &res)
		return res.Text
	}
	waitFor := func(text string) {
		t.Helper()
		var last string
		for range 50 {
			if last = snapshot(); strings.Contains(last, text) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("the page never showed %q:\n%.600s", text, last)
	}
	waitFor(`heading "Sign in"`)

	// By hand: a click on the page's empty corner, Tab into the first field, the user's name by keys, the
	// password pasted, Enter.
	send(map[string]any{"kind": "click", "x": 0.98, "y": 0.98})
	send(map[string]any{"kind": "key", "key": "Tab"})
	send(map[string]any{"kind": "key", "key": "d"})
	send(map[string]any{"kind": "key", "key": "w"})
	send(map[string]any{"kind": "key", "key": "Tab"})
	send(map[string]any{"kind": "text", "text": "not-a-real-password"})
	send(map[string]any{"kind": "key", "key": "Enter"})
	waitFor(`Signed in as dw`)

	// Closing the pane's session writes the cookies to the profile.
	if code := d.call("DELETE", "/api/v1/sessions/"+s.ID, owner, nil, nil); code != 204 {
		t.Fatalf("close: %d", code)
	}

	// An agent's session on the profile is signed in.
	tool(t, cs, false, "browser_open", map[string]any{"profile": "shop", "url": site.URL + "/account"})
	if got := tool(t, cs, false, "browser_snapshot", map[string]any{}); !strings.Contains(got, "Signed in as dw") {
		t.Errorf("the agent's session is not signed in:\n%.600s", got)
	}
	// And the profile's page data shows the site, by name.
	p := profileNamed(t, d, "shop")
	if p.HeldBy == nil {
		t.Errorf("the agent's session does not hold the profile")
	}
}
