package api_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome/cfttest"
	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/connect/connecttest"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type daemon struct {
	t   *testing.T
	url string
	// page is the page's origin of this start (#108): http://<label>.localhost:<port>.
	page   string
	dir    string
	st     *store.Store
	h      *host.Host
	owner  *keys.Owner
	secret string // a key, for the daemons that make one
	srv    *api.Server
	http   *httptest.Server
	// connect is the machine Connect sets Claude Code up on.
	connect *connecttest.Fake

	quit chan struct{} // closed when the daemon was asked to stop
	// clock is the host's time; a test turns it.
	clock *host.FakeClock
	// fromChrome are the requests a browser sent to the daemon, with the answer's status; guarded by mu.
	fromChrome []string

	mu       sync.Mutex
	browsers []*cdptest.Browser
	dirs     []string
	// logs is everything the host and the server logged.
	logs lockedBuffer
}

type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

// Hijack lets a socket through the recorder.
func (s *status) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	s.code = http.StatusSwitchingProtocols
	return http.NewResponseController(s.ResponseWriter).Hijack()
}

func (d *daemon) takeBrowserRequests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	got := d.fromChrome
	d.fromChrome = nil
	return got
}

func (d *daemon) browserRequests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.fromChrome...)
}

type realBrowser struct{ *chrome.Process }

func (b realBrowser) CDP() *cdp.Conn { return b.Conn }

var tuneHost func(*host.Config)

var tuneServer func(*api.Server)

func start(t *testing.T, dir string, real bool) *daemon {
	t.Helper()
	d := &daemon{t: t, dir: dir}
	var err error
	if d.st, err = store.Open(filepath.Join(dir, "durablebrowsers.db")); err != nil {
		t.Fatal(err)
	}
	if d.owner, err = keys.LoadOwner(dir); err != nil {
		t.Fatal(err)
	}
	if all, _ := d.st.Workspaces(); len(all) == 0 {
		if _, err := d.st.CreateWorkspace("default", ""); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(&d.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	srv := &api.Server{Store: d.st, Owner: d.owner, Version: "test", Page: http.NotFoundHandler(), Log: log}
	d.srv = srv
	srv.DataDir = dir
	d.connect = connecttest.New(filepath.Join(dir, "home"))
	d.connect.Distros = []*connecttest.Distro{{Name: "Ubuntu", Running: true, Claude: "/home/me/.local/bin/claude", Interop: true, Networking: "nat"}}
	srv.Connect = connect.New(connect.Config{System: d.connect, Windows: true, Exe: `C:\db\durablebrowsers.exe`, DataDir: dir, DefaultDataDir: dir})
	d.quit = make(chan struct{})
	srv.Quit = func() { close(d.quit) }
	d.clock = host.NewFakeClock(time.Now())
	cfg := host.Config{Log: log, Store: d.st, DataDir: dir, OnChange: srv.Changed, MaxLive: 4, Clock: d.clock,
		BuildIndex: cfttest.New(t, "131.0.6778.85", "130.0.6723.116").Index()}
	if real {
		cfg.Launch = func(profileDir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: profileDir, Args: []string{"--host-resolver-rules=MAP rebind.test 127.0.0.1"}})
			if err != nil {
				return nil, err
			}
			return realBrowser{p}, nil
		}
	} else {
		cfg.Launch = func(profileDir string) (host.Browser, error) {
			b := cdptest.New()
			d.mu.Lock()
			d.browsers = append(d.browsers, b)
			d.dirs = append(d.dirs, profileDir)
			d.mu.Unlock()
			return b, nil
		}
	}
	if tuneHost != nil {
		tuneHost(&cfg)
	}
	if d.h, err = host.New(cfg); err != nil {
		t.Fatal(err)
	}
	reg := tools.New(d.h, d.st)
	reg.OnChange = srv.Changed
	sealer, err := secrets.NewSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	reg.Secrets = secrets.New(d.st, sealer)
	srv.Secrets = reg.Secrets
	srv.Host, srv.Tools, srv.MCP = d.h, reg, mcpserver.New(reg, d.st, "test")
	if tuneServer != nil {
		tuneServer(srv)
	}
	handler := srv.Handler()
	d.http = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.UserAgent(), "Go-http-client") {
			handler.ServeHTTP(w, r) // the tests' own clients
			return
		}
		rec := &status{ResponseWriter: w, code: http.StatusOK}
		handler.ServeHTTP(rec, r)
		d.mu.Lock()
		d.fromChrome = append(d.fromChrome, fmt.Sprintf("%s %s %q -> %d", r.Method, r.URL.Path, r.Header.Get("Origin"), rec.code))
		d.mu.Unlock()
	}))
	d.url = d.http.URL
	d.page = pageOf(srv, d.url)
	reg.Self = []string{strings.TrimPrefix(d.url, "http://")}
	t.Cleanup(d.stop)
	return d
}

func (d *daemon) stop() {
	if d.http == nil {
		return
	}
	d.h.Shutdown()
	d.http.Close()
	d.st.Close()
	d.http = nil
}

// call is one request to the daemon. auth is a bearer token, or "cookie=…".
func (d *daemon) call(method, path, auth string, in any, out any) int {
	d.t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, d.url+path, body)
	if c, ok := strings.CutPrefix(auth, "cookie="); ok {
		req.Header.Set("Cookie", c)
	} else if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			d.t.Fatalf("%s %s: %v in %s", method, path, err, data)
		}
	}
	return res.StatusCode
}

func (d *daemon) key(name string) string {
	d.t.Helper()
	return d.keyWith(name, nil)
}

func (d *daemon) keyWith(name string, set any) string {
	d.t.Helper()
	var out struct {
		Secret string `json:"secret"`
	}
	in := map[string]any{"name": name}
	if set != nil {
		in["tools"] = set
	}
	if code := d.call("POST", "/api/v1/workspaces/default/keys", d.owner.Token(), in, &out); code != 201 {
		d.t.Fatalf("create key: %d", code)
	}
	return out.Secret
}

