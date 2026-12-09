package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type viewOut struct {
	View struct {
		ID, SessionID, KeyID, LoginID string
		CreatedAt, EndsAt             int64
	}
	Token, Embed string
}

// view has auth make a view token of a session.
func (d *daemon) view(auth, session string, in any) viewOut {
	d.t.Helper()
	var out viewOut
	if code := d.call("POST", "/api/v1/sessions/"+session+"/views", auth, in, &out); code != 201 || out.Token == "" {
		d.t.Fatalf("a view token of %s: %d", session, code)
	}
	return out
}

// viewSocket opens the live socket of a session as a page of origin would (none when ""), with query added to
// its address and the headers h.
func (d *daemon) viewSocket(session, query, origin string, h http.Header) (*websocket.Conn, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if h == nil {
		h = http.Header{}
	}
	if origin != "" {
		h.Set("Origin", origin)
	}
	u := strings.Replace(d.url, "http", "ws", 1) + "/api/v1/sessions/" + session + "/live?width=480&" + query
	ws, res, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h})
	code := 0
	if res != nil {
		code = res.StatusCode
	}
	return ws, code, err
}

func picture(t *testing.T, ws *websocket.Conn, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if kind, frame, err := ws.Read(ctx); err != nil || kind != websocket.MessageBinary || !bytes.Equal(frame, cdptest.JPEG) {
		t.Fatalf("%s: no picture: %v %v", what, kind, err)
	}
}

