package main

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
)

func connectCmd(args []string, out *bytes.Buffer) error { return connectCommand(args, out) }

func TestConnectCommand(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the targets of a daemon on Windows")
	}
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, connectCmd)
	if err != nil || !strings.Contains(out, "windows") || !strings.Contains(out, "wsl:Ubuntu") || !strings.Contains(out, "2.1.337") {
		t.Fatalf("list: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, connectCmd, "claude", "--wsl", "Ubuntu", "--tools", "full")
	if err != nil || !strings.Contains(out, "12 tools answered") || !strings.Contains(out, "skill") || strings.Contains(out, "dbk_") {
		t.Fatalf("claude --wsl: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, connectCmd, "check", "--wsl", "Ubuntu"); err != nil || !strings.Contains(out, "12 tools") || strings.Contains(out, "skill") {
		t.Errorf("check: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, connectCmd, "check"); err == nil || !strings.Contains(err.Error(), "no line") {
		t.Errorf("check of Windows without a setup: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, connectCmd, "line")
	if err != nil || !strings.Contains(out, "claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=") || strings.Contains(out, "dbk_") {
		t.Errorf("line: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, connectCmd, "remove", "--wsl", "Ubuntu"); err != nil || !strings.Contains(out, "revoked") {
		t.Errorf("remove: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, connectCmd, "claude", "--replace", "--no-skill"); err != nil || !strings.Contains(out, "tools answered") {
		t.Errorf("claude --replace: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, connectCmd, "check"); err != nil || !strings.Contains(out, "not the durablebrowsers skill") || !strings.Contains(out, "`durablebrowsers connect claude` installs it") {
		t.Errorf("check of a line without the skill: %v\n%s", err, out)
	}
	if _, err = cliRun(t, d, connectCmd, "claude", "--wsl", "Nope"); err == nil || !strings.Contains(err.Error(), "no such target") {
		t.Errorf("an unknown distro: %v", err)
	}
	if strings.Contains(d.connect.CommandLines(), "dbk_") {
		t.Error("a secret on a command line")
	}
}
