package api_test

import (
	"context"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type keySockets struct {
	closed map[string]chan websocket.StatusCode
}

func (d *daemon) openKeySockets(key, session string) keySockets {
	d.t.Helper()
	ks := keySockets{closed: map[string]chan websocket.StatusCode{}}
	watch := func(name string, c *websocket.Conn) {
		done := make(chan websocket.StatusCode, 1)
		ks.closed[name] = done
		d.t.Cleanup(func() { c.CloseNow() })
		go func() {
			for {
				if _, _, err := c.Read(context.Background()); err != nil {
					done <- websocket.CloseStatus(err)
					return
				}
			}
		}()
	}
	state, _, err := d.socket("/api/v1/state/socket", key)
	if err != nil {
		d.t.Fatalf("the state socket: %v", err)
	}
	next(d.t, state)
	watch("state", state)
	live, _, err := d.socket("/api/v1/sessions/"+session+"/live?width=480", key)
	if err != nil {
		d.t.Fatalf("the live socket: %v", err)
	}
	picture(d.t, live, "the live socket")
	watch("live", live)
	v := d.view(key, session, nil)
	view, _, err := d.viewSocket(session, "view="+url.QueryEscape(v.Token), "", nil)
	if err != nil {
		d.t.Fatalf("the view socket: %v", err)
	}
	picture(d.t, view, "the view socket")
	watch("view", view)
	_, recs := d.stream(key, "", "")
	<-recs // the cursor
	done := make(chan websocket.StatusCode, 1)
	ks.closed["events"] = done
	go func() {
		<-drain(recs)
		done <- 0
	}()
	return ks
}

func (ks keySockets) ended(t *testing.T, why string, names ...string) {
	t.Helper()
	for _, name := range names {
		select {
		case got := <-ks.closed[name]:
			if name != "events" && got != 4401 {
				t.Errorf("the %s socket of %s closed with %v", name, why, got)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("the %s socket of %s did not end", name, why)
		}
	}
}

func (ks keySockets) open(t *testing.T, why string, names ...string) {
	t.Helper()
	wait := time.After(300 * time.Millisecond)
	for _, name := range names {
		select {
		case got := <-ks.closed[name]:
			t.Errorf("the %s socket of %s closed with %v", name, why, got)
		case <-wait:
			return
		}
	}
}

var allSockets = []string{"state", "live", "view", "events"}

func TestHoldAndRetimeAreOrdered(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.Clock = d.clock
	owner := d.owner.Token()
	k := d.makeKey(owner, "default", map[string]any{"name": "raced", "expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, 201)
	var once sync.Once
	retimed := make(chan struct{})
	d.srv.SetBeforeArm(func() {
		once.Do(func() {
			// Now the end moves to a minute, and the change re-times the key's sockets; without the order, that would
			// run here and be overwritten.
			if _, err := d.st.SetKeyExpiry(k.Key.ID, d.clock.Now().Add(time.Minute).UnixMilli()); err != nil {
				t.Error(err)
			}
			go func() {
				d.srv.RetimeKey(k.Key.ID)
				close(retimed)
			}()
			time.Sleep(200 * time.Millisecond) // room for a retime that does not wait
		})
	})
	c, _, err := d.socket("/api/v1/state/socket", k.Secret)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	next(t, c)
	select {
	case <-retimed:
	case <-time.After(5 * time.Second):
		t.Fatal("the retime did not end")
	}
	d.clock.Advance(time.Minute)
	if got := closedWith(c); got != 4401 {
		t.Errorf("the socket of a key whose end moved during its hold closed with %v", got)
	}
}

func TestViewKeyKeepsNoSessionAwake(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	view := d.makeKey(owner, "default", map[string]any{"name": "board", "role": "view"}, 201)
	id := d.openIn(owner, "default", map[string]string{"profile": "board"})
	live, _, err := d.socket("/api/v1/sessions/"+id+"/live?width=480", view.Secret)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, live, "the live socket of a view key")
	d.clock.Advance(10 * time.Minute)
	if got := closedWith(live); got != 4409 {
		t.Errorf("the socket of a session that fell asleep under a view key closed with %v", got)
	}
}

// A key that is revoked, reaches its end, or whose rotation's grace is over for the secret a socket opened
// with, loses its open sockets at once: the state socket, the live socket, the events stream and the sockets
// of the view links it made.
func TestKeySocketsEnd(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.SetStreamTiming(time.Hour, time.Hour, 20*time.Millisecond)
	d.srv.Clock = d.clock
	owner := d.owner.Token()
	id := d.openIn(owner, "default", map[string]string{})

	// A revoke.
	k := d.makeKey(owner, "default", map[string]any{"name": "revoked"}, 201)
	ks := d.openKeySockets(k.Secret, id)
	if code := d.call("DELETE", "/api/v1/keys/"+k.Key.ID, owner, nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	ks.ended(t, "a revoked key", allSockets...)

	// An end, moved closer while the sockets are open: they follow it.
	k = d.makeKey(owner, "default", map[string]any{"name": "expiring", "role": "view", "expiresAt": d.clock.Now().Add(time.Hour).UnixMilli()}, 201)
	ks = d.openKeySockets(k.Secret, id)
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": d.clock.Now().Add(time.Minute).UnixMilli()}, nil); code != 200 {
		t.Fatalf("a closer end: %d", code)
	}
	d.clock.Advance(59 * time.Second)
	ks.open(t, "a key before its end", allSockets...)
	d.clock.Advance(time.Second)
	ks.ended(t, "a key at its end", allSockets...)

	// An end taken away: the sockets stay past it.
	k = d.makeKey(owner, "default", map[string]any{"name": "kept", "expiresAt": d.clock.Now().Add(time.Minute).UnixMilli()}, 201)
	ks = d.openKeySockets(k.Secret, id)
	if code := d.call("PATCH", "/api/v1/keys/"+k.Key.ID, owner, map[string]any{"expiresAt": nil}, nil); code != 200 {
		t.Fatalf("no end: %d", code)
	}
	d.clock.Advance(2 * time.Minute)
	ks.open(t, "a key whose end was taken away", allSockets...)

	// A rotation: the old secret's sockets end with its grace.
	k = d.makeKey(owner, "default", map[string]any{"name": "rotating"}, 201)
	old := d.openKeySockets(k.Secret, id)
	var rotated madeKey
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, map[string]any{"grace": "10m"}, &rotated); code != 200 {
		t.Fatalf("rotate: %d", code)
	}
	fresh := d.openKeySockets(rotated.Secret, id)
	d.clock.Advance(9 * time.Minute)
	old.open(t, "the old secret during the grace", allSockets...)
	d.clock.Advance(time.Minute)
	old.ended(t, "the old secret after the grace", "state", "live", "events")
	old.open(t, "a link the key made with the old secret", "view")
	fresh.open(t, "the new secret after the grace", allSockets...)

	// A rotation without a grace ends the sockets of the secret it replaces at once.
	if code := d.call("POST", "/api/v1/keys/"+k.Key.ID+"/rotate", owner, map[string]any{"grace": "0s"}, nil); code != 200 {
		t.Fatalf("rotate: %d", code)
	}
	fresh.ended(t, "a secret rotated without grace", "state", "live", "events")
}
