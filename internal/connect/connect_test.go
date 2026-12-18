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

const (
	secret1 = "dbk_aaaa1111_0123456789abcdef"
	secret2 = "dbk_bbbb2222_fedcba9876543210"
)

type world struct {
	t    *testing.T
	fake *connecttest.Fake
	c    *connect.Connector
	data string
	exe  string
}

func newWorld(t *testing.T) *world {
	home := filepath.Join(t.TempDir(), "home")
	data := filepath.Join(home, ".durablebrowsers-test")
	exe := `C:\Program Files\durablebrowsers\durablebrowsers.exe`
	f := connecttest.New(home)
	f.Distros = []*connecttest.Distro{
		{Name: "Ubuntu", Running: true, Claude: "/home/me/.local/bin/claude", Interop: true, Networking: "mirrored"},
		{Name: "Debian", Claude: "/home/me/.local/bin/claude", Interop: false, Networking: "nat"},
		{Name: "docker-desktop", Running: true},
	}
	f.Default = "Ubuntu"
	c := connect.New(connect.Config{System: f, Windows: true, Exe: exe, DataDir: data, DefaultDataDir: filepath.Join(home, ".durablebrowsers")})
	return &world{t: t, fake: f, c: c, data: data, exe: exe}
}

func (w *world) target(id string) connect.Target {
	w.t.Helper()
	t, err := w.c.Find(context.Background(), id)
	if err != nil {
		w.t.Fatalf("%s: %v", id, err)
	}
	return w.c.Probe(context.Background(), t)
}

func (w *world) noSecretRan() {
	w.t.Helper()
	if lines := w.fake.CommandLines(); strings.Contains(lines, "0123456789abcdef") || strings.Contains(lines, "fedcba9876543210") {
		w.t.Errorf("a secret was on a command line:\n%s", lines)
	}
}

func steps(r connect.Result) string {
	var b []string
	for _, s := range r.Steps {
		ok := "ok"
		if !s.OK {
			ok = "FAILED"
		}
		b = append(b, s.Name+" "+ok+": "+s.Detail)
	}
	return strings.Join(b, "\n")
}

func TestTargets(t *testing.T) {
	w := newWorld(t)
	all := w.c.Targets(context.Background())
	var ids []string
	for _, x := range all {
		ids = append(ids, x.ID)
	}
	if got := strings.Join(ids, ","); got != "windows,wsl:Ubuntu,wsl:Debian" {
		t.Fatalf("targets: %s", got)
	}
	win, ubuntu, debian := all[0], all[1], all[2]
	if !win.Probed || !win.Claude.Found || win.Claude.Version != "2.1.337" || win.Setup.State != connect.StateNone || win.Problem != "" {
		t.Errorf("windows: %+v %+v %+v", win, win.Claude, win.Setup)
	}
	if !ubuntu.Probed || !*ubuntu.DefaultDistro || !*ubuntu.Running || ubuntu.Label != "claude-code-wsl-ubuntu" ||
		ubuntu.WSL.Networking != "mirrored" || !ubuntu.WSL.Interop || ubuntu.Claude.Path != "/home/me/.local/bin/claude" {
		t.Errorf("ubuntu: %+v %+v %+v", ubuntu, ubuntu.WSL, ubuntu.Claude)
	}
	if debian.Probed || *debian.Running || debian.Claude != nil || debian.Setup != nil {
		t.Errorf("a stopped distro is probed: %+v", debian)
	}
	if w.fake.Distros[1].Running {
		t.Error("listing started a stopped distro")
	}
	if _, err := w.c.Find(context.Background(), "wsl:Ubuntu; rm -rf ~"); err != connect.ErrNoTarget {
		t.Errorf("a distro wsl.exe does not list: %v", err)
	}
	if _, err := w.c.Find(context.Background(), "wsl:docker-desktop"); err != connect.ErrNoTarget {
		t.Errorf("docker-desktop: %v", err)
	}
	debian = w.target("wsl:Debian")
	if !strings.Contains(debian.Problem, "[interop]") || !strings.Contains(debian.Problem, "wsl --shutdown") {
		t.Errorf("interop off: %q", debian.Problem)
	}
}

