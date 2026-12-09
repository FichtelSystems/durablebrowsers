package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

// beyond is the daemon's listener beyond loopback (#71) in a test: TLS, on 127.0.0.1 since a test has no other
// address of its own; the handler is what marks a request as one of that listener.
type beyond struct {
	t    *testing.T
	ts   *httptest.Server
	host string // IP:PORT, what the listener is
}

func remoteOf(t *testing.T, d *daemon, names ...string) *beyond {
	t.Helper()
	ts := httptest.NewUnstartedServer(d.srv.RemoteHandler())
	addr := ts.Listener.Addr().String()
	d.srv.Remote = &api.Remote{Addr: addr, Names: names}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &beyond{t: t, ts: ts, host: addr}
}

// do is one request over TLS with its own Host (the listener's when ""), auth (a bearer) and headers.
func (b *beyond) do(method, path, host, auth string, h http.Header, in any) (int, string) {
	b.t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, method, b.ts.URL+path, body)
	if host != "" {
		req.Host = host
	}
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	for k, v := range h {
		req.Header[k] = v
	}
	res, err := b.ts.Client().Do(req)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return res.StatusCode, ""
	}
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(data)
}

// Beyond loopback a key is the one caller, and only the API and MCP answer: the page, its sign-in and every route
// of the owner's stay on the daemon's machine.
func TestRemoteTakesKeysAlone(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	b := remoteOf(t, d)
	owner := d.owner.Token()
	login := d.login().Value

	// health says it runs, and nothing of the page's or the owner's.
	code, body := b.do("GET", "/api/v1/health", "", "", nil, nil)
	if code != 200 || !strings.Contains(body, `"ok":true`) || strings.Contains(body, "localhost") || strings.Contains(body, "origin") {
		t.Errorf("health: %d %s", code, body)
	}
	for _, q := range []string{"?challenge=" + strings.Repeat("a", 32), "?challenge=" + strings.Repeat("a", 32) + "&key=abc", "?key=abc"} {
		if code, body := b.do("GET", "/api/v1/health"+q, "", "", nil, nil); code != 400 || errorCode(body) != "local_only" {
			t.Errorf("health%s: %d %s, want 400 local_only", q, code, body)
		}
	}

	// A key works as on loopback.
	if code, body := b.do("GET", "/api/v1/state", "", key, nil, nil); code != 200 || !strings.Contains(body, `"sessions"`) {
		t.Errorf("state with a key: %d %s", code, body)
	}
	var opened struct{ ID string }
	code, body = b.do("POST", "/api/v1/workspaces/default/sessions", "", key, nil, map[string]any{})
	if code != 201 || json.Unmarshal([]byte(body), &opened) != nil || opened.ID == "" {
		t.Fatalf("a session opened with a key: %d %s", code, body)
	}
	if code, body := b.do("POST", "/api/v1/sessions/"+opened.ID+"/tools/browser_snapshot", "", key, nil, map[string]any{}); code != 200 {
		t.Errorf("a tool with a key: %d %s", code, body)
	}

	// The owner's token and the page's bearer are not taken, not even where a key would be.
	for _, who := range []string{owner, login, "", "dbs_nothing", "a-key-that-is-none"} {
		if code, body := b.do("GET", "/api/v1/state", "", who, nil, nil); code != 401 || !strings.Contains(body, "keys alone") {
			t.Errorf("state as %.8s…: %d %s, want 401", who, code, body)
		}
	}
	// A route of the owner's, and the page's sign-in, are of the daemon's machine.
	for _, r := range []struct{ method, path string }{
		{"GET", "/api/v1/daemon"}, {"POST", "/api/v1/quit"}, {"GET", "/api/v1/owner/logins"}, {"POST", "/api/v1/owner/ticket"},
		{"POST", "/api/v1/owner/challenge"}, {"POST", "/api/v1/owner/login"}, {"POST", "/api/v1/owner/session"},
		{"POST", "/api/v1/owner/socket-ticket"}, {"GET", "/api/v1/connect"}, {"GET", "/api/v1/app-keys"},
	} {
		for _, who := range []string{owner, login, key, ""} {
			if code, body := b.do(r.method, r.path, "", who, nil, map[string]any{}); code != 403 || errorCode(body) != "local_only" {
				t.Errorf("%s %s as %.8s…: %d %s, want 403 local_only", r.method, r.path, who, code, body)
			}
		}
	}
	if code := d.call("GET", "/api/v1/daemon", owner, nil, nil); code != 200 {
		t.Errorf("the owner on loopback: %d", code)
	}

	// No page, no embed page, no worker's script: the API and MCP alone.
	for _, path := range []string{"/", "/index.html", "/assets/index-abc.js", "/embed/s_abc?t=dbv_x_y", "/sw.js"} {
		h := http.Header{}
		if path == "/sw.js" {
			h.Set("Service-Worker", "script")
		}
		if code, body := b.do("GET", path, "", key, h, nil); code != 404 || errorCode(body) != "not_here" {
			t.Errorf("%s: %d %s, want 404 not_here", path, code, body)
		}
	}

	// MCP takes a key there, and nothing else.
	mcpCall := map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}
	mcpHeaders := http.Header{"Accept": {"application/json, text/event-stream"}, "Content-Type": {"application/json"}}
	if code, body := b.do("POST", "/mcp", "", key, mcpHeaders, mcpCall); code != 200 || !strings.Contains(body, "browser_navigate") {
		t.Errorf("MCP with a key: %d %.300s", code, body)
	}
	for _, who := range []string{owner, login} {
		if code, _ := b.do("POST", "/mcp", "", who, mcpHeaders, mcpCall); code != 401 {
			t.Errorf("MCP as the owner: %d, want 401", code)
		}
	}
}

