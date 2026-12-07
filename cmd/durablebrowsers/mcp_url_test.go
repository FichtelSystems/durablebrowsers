package main

import (
	"context"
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

	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
)

func TestLoopbackBase(t *testing.T) {
	for raw, want := range map[string]string{
		"http://127.0.0.1:4330":    "http://127.0.0.1:4330",
		"http://127.0.0.1:4330/":   "http://127.0.0.1:4330",
		"http://127.5.5.5:1":       "http://127.5.5.5:1",
		"http://[::1]:65535":       "http://[::1]:65535",
		"http://[::ffff:7f00:1]:9": "http://[::ffff:7f00:1]:9",
	} {
		got, err := loopbackBase(raw)
		if (want == "") != (err != nil) || got != want {
			t.Errorf("%q: %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "127.0.0.1:4330", "https://127.0.0.1:4330", "http://localhost:4330", "http://127.0.0.1", "http://127.0.0.1:0",
		"http://127.0.0.1:65536", "http://example.com:4330", "http://10.0.0.1:4330", "http://0.0.0.0:4330",
		"http://192.168.1.2:4330", "http://u:p@127.0.0.1:4330", "http://127.0.0.1:4330/mcp", "http://127.0.0.1:4330/?x=1",
		"http://127.0.0.1:4330#x", "ftp://127.0.0.1:4330", "http://2130706433:4330",
	} {
		if got, err := loopbackBase(bad); err == nil {
			t.Errorf("%q was taken: %q", bad, got)
		}
	}
}

// proofDir is the --data of a case: the folder when it holds the owner's token.
func proofDir(dir string, has bool) string {
	if has {
		return dir
	}
	return ""
}

func TestBridgeToAGivenAddress(t *testing.T) {
	other := func() string {
		dir := t.TempDir()
		tok := "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
		if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(tok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	for name, folders := range map[string]func(c common) (data, proof string){
		"a folder without the owner's token (an SSH host)":           func(common) (string, string) { return t.TempDir(), "" },
		"the default folder holds another daemon's token, no --data": func(common) (string, string) { return other(), "" },
		"the daemon's own folder given by --data (the proof is checked)": func(c common) (string, string) {
			return other(), c.data
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec := &seen{}
			c, key := memDaemon(t, rec)
			if err := os.Remove(filepath.Join(c.data, addrFile)); err != nil {
				t.Fatal(err)
			}
			data, proof := folders(c)
			b := &bridge{common: common{data: data, port: 1}, proofData: proof, url: "http://127.0.0.1:" + strconv.Itoa(c.port),
				key: key, client: "worker-7", agent: "claude-code",
				dir: filepath.Join(t.TempDir(), "proj"), remote: "git@git.example:team/repo.git",
				startDaemon: func(common) error { t.Error("a daemon was started"); return nil }, waitFor: time.Second}
			cs := stdioClient(t, b)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_open", Arguments: map[string]any{}})
			if err != nil || res.IsError {
				t.Fatalf("browser_open: %v %+v", err, res)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if len(rec.headers) == 0 {
				t.Fatal("no call reached the daemon")
			}
			for _, h := range rec.headers {
				if h.Get(mcpserver.ClientHeader) != "worker-7" || h.Get(mcpserver.ProjectRemoteHeader) != "git@git.example:team/repo.git" ||
					h.Get(mcpserver.ProjectHeader) != filepath.ToSlash(b.dir) {
					t.Errorf("headers: %v", h)
				}
			}
		})
	}
}

// What answers where the port was forwarded must prove itself before it sees the key.
func TestBridgeSendsNoKeyToAProgramThatIsNotTheDaemon(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	good := strings.Repeat("ab", 32)
	for name, c := range map[string]struct {
		health   string
		folder   bool // the folder has the owner's token
		wantFail bool
	}{
		"no answer of health":         {health: "", wantFail: true},
		"ok without a proof":          {health: `{"ok":true}`, wantFail: true},
		"a proof that is not hex":     {health: `{"ok":true,"proof":"nope"}`, wantFail: true},
		"a proof of the wrong length": {health: `{"ok":true,"proof":"abab"}`, wantFail: true},
		"not ok":                      {health: `{"ok":false,"proof":"` + good + `"}`, wantFail: true},
		"a wrong proof, checked":      {health: `{"ok":true,"proof":"` + good + `"}`, folder: true, wantFail: true},
		// An SSH host: what answers must prove it knows the key, not only that it looks like a daemon.
		"a proof of the right shape, host": {health: `{"ok":true,"proof":"` + good + `"}`, wantFail: true},
		"key proofs of the right shape, host": {health: `{"ok":true,"proof":"` + good + `","keyProofs":["` + good + `","` +
			strings.Repeat("cd", 32) + `"]}`, wantFail: true},
		"key proofs under the owner's proof, host": {health: `{"ok":true,"proof":"` + good + `","keyProofs":["` + good + `"]}`, wantFail: true},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var auth []string
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				auth = append(auth, r.Header.Get("Authorization"))
				mu.Unlock()
				if r.URL.Path == "/api/v1/health" && c.health != "" {
					w.Write([]byte(c.health))
					return
				}
				http.NotFound(w, r)
			}))
			defer other.Close()
			dir := t.TempDir()
			if c.folder {
				if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			b := &bridge{common: common{data: t.TempDir()}, proofData: proofDir(dir, c.folder), url: other.URL, key: "dbk_secret_key",
				startDaemon: func(common) error { t.Error("a daemon was started"); return nil }}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cs, _ := mcp.NewInMemoryTransports()
			err := b.run(ctx, cs)
			mu.Lock()
			defer mu.Unlock()
			for _, a := range auth {
				if a != "" && c.wantFail {
					t.Errorf("the key was sent to a program that did not prove itself: %q", a)
				}
			}
			if c.wantFail && (err == nil || !strings.Contains(err.Error(), "nothing was sent") && !strings.Contains(err.Error(), "no daemon answers")) {
				t.Errorf("error: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "dbk_secret_key") {
				t.Errorf("the key is in the error: %v", err)
			}
		})
	}
}

// A daemon that does not know the key (another daemon, or the key's id with another secret, or a
// revoked key) does not prove itself to the bridge on an SSH host, and all are refused alike, before
// anything is sent.
func TestBridgeRefusesADaemonThatDoesNotKnowTheKey(t *testing.T) {
	rec := &seen{}
	c, key := memDaemon(t, rec)
	id := strings.TrimPrefix(key, "dbk_")
	id = id[:strings.Index(id, "_")]
	var errs []string
	for name, sent := range map[string]string{
		"an unknown id":              "dbk_zzzzzzzz_" + strings.Repeat("0", 64),
		"the id with a wrong secret": "dbk_" + id + "_" + strings.Repeat("0", 64),
		"not a key":                  "something else",
	} {
		b := &bridge{common: common{data: t.TempDir(), port: 1}, url: "http://127.0.0.1:" + strconv.Itoa(c.port), key: sent,
			startDaemon: func(common) error { t.Error("a daemon was started"); return nil }, waitFor: time.Second}
		_, err := b.ensureDaemon(context.Background())
		if err == nil || !strings.Contains(err.Error(), "nothing was sent") {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), strings.Repeat("0", 64)) {
			t.Errorf("%s: the key is in the error: %v", name, err)
		}
		if name != "not a key" {
			errs = append(errs, err.Error())
		}
	}
	if len(errs) == 2 && errs[0] != errs[1] {
		t.Errorf("an unknown id and a wrong secret are told apart: %q, %q", errs[0], errs[1])
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.headers) != 0 {
		t.Errorf("a call reached the daemon: %v", rec.headers)
	}
}

// The bridge never starts a daemon for an address it was given.
func TestBridgeToAGivenAddressStartsNoDaemon(t *testing.T) {
	b := &bridge{common: common{data: t.TempDir()}, url: "http://127.0.0.1:" + strconv.Itoa(free(t)), key: "dbk_a_b",
		startDaemon: func(common) error { t.Error("a daemon was started"); return nil }, waitFor: time.Second}
	if _, err := b.ensureDaemon(context.Background()); err == nil || !strings.Contains(err.Error(), "no daemon answers") {
		t.Errorf("a port nothing listens on: %v", err)
	}
	b.url = "http://example.com:80"
	if _, err := b.ensureDaemon(context.Background()); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("an address that is not loopback: %v", err)
	}
}
