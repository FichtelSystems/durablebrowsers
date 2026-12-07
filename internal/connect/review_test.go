package connect_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/connect/connecttest"
)

func lineConfig(env map[string]string) []byte {
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"durablebrowsers": map[string]any{
		"type": "stdio", "command": "/mnt/c/db/durablebrowsers.exe", "args": []string{"mcp"}, "env": env}}})
	return cfg
}

// The values of a line never go on the command line of the WSL check: wsl.exe hands them over from
// its own environment.
func TestWSLCheckKeepsValuesOffTheCommandLine(t *testing.T) {
	w := newWorld(t)
	w.fake.Env["WSLENV"] = "CLAUDE_CONFIG_DIR/p"
	file := filepath.Join(w.data, "clients", "mine.key")
	w.fake.Files[file] = []byte(secret1 + "\n")
	w.fake.Distros[0].Config = lineConfig(map[string]string{
		"DURABLEBROWSERS_KEY_FILE": file, "DURABLEBROWSERS_KEY": secret2, "WSLENV": "DURABLEBROWSERS_KEY_FILE"})
	c := w.c.Check(context.Background(), w.target("wsl:Ubuntu"))
	if !c.OK {
		t.Fatalf("check: %+v", c)
	}
	var bridge []string
	for _, r := range w.fake.Ran {
		if strings.Contains(strings.Join(r, " "), "/mnt/c/db/durablebrowsers.exe") {
			bridge = r
		}
	}
	got := strings.Join(bridge, " ")
	want := "wsl.exe -d Ubuntu --cd ~ --exec env WSLENV=DURABLEBROWSERS_KEY_FILE /mnt/c/db/durablebrowsers.exe mcp"
	if got != want {
		t.Errorf("the check ran\n%s\nwant\n%s", got, want)
	}
	if lines := w.fake.CommandLines(); strings.Contains(lines, "fedcba9876543210") || strings.Contains(lines, file) {
		t.Errorf("a value of the line is on a command line:\n%s", lines)
	}
	env := strings.Join(w.fake.LastEnv, "\n")
	for _, kv := range []string{"DURABLEBROWSERS_KEY_FILE=" + file, "DURABLEBROWSERS_KEY=" + secret2,
		"WSLENV=CLAUDE_CONFIG_DIR/p:DURABLEBROWSERS_KEY:DURABLEBROWSERS_KEY_FILE"} {
		if !strings.Contains(env, kv) {
			t.Errorf("wsl.exe's environment lacks %s:\n%s", kv, env)
		}
	}

	for _, bad := range []map[string]string{{"-u": "x"}, {"A B": "x"}, {"WSLENV": "X;rm"}} {
		w.fake.Distros[0].Config = lineConfig(bad)
		if c := w.c.Check(context.Background(), w.target("wsl:Ubuntu")); c.OK || !strings.Contains(c.Detail, "is not run") {
			t.Errorf("%v: %+v", bad, c)
		}
	}
}

func TestSetupDoesNotRemoveALineItCannotPutBack(t *testing.T) {
	w := newWorld(t)
	config := filepath.Join(w.fake.HomeDir, ".claude.json")
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"durablebrowsers": map[string]any{
		"type": "http", "url": "http://127.0.0.1:4330/mcp/c/x", "headers": map[string]string{"Authorization": "Bearer " + secret2}}}})
	w.fake.Files[config] = cfg
	r := w.c.Setup(context.Background(), w.target("windows"), secret1, true, false)
	if r.OK || len(r.Steps) != 1 || r.Steps[0].Name != "remove" || !strings.Contains(r.Steps[0].Detail, "replace") {
		t.Fatalf("%s", steps(r))
	}
	if string(w.fake.Files[config]) != string(cfg) || len(w.fake.Files) != 2 {
		t.Error("a refused setup changed something")
	}
	if step, refused := connect.Refusal(w.target("windows"), false); !refused || step.Name != "remove" {
		t.Errorf("refusal: %+v", step)
	}
	if r := w.c.Setup(context.Background(), w.target("windows"), secret1, true, true); !r.OK {
		t.Fatalf("replace: %s", steps(r))
	}
}

func TestUnreadConfigKeepsEverything(t *testing.T) {
	w := newWorld(t)
	if r := w.c.Setup(context.Background(), w.target("windows"), secret1, true, false); !r.OK {
		t.Fatal(steps(r))
	}
	config := filepath.Join(w.fake.HomeDir, ".claude.json")
	w.fake.Files[config] = []byte("{not json")
	win := w.target("windows")
	if !strings.Contains(win.Problem, "could not be read") {
		t.Errorf("problem: %q", win.Problem)
	}
	r := w.c.Remove(context.Background(), win)
	file := filepath.Join(w.data, "clients", "claude-code.key")
	if r.OK || r.OldKeyID != "" || len(r.Steps) != 1 || r.Steps[0].Name != "claude" || !w.fake.Exists(file) {
		t.Errorf("remove of an unread config: %s", steps(r))
	}
	if r := w.c.Setup(context.Background(), win, secret2, true, true); r.OK || string(w.fake.Files[file]) != secret1+"\n" {
		t.Errorf("setup of an unread config: %s", steps(r))
	}

	d := w.fake.Distros[0]
	if r := w.c.Setup(context.Background(), w.target("wsl:Ubuntu"), secret1, false, false); !r.OK {
		t.Fatal(steps(r))
	}
	d.Unreadable = true
	r = w.c.Remove(context.Background(), w.target("wsl:Ubuntu"))
	if r.OK || r.OldKeyID != "" || !w.fake.Exists(filepath.Join(w.data, "clients", "claude-code-wsl-ubuntu.key")) {
		t.Errorf("remove of an unreadable distro config: %s", steps(r))
	}
}

func TestDistrosSharingALabelAreRefused(t *testing.T) {
	w := newWorld(t)
	w.fake.Distros = append(w.fake.Distros,
		&connecttest.Distro{Name: "Ubuntu.1", Running: true, Claude: "/c", Interop: true},
		&connecttest.Distro{Name: "Ubuntu-1", Running: true, Claude: "/c", Interop: true})
	a := w.target("wsl:Ubuntu.1")
	if !strings.Contains(a.Problem, "Ubuntu-1") || connect.Clash(a) != "Ubuntu-1" {
		t.Errorf("problem: %q", a.Problem)
	}
	if r := w.c.Setup(context.Background(), a, secret1, true, false); r.OK || len(w.fake.Files) != 1 {
		t.Errorf("a clashing distro was set up: %s", steps(r))
	}
	if w.target("wsl:Ubuntu").Problem != "" {
		t.Error("a distro of its own label is refused")
	}
}
