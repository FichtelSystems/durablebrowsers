package api_test

import (
	"strings"
	"testing"
	"time"
)

type controlRow struct {
	ID      string
	Control string
}

func controlOf(t *testing.T, d *daemon, id string) string {
	t.Helper()
	var st struct{ Sessions []controlRow }
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st); code != 200 {
		t.Fatalf("state: %d", code)
	}
	for _, x := range st.Sessions {
		if x.ID == id {
			return x.Control
		}
	}
	t.Fatalf("no session %s in the state", id)
	return ""
}

type toolOut struct {
	Text    string
	IsError bool
}

func TestControlIsTheOwnersAndShownInTheState(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	path := "/api/v1/sessions/" + s.ID
	if c := controlOf(t, d, s.ID); c != "agent" {
		t.Fatalf("the default control is %q", c)
	}
	if code := d.call("PATCH", path, d.key("agent"), map[string]string{"control": "you"}, nil); code != 403 {
		t.Errorf("a key set control: %d", code)
	}
	for name, body := range map[string]any{
		"an unknown word": map[string]string{"control": "nobody"},
		"a number":        map[string]int{"control": 1},
		"no control":      map[string]string{},
		"another member":  map[string]string{"control": "you", "name": "x"},
	} {
		if code := d.call("PATCH", path, owner, body, nil); code != 400 {
			t.Errorf("%s: %d", name, code)
		}
	}
	for _, mode := range []string{"you", "both", "agent"} {
		var out controlRow
		if code := d.call("PATCH", path, owner, map[string]string{"control": mode}, &out); code != 200 || out.Control != mode {
			t.Fatalf("set %s: %d %+v", mode, code, out)
		}
		if c := controlOf(t, d, s.ID); c != mode {
			t.Errorf("the state after %s: %q", mode, c)
		}
	}
	if code := d.call("PATCH", "/api/v1/sessions/s_nope", owner, map[string]string{"control": "you"}, nil); code != 404 {
		t.Errorf("an unknown session: %d", code)
	}
}

func TestControlYouHoldsAnAgentsToolCall(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	key := d.key("agent")
	s := ownerSession(t, d, "shop")
	tool := "/api/v1/sessions/" + s.ID + "/tools/browser_snapshot"
	if code := d.call("PATCH", "/api/v1/sessions/"+s.ID, owner, map[string]string{"control": "you"}, nil); code != 200 {
		t.Fatalf("take control: %d", code)
	}
	var refused toolOut
	start1 := time.Now()
	if code := d.call("POST", tool, key, map[string]any{"wait": 0.2}, &refused); code != 200 || !refused.IsError ||
		!strings.Contains(refused.Text, "the owner has control of this session") || time.Since(start1) < 200*time.Millisecond {
		t.Fatalf("a call with a short wait: %d %+v after %v", code, refused, time.Since(start1))
	}
	var mine toolOut
	if code := d.call("POST", tool, owner, map[string]any{"wait": 0}, &mine); code != 200 || mine.IsError {
		t.Fatalf("the owner's call while the owner has control: %d %+v", code, mine)
	}

	got := make(chan toolOut, 1)
	go func() {
		var out toolOut
		d.call("POST", tool, key, map[string]any{"wait": 30}, &out)
		got <- out
	}()
	time.Sleep(300 * time.Millisecond)
	select {
	case out := <-got:
		t.Fatalf("the call ran while the owner had control: %+v", out)
	default:
	}
	if code := d.call("PATCH", "/api/v1/sessions/"+s.ID, owner, map[string]string{"control": "both"}, nil); code != 200 {
		t.Fatalf("give control back: %d", code)
	}
	select {
	case out := <-got:
		if out.IsError || !strings.Contains(strings.SplitN(out.Text, "\n", 2)[0], "for the owner to give control back") {
			t.Errorf("the call after control came back: %+v", out)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not run after control came back")
	}
}

func TestControlAgentDropsTheOwnersInput(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	s := ownerSession(t, d, "shop")
	_, ticket := d.socketTicket(d.login().Value, s.ID)
	ws, code, err := d.socket("/api/v1/sessions/"+s.ID+"/live?width=640", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	picture(t, ws, "the live socket")
	if code := d.call("PATCH", "/api/v1/sessions/"+s.ID, owner, map[string]string{"control": "agent"}, nil); code != 200 {
		t.Fatalf("view only: %d", code)
	}
	sendText(t, ws, "dropped-while-view-only")
	if typed(d, "dropped-while-view-only", time.Second) {
		t.Fatal("input reached the page of a view-only pane")
	}
	d.call("PATCH", "/api/v1/sessions/"+s.ID, owner, map[string]string{"control": "both"}, nil)
	sendText(t, ws, "typed-when-both")
	if !typed(d, "typed-when-both", 5*time.Second) {
		t.Fatal("input did not reach the page when control was both")
	}
}