// The listener beyond loopback answers its own names alone: its IP address, or a name of its certificate, on its
// port; never a name of this machine or the page's.
func TestRemoteHostIsItsOwn(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	b := remoteOf(t, d, "pc.example.test")
	_, port, _ := net.SplitHostPort(b.host)
	for _, host := range []string{b.host, "pc.example.test:" + port, "PC.Example.Test:" + port} {
		if code, body := b.do("GET", "/api/v1/state", host, key, nil, nil); code != 200 {
			t.Errorf("Host %s: %d %s", host, code, body)
		}
	}
	page := strings.TrimPrefix(d.page, "http://")
	for _, host := range []string{"localhost:" + port, "127.0.0.2:" + port, "[::1]:" + port, "pc.example.test", "pc.example.test:1",
		"other.example.test:" + port, d.srv.Label + ".localhost:" + port, page, "evil.test"} {
		if code, body := b.do("GET", "/api/v1/state", host, key, nil, nil); code != 403 || errorCode(body) != "forbidden_host" {
			t.Errorf("Host %s: %d %s, want 403 forbidden_host", host, code, body)
		}
	}
	if code, _ := b.do("GET", "/api/v1/health", "pc.example.test:"+port, "", nil, nil); code != 200 {
		t.Errorf("health by the certificate's name: %d", code)
	}

	// On 443 a Host may leave its port out; on another port it may not. (In process: a test cannot listen on 443.)
	d2 := start(t, t.TempDir(), false)
	d2.srv.Remote = &api.Remote{Addr: "192.0.2.7:443", Names: []string{"pc.example.test"}}
	for host, want := range map[string]int{"pc.example.test": 200, "192.0.2.7": 200, "192.0.2.7:443": 200, "[::ffff:192.0.2.7]:443": 200,
		"192.0.2.7:4331": 403, "pc.example.test:4331": 403, "192.0.2.8": 403} {
		rec := httptest.NewRecorder()
		d2.srv.RemoteHandler().ServeHTTP(rec, httptest.NewRequest("GET", "https://"+host+"/api/v1/health", nil))
		if rec.Code != want {
			t.Errorf("Host %s on 443: %d %s, want %d", host, rec.Code, rec.Body, want)
		}
	}
}

