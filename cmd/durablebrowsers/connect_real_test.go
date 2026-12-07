package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// TestRealConnect sets up the real Claude Code on Windows and in the default WSL distro against a daemon
// of its own, checks the line and removes it. Claude Code's config is a temporary folder: the daemon gets
// CLAUDE_CONFIG_DIR, and WSLENV hands it to the distro, so the owner's own config is never touched. Both
// write the same folder's .claude.json, so one target is done before the other starts.
func TestRealConnect(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CLAUDE") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CLAUDE=1 to run the real Claude Code, on a temporary config")
	}
	if runtime.GOOS != "windows" {
		t.Skip("Windows and WSL")
	}
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	t.Setenv("WSLENV", "CLAUDE_CONFIG_DIR/p")
	t.Setenv(envBin, buildBinary(t))
	dir := t.TempDir()
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The check opens no browser, and nor does this daemon: no warm one either.
	st, err := store.Open(filepath.Join(dir, "durablebrowsers.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetDaemonSetting(settings.WarmBrowserName, "false"); err != nil {
		t.Fatal(err)
	}
	st.Close()
	d := startDaemonProc(t, dir, "")
	defer func() {
		d.t = t
		d.call("POST", "/api/v1/quit", owner.Token(), nil, nil)
		select {
		case <-d.done:
		case <-time.After(30 * time.Second):
			t.Error("the daemon did not stop")
		}
	}()
	token := owner.Token()

	var list struct {
		Targets []struct {
			ID            string
			DefaultDistro bool
			Probed        bool
			Problem       string
		}
	}
	if code := d.call("GET", "/api/v1/connect", token, nil, &list); code != 200 {
		t.Fatalf("list: %d", code)
	}
	ids := []string{"windows"}
	for _, x := range list.Targets {
		if x.DefaultDistro {
			ids = append(ids, x.ID)
		}
	}
	if len(ids) < 2 {
		t.Logf("no default WSL distro: Windows alone (%+v)", list.Targets)
	}
	config := filepath.Join(cfg, ".claude.json")
	for _, id := range ids {
		t.Run(id, func(t *testing.T) {
			d.t = t
			path := "/api/v1/connect/" + url.PathEscape(id)
			var probe struct{ Problem string }
			if d.call("POST", path+"/probe", token, nil, &probe); probe.Problem != "" {
				t.Skipf("%s cannot be set up here: %s", id, probe.Problem)
			}
			var res struct {
				OK    bool
				Steps []struct {
					Name, Detail string
					OK           bool
				}
				Check *struct {
					OK    bool
					Tools int
					MS    int64
				}
			}
			code := d.call("POST", path, token, map[string]any{"workspace": "default"}, &res)
			for _, s := range res.Steps {
				t.Logf("%-8s %v %s", s.Name, s.OK, s.Detail)
			}
			if code != 200 || !res.OK || res.Check == nil || res.Check.Tools == 0 {
				t.Fatalf("setup: %d ok=%v", code, res.OK)
			}
			t.Logf("check: %d tools in %d ms", res.Check.Tools, res.Check.MS)
			var servers struct {
				MCPServers map[string]struct {
					Command string
					Args    []string
					Env     map[string]string
				}
			}
			raw, err := os.ReadFile(config)
			if err != nil || json.Unmarshal(raw, &servers) != nil {
				t.Fatalf("the temporary config: %v", err)
			}
			line, ok := servers.MCPServers["durablebrowsers"]
			if !ok {
				t.Fatalf("no line in %s", config)
			}
			t.Logf("the line: %+v", line)

			var chk struct {
				OK    bool
				Tools int
			}
			if d.call("POST", path+"/check", token, nil, &chk); !chk.OK || chk.Tools == 0 {
				t.Errorf("check: %+v", chk)
			}
			var gone struct{ OK bool }
			if d.call("DELETE", path, token, nil, &gone); !gone.OK {
				t.Errorf("remove: %+v", gone)
			}
			raw, _ = os.ReadFile(config)
			servers.MCPServers = nil
			_ = json.Unmarshal(raw, &servers)
			if _, ok := servers.MCPServers["durablebrowsers"]; ok {
				t.Error("the line stayed")
			}
		})
	}
}