func TestSetupWindows(t *testing.T) {
	w := newWorld(t)
	win := w.target("windows")
	r := w.c.Setup(context.Background(), win, secret1, true, false)
	if !r.OK || r.OldKeyID != "" || r.Check == nil || r.Check.Tools != 12 || r.Check.Skill != connect.StateOurs {
		t.Fatalf("setup: %v %+v\n%s", r.OK, r.Check, steps(r))
	}
	file := filepath.Join(w.data, "clients", "claude-code.key")
	if got := string(w.fake.Files[file]); got != secret1+"\n" || !w.fake.Private[file] {
		t.Errorf("key file %q private %v", got, w.fake.Private[file])
	}
	var e struct {
		Command string
		Args    []string
		Env     map[string]string
	}
	_ = json.Unmarshal(w.fake.Servers()[connect.Server], &e)
	wantArgs := "mcp --data " + w.data + " --client claude-code"
	if e.Command != w.exe || strings.Join(e.Args, " ") != wantArgs || e.Env["DURABLEBROWSERS_KEY_FILE"] != file || len(e.Env) != 1 {
		t.Errorf("the line: %+v", e)
	}
	skill := filepath.Join(w.fake.HomeDir, ".claude", "skills", "durablebrowsers", "SKILL.md")
	if !strings.Contains(string(w.fake.Files[skill]), "name: durablebrowsers") {
		t.Error("no skill")
	}
	after := w.target("windows")
	if after.Setup.State != connect.StateOurs || after.Setup.KeyID != "k_aaaa1111" || !after.Setup.Skill || after.Setup.KeyFile != file {
		t.Errorf("after: %+v", after.Setup)
	}

	// Again: the earlier line goes, and the key the file held is answered for revoking.
	r = w.c.Setup(context.Background(), after, secret2, true, false)
	if !r.OK || r.OldKeyID != "k_aaaa1111" || r.Steps[1].Name != "remove" {
		t.Fatalf("again: %v %s\n%s", r.OK, r.OldKeyID, steps(r))
	}
	w.noSecretRan()

	r = w.c.Remove(context.Background(), w.target("windows"))
	if !r.OK || r.OldKeyID != "k_bbbb2222" {
		t.Fatalf("remove: %s", steps(r))
	}
	if _, ok := w.fake.Servers()[connect.Server]; ok {
		t.Error("the line stayed")
	}
	if w.fake.Exists(file) || w.fake.Exists(skill) {
		t.Error("the key file or the skill stayed")
	}
}

func TestSetupDefaultDataHasNoFlag(t *testing.T) {
	w := newWorld(t)
	w.c = connect.New(connect.Config{System: w.fake, Windows: true, Exe: w.exe, DataDir: w.data, DefaultDataDir: strings.ToUpper(w.data)})
	if r := w.c.Setup(context.Background(), w.target("windows"), secret1, false, false); !r.OK {
		t.Fatal(steps(r))
	}
	var e struct{ Args []string }
	_ = json.Unmarshal(w.fake.Servers()[connect.Server], &e)
	if strings.Join(e.Args, " ") != "mcp --client claude-code" {
		t.Errorf("args: %v", e.Args)
	}
}

