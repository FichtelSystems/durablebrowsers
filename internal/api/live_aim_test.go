package api_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func textMessage(t *testing.T, ws *websocket.Conn, key string) json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("no %q message: %v", key, err)
		}
		if kind != websocket.MessageText {
			continue
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(data, &m) != nil {
			t.Fatalf("a message that is no object: %s", data)
		}
		if v, ok := m[key]; ok {
			return v
		}
	}
}

type aimMsg struct {
	Tab, Ref, Tool, Client string
	Box                    []float64
	Point                  []float64
}

// A key's click is announced on the owner's socket that asked for aims, with the tool and the client label
// and the box and point as fractions, and never the key; the switch for refs sends the boxes of the last
// snapshot, again after each snapshot, and stops when it is off.
func TestLiveSocketAnnouncesAnAgentsAimAndRefs(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")
	opened := tool(t, cs, false, "browser_open", map[string]any{"url": "https://shop.test/start"})
	s := sessionOf(t, opened)
	ref := refIn(t, opened, `button "Go"`)

	_, ticket := d.socketTicket(d.login().Value, s)
	ws, code, err := d.socket("/api/v1/sessions/"+s+"/live?width=1280&aim=1", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")

	tool(t, cs, false, "browser_click", map[string]any{"ref": ref})
	var a aimMsg
	raw := textMessage(t, ws, "aim")
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if a.Ref != ref || a.Tool != "browser_click" || a.Client != "worker-1" || a.Tab != "t1" {
		t.Errorf("aim %s", raw)
	}
	if len(a.Box) != 4 || len(a.Point) != 2 || a.Box[2] <= 0 || a.Box[3] <= 0 {
		t.Fatalf("aim %s", raw)
	}
	for _, v := range append(a.Box[:len(a.Box):len(a.Box)], a.Point...) {
		if v < 0 || v > 1 {
			t.Errorf("a coordinate that is no fraction: %s", raw)
		}
	}
	if strings.Contains(string(raw), key) {
		t.Error("the key is on the socket")
	}

	// Show refs: off until asked; on, the boxes of the last snapshot.
	send := func(msg string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := ws.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatal(err)
		}
	}
	type refsMsg struct {
		Tab   string
		Boxes []struct {
			Ref string
			Box []float64
		}
	}
	send(`{"refs":true}`)
	var r refsMsg
	if err := json.Unmarshal(textMessage(t, ws, "refs"), &r); err != nil {
		t.Fatal(err)
	}
	if r.Tab != "t1" || len(r.Boxes) < 3 {
		t.Errorf("refs on: %+v", r)
	}
	for _, b := range r.Boxes {
		if b.Ref == "" || len(b.Box) != 4 {
			t.Errorf("a box %+v", b)
		}
	}
	tool(t, cs, false, "browser_snapshot", map[string]any{})
	if err := json.Unmarshal(textMessage(t, ws, "refs"), &r); err != nil || len(r.Boxes) < 3 {
		t.Errorf("refs after a snapshot: %+v %v", r, err)
	}
}

func TestLiveSocketWithoutAimGetsNone(t *testing.T) {
	d := start(t, t.TempDir(), false)
	cs := d.agent(d.key("claude"), "worker-1")
	opened := tool(t, cs, false, "browser_open", map[string]any{"url": "https://shop.test/start"})
	s := sessionOf(t, opened)
	_, ticket := d.socketTicket(d.login().Value, s)
	ws, code, err := d.socket("/api/v1/sessions/"+s+"/live?width=480", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, opened, `button "Go"`)})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageText {
			t.Fatalf("a message nobody asked for: %s", data)
		}
	}
}
