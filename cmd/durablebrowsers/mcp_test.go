package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type seen struct {
	mu      sync.Mutex
	headers []http.Header
}

func (s *seen) add(h http.Header) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.headers = append(s.headers, h.Clone())
}

func memDaemon(t *testing.T, rec *seen) (c common, key string) {
	t.Helper()
	return memDaemonWith(t, rec, "")
}

// memDaemonWith is memDaemon with a key of a tool set.
func memDaemonWith(t *testing.T, rec *seen, set string) (c common, key string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "durablebrowsers.db"))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{Store: st, Owner: owner, Version: "test", Page: http.NotFoundHandler()}
	h, err := host.New(host.Config{Store: st, DataDir: dir, OnChange: srv.Changed, MaxLive: 2,
		Launch: func(string) (host.Browser, error) { return cdptest.New(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.New(h, st)
	reg.OnChange = srv.Changed
	srv.Host, srv.Tools, srv.MCP = h, reg, mcpserver.New(reg, st, "test")
	front := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/mcp") {
			rec.add(r.Header)
		}
		srv.Handler().ServeHTTP(w, r)
	})
	hs := httptest.NewServer(front)
	t.Cleanup(func() { h.Shutdown(); hs.Close(); st.Close() })
	reg.Self = []string{strings.TrimPrefix(hs.URL, "http://")}

	_, secret, err := keys.Mint(st, ws.ID, "bridge", set)
	if err != nil {
		t.Fatal(err)
	}
	announce(t, dir, hs.URL)
	port, _ := strconv.Atoi(hs.URL[strings.LastIndex(hs.URL, ":")+1:])
	return common{data: dir, port: port}, secret
}

func stdioClient(t *testing.T, b *bridge) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cs, ct := mcp.NewInMemoryTransports()
	done := make(chan error, 1)
	go func() { done <- b.run(ctx, cs) }()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "stdio-client", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		cancel()
		t.Fatalf("connect through the bridge: %v (bridge: %v)", err, <-done)
	}
	t.Cleanup(func() { client.Close(); cancel(); <-done })
	return client
}

func TestBridgeWalk(t *testing.T) {
	rec := &seen{}
	c, key := memDaemon(t, rec)
	b := &bridge{common: c, key: key, client: "claude-code", agent: "claude-code",
		dir: filepath.Join(t.TempDir(), "my project"), remote: "git@git.example:team/repo.git",
		startDaemon: func(common) error { t.Error("a daemon runs; none must start"); return nil }, waitFor: time.Second}
	cs := stdioClient(t, b)

	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tl := range list.Tools {
		names[tl.Name] = true
	}
	for _, want := range []string{"browser_open", "browser_navigate", "browser_snapshot", "browser_close"} {
		if !names[want] {
			t.Errorf("the bridge lacks %s: %v", want, names)
		}
	}

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_open", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("browser_open: %v %+v", err, res)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "s_") {
		t.Errorf("browser_open answered %q, no session", text)
	}
	res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_click", Arguments: map[string]any{"ref": "e99"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Errorf("a click on a ref that is not there is no error: %+v", res)
	}
	if res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_close"}); err != nil || res.IsError {
		t.Fatalf("browser_close: %v %+v", err, res)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.headers) == 0 {
		t.Fatal("no call reached the daemon")
	}
	for _, h := range rec.headers {
		for name, want := range map[string]string{
			mcpserver.ClientHeader:        "claude-code",
			mcpserver.AgentHeader:         "claude-code",
			mcpserver.ProjectHeader:       filepath.ToSlash(b.dir),
			mcpserver.ProjectRemoteHeader: "git@git.example:team/repo.git",
		} {
			if got := h.Get(name); got != want {
				t.Errorf("%s = %q, want %q", name, got, want)
			}
		}
	}
}

func TestBridgeWrongKey(t *testing.T) {
	c, _ := memDaemon(t, &seen{})
	b := &bridge{common: c, key: "dbk_nope_nope", startDaemon: func(common) error { return nil }, waitFor: time.Second}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cs, _ := mcp.NewInMemoryTransports()
	err := b.run(ctx, cs)
	if err == nil || !strings.Contains(err.Error(), "did not take the key") {
		t.Errorf("a key the daemon refuses: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "dbk_nope_nope") {
		t.Errorf("the key is in the error: %v", err)
	}
}

func free(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestBridgeStartsTheDaemon(t *testing.T) {
	port := free(t)
	var started []int
	var srv *http.Server
	b := &bridge{common: common{data: t.TempDir(), port: port}, waitFor: 10 * time.Second}
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	b.startDaemon = func(c common) error {
		started = append(started, c.port)
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(c.port))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(c.data, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok": true}`)) })
		srv = &http.Server{Handler: proving(token, mux)}
		go srv.Serve(ln)
		return writeAddr(c.data, ln.Addr().String())
	}
	t.Cleanup(func() {
		if srv != nil {
			srv.Close()
		}
	})
	if _, err := b.ensureDaemon(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(started) != 1 || started[0] != port {
		t.Errorf("starts: %v", started)
	}
	if _, err := b.ensureDaemon(context.Background()); err != nil || len(started) != 1 {
		t.Errorf("a running daemon was started again: %v %v", err, started)
	}
}

func TestBridgeDaemonThatDoesNotStart(t *testing.T) {
	b := &bridge{common: common{port: free(t)}, waitFor: 300 * time.Millisecond, startDaemon: func(common) error { return nil }}
	b.data = t.TempDir()
	if _, err := b.ensureDaemon(context.Background()); err == nil || !strings.Contains(err.Error(), "daemon.log") {
		t.Errorf("a daemon that never answers: %v", err)
	}
	b.startDaemon = func(common) error { return os.ErrPermission }
	if _, err := b.ensureDaemon(context.Background()); err == nil {
		t.Error("a starter that fails gave no error")
	}
}

func TestReadKey(t *testing.T) {
	t.Setenv(keyEnv, "")
	t.Setenv(keyFileEnv, "")
	if _, err := readKey(""); err == nil {
		t.Error("no key was no error")
	}
	t.Setenv(keyEnv, " dbk_a_b\n")
	if k, err := readKey(""); err != nil || k != "dbk_a_b" {
		t.Errorf("env: %q %v", k, err)
	}
	file := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(file, []byte("dbk_c_d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if k, err := readKey(file); err != nil || k != "dbk_c_d" {
		t.Errorf("file: %q %v", k, err)
	}
	t.Setenv(keyFileEnv, file)
	if k, _ := readKey(""); k != "dbk_c_d" {
		t.Errorf("file from env: %q", k)
	}
}

func TestCleanRemote(t *testing.T) {
	for in, want := range map[string]string{
		"https://oauth2:glpat-secret@git.example/team/repo.git": "https://git.example/team/repo.git",
		"https://git.example/team/repo.git":                     "https://git.example/team/repo.git",
		"git@git.example:team/repo.git":                         "git@git.example:team/repo.git",
		"":                                                      "",
	} {
		if got := cleanRemote(in); got != want {
			t.Errorf("cleanRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDaemonCommandHasAnAbsoluteDataFolder(t *testing.T) {
	cmd, err := daemonCommand("durablebrowsers.exe", common{data: filepath.Join("..", "x", "data"), port: 4399})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs(filepath.Join("..", "x", "data"))
	if cmd.Dir != want || cmd.Args[3] != want || cmd.Args[1] != "serve" || cmd.Args[5] != "4399" {
		t.Errorf("the daemon's command: %v in %s, want the data folder %s", cmd.Args, cmd.Dir, want)
	}
}
