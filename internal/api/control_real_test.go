package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRealTypingAndControl(t *testing.T) {
	d, site, _ := startReal(t, "agent-1")
	owner := d.owner.Token()
	key := d.secret

	var s sessionRow
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]any{"url": site.URL + "/login"}, &s); code != 201 {
		t.Fatalf("open: %d", code)
	}
	ownerHands(t, d, s.ID)
	session := "/api/v1/sessions/" + s.ID
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket(session+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if kind, frame, err := ws.Read(ctx); err != nil || kind != websocket.MessageBinary || len(frame) < 100 {
		t.Fatalf("no picture of the real page: %v %d %v", kind, len(frame), err)
	}
	// The socket's pictures are read so that the cast keeps going.
	go func() {
		for {
			if _, _, err := ws.Read(ctx); err != nil {
				return
			}
		}
	}()
	send := func(m map[string]any) {
		t.Helper()
		data, _ := json.Marshal(m)
		if err := ws.Write(ctx, websocket.MessageText, data); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func(auth string) string {
		t.Helper()
		var res struct{ Text string }
		d.call("POST", session+"/tools/browser_snapshot", auth, map[string]any{}, &res)
		return res.Text
	}
	waitFor := func(text string) {
		t.Helper()
		var last string
		for range 50 {
			if last = snapshot(owner); strings.Contains(last, text) {
				return
			}
			time.Sleep(200 * time.Millisecond)
		}
		t.Fatalf("the page never showed %q:\n%.600s", text, last)
	}
	waitFor(`heading "Sign in"`)

	// Text typed in the pane arrives in the field: the login takes the user's name and password from what was
	// sent, and says who signed in.
	send(map[string]any{"kind": "move", "x": 0.5, "y": 0.5})
	send(map[string]any{"kind": "click", "x": 0.98, "y": 0.98, "modifiers": []string{"Shift"}})
	send(map[string]any{"kind": "down", "x": 0.9, "y": 0.9})
	send(map[string]any{"kind": "move", "x": 0.95, "y": 0.95, "button": "left"})
	send(map[string]any{"kind": "up", "x": 0.97, "y": 0.97})
	send(map[string]any{"kind": "key", "key": "Tab"})
	send(map[string]any{"kind": "text", "text": "dw"})
	send(map[string]any{"kind": "key", "key": "Tab"})
	send(map[string]any{"kind": "text", "text": "not-a-real-password"})
	send(map[string]any{"kind": "key", "key": "Enter"})
	waitFor(`Signed in as dw`)

	// Control "you": the agent's call waits, the owner's hands work.
	if code := d.call("PATCH", session, owner, map[string]string{"control": "you"}, nil); code != 200 {
		t.Fatalf("take control: %d", code)
	}
	var refused toolOut
	if code := d.call("POST", session+"/tools/browser_snapshot", key, map[string]any{"wait": 0.3}, &refused); code != 200 || !refused.IsError ||
		!strings.Contains(refused.Text, "the owner has control of this session") {
		t.Fatalf("a call with a short wait: %d %+v", code, refused)
	}
	answered := make(chan toolOut, 1)
	began := time.Now()
	go func() {
		var out toolOut
		d.call("POST", session+"/tools/browser_snapshot", key, map[string]any{"wait": 40}, &out)
		answered <- out
	}()
	time.Sleep(1500 * time.Millisecond)
	select {
	case out := <-answered:
		t.Fatalf("the agent's call answered while the owner had control: %.200s", out.Text)
	default:
	}
	send(map[string]any{"kind": "click", "x": 0.98, "y": 0.98}) // the owner still works the page
	time.Sleep(300 * time.Millisecond)
	if code := d.call("PATCH", session, owner, map[string]string{"control": "both"}, nil); code != 200 {
		t.Fatalf("give control back: %d", code)
	}
	select {
	case out := <-answered:
		first, _, _ := strings.Cut(out.Text, "\n")
		if out.IsError || !strings.Contains(first, "for the owner to give control back") || !strings.Contains(out.Text, "Signed in as dw") {
			t.Errorf("the call after control came back: %+v", out)
		}
		if waited := time.Since(began); waited < 1500*time.Millisecond {
			t.Errorf("the call answered after only %v", waited)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the agent's call did not answer after control came back")
	}
}