func TestSetupWSL(t *testing.T) {
	w := newWorld(t)
	r := w.c.Setup(context.Background(), w.target("wsl:Ubuntu"), secret1, true, false)
	if !r.OK || r.Check.Tools != 12 {
		t.Fatalf("setup: %s", steps(r))
	}
	d := w.fake.Distros[0]
	var cfg struct {
		MCPServers map[string]struct {
			Command string
			Args    []string
			Env     map[string]string
		}
	}
	_ = json.Unmarshal(d.Config, &cfg)
	e := cfg.MCPServers[connect.Server]
	file := filepath.Join(w.data, "clients", "claude-code-wsl-ubuntu.key")
	if e.Command != "/mnt/c/Program Files/durablebrowsers/durablebrowsers.exe" || e.Env["DURABLEBROWSERS_KEY_FILE"] != file ||
		e.Env["WSLENV"] != "DURABLEBROWSERS_KEY_FILE" || !strings.HasSuffix(strings.Join(e.Args, " "), "--client claude-code-wsl-ubuntu") {
		t.Errorf("the line: %+v", e)
	}
	if !strings.Contains(string(d.Skill), "durablebrowsers-skill: ours") {
		t.Error("no skill in the distro")
	}
	if string(w.fake.Files[file]) != secret1+"\n" {
		t.Error("the key file is not on Windows")
	}
	if _, ok := w.fake.Servers()[connect.Server]; ok {
		t.Error("the setup of a distro wrote Windows' config")
	}
	w.noSecretRan()

	if r := w.c.Remove(context.Background(), w.target("wsl:Ubuntu")); !r.OK || r.OldKeyID != "k_aaaa1111" || d.Skill != nil {
		t.Errorf("remove: %s", steps(r))
	}
}

func TestSetupWithAProblemDoesNothing(t *testing.T) {
	w := newWorld(t)
	r := w.c.Setup(context.Background(), w.target("wsl:Debian"), secret1, true, false)
	if r.OK || len(r.Steps) != 1 || r.Steps[0].Name != "claude" || !strings.Contains(r.Steps[0].Detail, "Interop") {
		t.Fatalf("%s", steps(r))
	}
	if len(w.fake.Files) != 1 {
		t.Errorf("files were written: %v", w.fake.Files)
	}
}

func TestFailedSetupIsUndone(t *testing.T) {
	w := newWorld(t)
	file := filepath.Join(w.data, "clients", "claude-code.key")
	w.fake.Files[file] = []byte(secret2 + "\n")
	// A line of the user's own, which a setup replaces and puts back when it fails.
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"durablebrowsers": map[string]any{
		"type": "stdio", "command": "durablebrowsers", "args": []string{"mcp"}, "env": map[string]string{"DURABLEBROWSERS_KEY_FILE": `D:\mine.key`}}}})
	w.fake.Files[filepath.Join(w.fake.HomeDir, ".claude.json")] = cfg
	win := w.target("windows")
	if win.Setup.State != connect.StateOther || win.Setup.Command != `DURABLEBROWSERS_KEY_FILE=D:\mine.key durablebrowsers mcp` {
		t.Fatalf("before: %+v", win.Setup)
	}
	w.fake.FailAdd = true
	r := w.c.Setup(context.Background(), win, secret1, true, false)
	last := r.Steps[len(r.Steps)-1]
	if r.OK || last.Name != "claude" || !strings.Contains(last.Detail, "the key file put back") || !strings.Contains(last.Detail, "could not be put back") {
		// FailAdd fails the putting back too.
		t.Fatalf("%s", steps(r))
	}
	if string(w.fake.Files[file]) != secret2+"\n" {
		t.Error("the key file was not put back")
	}

	w.fake.FailAdd = false
	w.fake.Tools = 0
	w.fake.Files[filepath.Join(w.fake.HomeDir, ".claude.json")] = cfg
	r = w.c.Setup(context.Background(), w.target("windows"), secret1, true, false)
	last = r.Steps[len(r.Steps)-1]
	if r.OK || last.Name != "check" || !strings.Contains(last.Detail, "the earlier line put back") || !strings.Contains(last.Detail, "the skill removed") {
		t.Fatalf("%s", steps(r))
	}
	if after := w.target("windows"); after.Setup.State != connect.StateOther || after.Setup.Skill {
		t.Errorf("after: %+v", after.Setup)
	}
}

func TestSkillOfTheUserStays(t *testing.T) {
	w := newWorld(t)
	skill := filepath.Join(w.fake.HomeDir, ".claude", "skills", "durablebrowsers", "SKILL.md")
	w.fake.Files[skill] = []byte("mine")
	r := w.c.Setup(context.Background(), w.target("windows"), secret1, true, false)
	if !r.OK || string(w.fake.Files[skill]) != "mine" || r.Check.Skill != connect.StateOther {
		t.Fatalf("%+v\n%s", r.Check, steps(r))
	}
	w.c.Remove(context.Background(), w.target("windows"))
	if string(w.fake.Files[skill]) != "mine" {
		t.Error("remove deleted a skill that is not ours")
	}
}

