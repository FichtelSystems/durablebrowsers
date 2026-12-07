package api_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func tabsMessage(t *testing.T, ws *websocket.Conn, ok func([]liveTab) bool) []liveTab {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("no tabs message: %v", err)
		}
		if kind != websocket.MessageText {
			continue
		}
		var m struct{ Tabs []liveTab }
		if json.Unmarshal(data, &m) != nil {
			t.Fatalf("a message that is no tab list: %s", data)
		}
		if ok(m.Tabs) {
			return m.Tabs
		}
	}
}

func TestLiveSocketTellsTheTabs(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	call := func(name string, args map[string]any) {
		t.Helper()
		if code := d.call("POST", "/api/v1/sessions/"+s.ID+"/tools/"+name, owner, args, nil); code != 200 {
			t.Fatalf("%s: %d", name, code)
		}
	}
	call("browser_navigate", map[string]any{"url": "https://one.test/"})

	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=1280&tabs=1", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	first := tabsMessage(t, ws, func([]liveTab) bool { return true })
	if len(first) != 1 || first[0].ID != "t1" || !first[0].Selected || first[0].URL != "https://one.test/" {
		t.Fatalf("the tabs on opening: %+v", first)
	}
	call("browser_tabs", map[string]any{"action": "open", "url": "https://two.test/"})
	two := tabsMessage(t, ws, func(l []liveTab) bool { return len(l) == 2 })
	if two[0].Selected || !two[1].Selected || two[1].ID != "t2" {
		t.Errorf("after opening a tab: %+v", two)
	}
	call("browser_tabs", map[string]any{"action": "select", "tab": "t1"})
	tabsMessage(t, ws, func(l []liveTab) bool { return len(l) == 2 && l[0].Selected })
	call("browser_tabs", map[string]any{"action": "close", "tab": "t2"})
	tabsMessage(t, ws, func(l []liveTab) bool { return len(l) == 1 })
}

func TestLiveSocketWithoutTabsGetsNoText(t *testing.T) {
	d := start(t, t.TempDir(), false)
	s := ownerSession(t, d, "shop")
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=480", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second+500*time.Millisecond)
	defer cancel()
	if kind, data, err := ws.Read(ctx); err == nil {
		t.Errorf("a message nobody asked for: %v %q", kind, data)
	}
}

func TestScreencastStopsWhenTheLastSocketCloses(t *testing.T) {
	d := start(t, t.TempDir(), false)
	s := ownerSession(t, d, "shop")
	open := func(width string) *websocket.Conn {
		t.Helper()
		_, ticket := d.socketTicket(d.login().Value, s.ID)
		ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width="+width, "ticket="+ticket)
		if err != nil {
			t.Fatalf("live: %d %v", code, err)
		}
		picture(t, ws, "the live socket")
		return ws
	}
	d.mu.Lock()
	b := d.browsers[0]
	d.mu.Unlock()
	casting := func() bool {
		for _, tab := range b.Tabs() {
			if b.Casting(tab.ID) {
				return true
			}
		}
		return false
	}
	a, c := open("480"), open("1280")
	for range 100 {
		if casting() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !casting() {
		t.Fatal("no screencast with two viewers")
	}
	a.CloseNow()
	time.Sleep(300 * time.Millisecond)
	if !casting() {
		t.Fatal("the screencast stopped with a viewer left")
	}
	c.CloseNow()
	for range 100 {
		if !casting() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the screencast still runs after the last viewer left")
}

type liveTab struct {
	ID       string
	Title    string
	URL      string
	Selected bool
}