type bearer struct {
	key, client string
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	if b.client != "" {
		r.Header.Set(mcpserver.ClientHeader, b.client)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func (d *daemon) agent(key, client string) *mcp.ClientSession {
	d.t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:             d.url + "/mcp",
		HTTPClient:           &http.Client{Transport: bearer{key, client}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		d.t.Fatalf("mcp connect: %v", err)
	}
	d.t.Cleanup(func() { cs.Close() })
	return cs
}

func tool(t *testing.T, cs *mcp.ClientSession, wantErr bool, name string, args map[string]any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if res.IsError != wantErr {
		t.Fatalf("%s: isError = %v, want %v: %s", name, res.IsError, wantErr, text)
	}
	return text
}

func sessionOf(t *testing.T, answer string) string {
	t.Helper()
	id, _, _ := strings.Cut(answer, " ")
	if !strings.HasPrefix(id, "s_") {
		t.Fatalf("the answer does not start with a session: %q", answer)
	}
	return id
}

type state struct {
	Workspaces []struct{ ID, Name string }
	Sessions   []struct {
		ID, State, Reason, Profile, Kind, Client, URL, Title, LastAction string
	}
	Keys []struct{ ID, Name string }
}

func (d *daemon) state(auth string) state {
	d.t.Helper()
	var s state
	if code := d.call("GET", "/api/v1/state", auth, nil, &s); code != 200 {
		d.t.Fatalf("state: %d", code)
	}
	return s
}

func TestGuard(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("agent")

	get := func(path string, set func(*http.Request)) int {
		req, _ := http.NewRequest("GET", d.url+path, nil)
		set(req)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := get("/api/v1/health", func(r *http.Request) { r.Host = "evil.example" }); code != 403 {
		t.Errorf("a foreign Host: %d", code)
	}
	if code := get("/api/v1/health", func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); code != 403 {
		t.Errorf("a foreign Origin: %d", code)
	}
	if code := get("/api/v1/health", func(r *http.Request) {}); code != 200 {
		t.Errorf("health: %d", code)
	}
	// An allowed origin may call, but a socket comes from the daemon's own page alone: a session's browser stops
	// no socket.
	d.srv.AllowOrigins = []string{"http://localhost:5173"}
	if code := get("/api/v1/health", func(r *http.Request) { r.Header.Set("Origin", "http://localhost:5173") }); code != 200 {
		t.Errorf("an allowed Origin: %d", code)
	}
	for _, h := range []http.Header{
		{"Origin": {"http://localhost:5173"}, "Connection": {"keep-alive, Upgrade"}, "Upgrade": {"websocket"}},
		{"Origin": {"http://localhost:5173"}, "Connection": {"Upgrade"}},
		{"Origin": {"http://evil.example"}, "Upgrade": {"websocket"}},
	} {
		if code := get("/api/v1/state/socket", func(r *http.Request) { maps.Copy(r.Header, h) }); code != 403 {
			t.Errorf("a socket from %v: %d", h, code)
		}
	}
	d.srv.AllowOrigins = nil
	// A report a browser sends on its own reaches no route, with a key or without, from an origin or from none;
	// its preflight comes with an origin, which the guard refuses.
	for _, ct := range []string{"application/reports+json", "application/csp-report", "application/reports+json; charset=utf-8"} {
		req, _ := http.NewRequest("POST", d.url+"/api/v1/workspaces", strings.NewReader(`[{"type":"csp-violation"}]`))
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Authorization", "Bearer "+d.owner.Token())
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("a report as %s: %d", ct, res.StatusCode)
		}
	}
	if code := get("/api/v1/state", func(r *http.Request) {
		r.Method = "OPTIONS"
		r.Header.Set("Origin", "http://127.0.0.1:1")
		r.Header.Set("Access-Control-Request-Method", "POST")
	}); code != 403 {
		t.Errorf("a report's preflight: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", "", nil, nil); code != 401 {
		t.Errorf("state without a key: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", "dbk_nope_nope", nil, nil); code != 401 {
		t.Errorf("state with a wrong key: %d", code)
	}
	if code := d.call("POST", "/api/v1/workspaces", key, map[string]string{"name": "x"}, nil); code != 403 {
		t.Errorf("a key making a workspace: %d", code)
	}
	if s := d.state(key); len(s.Keys) != 0 {
		t.Errorf("a key sees keys: %v", s.Keys)
	}

	var ws struct{ ID string }
	d.call("POST", "/api/v1/workspaces", d.owner.Token(), map[string]string{"name": "other"}, &ws)
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/other/sessions", d.owner.Token(), map[string]string{}, &x); code != 201 {
		t.Fatalf("open: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_snapshot", key, map[string]string{}, nil); code != 404 {
		t.Errorf("a key on another workspace's session: %d", code)
	}
	if code := d.call("POST", "/api/v1/workspaces/other/sessions", key, map[string]string{}, nil); code != 404 {
		t.Errorf("a key opening in another workspace: %d", code)
	}
}

func (d *daemon) socket(path, auth string) (*websocket.Conn, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	u := strings.Replace(d.url, "http", "ws", 1) + path
	opts := &websocket.DialOptions{}
	if tk, ok := strings.CutPrefix(auth, "ticket="); ok {
		if strings.Contains(u, "?") {
			u += "&ticket=" + tk
		} else {
			u += "?ticket=" + tk
		}
	} else if auth != "" {
		opts.HTTPHeader = http.Header{"Authorization": {"Bearer " + auth}}
	}
	ws, res, err := websocket.Dial(ctx, u, opts)
	code := 0
	if res != nil {
		code = res.StatusCode
	}
	return ws, code, err
}

func TestOwnerSignsIn(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var tk struct{ Ticket string }
	if code := d.call("POST", "/api/v1/owner/ticket", d.owner.Token(), nil, &tk); code != 200 || tk.Ticket == "" {
		t.Fatalf("ticket: %d", code)
	}
	login := func(body map[string]string) (int, loginOut) {
		data, _ := json.Marshal(body)
		res, err := http.Post(d.url+"/api/v1/owner/login", "application/json", bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if c := res.Header.Values("Set-Cookie"); len(c) != 0 {
			t.Errorf("the login sets a cookie: %d of them", len(c))
		}
		var out loginOut
		_ = json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
	p := newPage(t, d.page)
	if code, _ := login(map[string]string{"ticket": tk.Ticket, "madeBy": "cookie", "publicKey": p.publicKey()}); code != 400 {
		t.Errorf("a login made by neither the page nor the window: %d", code)
	}
	code, l := login(map[string]string{"ticket": tk.Ticket, "publicKey": p.publicKey()})
	if code != 201 || l.Value != "" || l.Login.ID == "" || l.Login.MadeBy != "page" || l.Login.EndsAt <= l.Login.CreatedAt {
		t.Fatalf("login: %d %+v", code, l)
	}
	p.login = l.Login.ID
	var b string
	if b, code = p.bearer(); code != 200 || strings.Contains(b, d.owner.Token()) {
		t.Fatalf("bearer: %d", code)
	}
	l.Value = b
	if code := d.call("GET", "/api/v1/state", l.Value, nil, nil); code != 200 {
		t.Errorf("state with the login: %d", code)
	}
	if code, _ := login(map[string]string{"ticket": tk.Ticket, "publicKey": p.publicKey()}); code != 401 {
		t.Errorf("a ticket used twice: %d", code)
	}

	// The cookie of the base is nothing now, not even its right value.
	mac := hmac.New(sha256.New, []byte(d.owner.Token()))
	mac.Write([]byte("durablebrowsers owner cookie"))
	old := "db_owner=" + hex.EncodeToString(mac.Sum(nil))
	if code := d.call("GET", "/api/v1/state", "cookie="+old, nil, nil); code != 401 {
		t.Errorf("state with the old cookie: %d", code)
	}
	if _, code, err := d.socket("/api/v1/state/socket", ""); err == nil || code != 401 {
		t.Errorf("a state socket with nothing but a cookie jar: %d %v", code, err)
	}

	// The owner sees the logins, knows which is its own, and ends one.
	other := d.login()
	var raw struct {
		Logins []struct {
			ID      string
			Current bool
		}
	}
	if code := d.call("GET", "/api/v1/owner/logins", l.Value, nil, &raw); code != 200 || len(raw.Logins) != 2 {
		t.Fatalf("logins: %d %+v", code, raw)
	}
	for _, x := range raw.Logins {
		if x.Current != (x.ID == l.Login.ID) {
			t.Errorf("which login is the caller's: %+v", raw.Logins)
		}
	}
	key := d.key("agent")
	if code := d.call("GET", "/api/v1/owner/logins", key, nil, nil); code != 403 {
		t.Errorf("a key reading the logins: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/owner/logins/"+other.Login.ID, l.Value, nil, nil); code != 204 {
		t.Fatalf("end a login: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", other.Value, nil, nil); code != 401 {
		t.Errorf("a revoked login: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/owner/logins/"+other.Login.ID, l.Value, nil, nil); code != 404 {
		t.Errorf("a login ended twice: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", l.Value, nil, nil); code != 200 {
		t.Errorf("the login that was not ended: %d", code)
	}

	// Stopping the daemon is the owner's alone.
	if code := d.call("POST", "/api/v1/quit", d.key("agent"), nil, nil); code != 403 {
		t.Errorf("a key stopping the daemon: %d", code)
	}
	if code := d.call("POST", "/api/v1/quit", d.owner.Token(), nil, nil); code != 204 {
		t.Errorf("the owner stopping the daemon: %d", code)
	}
	select {
	case <-d.quit:
	case <-time.After(5 * time.Second):
		t.Error("the daemon was not told to stop")
	}
}

// A login cannot make itself a new one, nor end every login: only the token that the command line shows may.
func TestOnlyTheTokenMakesLogins(t *testing.T) {
	d := start(t, t.TempDir(), false)
	l := d.login()
	other := d.login()

	if code := d.call("POST", "/api/v1/owner/ticket", l.Value, nil, nil); code != 403 {
		t.Errorf("a login asking for a login ticket: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/owner/logins", l.Value, nil, nil); code != 403 {
		t.Errorf("a login ending every login: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/owner/logins", d.key("claude"), nil, nil); code != 403 {
		t.Errorf("a key ending every login: %d", code)
	}

	_, tk := d.socketTicket(l.Value, "")
	ws, _, err := d.socket("/api/v1/state/socket", "ticket="+tk)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, _, err := ws.Read(ctx); err != nil {
		t.Fatal(err)
	}
	var out struct{ Ended int }
	if code := d.call("DELETE", "/api/v1/owner/logins", d.owner.Token(), nil, &out); code != 200 || out.Ended != 2 {
		t.Fatalf("end every login: %d %+v", code, out)
	}
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != 4401 {
				t.Errorf("the socket after every login ended: %v", err)
			}
			break
		}
	}
	for _, v := range []string{l.Value, other.Value} {
		if code := d.call("GET", "/api/v1/state", v, nil, nil); code != 401 {
			t.Errorf("a login after every login ended: %d", code)
		}
	}
}

func TestSecretsAreNotCached(t *testing.T) {
	d := start(t, t.TempDir(), false)
	l := d.login()
	var tk struct{ Ticket string }
	post := func(path, auth, body string) *http.Response {
		req, _ := http.NewRequest("POST", d.url+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	res := post("/api/v1/owner/ticket", d.owner.Token(), "")
	_ = json.NewDecoder(res.Body).Decode(&tk)
	res.Body.Close()
	for _, r := range []*http.Response{
		res,
		post("/api/v1/owner/login", "", `{"ticket": "`+tk.Ticket+`", "publicKey": "`+newPage(t, d.url).publicKey()+`"}`),
		post("/api/v1/owner/socket-ticket", l.Value, `{"socket": "state"}`),
	} {
		r.Body.Close()
		if r.StatusCode >= 300 || r.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d, Cache-Control %q", r.Request.URL.Path, r.StatusCode, r.Header.Get("Cache-Control"))
		}
	}
}

func TestTheOpenPageGoesWithItsTicket(t *testing.T) {
	dir := t.TempDir()
	d := start(t, dir, false)
	page := filepath.Join(dir, api.OpenPage)
	ticket := func() string {
		var tk struct{ Ticket string }
		d.call("POST", "/api/v1/owner/ticket", d.owner.Token(), nil, &tk)
		return tk.Ticket
	}
	write := func(tk string) {
		if err := os.WriteFile(page, []byte(`<script>location.replace("http://127.0.0.1:1/#ticket=`+tk+`")</script>`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mine, other := ticket(), ticket()
	write(other)
	if code := d.call("POST", "/api/v1/owner/login", "", map[string]string{"ticket": mine, "publicKey": newPage(t, d.url).publicKey()}, nil); code != 201 {
		t.Fatalf("login: %d", code)
	}
	if _, err := os.Stat(page); err != nil {
		t.Errorf("another run's page was removed: %v", err)
	}
	if code := d.call("POST", "/api/v1/owner/login", "", map[string]string{"ticket": other, "publicKey": newPage(t, d.url).publicKey()}, nil); code != 201 {
		t.Fatalf("login: %d", code)
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Errorf("the page of a used ticket stays: %v", err)
	}
}

// A store that fails is not a caller that was refused: the page would drop its login on a 401.
func TestAStoreThatFailsIsNotUnauthorized(t *testing.T) {
	d := start(t, t.TempDir(), false)
	l := d.login()
	key := d.key("claude")
	d.st.Close()
	for _, auth := range []string{l.Value, key} {
		var out struct{ Error struct{ Message string } }
		if code := d.call("GET", "/api/v1/state", auth, nil, &out); code != 500 || strings.Contains(out.Error.Message, auth) {
			t.Errorf("a caller checked on a closed store: %d %q", code, out.Error.Message)
		}
	}
}

func (d *daemon) socketTicket(auth, session string) (int, string) {
	d.t.Helper()
	in := map[string]string{"socket": "state"}
	if session != "" {
		in = map[string]string{"socket": "live", "session": session}
	}
	var tk struct{ Ticket string }
	code := d.call("POST", "/api/v1/owner/socket-ticket", auth, in, &tk)
	return code, tk.Ticket
}

func TestLoginEndsItsSockets(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	id := sessionOf(t, tool(t, d.agent(key, "worker-1"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	l := d.login()
	keep := d.login() // another login, whose socket stays

	if code, _ := d.socketTicket(key, ""); code != 403 {
		t.Errorf("a key asking for a socket ticket: %d", code)
	}
	if code, _ := d.socketTicket("", ""); code != 401 {
		t.Errorf("nobody asking for a socket ticket: %d", code)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	code, tk := d.socketTicket(l.Value, "")
	if code != 200 || tk == "" {
		t.Fatalf("socket ticket: %d", code)
	}
	state, _, err := d.socket("/api/v1/state/socket", "ticket="+tk)
	if err != nil {
		t.Fatalf("the state socket with a ticket: %v", err)
	}
	defer state.CloseNow()
	if _, msg, err := state.Read(ctx); err != nil || !strings.Contains(string(msg), `"type":"state"`) {
		t.Fatalf("the first state: %v %s", err, msg)
	}
	if _, code, err := d.socket("/api/v1/state/socket", "ticket="+tk); err == nil || code != 401 {
		t.Errorf("a socket ticket used twice: %d %v", code, err)
	}
	if code := d.call("POST", "/api/v1/owner/login", "", map[string]string{"ticket": tk, "publicKey": newPage(t, d.url).publicKey()}, nil); code != 401 {
		t.Errorf("a socket ticket traded for a login: %d", code)
	}

	_, tk = d.socketTicket(l.Value, "")
	if _, code, err := d.socket("/api/v1/sessions/"+id+"/live", "ticket="+tk); err == nil || code != 401 {
		t.Errorf("a state ticket on the live socket: %d %v", code, err)
	}
	_, tk = d.socketTicket(l.Value, id)
	if _, code, err := d.socket("/api/v1/state/socket", "ticket="+tk); err == nil || code != 401 {
		t.Errorf("a live ticket on the state socket: %d %v", code, err)
	}
	_, tk = d.socketTicket(l.Value, "s_other")
	if _, code, err := d.socket("/api/v1/sessions/"+id+"/live", "ticket="+tk); err == nil || code != 401 {
		t.Errorf("a live ticket of another session: %d %v", code, err)
	}
	if code := d.call("POST", "/api/v1/owner/socket-ticket", l.Value, map[string]string{"socket": "live"}, nil); code != 400 {
		t.Errorf("a live ticket without its session: %d", code)
	}

	_, tk = d.socketTicket(l.Value, id)
	live, _, err := d.socket("/api/v1/sessions/"+id+"/live?width=480", "ticket="+tk)
	if err != nil {
		t.Fatalf("the live socket with a ticket: %v", err)
	}
	defer live.CloseNow()
	if kind, frame, err := live.Read(ctx); err != nil || kind != websocket.MessageBinary || !bytes.Equal(frame, cdptest.JPEG) {
		t.Fatalf("live: %v %v", kind, err)
	}
	// Another login opens a socket of its own.
	_, tk = d.socketTicket(keep.Value, "")
	kept, _, err := d.socket("/api/v1/state/socket", "ticket="+tk)
	if err != nil {
		t.Fatal(err)
	}
	defer kept.CloseNow()
	if _, _, err := kept.Read(ctx); err != nil {
		t.Fatal(err)
	}
	// A ticket that is never used ends with its login too.
	_, unused := d.socketTicket(l.Value, "")

	if code := d.call("DELETE", "/api/v1/owner/logins/"+l.Login.ID, keep.Value, nil, nil); code != 204 {
		t.Fatalf("end the login: %d", code)
	}
	ended := func(c *websocket.Conn, what string) {
		t.Helper()
		rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
		defer rcancel()
		for {
			_, _, err := c.Read(rctx)
			if err == nil {
				continue // a state or a frame that was on its way
			}
			if websocket.CloseStatus(err) != 4401 {
				t.Errorf("the %s socket of an ended login: %v", what, err)
			}
			return
		}
	}
	ended(state, "state")
	ended(live, "live")
	if _, code, err := d.socket("/api/v1/state/socket", "ticket="+unused); err == nil || code != 401 {
		t.Errorf("a socket ticket of an ended login: %d %v", code, err)
	}
	if code, _ := d.socketTicket(l.Value, ""); code != 401 {
		t.Errorf("an ended login asking for a socket ticket: %d", code)
	}

	// The other login's socket is still there: a new key reaches it as a change.
	d.key("after")
	rctx, rcancel := context.WithTimeout(ctx, 2*time.Second)
	defer rcancel()
	if _, _, err := kept.Read(rctx); err != nil {
		t.Errorf("the socket of a login that was not ended: %v", err)
	}
}

// No route sets a cookie, whoever calls it: the owner's sign-in is a bearer.
func TestNoRouteSetsACookie(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	id := sessionOf(t, tool(t, d.agent(key, "worker-1"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	l := d.login()
	var tk struct{ Ticket string }
	d.call("POST", "/api/v1/owner/ticket", d.owner.Token(), nil, &tk)

	values := strings.NewReplacer("{ws}", "default", "{id}", id, "{name}", "browser_snapshot")
	patterns := d.srv.Patterns()
	if len(patterns) < 20 {
		t.Fatalf("%d routes", len(patterns))
	}
	walked := 0
	for _, p := range patterns {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			method, path = "GET", p // a pattern without a method takes every one
		}
		if p == "POST /api/v1/quit" || p == "DELETE /api/v1/owner/logins/{id}" || p == "DELETE /api/v1/owner/logins" {
			continue // they end what the walk needs: each has its own test
		}
		if p == "GET /api/v1/events" {
			continue // a stream, which does not end: its own tests
		}
		path = values.Replace(path)
		for _, auth := range []string{"", key, l.Value, d.owner.Token()} {
			body := `{}`
			if p == "POST /api/v1/owner/login" && auth == d.owner.Token() {
				body = `{"ticket": "` + tk.Ticket + `", "publicKey": "` + newPage(t, d.url).publicKey() + `"}` // the one call that signs in
			}
			req, _ := http.NewRequest(method, d.url+path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if auth != "" {
				req.Header.Set("Authorization", "Bearer "+auth)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("%s: %v", p, err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if c := res.Header.Values("Set-Cookie"); len(c) != 0 {
				t.Errorf("%s %s answered %d with a cookie", method, path, res.StatusCode)
			}
			if p == "POST /api/v1/owner/login" && auth == d.owner.Token() && res.StatusCode != 201 {
				t.Errorf("the login of the walk: %d", res.StatusCode)
			}
			walked++
		}
	}
	// The sockets, opened for real.
	for _, path := range []string{"/api/v1/state/socket", "/api/v1/sessions/" + id + "/live"} {
		session := ""
		if strings.HasSuffix(path, "/live") {
			session = id
		}
		_, tk := d.socketTicket(l.Value, session)
		ws, res, err := websocket.Dial(context.Background(), strings.Replace(d.url, "http", "ws", 1)+path+"?ticket="+tk, nil)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if c := res.Header.Values("Set-Cookie"); len(c) != 0 {
			t.Errorf("%s set a cookie", path)
		}
		ws.CloseNow()
	}
	t.Logf("%d routes, %d calls", len(patterns), walked)
}

func TestWalk(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")

	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var offered []string
	for _, tool := range list.Tools {
		offered = append(offered, tool.Name)
	}
	slices.Sort(offered)
	core := tools.Names(tools.SetCore)
	slices.Sort(core)
	if !slices.Equal(offered, core) {
		t.Errorf("a new key is offered %v, want core's %v", offered, core)
	}

	page := tool(t, cs, false, "browser_navigate", map[string]any{"url": "shop.test/start"})
	id := sessionOf(t, page)
	for _, want := range []string{"Fake page at shop.test", "https://shop.test/start", `textbox "Search" [ref=e1]`, `button "Go" [ref=e2]`, `link "Next page" [ref=e3]`} {
		if !strings.Contains(page, want) {
			t.Errorf("navigate lacks %q:\n%s", want, page)
		}
	}
	typed := tool(t, cs, false, "browser_type", map[string]any{"ref": "e1", "text": "shoes"})
	if !strings.Contains(typed, `typed into textbox "Search"`) || !strings.Contains(typed, `textbox "Search" [ref=e1]: shoes`) {
		t.Errorf("type:\n%s", typed)
	}
	if strings.Contains(typed, "Next page") {
		t.Errorf("type answered with lines that did not change:\n%s", typed)
	}
	clicked := tool(t, cs, false, "browser_click", map[string]any{"ref": "e3"})
	if !strings.Contains(clicked, "https://shop.test/next") || !strings.Contains(clicked, `clicked link "Next page" (navigated)`) || !strings.Contains(clicked, `button "Go"`) {
		t.Errorf("click:\n%s", clicked)
	}
	if got := tool(t, cs, true, "browser_click", map[string]any{"ref": "e99"}); !strings.Contains(got, "new snapshot") {
		t.Errorf("a ref that is not there: %s", got)
	}
	for _, refused := range []string{"file:///c:/secret.txt", "chrome://settings", d.url + "/api/v1/state", "localhost:" + d.url[strings.LastIndex(d.url, ":")+1:]} {
		if got := tool(t, cs, true, "browser_navigate", map[string]any{"url": refused}); !strings.Contains(got, "refused") && !strings.Contains(got, "itself") {
			t.Errorf("%s was not refused: %s", refused, got)
		}
	}

	// The same key under another label is another client with its own browser.
	other := tool(t, d.agent(key, "worker-2"), false, "browser_navigate", map[string]any{"url": "https://docs.test/"})
	if sessionOf(t, other) == id {
		t.Error("two clients share one session")
	}

	s := d.state(d.owner.Token())
	if len(s.Sessions) != 2 {
		t.Fatalf("%d sessions in the state", len(s.Sessions))
	}
	for _, x := range s.Sessions {
		if x.ID != id {
			continue
		}
		if x.State != "live" || x.Kind != "tab" || x.Client != "worker-1" || x.URL != "https://shop.test/next" || x.LastAction != "browser_click e99" && x.LastAction != "browser_click e3" {
			t.Errorf("the session in the state: %+v", x)
		}
	}
	if n := len(d.browsers); n != 1 {
		t.Errorf("%d browsers for two ephemeral sessions: managed tabs share one", n)
	}

	// A part of the page, in a mode, paged: the call that goes on keeps them.
	part := tool(t, cs, false, "browser_snapshot", map[string]any{"mode": "interactive", "ref": "e2", "maxChars": 5})
	if !strings.Contains(part, `button "Go" [ref=e2]`) || strings.Contains(part, "Search") || strings.Contains(part, "more lines") {
		t.Errorf("snapshot of a ref:\n%s", part)
	}
	paged := tool(t, cs, false, "browser_snapshot", map[string]any{"mode": "interactive", "maxChars": 50})
	if !strings.Contains(paged, `more lines: browser_snapshot {"offset": 1, "mode": "interactive", "maxChars": 50}`) {
		t.Errorf("a paged snapshot does not say how it goes on:\n%s", paged)
	}
	if got := tool(t, cs, true, "browser_snapshot", map[string]any{"mode": "all"}); !strings.Contains(got, "interactive") {
		t.Errorf("an unknown mode: %s", got)
	}

	// The picture, to the owner's page.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, strings.Replace(d.url, "http", "ws", 1)+"/api/v1/sessions/"+id+"/live?width=480", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + d.owner.Token()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	kind, frame, err := ws.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || !bytes.Equal(frame, cdptest.JPEG) {
		t.Errorf("live: %v %v, %d bytes", kind, err, len(frame))
	}
	ws.Close(websocket.StatusNormalClosure, "")

	if got := tool(t, cs, false, "browser_close", nil); !strings.Contains(got, "closed") {
		t.Errorf("close: %s", got)
	}
	if s := d.state(d.owner.Token()); len(s.Sessions) != 1 {
		t.Errorf("%d sessions after closing one", len(s.Sessions))
	}
	if events, _ := d.st.Events(id, 50); len(events) < 5 {
		t.Errorf("%d events of the session in the log", len(events))
	} else {
		for _, e := range events {
			if strings.Contains(e.Text, "shoes") {
				t.Errorf("the log holds what was typed: %q", e.Text)
			}
		}
	}

	var keysOut state
	d.call("GET", "/api/v1/state", d.owner.Token(), nil, &keysOut)
	if code := d.call("DELETE", "/api/v1/keys/"+keysOut.Keys[0].ID, d.owner.Token(), nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if code := d.call("GET", "/api/v1/state", key, nil, nil); code != 401 {
		t.Errorf("a revoked key: %d", code)
	}
}

func TestDurable(t *testing.T) {
	dir := t.TempDir()
	d := start(t, dir, false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")

	opened := tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/dashboard"})
	id := sessionOf(t, opened)
	if !strings.Contains(opened, `profile "gitlab": its logins are kept`) {
		t.Errorf("open:\n%s", opened)
	}
	if got := tool(t, d.agent(key, "worker-2"), true, "browser_open", map[string]any{"profile": "gitlab"}); !strings.Contains(got, "in use by worker-1") || !strings.Contains(got, id) {
		t.Errorf("a profile in use: %s", got)
	}
	tool(t, cs, false, "browser_navigate", map[string]any{"url": "https://scratch.test/"}) // goes to the profile's session
	scratch := tool(t, d.agent(key, "worker-3"), false, "browser_navigate", map[string]any{"url": "https://scratch.test/"})
	d.stop()

	d = start(t, dir, false)
	s := d.state(d.owner.Token())
	if len(s.Sessions) != 1 || s.Sessions[0].ID != id || s.Sessions[0].State != "hibernated" {
		t.Fatalf("after the restart: %+v", s.Sessions)
	}
	if x, err := d.st.Session(sessionOf(t, scratch)); err != nil || x.State != "closed" {
		t.Errorf("an ephemeral session after the restart: %+v %v", x, err)
	}
	cs = d.agent(key, "worker-1")
	woke := tool(t, cs, false, "browser_snapshot", nil)
	if sessionOf(t, woke) != id || !strings.Contains(woke, "woke") || !strings.Contains(woke, "https://scratch.test/") {
		t.Errorf("the first call after the restart:\n%s", woke)
	}
	if len(d.dirs) != 1 || filepath.Base(filepath.Dir(d.dirs[0])) != "profiles" {
		t.Errorf("the browser's folders after waking: %v", d.dirs)
	}

	// A browser that ends on its own puts its session to rest, not to death.
	d.browsers[0].Crash()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s := d.state(d.owner.Token()); len(s.Sessions) == 1 && s.Sessions[0].State == "hibernated" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := d.state(d.owner.Token()); s.Sessions[0].State != "hibernated" || !strings.Contains(s.Sessions[0].Reason, "on its own") {
		t.Fatalf("after the crash: %+v", s.Sessions)
	}
	if again := tool(t, cs, false, "browser_snapshot", nil); sessionOf(t, again) != id {
		t.Errorf("after the crash:\n%s", again)
	}

	// keep puts it to sleep by hand.
	if got := tool(t, cs, false, "browser_close", map[string]any{"keep": true}); !strings.Contains(got, "sleeping") {
		t.Errorf("close with keep: %s", got)
	}
	if s := d.state(d.owner.Token()); s.Sessions[0].State != "hibernated" {
		t.Errorf("after keep: %+v", s.Sessions)
	}
}

func TestOneLabelOnBothFaces(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	id := sessionOf(t, tool(t, d.agent(key, "worker 1\t"), false, "browser_open", map[string]any{"profile": "gitlab"}))

	open := func(label string) (int, string) {
		req, _ := http.NewRequest("POST", d.url+"/api/v1/workspaces/default/sessions", strings.NewReader(`{"profile": "gitlab"}`))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set(mcpserver.ClientHeader, label)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var out struct{ ID, Client string }
		_ = json.NewDecoder(res.Body).Decode(&out)
		if out.Client != "" && out.Client != "worker1" {
			t.Errorf("the label over REST is %q", out.Client)
		}
		return res.StatusCode, out.ID
	}
	if code, got := open("worker 1\t"); code != 201 || got != id {
		t.Errorf("the same client over REST: %d %q, want its session %s", code, got, id)
	}
	if code, _ := open("worker 2"); code != 409 {
		t.Errorf("another client on the profile over REST: %d", code)
	}
}

// A live socket for a session that is not there opens and says so, as web/API.md has it: a page cannot read
// the status of a refused upgrade.
func TestLiveSocketOfNoSession(t *testing.T) {
	d := start(t, t.TempDir(), false)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, strings.Replace(d.url, "http", "ws", 1)+"/api/v1/sessions/s_nobody/live", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + d.owner.Token()}},
	})
	if err != nil {
		t.Fatalf("the socket did not open: %v", err)
	}
	defer ws.CloseNow()
	if _, _, err := ws.Read(ctx); websocket.CloseStatus(err) != 4404 {
		t.Errorf("the socket of no session closed with %v", err)
	}
}

func TestLimit(t *testing.T) {
	d := start(t, t.TempDir(), false) // four live sessions at most
	key := d.key("claude")
	for i := range 4 {
		tool(t, d.agent(key, fmt.Sprint("w", i)), false, "browser_navigate", map[string]any{"url": "https://a.test/"})
	}
	if got := tool(t, d.agent(key, "w4"), true, "browser_navigate", map[string]any{"url": "https://a.test/", "wait": 0}); !strings.Contains(got, "in use") || !strings.Contains(got, "place 1 in line") {
		t.Errorf("a fifth session: %s", got)
	}
}

func startReal(t *testing.T, client string) (*daemon, *fixture.Site, *mcp.ClientSession) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	// The daemon refuses its own address by loopback and port; the site is on another port.
	d := start(t, t.TempDir(), true)
	d.secret = d.keyWith("claude", "full")
	return d, site, d.agent(d.secret, client)
}

func TestRealProfileDeletedRightAfterItsSession(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	owner := d.owner.Token()
	tool(t, cs, false, "browser_open", map[string]any{"profile": "shop", "url": site.URL + "/login"})
	var list struct{ Profiles []profileOut }
	if code := d.call("GET", profiles, owner, nil, &list); code != 200 || len(list.Profiles) != 1 || list.Profiles[0].HeldBy == nil {
		t.Fatalf("the profile in use: %d %+v", code, list)
	}
	id := list.Profiles[0].ID
	folder := filepath.Join(d.dir, "profiles", id)
	if _, err := os.Stat(folder); err != nil {
		t.Fatalf("the profile's folder: %v", err)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+id, owner, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+id+"?purge=1", owner, nil, nil); code != 204 {
		t.Fatalf("purge right after: %d", code)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder after the purge: %v", err)
	}
	var gone errOut
	if code := d.call("DELETE", "/api/v1/profiles/"+id, owner, nil, &gone); code != 404 {
		t.Errorf("the record after the purge: %d %+v", code, gone)
	}
}

func refIn(t *testing.T, answer, text string) string {
	t.Helper()
	for _, l := range strings.Split(answer, "\n") {
		if strings.Contains(l, text) {
			if _, rest, ok := strings.Cut(l, "[ref="); ok {
				ref, _, _ := strings.Cut(rest, "]")
				return ref
			}
			t.Fatalf("no ref on %q", l)
		}
	}
	t.Fatalf("no line with %q in\n%s", text, answer)
	return ""
}

// TestRealWalk is the base's proof on a real Chrome: an MCP client with a key signs in on a page, the picture
// arrives, and after the daemon was stopped and started the session wakes under its id, still signed in.
func TestRealWalk(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	dir, secret := d.dir, d.secret

	page := tool(t, cs, false, "browser_open", map[string]any{"profile": "site", "url": site.URL + "/login"})
	id := sessionOf(t, page)
	t.Logf("open:\n%s", page)
	if !strings.Contains(page, `heading "Sign in" [level=1]`) || !strings.Contains(page, `textbox "Username" [ref=e1]`) {
		t.Fatalf("the page was not read:\n%s", page)
	}
	typed := tool(t, cs, false, "browser_type", map[string]any{"ref": refIn(t, page, `textbox "Username"`), "text": "dw"})
	t.Logf("type:\n%s", typed)
	clicked := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `button "Sign in"`)})
	t.Logf("click:\n%s", clicked)
	if !strings.Contains(clicked, "Signed in as dw") || !strings.Contains(clicked, "(navigated)") {
		t.Fatalf("the click did not sign in:\n%s", clicked)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, strings.Replace(d.url, "http", "ws", 1)+"/api/v1/sessions/"+id+"/live?width=640", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + d.owner.Token()}},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws.SetReadLimit(8 << 20)
	if _, frame, err := ws.Read(ctx); err != nil || len(frame) < 1000 || frame[0] != 0xff || frame[1] != 0xd8 {
		t.Errorf("live: %d bytes, %v", len(frame), err)
	}
	ws.Close(websocket.StatusNormalClosure, "")

	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "browser_screenshot"})
	if err != nil || len(res.Content) != 2 {
		t.Errorf("screenshot: %v, %d parts", err, len(res.Content))
	}

	// The same key and client label find the same session after a restart.
	d.stop()
	d = start(t, dir, true)
	cs = d.agent(secret, "worker-1")
	back := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/account"})
	t.Logf("after the restart:\n%s", back)
	if sessionOf(t, back) != id || !strings.Contains(back, "Signed in as dw") {
		t.Fatalf("the session did not come back signed in:\n%s", back)
	}

	// An ephemeral session shares no cookie with the profile.
	fresh := tool(t, d.agent(secret, "worker-2"), false, "browser_navigate", map[string]any{"url": site.URL + "/account"})
	if !strings.Contains(fresh, "Signed in as nobody") {
		t.Errorf("an ephemeral session saw the profile's login:\n%s", fresh)
	}
}

func TestWorkspaceSettings(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	key := d.key("agent")
	type detail struct {
		ID, Name string
		Settings struct {
			Limits struct {
				MaxLive    int    `json:"maxLive"`
				CurrentFor string `json:"currentFor"`
			} `json:"limits"`
			Motion string `json:"motion"`
		} `json:"settings"`
	}
	var ws detail
	if code := d.call("GET", "/api/v1/workspaces/default", owner, nil, &ws); code != 200 || ws.Settings.Limits.CurrentFor != "30m" || ws.Settings.Motion != "page" {
		t.Fatalf("a workspace with nothing set: %d %+v", code, ws)
	}
	var e struct {
		Error struct{ Code, Message, Field string }
	}
	for body, field := range map[string]string{
		`{"settings": {"limits": {"maxLive": "five"}}}`: "settings.limits.maxLive",
		`{"settings": {"limits": {"maxLve": 5}}}`:       "settings.limits.maxLve",
		`{"settings": {"motion": "fast"}}`:              "settings.motion",
		`{"settings": 5}`:                               "settings",
		`{"name": ""}`:                                  "name",
		`{"name": null}`:                                "name",
		`{"settings": {"limits": {"maxLve": null}}}`:    "settings.limits.maxLve",
		`{"colour": "red"}`:                             "colour",
	} {
		e.Error.Field = ""
		if code := d.call("PATCH", "/api/v1/workspaces/default", owner, json.RawMessage(body), &e); code != 400 || e.Error.Field != field || !strings.Contains(e.Error.Message, field) {
			t.Errorf("%s: %d %+v, want 400 about %s", body, code, e.Error, field)
		}
	}
	if code := d.call("PATCH", "/api/v1/workspaces/default", owner, json.RawMessage(`{"name": "dev", "settings": {"limits": {"maxLive": 3}, "motion": "off"}}`), &ws); code != 200 ||
		ws.Name != "dev" || ws.Settings.Limits.MaxLive != 3 || ws.Settings.Motion != "off" || ws.Settings.Limits.CurrentFor != "30m" {
		t.Fatalf("a good change: %d %+v", code, ws)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/dev", owner, json.RawMessage(`{"settings": {"motion": null}}`), &ws); code != 200 || ws.Settings.Motion != "page" || ws.Settings.Limits.MaxLive != 3 {
		t.Errorf("a setting put back: %d %+v", code, ws)
	}
	// A key reads its own workspace and changes nothing.
	if code := d.call("GET", "/api/v1/workspaces/dev", key, nil, &ws); code != 200 || ws.Settings.Limits.MaxLive != 3 {
		t.Errorf("a key reading its workspace: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/dev", key, json.RawMessage(`{"name": "mine"}`), nil); code != 403 {
		t.Errorf("a key changing its workspace: %d", code)
	}
	var other struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces", owner, map[string]string{"name": "other"}, &other); code != 201 {
		t.Fatal(code)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+other.ID, key, nil, nil); code != 404 {
		t.Errorf("a key reading another workspace: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/other", owner, json.RawMessage(`{"name": "dev"}`), nil); code != 409 {
		t.Errorf("a rename onto a name that is taken: %d", code)
	}
}

func TestDeleteWorkspace(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var shop struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces", owner, map[string]string{"name": "shop"}, &shop); code != 201 {
		t.Fatal(code)
	}
	var made struct{ Secret string }
	if code := d.call("POST", "/api/v1/workspaces/shop/keys", owner, map[string]string{"name": "app"}, &made); code != 201 {
		t.Fatal(code)
	}
	var x struct{ ID, State string }
	if code := d.call("POST", "/api/v1/workspaces/shop/sessions", made.Secret, map[string]string{"profile": "gitlab"}, &x); code != 201 || x.State != "live" {
		t.Fatalf("a session in the workspace: %d %+v", code, x)
	}
	var tab struct{ ID, State string }
	if code := d.call("POST", "/api/v1/workspaces/shop/sessions", made.Secret, map[string]string{}, &tab); code != 201 || tab.State != "live" {
		t.Fatalf("an ephemeral session in the workspace: %d %+v", code, tab)
	}

	if code := d.call("DELETE", "/api/v1/workspaces/shop", owner, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if live, _ := d.h.LiveCount(); live != 0 {
		t.Errorf("%d runtimes after the workspace was deleted", live)
	}
	for _, id := range []string{x.ID, tab.ID} {
		if got, _ := d.st.Session(id); got.State != store.StateClosed {
			t.Errorf("session %s of the deleted workspace is %s", id, got.State)
		}
	}
	if code := d.call("GET", "/api/v1/state", made.Secret, nil, nil); code != 401 {
		t.Errorf("the key of a deleted workspace: %d", code)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+shop.ID, owner, nil, nil); code != 404 {
		t.Errorf("a deleted workspace: %d", code)
	}
	if s := d.state(owner); len(s.Workspaces) != 1 {
		t.Errorf("the state lists %d workspaces", len(s.Workspaces))
	}
	var e struct{ Error struct{ Code string } }
	if code := d.call("DELETE", "/api/v1/workspaces/default", owner, nil, &e); code != 409 || e.Error.Code != "last_workspace" {
		t.Errorf("deleting the last workspace: %d %+v", code, e)
	}
	if code := d.call("POST", "/api/v1/workspaces", owner, map[string]string{"name": "shop"}, nil); code != 201 {
		t.Errorf("the name of a deleted workspace: %d", code)
	}
}

func TestRealTools(t *testing.T) {
	_, site, cs := startReal(t, "tools")

	// browser_open: an ephemeral session, and a page at once.
	opened := tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/"})
	id := sessionOf(t, opened)
	if !strings.Contains(opened, `heading "Fixture site"`) {
		t.Errorf("open:\n%s", opened)
	}

	// browser_navigate and browser_snapshot read every page of the site.
	for _, want := range fixture.Pages {
		t.Run("page"+want.Path, func(t *testing.T) {
			nav := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + want.Path})
			snap := tool(t, cs, false, "browser_snapshot", map[string]any{})
			if sessionOf(t, nav) != id {
				t.Errorf("navigate left the session %s: %.60s", id, nav)
			}
			for _, line := range want.Snapshot {
				if !strings.Contains(nav, line) {
					t.Errorf("navigate lacks %q:\n%s", line, nav)
				}
				if !strings.Contains(snap, line) {
					t.Errorf("snapshot lacks %q:\n%s", line, snap)
				}
			}
		})
	}

	t.Run("snapshot pages through a long list", func(t *testing.T) {
		first := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/list"})
		rest := first[strings.LastIndex(first, "… ")+len("… "):]
		var more, offset int
		if _, err := fmt.Sscanf(rest, `%d more lines: browser_snapshot {"offset": %d}`, &more, &offset); err != nil || more == 0 {
			t.Fatalf("the list did not say where it goes on (%v): …%.200s", err, rest)
		}
		part := tool(t, cs, false, "browser_snapshot", map[string]any{"offset": offset})
		if strings.Contains(part, `link "Item 1"`) || !strings.Contains(part, `link "Item `) {
			t.Errorf("the next part:\n%.300s", part)
		}
	})

	t.Run("click and type on a single-page app", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/spa"})
		got := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `link "Settings"`)})
		if !strings.Contains(got, "Settings") || !strings.Contains(got, "Nothing to set") {
			t.Errorf("the route did not show:\n%s", got)
		}
	})

	t.Run("type into a form and submit it", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
		got := tool(t, cs, false, "browser_type", map[string]any{"ref": refIn(t, page, `textbox "Username"`), "text": "dw", "submit": true})
		if !strings.Contains(got, "Signed in as dw") {
			t.Errorf("submit did not sign in:\n%s", got)
		}
	})

	t.Run("click a menu", func(t *testing.T) {
		page := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/menu"})
		got := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `button "Options"`)})
		t.Logf("after the click:\n%s", got)
		time.Sleep(500 * time.Millisecond)
		open := tool(t, cs, false, "browser_snapshot", map[string]any{})
		if !strings.Contains(open, "Billing") {
			t.Errorf("the menu did not open:\n%s", open)
		}
	})

	t.Run("screenshot", func(t *testing.T) {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_screenshot", Arguments: map[string]any{"fullPage": true}})
		if err != nil || len(res.Content) != 2 {
			t.Fatalf("screenshot: %v, %v", err, res)
		}
		img, ok := res.Content[1].(*mcp.ImageContent)
		if !ok || len(img.Data) < 500 || img.Data[0] != 0xff || img.Data[1] != 0xd8 {
			t.Errorf("the picture: %T, %d bytes", res.Content[1], len(img.Data))
		}
	})

	t.Run("close", func(t *testing.T) {
		got := tool(t, cs, false, "browser_close", map[string]any{})
		t.Logf("close: %s", got)
		if again := tool(t, cs, true, "browser_snapshot", map[string]any{"session": id}); again == "" {
			t.Error("a closed session answered with nothing")
		}
	})
}