func closedWith(ws *websocket.Conn) websocket.StatusCode {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// get fetches an address, or a path on the page's origin, where the embed page is.
func (d *daemon) get(path string) (int, http.Header, string) {
	d.t.Helper()
	if !strings.HasPrefix(path, "http") {
		path = d.page + path
	}
	res, err := http.Get(path)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, string(data)
}

// A view token shows one session's picture to whoever holds it, on the embed page and on the live socket, and
// does nothing else: no tool, no input, no route, no other session.
func TestViewLink(t *testing.T) {
	d := start(t, t.TempDir(), false)
	clock := host.NewFakeClock(time.Now())
	d.srv.Clock = clock
	d.srv.Embed = []byte(`<!doctype html><title>embed</title>`)
	d.http.Config.ErrorLog = log.New(&d.logs, "http: ", 0)
	key := d.key("board")
	agent := d.agent(key, "worker-1")
	id := sessionOf(t, tool(t, agent, false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	other := sessionOf(t, tool(t, d.agent(key, "worker-2"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	var tokens []string
	keep := func(v viewOut) viewOut {
		tokens = append(tokens, v.Token)
		return v
	}

	// Who may make one, and for how long.
	v := keep(d.view(key, id, map[string]string{"for": "10m"}))
	if v.View.SessionID != id || v.View.KeyID == "" || v.View.EndsAt-v.View.CreatedAt != (10*time.Minute).Milliseconds() ||
		v.Embed != d.page+"/embed/"+id+"?t="+url.QueryEscape(v.Token) || !strings.HasPrefix(v.Token, "dbv_") {
		t.Errorf("the view token: %+v", v.View)
	}
	if byOwner := keep(d.view(d.login().Value, id, nil)); byOwner.View.KeyID != "" || byOwner.View.EndsAt-byOwner.View.CreatedAt != time.Hour.Milliseconds() {
		t.Errorf("the owner's view token: %+v", byOwner.View)
	}
	for _, life := range []string{"30s", "25h", "never", "soon"} {
		if code := d.call("POST", "/api/v1/sessions/"+id+"/views", key, map[string]string{"for": life}, nil); code != 400 {
			t.Errorf("a view token for %s: %d", life, code)
		}
	}
	d.workspace(d.owner.Token(), "shop")
	if code := d.call("POST", "/api/v1/sessions/"+id+"/views", keyOf(t, d, "shop"), nil, nil); code != 404 {
		t.Errorf("a key of another workspace makes a view token: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/views", "", nil, nil); code != 401 {
		t.Errorf("nobody makes a view token: %d", code)
	}

	code, h, page := d.get(v.Embed)
	if code != 200 || page != string(d.srv.Embed) {
		t.Fatalf("the embed page: %d %q", code, page)
	}
	if csp := h.Get("Content-Security-Policy"); !strings.HasSuffix(csp, "frame-ancestors 'none'") || strings.Contains(csp, "*") {
		t.Errorf("the embed page's policy: %s", csp)
	}
	if h.Get("Referrer-Policy") != "no-referrer" || h.Get("Cache-Control") != "no-store" || h.Get("X-Frame-Options") != "" {
		t.Errorf("the embed page's headers: %v", h)
	}
	// The embed page is on the page's origin of this start alone (#108): on the daemon's address it is not.
	if code, _, body := d.get(d.url + strings.TrimPrefix(v.Embed, d.page)); code != http.StatusMisdirectedRequest || strings.Contains(body, "embed</title>") {
		t.Errorf("the embed page on the daemon's address: %d", code)
	}
	for _, path := range []string{"/embed/" + other + "?t=" + url.QueryEscape(v.Token), "/embed/" + id, "/embed/" + id + "?t=dbv_nobody_x"} {
		if code, _, body := d.get(path); code != 401 || strings.Contains(body, v.Token) {
			t.Errorf("the embed page of %s: %d", strings.Split(path, "?")[0], code)
		}
	}

	// The picture arrives; input is refused.
	ws, code, err := d.viewSocket(id, "view="+url.QueryEscape(v.Token), "", nil)
	if err != nil {
		t.Fatalf("the live socket with a view token: %d %v", code, err)
	}
	picture(t, ws, "the live socket with a view token")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = ws.Write(ctx, websocket.MessageText, []byte(`{"type":"click","x":10,"y":10}`))
	if got := closedWith(ws); got != websocket.StatusPolicyViolation {
		t.Errorf("input on a view socket: closed with %v", got)
	}

	if _, code, err := d.viewSocket(other, "view="+url.QueryEscape(v.Token), "", nil); err == nil || code != 401 {
		t.Errorf("the live socket of another session: %d %v", code, err)
	}
	if ws, code, err := d.socket("/api/v1/state/socket?view="+url.QueryEscape(v.Token), ""); err == nil || code != 401 {
		if ws != nil {
			ws.CloseNow()
		}
		t.Errorf("the state socket with a view token: %d %v", code, err)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/browser_snapshot", v.Token, nil, nil); code != 401 {
		t.Errorf("a tool call with a view token: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/tools/browser_snapshot?view="+url.QueryEscape(v.Token), "", nil, nil); code != 401 {
		t.Errorf("a tool call with a view token in the address: %d", code)
	}
	mcpReq, _ := http.NewRequest("POST", d.url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	mcpReq.Header.Set("Authorization", "Bearer "+v.Token)
	mcpReq.Header.Set("Content-Type", "application/json")
	mcpReq.Header.Set("Accept", "application/json, text/event-stream")
	if res, err := http.DefaultClient.Do(mcpReq); err != nil || res.StatusCode != 401 {
		t.Errorf("MCP with a view token: %v %v", res.StatusCode, err)
	} else {
		res.Body.Close()
	}
	values := strings.NewReplacer("{ws}", "default", "{id}", id, "{name}", "browser_snapshot", "{view}", v.View.ID)
	for _, p := range d.srv.Patterns() {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			method, path = "GET", p
		}
		if p == "GET /api/v1/health" || p == "POST /api/v1/owner/challenge" || path == "/" {
			continue // open to anyone, and the page and a nonce hold nothing
		}
		path = values.Replace(path)
		for _, how := range []string{"bearer", "address"} {
			req, _ := http.NewRequest(method, d.url+path, strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			if how == "bearer" {
				req.Header.Set("Authorization", "Bearer "+v.Token)
			} else {
				req.URL.RawQuery = "view=" + url.QueryEscape(v.Token) + "&ticket=" + url.QueryEscape(v.Token)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			data, _ := io.ReadAll(res.Body)
			res.Body.Close()
			if res.StatusCode < 400 {
				t.Errorf("%s with a view token as %s: %d", p, how, res.StatusCode)
			}
			if strings.Contains(string(data), v.Token) {
				t.Errorf("%s answered with the view token", p)
			}
		}
	}

	// An origin the owner allows may open the live socket with a view token, and with nothing else; another
	// origin may not.
	if code := d.call("PATCH", "/api/v1/daemon", key, map[string]any{"embedOrigins": []string{"https://board.test"}}, nil); code != 403 {
		t.Errorf("a key sets the embed origins: %d", code)
	}
	for _, bad := range []string{"*", "https://*.board.test", "https://board.test/x", "https://board.test?x", "javascript:alert(1)", "null", "'self'",
		"https://board.test;script-src *", "https://board.test https://evil.test", "https://user@board.test", "ftp://board.test", "https://board.test:99999"} {
		if code := d.call("PATCH", "/api/v1/daemon", d.owner.Token(), map[string]any{"embedOrigins": []string{bad}}, nil); code != 400 {
			t.Errorf("an embed origin %q: %d", bad, code)
		}
	}
	var info struct{ EmbedOrigins []string }
	if code := d.call("PATCH", "/api/v1/daemon", d.owner.Token(), map[string]any{"embedOrigins": []string{"https://Board.test:443", "http://localhost:3000"}}, &info); code != 200 ||
		strings.Join(info.EmbedOrigins, " ") != "https://board.test http://localhost:3000" {
		t.Errorf("the embed origins: %d %v", code, info.EmbedOrigins)
	}
	if _, h, _ := d.get(v.Embed); !strings.HasSuffix(h.Get("Content-Security-Policy"), "frame-ancestors https://board.test http://localhost:3000") {
		t.Errorf("the embed page's policy with origins: %s", h.Get("Content-Security-Policy"))
	}
	ws, code, err = d.viewSocket(id, "view="+url.QueryEscape(v.Token), "https://board.test", nil)
	if err != nil {
		t.Fatalf("the live socket from an embedding origin: %d %v", code, err)
	}
	picture(t, ws, "the live socket from an embedding origin")
	ws.CloseNow()
	_, ticket := d.socketTicket(d.login().Value, id)
	for _, c := range []struct {
		what, session, query, origin string
		h                            http.Header
		want                         int
	}{
		{"an origin not on the list", id, "view=" + url.QueryEscape(v.Token), "https://evil.test", nil, 403},
		{"an origin like one on the list", id, "view=" + url.QueryEscape(v.Token), "http://board.test", nil, 403},
		{"an embedding origin with a ticket", id, "ticket=" + ticket, "https://board.test", nil, 403},
		{"an embedding origin with a ticket and a view token", id, "ticket=" + ticket + "&view=" + url.QueryEscape(v.Token), "https://board.test", nil, 403},
		{"an embedding origin with the owner's token", id, "view=" + url.QueryEscape(v.Token), "https://board.test", http.Header{"Authorization": {"Bearer " + d.owner.Token()}}, 403},
		{"an embedding origin without a token", id, "", "https://board.test", http.Header{"Authorization": {"Bearer " + d.owner.Token()}}, 403},
		{"an embedding origin with a wrong token", id, "view=dbv_nobody_x", "https://board.test", nil, 401},
		{"an embedding origin on another session", other, "view=" + url.QueryEscape(v.Token), "https://board.test", nil, 401},
	} {
		if ws, code, err := d.viewSocket(c.session, c.query, c.origin, c.h); err == nil || code != c.want {
			if ws != nil {
				ws.CloseNow()
			}
			t.Errorf("%s: %d %v, want %d", c.what, code, err, c.want)
		}
	}
	for _, path := range []string{"/api/v1/state/socket?view=" + url.QueryEscape(v.Token), "/api/v1/sessions/" + id + "/live/x?view=" + url.QueryEscape(v.Token)} {
		req, _ := http.NewRequest("GET", d.url+path, nil)
		req.Header = http.Header{"Origin": {"https://board.test"}, "Connection": {"Upgrade"}, "Upgrade": {"websocket"}}
		if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
			t.Errorf("a socket of %s from an embedding origin: %v %v", path, res.StatusCode, err)
		} else {
			res.Body.Close()
		}
	}
	req, _ := http.NewRequest("GET", d.url+"/api/v1/state", nil)
	req.Header = http.Header{"Origin": {"https://board.test"}, "Authorization": {"Bearer " + d.owner.Token()}}
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Errorf("a call from an embedding origin: %v %v", res.StatusCode, err)
	} else {
		res.Body.Close()
	}

	// Revoked, it ends at once, its open socket too.
	revoked := keep(d.view(key, id, nil))
	ws, _, err = d.viewSocket(id, "view="+url.QueryEscape(revoked.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a token about to be revoked")
	var list struct{ Views []struct{ ID string } }
	if code := d.call("GET", "/api/v1/sessions/"+id+"/views", key, nil, &list); code != 200 || len(list.Views) != 3 {
		t.Errorf("the view tokens: %d %v", code, list.Views)
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+other+"/views/"+revoked.View.ID, key, nil, nil); code != 404 {
		t.Errorf("revoked through another session: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+id+"/views/"+revoked.View.ID, key, nil, nil); code != 204 {
		t.Errorf("revoke: %d", code)
	}
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket of a revoked token closed with %v", got)
	}
	if _, code, err := d.viewSocket(id, "view="+url.QueryEscape(revoked.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a revoked token: %d %v", code, err)
	}
	if code := d.call("GET", "/api/v1/sessions/"+id+"/views", key, nil, &list); code != 200 || len(list.Views) != 2 {
		t.Errorf("the view tokens after a revoke: %d %v", code, list.Views)
	}

	// After its time it is refused, and its open socket ends.
	short := keep(d.view(key, id, map[string]string{"for": "1m"}))
	ws, _, err = d.viewSocket(id, "view="+url.QueryEscape(short.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a token about to end")
	clock.Advance(time.Minute)
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket of a token at its end closed with %v", got)
	}
	if _, code, err := d.viewSocket(id, "view="+url.QueryEscape(short.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a token after its time: %d %v", code, err)
	}
	if code, _, _ := d.get(short.Embed); code != 401 {
		t.Errorf("the embed page of a token after its time: %d", code)
	}

	// A key that is revoked takes the tokens it made with it.
	board2 := keyOf(t, d, "default")
	byKey := keep(d.view(board2, id, nil))
	ws, _, err = d.viewSocket(id, "view="+url.QueryEscape(byKey.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a token of a key about to be revoked")
	if code := d.call("DELETE", "/api/v1/keys/"+keyID(t, board2), d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke the key: %d", code)
	}
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket of a token of a revoked key closed with %v", got)
	}
	if _, code, err := d.viewSocket(id, "view="+url.QueryEscape(byKey.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a token of a revoked key: %d %v", code, err)
	}

	// When the session closes, so does every token of it.
	ws, _, err = d.viewSocket(id, "view="+url.QueryEscape(v.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a session about to close")
	if code := d.call("DELETE", "/api/v1/sessions/"+id, key, nil, nil); code != 204 {
		t.Fatalf("close: %d", code)
	}
	if got := closedWith(ws); got != 4404 {
		t.Errorf("the socket of a session that closed closed with %v", got)
	}
	if _, code, err := d.viewSocket(id, "view="+url.QueryEscape(v.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a token of a closed session: %d %v", code, err)
	}
	if code, _, _ := d.get(v.Embed); code != 401 {
		t.Errorf("the embed page of a closed session: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+id+"/views", key, nil, nil); code != 410 {
		t.Errorf("a view token of a closed session: %d", code)
	}

	// No token, nor its secret, in any line the daemon logged.
	logs := d.logs.String()
	for _, tk := range tokens {
		_, secret, _ := strings.Cut(strings.TrimPrefix(tk, "dbv_"), "_")
		if strings.Contains(logs, tk) || strings.Contains(logs, secret) {
			t.Errorf("a view token is in the log:\n%s", logs)
		}
	}
	if len(tokens) < 5 {
		t.Errorf("only %d tokens were checked", len(tokens))
	}
}

func still(ws *websocket.Conn) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, _, err := ws.Read(ctx)
	return err == nil || websocket.CloseStatus(err) == -1 && ctx.Err() != nil
}

// A view link ends with what made it and with what it shows: the owner's login, an app key, the session's
// workspace, the embedding origin; and it keeps no session awake.
func TestViewLinkEnds(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()

	// The login that made it ends: the link and its socket end.
	l := d.login()
	id := d.openIn(owner, "default", map[string]string{})
	byLogin := d.view(l.Value, id, nil)
	if byLogin.View.LoginID != l.Login.ID || byLogin.View.KeyID != "" {
		t.Errorf("a login's view token: %+v", byLogin.View)
	}
	ws, _, err := d.viewSocket(id, "view="+url.QueryEscape(byLogin.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a login's token")
	if code := d.call("DELETE", "/api/v1/owner/logins/"+l.Login.ID, owner, nil, nil); code != 204 {
		t.Fatalf("end the login: %d", code)
	}
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket of a token of an ended login closed with %v", got)
	}
	if _, code, err := d.viewSocket(id, "view="+url.QueryEscape(byLogin.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a token of an ended login: %d %v", code, err)
	}
	if code, _, _ := d.get(byLogin.Embed); code != 401 {
		t.Errorf("the embed page of a token of an ended login: %d", code)
	}
	// One made with the owner's token names no login.
	byToken := d.view(owner, id, nil)
	if byToken.View.LoginID != "" || byToken.View.KeyID != "" {
		t.Errorf("the owner's token's view token: %+v", byToken.View)
	}

	// An app key that is revoked ends the sockets of the links it made.
	app := d.appKey("softpipe", nil)
	aws := d.workspace(app.Secret, "project")
	aid := d.openIn(app.Secret, aws.ID, map[string]string{})
	byApp := d.view(app.Secret, aid, nil)
	ws, _, err = d.viewSocket(aid, "view="+url.QueryEscape(byApp.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of an app's token")
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, owner, nil, nil); code != 204 {
		t.Fatalf("revoke the app key: %d", code)
	}
	if got := closedWith(ws); got != 4401 {
		t.Errorf("the socket of a token of a revoked app key closed with %v", got)
	}

	shop := d.workspace(owner, "shop")
	sid := d.openIn(owner, shop.ID, map[string]string{})
	inShop := d.view(owner, sid, nil)
	ws, _, err = d.viewSocket(sid, "view="+url.QueryEscape(inShop.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a token in a workspace about to go")
	if code := d.call("DELETE", "/api/v1/workspaces/"+shop.ID, owner, nil, nil); code != 204 {
		t.Fatalf("delete the workspace: %d", code)
	}
	if got := closedWith(ws); got != 4404 {
		t.Errorf("the socket of a token of a deleted workspace closed with %v", got)
	}
	if _, code, err := d.viewSocket(sid, "view="+url.QueryEscape(inShop.Token), "", nil); err == nil || code != 401 {
		t.Errorf("a token of a deleted workspace: %d %v", code, err)
	}

	// An origin taken off the list keeps no socket it opened; the others stay.
	if code := d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"embedOrigins": []string{"https://board.test", "https://other.test"}}, nil); code != 200 {
		t.Fatalf("set the origins: %d", code)
	}
	fromBoard, _, err := d.viewSocket(id, "view="+url.QueryEscape(byToken.Token), "https://board.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, fromBoard, "the socket from the board")
	fromOther, _, err := d.viewSocket(id, "view="+url.QueryEscape(byToken.Token), "https://other.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, fromOther, "the socket from the other origin")
	own, _, err := d.viewSocket(id, "view="+url.QueryEscape(byToken.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, own, "the socket of the embed page")
	if code := d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"embedOrigins": []string{"https://other.test"}}, nil); code != 200 {
		t.Fatalf("take an origin off: %d", code)
	}
	if got := closedWith(fromBoard); got != 4401 {
		t.Errorf("the socket of an origin taken off the list closed with %v", got)
	}
	if !still(fromOther) || !still(own) {
		t.Error("a socket of an origin still allowed was closed")
	}
	fromOther.CloseNow()
	own.CloseNow()

	pid := d.openIn(owner, "default", map[string]string{"profile": "board"})
	asleep := d.view(owner, pid, nil)
	ws, _, err = d.viewSocket(pid, "view="+url.QueryEscape(asleep.Token), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	picture(t, ws, "the socket of a session about to sleep")
	d.clock.Advance(10 * time.Minute)
	if got := closedWith(ws); got != 4409 {
		t.Errorf("the socket of a session that fell asleep under a view link closed with %v", got)
	}
}

func keyOf(t *testing.T, d *daemon, ws string) string {
	t.Helper()
	var out struct{ Secret string }
	if code := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", d.owner.Token(), map[string]string{"name": "another"}, &out); code != 201 {
		t.Fatalf("a key of %s: %d", ws, code)
	}
	return out.Secret
}

// keyID is the id of a key, which its secret shows.
func keyID(t *testing.T, secret string) string {
	t.Helper()
	id, _, ok := strings.Cut(strings.TrimPrefix(secret, "dbk_"), "_")
	if !ok {
		t.Fatal("not a key")
	}
	return "k_" + id
}

// The managing app makes view tokens of its workspaces' sessions, and of no other.
func TestViewLinkOfAnApp(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "project")
	id := d.openIn(app.Secret, ws.ID, map[string]string{})
	v := d.view(app.Secret, id, nil)
	if v.View.KeyID != app.Key.ID {
		t.Errorf("the app's view token: %+v", v.View)
	}
	ws2, code, err := d.viewSocket(id, "view="+url.QueryEscape(v.Token), "", nil)
	if err != nil {
		t.Fatalf("the app's view token: %d %v", code, err)
	}
	picture(t, ws2, "the app's view token")
	ws2.CloseNow()
	owners := d.openIn(d.owner.Token(), "default", map[string]string{})
	if code := d.call("POST", "/api/v1/sessions/"+owners+"/views", app.Secret, nil, nil); code != 404 {
		t.Errorf("an app makes a view token of the owner's session: %d", code)
	}
	var info map[string]json.RawMessage
	if code := d.call("PATCH", "/api/v1/daemon", app.Secret, map[string]any{"embedOrigins": []string{"https://board.test"}}, &info); code != 403 {
		t.Errorf("an app sets the embed origins: %d", code)
	}
}