// With TLS the guard compares an Origin with the scheme it serves: a client that sends its own address as its
// Origin (some socket libraries do) is taken in https, never in http; no other origin is let in.
func TestRemoteOriginInItsScheme(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	d.srv.AllowOrigins = []string{"http://localhost:5173"}
	b := remoteOf(t, d)
	origin := func(o string) http.Header { return http.Header{"Origin": {o}} }
	if code, body := b.do("GET", "/api/v1/state", "", key, origin("https://"+b.host), nil); code != 200 {
		t.Errorf("Origin https://%s with a key: %d %s", b.host, code, body)
	}
	for _, o := range []string{"http://" + b.host, d.page, "http://localhost:5173", "https://evil.test", "null", "https://" + b.host + ".evil.test"} {
		if code, body := b.do("GET", "/api/v1/state", "", key, origin(o), nil); code != 403 || errorCode(body) != "forbidden_origin" {
			t.Errorf("Origin %s: %d %s, want 403 forbidden_origin", o, code, body)
		}
	}
	// Its own address without a key is no client of its own: no page runs there, so it is refused as a browser.
	if code, body := b.do("GET", "/api/v1/state", "", "", origin("https://"+b.host), nil); code != 403 || errorCode(body) != "forbidden_origin" {
		t.Errorf("Origin https://%s without a key: %d %s, want 403 forbidden_origin", b.host, code, body)
	}
	// On loopback the scheme is http, as before.
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(d.url, "http://"))
	for o, want := range map[string]int{"http://127.0.0.1:" + port: 200, "https://127.0.0.1:" + port: 403} {
		code, _, body := fetch(t, "GET", d.url+"/api/v1/state", "", http.Header{"Origin": {o}, "Authorization": {"Bearer " + key}}, nil)
		if code != want {
			t.Errorf("on loopback, Origin %s: %d %s, want %d", o, code, body, want)
		}
	}
}

// The listener beyond loopback is TLS: a request of it without TLS is refused, whatever it shows.
func TestRemoteIsTLS(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	ts := httptest.NewServer(d.srv.RemoteHandler())
	t.Cleanup(ts.Close)
	d.srv.Remote = &api.Remote{Addr: strings.TrimPrefix(ts.URL, "http://")}
	code, _, body := fetch(t, "GET", ts.URL+"/api/v1/state", "", http.Header{"Authorization": {"Bearer " + key}}, nil)
	if code != 403 || errorCode(body) != "tls_required" {
		t.Errorf("without TLS: %d %s, want 403 tls_required", code, body)
	}
}

// A connection that is not of loopback and came in on no listener beyond loopback is refused: the loopback
// handler takes loopback alone, whatever Host it is sent.
func TestLoopbackHandlerTakesLoopbackAlone(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	d.srv.Remote = &api.Remote{Addr: "192.0.2.7:4331"}
	for _, host := range []string{"192.0.2.7:4331", "127.0.0.1:4330", "localhost:4330", d.srv.Label + ".localhost:4331"} {
		req := httptest.NewRequest("GET", "http://"+host+"/api/v1/state", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("192.0.2.7"), Port: 4331}))
		rec := httptest.NewRecorder()
		d.srv.Handler().ServeHTTP(rec, req)
		if rec.Code != 403 || errorCode(rec.Body.String()) != "forbidden_host" {
			t.Errorf("Host %s on 192.0.2.7: %d %s, want 403 forbidden_host", host, rec.Code, rec.Body)
		}
	}
}

// A socket opens beyond loopback with a key in its header, over TLS; a socket ticket and a view token are the
// owner's page's and are refused there.
func TestRemoteSockets(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	b := remoteOf(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wss := "wss" + strings.TrimPrefix(b.ts.URL, "https")
	conn, _, err := websocket.Dial(ctx, wss+"/api/v1/state/socket", &websocket.DialOptions{
		HTTPClient: b.ts.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + key}}})
	if err != nil {
		t.Fatalf("the state socket with a key: %v", err)
	}
	_, msg, err := conn.Read(ctx)
	conn.Close(websocket.StatusNormalClosure, "")
	if err != nil || !strings.Contains(string(msg), `"sessions"`) {
		t.Errorf("the state socket's first message: %v %.200s", err, msg)
	}
	_, ticket := d.socketTicket(d.owner.Token(), "")
	challenge := "?challenge=" + strings.Repeat("c", 32)
	for _, q := range []string{"?ticket=" + ticket, "?view=dbv_x_y", challenge} {
		path := "/api/v1/state/socket" + q
		if strings.HasPrefix(q, "?view") {
			path = "/api/v1/sessions/s_x/live" + q
		}
		// A key does not open it either: these are the page's.
		_, res, err := websocket.Dial(ctx, wss+path, &websocket.DialOptions{HTTPClient: b.ts.Client(),
			HTTPHeader: http.Header{"Authorization": {"Bearer " + key}}})
		if err == nil || res == nil || res.StatusCode != 403 {
			t.Errorf("%s: %v %v, want 403", path, err, res)
			continue
		}
		if body, _ := io.ReadAll(res.Body); errorCode(string(body)) != "local_only" {
			t.Errorf("%s: %s, want local_only", path, body)
		}
	}
}

