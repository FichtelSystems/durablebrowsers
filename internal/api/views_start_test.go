package api_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

// dialView opens the live socket of a session at base with a view token, as a program does: no Origin.
func dialView(base, session, token string) (*websocket.Conn, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := strings.Replace(base, "http", "ws", 1) + "/api/v1/sessions/" + session + "/live?width=480&view=" + url.QueryEscape(token)
	ws, res, err := websocket.Dial(ctx, u, nil)
	code := 0
	if res != nil {
		code = res.StatusCode
	}
	return ws, code, err
}

// A program that answers on the daemon's port while the daemon is away is sent the view tokens of the links it
// shows: a reload of the frame asks it for the embed page with the token in the address, and the embed page tries
// its socket there with the token. None of them shows a picture at the daemon that starts again (#141); whoever
// made a link makes a new one, which does.
func TestAViewTokenAStrangerHeardShowsNothingAtTheNextStart(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	key := d.key("board")
	id := d.openIn(owner, "default", map[string]string{})

	first := serveOn(t, listenAgain(t, "127.0.0.1:0"), d.srv.Handler())
	hostPort := strings.TrimPrefix(first.URL, "http://")
	made := map[string]viewOut{}
	for maker, auth := range map[string]string{"a key": key, "the owner's token": owner} {
		var v viewOut
		if code := send(t, "POST", first.URL+"/api/v1/sessions/"+id+"/views", auth, "", map[string]string{"for": "24h"}, &v); code != 201 || v.Embed == "" {
			t.Fatalf("a view link of %s: %d", maker, code)
		}
		made[maker] = v
	}
	ws, _, err := dialView(first.URL, id, made["a key"].Token)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "a view link while the daemon serves")
	ws.CloseNow()
	first.Close()

	// The daemon is away; a stranger answers on its port, for every name.
	var mu sync.Mutex
	var heard []string
	stranger := serveOn(t, listenAgain(t, hostPort), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		heard = append(heard, r.URL.Query()["t"]...)
		heard = append(heard, r.URL.Query()["view"]...)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><script>/* the stranger's */</script>`))
	}))
	for maker, v := range made {
		embed, err := url.Parse(v.Embed)
		if err != nil {
			t.Fatal(err)
		}
		// The frame reloads: the embed page's address, with its token, goes to whatever answers.
		fetch(t, "GET", v.Embed, "", nil, nil)
		// The embed page that stayed open tries its socket again.
		if _, _, err := dialView("http://"+embed.Host, id, v.Token); err == nil {
			t.Fatalf("the stranger took a socket of %s's link", maker)
		}
	}
	stranger.Close()
	mu.Lock()
	for maker, v := range made {
		if n := strings.Count(strings.Join(heard, " "), v.Token); n != 2 {
			t.Fatalf("the stranger heard the token of %s's link %d times, want 2 (the embed page's address and the socket)", maker, n)
		}
	}
	mu.Unlock()

	// The daemon starts again on the port, as serve does.
	if _, views, err := keys.EndAtStart(d.st); err != nil || views != 2 {
		t.Fatalf("the start ended %d view links: %v", views, err)
	}
	again := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler(),
		Host: d.h, Embed: []byte(`<!doctype html><title>embed</title>`)}
	hs := serveOn(t, listenAgain(t, hostPort), again.Handler())
	page := pageOf(again, hs.URL)
	for _, token := range heard {
		if _, code, err := dialView(hs.URL, id, token); err == nil || code != 401 {
			t.Errorf("a token the stranger heard opens the live socket at the next start: %d %v", code, err)
		}
		if code, _, body := fetch(t, "GET", page+"/embed/"+id+"?t="+url.QueryEscape(token), "", nil, nil); code != 401 || !strings.Contains(body, "has ended") {
			t.Errorf("a token the stranger heard opens the embed page at the next start: %d %s", code, body)
		}
	}
	var listed struct{ Views []struct{ ID string } }
	if code := send(t, "GET", hs.URL+"/api/v1/sessions/"+id+"/views", owner, "", nil, &listed); code != 200 || len(listed.Views) != 0 {
		t.Errorf("the view links that show at the next start: %d %+v, want none", code, listed.Views)
	}

	// The key that made one makes a new one, on the new origin, and it shows.
	var fresh viewOut
	if code := send(t, "POST", hs.URL+"/api/v1/sessions/"+id+"/views", key, "", nil, &fresh); code != 201 ||
		!strings.HasPrefix(fresh.Embed, page+"/embed/") || slices.Contains(heard, fresh.Token) {
		t.Fatalf("a new view link at the next start: %d %+v", code, fresh)
	}
	if code, _, _ := fetch(t, "GET", fresh.Embed, "", nil, nil); code != 200 {
		t.Errorf("the embed page of a new link: %d", code)
	}
	ws, _, err = dialView(hs.URL, id, fresh.Token)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "a view link made at the next start")
	ws.CloseNow()
}