// A check says whether the skill is there beside the line, so that a line set up without it is named.
func TestCheckSaysWhetherTheSkillIsThere(t *testing.T) {
	w := newWorld(t)
	if c := w.c.Check(context.Background(), w.target("windows")); c.Skill != "" {
		t.Errorf("no line: %+v", c)
	}
	r := w.c.Setup(context.Background(), w.target("windows"), secret1, false, false)
	if !r.OK || r.Check.Skill != connect.StateNone {
		t.Fatalf("a setup without the skill: %+v\n%s", r.Check, steps(r))
	}
	if c := w.c.Check(context.Background(), w.target("windows")); !c.OK || c.Skill != connect.StateNone {
		t.Errorf("the line without the skill: %+v", c)
	}
	r = w.c.Setup(context.Background(), w.target("windows"), secret2, true, false)
	if c := w.c.Check(context.Background(), w.target("windows")); !r.OK || !c.OK || c.Skill != connect.StateOurs {
		t.Errorf("the line with the skill: %+v\n%s", c, steps(r))
	}
}

func TestCheckOfAnotherLineHidesItsSecret(t *testing.T) {
	w := newWorld(t)
	cfg, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"durablebrowsers": map[string]any{
		"command": "durablebrowsers", "args": []string{"mcp"}, "env": map[string]string{"DURABLEBROWSERS_KEY": secret1}}}})
	w.fake.Files[filepath.Join(w.fake.HomeDir, ".claude.json")] = cfg
	win := w.target("windows")
	if strings.Contains(win.Setup.Command, "dbk_") || win.Setup.Command != "DURABLEBROWSERS_KEY=*** durablebrowsers mcp" {
		t.Errorf("command: %q", win.Setup.Command)
	}
	if c := w.c.Check(context.Background(), win); c.OK {
		t.Errorf("a line without a key file checked: %+v", c)
	}
}

// sh is a word as a POSIX shell takes it: a temporary folder of Windows (`\`, `:`) is quoted, one of Linux is not.
func sh(w string) string {
	if strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:,+@") == "" {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

func TestLine(t *testing.T) {
	w := newWorld(t)
	ubuntu := w.target("wsl:Ubuntu")
	got := w.c.Line(context.Background(), ubuntu)
	file := filepath.Join(w.data, "clients", "claude-code-wsl-ubuntu.key")
	want := "claude mcp add --scope user durablebrowsers --env " + sh("DURABLEBROWSERS_KEY_FILE="+file) + " --env WSLENV=DURABLEBROWSERS_KEY_FILE -- " +
		"'/mnt/c/Program Files/durablebrowsers/durablebrowsers.exe' mcp --data " + sh(w.data) + " --client claude-code-wsl-ubuntu"
	if got != want {
		t.Errorf("line:\n%s\nwant\n%s", got, want)
	}
	if old, err := w.c.WriteKey(ubuntu, secret1); err != nil || old != "" {
		t.Fatal(old, err)
	}
	if old, _ := w.c.WriteKey(ubuntu, secret2); old != "k_aaaa1111" {
		t.Errorf("old key: %q", old)
	}
	if win := w.c.Line(context.Background(), w.target("windows")); !strings.Contains(win, `-- "C:\Program Files\durablebrowsers\durablebrowsers.exe" mcp`) {
		t.Errorf("windows line: %s", win)
	}
}

func TestHold(t *testing.T) {
	w := newWorld(t)
	release, ok := w.c.Hold("windows")
	if !ok {
		t.Fatal("not held")
	}
	if _, ok := w.c.Hold("windows"); ok {
		t.Error("held twice")
	}
	if _, ok := w.c.Hold("wsl:Ubuntu"); !ok {
		t.Error("another target is held too")
	}
	release()
	if _, ok := w.c.Hold("windows"); !ok {
		t.Error("not released")
	}
}