// A view link made beyond loopback names no embed address: the embed page is on loopback alone. Its token is
// the same as one made there.
func TestRemoteViewLink(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("remote")
	b := remoteOf(t, d)
	var opened struct{ ID string }
	if code, body := b.do("POST", "/api/v1/workspaces/default/sessions", "", key, nil, map[string]any{}); code != 201 || json.Unmarshal([]byte(body), &opened) != nil {
		t.Fatalf("open: %d %s", code, body)
	}
	code, body := b.do("POST", "/api/v1/sessions/"+opened.ID+"/views", "", key, nil, map[string]any{})
	if code != 201 || !strings.Contains(body, `"token":"dbv_`) || strings.Contains(body, "embed") {
		t.Errorf("a view link beyond loopback: %d %s", code, body)
	}
	var made struct{ Embed string }
	if code := d.call("POST", "/api/v1/sessions/"+opened.ID+"/views", key, map[string]any{}, &made); code != 201 || !strings.HasPrefix(made.Embed, d.page+"/embed/") {
		t.Errorf("on loopback: %d %q", code, made.Embed)
	}
}

// A wildcard name of the owner's certificate covers one label more, as a TLS client takes it.
func TestRemoteWildcardName(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.srv.Remote = &api.Remote{Addr: "192.0.2.7:4331", Names: []string{"*.corp.example", "pc.example.net"}}
	for host, want := range map[string]int{"a.corp.example:4331": 200, "A.Corp.Example.:4331": 200, "corp.example:4331": 403,
		"b.a.corp.example:4331": 403, ".corp.example:4331": 403, "pc.example.net:4331": 200, "x.pc.example.net:4331": 403} {
		rec := httptest.NewRecorder()
		d.srv.RemoteHandler().ServeHTTP(rec, httptest.NewRequest("GET", "https://"+host+"/api/v1/health", nil))
		if rec.Code != want {
			t.Errorf("Host %s: %d, want %d", host, rec.Code, want)
		}
	}
}

// Every route the description marks x-local-only is 403 local_only beyond loopback, to every caller; every other
// route takes no owner there: the owner's token and a login are 401 as no key.
func TestRemoteWalk(t *testing.T) {
	d := start(t, t.TempDir(), false)
	desc := d.description(d.owner.Token())
	w := d.world()
	w.picture = "p_1.jpg"
	b := remoteOf(t, d)
	local := 0
	for pattern, item := range desc.Paths {
		for method, op := range item {
			method = strings.ToUpper(method)
			if _, tool := op["x-tool"].(string); tool && !strings.HasSuffix(pattern, "/browser_snapshot") {
				continue
			}
			path := w.path(pattern)
			if op["x-local-only"] == true {
				local++
				for _, kind := range []string{"none", "owner", "login", "key", "app"} {
					if code, body := b.do(method, path, "", w.callers[kind], nil, w.body(method, pattern)); code != 403 || errorCode(body) != "local_only" {
						t.Errorf("%s %s as %s: %d %.200s, want 403 local_only", method, pattern, kind, code, body)
					}
				}
				continue
			}
			if s, ok := op["security"].([]any); ok && len(s) == 0 {
				continue // public, and answers there: health
			}
			for _, kind := range []string{"none", "owner", "login"} {
				if code, body := b.do(method, path, "", w.callers[kind], nil, w.body(method, pattern)); code != 401 {
					t.Errorf("%s %s as %s: %d %.200s, want 401", method, pattern, kind, code, body)
				}
			}
		}
	}
	callers := func(op map[string]any) []string {
		var out []string
		for _, c := range op["x-callers"].([]any) {
			out = append(out, c.(string))
		}
		return out
	}
	// What is local follows from the access: the owner's routes and the page's sign-in.
	for pattern, item := range desc.Paths {
		for method, op := range item {
			c := callers(op)
			want := slices.Equal(c, []string{"owner"}) || slices.Equal(c, []string{"token"}) || (len(c) == 0 && pattern != "/api/v1/health")
			if got := op["x-local-only"] == true; got != want {
				t.Errorf("%s %s: x-local-only %v, x-callers %v", method, pattern, got, c)
			}
		}
	}
	if local < 30 {
		t.Errorf("%d routes are local only: the walk lost some", local)
	}
}
