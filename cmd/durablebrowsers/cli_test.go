package main

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func cliRun(t *testing.T, d *trayDaemon, f func([]string, *bytes.Buffer) error, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	args = append(args, "--data", d.c.data, "--port", strconv.Itoa(freePort(t)))
	err := f(args, &out)
	return out.String(), err
}

func sessionCmd(args []string, out *bytes.Buffer) error { return sessionCommand(args, out) }
func profileCmd(args []string, out *bytes.Buffer) error { return profileCommand(args, out) }
func keyCmd(args []string, out *bytes.Buffer) error     { return keyCommand(args, out) }
func workspaceCmd(args []string, o *bytes.Buffer) error { return workspaceCommand(args, o) }

func asJSON(t *testing.T, s string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), into); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
}

func TestWorkspaceCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, workspaceCmd, "ls")
	if err != nil || !strings.HasPrefix(out, "ID") || !strings.Contains(out, "default") {
		t.Fatalf("ls: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, workspaceCmd, "create", "shop")
	if err != nil || !strings.Contains(out, "shop") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, workspaceCmd, "ls", "--json")
	var list []workspace
	asJSON(t, out, &list)
	if err != nil || len(list) != 2 {
		t.Fatalf("ls --json: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, workspaceCmd, "create", "blog", "--json")
	var made workspace
	asJSON(t, out, &made)
	if err != nil || made.Name != "blog" || !strings.HasPrefix(made.ID, "ws_") {
		t.Fatalf("create --json: %v %+v", err, made)
	}
	if out, err = cliRun(t, d, workspaceCmd, "rm", "shop"); err != nil || !strings.Contains(out, "shop removed") {
		t.Fatalf("rm: %v %q", err, out)
	}
	out, err = cliRun(t, d, workspaceCmd, "rm", made.ID, "--json")
	var rm map[string]any
	asJSON(t, out, &rm)
	if err != nil || rm["removed"] != true {
		t.Fatalf("rm --json: %v %s", err, out)
	}
	if _, err := cliRun(t, d, workspaceCmd, "rm", "default"); err == nil || !strings.Contains(err.Error(), "one workspace at least") {
		t.Errorf("the last workspace: %v", err)
	}
	if _, err := cliRun(t, d, workspaceCmd, "rm"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("rm without a name: %v", err)
	}
}

func warmCmd(args []string, o *bytes.Buffer) error { return warmCommand(args, o) }

func TestWarmCommand(t *testing.T) {
	d := startTrayDaemon(t)
	if out, err := cliRun(t, d, warmCmd); err != nil || !strings.HasPrefix(out, "warm browser: on") {
		t.Fatalf("read: %v %q", err, out)
	}
	if out, err := cliRun(t, d, warmCmd, "off"); err != nil || !strings.HasPrefix(out, "warm browser: off") {
		t.Fatalf("off: %v %q", err, out)
	}
	out, err := cliRun(t, d, warmCmd, "--json")
	var info struct{ WarmBrowser bool }
	asJSON(t, out, &info)
	if err != nil || info.WarmBrowser {
		t.Fatalf("--json after off: %v %s", err, out)
	}
	if out, err := cliRun(t, d, warmCmd, "default"); err != nil || !strings.HasPrefix(out, "warm browser: on") {
		t.Fatalf("default: %v %q", err, out)
	}
	if _, err := cliRun(t, d, warmCmd, "maybe"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("a wrong word: %v", err)
	}
}

func TestKeyCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, keyCmd, "create", "--name", "claude")
	if err != nil || !strings.HasPrefix(out, "dbk_") || !strings.Contains(out, "Shown once") || !strings.Contains(out, d.baseURL()+"/mcp/c/claude-code") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	secret := strings.SplitN(out, "\n", 2)[0]
	out, err = cliRun(t, d, keyCmd, "create", "--name", "softpipe", "--json")
	var made struct {
		Key    apiKey `json:"key"`
		Secret string `json:"secret"`
	}
	asJSON(t, out, &made)
	if err != nil || !strings.HasPrefix(made.Secret, "dbk_") || made.Key.Name != "softpipe" {
		t.Fatalf("create --json: %v %s", err, out)
	}
	out, err = cliRun(t, d, keyCmd, "ls")
	if err != nil || !strings.Contains(out, "claude") || !strings.Contains(out, "softpipe") || !strings.Contains(out, "default") ||
		strings.Contains(out, secret) || strings.Contains(out, made.Secret) {
		t.Fatalf("ls: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, keyCmd, "ls", "--json")
	var list []apiKey
	asJSON(t, out, &list)
	if err != nil || len(list) != 2 || strings.Contains(out, made.Secret) || strings.Contains(out, secret) {
		t.Fatalf("ls --json: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"tools": "core"`) {
		t.Errorf("a new key is not core:\n%s", out)
	}
	out, err = cliRun(t, d, keyCmd, "create", "--name", "picker", "--tools", "browser_navigate, browser_hover", "--json")
	var picked struct {
		Key apiKey `json:"key"`
	}
	asJSON(t, out, &picked)
	if err != nil || setText(picked.Key.Tools) != "browser_navigate,browser_hover" {
		t.Fatalf("create --tools: %v %s", err, out)
	}
	if out, err = cliRun(t, d, keyCmd, "tools", picked.Key.ID, "full"); err != nil || !strings.Contains(out, picked.Key.ID+" tools: full") {
		t.Fatalf("tools: %v %q", err, out)
	}
	if _, err = cliRun(t, d, keyCmd, "tools", picked.Key.ID, "browser_nope"); err == nil || !strings.Contains(err.Error(), "browser_nope") {
		t.Errorf("tools with a tool that is not there: %v", err)
	}
	if out, err = cliRun(t, d, keyCmd, "ls"); err != nil || !strings.Contains(out, "TOOLS") || !strings.Contains(out, "full") {
		t.Errorf("ls with tools: %v\n%s", err, out)
	}
	if _, err = cliRun(t, d, keyCmd, "revoke", picked.Key.ID); err != nil {
		t.Fatal(err)
	}
	if out, err = cliRun(t, d, keyCmd, "revoke", made.Key.ID); err != nil || !strings.Contains(out, made.Key.ID+" revoked") {
		t.Fatalf("revoke: %v %q", err, out)
	}
	out, err = cliRun(t, d, keyCmd, "revoke", list[0].ID, "--json")
	var rv map[string]any
	asJSON(t, out, &rv)
	if err != nil || rv["revoked"] != true {
		t.Fatalf("revoke --json: %v %s", err, out)
	}
	out, _ = cliRun(t, d, keyCmd, "ls", "--json")
	asJSON(t, out, &list)
	if len(list) != 0 {
		t.Errorf("keys left after revoking both: %v", list)
	}
	if _, err := cliRun(t, d, keyCmd, "create"); err == nil || !strings.Contains(err.Error(), "--name") {
		t.Errorf("create without a name: %v", err)
	}
	if _, err := cliRun(t, d, keyCmd, "revoke", "k_nobody"); err == nil {
		t.Error("revoke of an unknown key: no error")
	}
}

func TestSessionAndProfileCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, sessionCmd, "ls")
	if err != nil || !strings.HasPrefix(out, "ID") || strings.Count(out, "\n") != 1 {
		t.Fatalf("an empty ls: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, sessionCmd, "ls", "--json")
	if err != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("an empty ls --json: %v %q", err, out)
	}

	out, err = cliRun(t, d, sessionCmd, "open", "--profile", "gitlab", "--name", "main", "--url", "https://site.test/")
	if err != nil || !strings.Contains(out, "s_") || !strings.Contains(out, "gitlab") || !strings.Contains(out, "default") {
		t.Fatalf("open: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, sessionCmd, "open", "--json", "--url", "https://site.test/")
	var eph session2
	asJSON(t, out, &eph)
	if err != nil || !strings.HasPrefix(eph.ID, "s_") || eph.Profile != "" {
		t.Fatalf("open --json: %v %s", err, out)
	}

	out, err = cliRun(t, d, sessionCmd, "ls", "--json")
	var list []session2
	asJSON(t, out, &list)
	if err != nil || len(list) != 2 {
		t.Fatalf("ls --json: %v %s", err, out)
	}
	var prof session2
	for _, s := range list {
		if s.Profile == "gitlab" {
			prof = s
		}
	}
	if out, err = cliRun(t, d, sessionCmd, "ls", "--workspace", "default"); err != nil || strings.Count(out, "\n") != 3 {
		t.Errorf("ls --workspace: %v\n%s", err, out)
	}
	if _, err := cliRun(t, d, sessionCmd, "ls", "--workspace", "nowhere"); err == nil || !strings.Contains(err.Error(), "no workspace") {
		t.Errorf("ls of an unknown workspace: %v", err)
	}

	out, err = cliRun(t, d, profileCmd, "ls")
	if err != nil || !strings.Contains(out, "gitlab") || strings.Count(out, "\n") != 2 {
		t.Fatalf("profile ls: %v\n%s", err, out)
	}

	if out, err = cliRun(t, d, sessionCmd, "hibernate", prof.ID); err != nil || strings.TrimSpace(out) != prof.ID+" hibernated" {
		t.Fatalf("hibernate: %v %q", err, out)
	}
	out, err = cliRun(t, d, sessionCmd, "hibernate", eph.ID, "--json")
	var hb map[string]string
	asJSON(t, out, &hb)
	if err != nil || hb["id"] != eph.ID || hb["state"] != "closed" {
		t.Fatalf("hibernate of an ephemeral session: %v %s", err, out)
	}
	if out, err = cliRun(t, d, sessionCmd, "close", prof.ID); err != nil || strings.TrimSpace(out) != prof.ID+" closed" {
		t.Fatalf("close: %v %q", err, out)
	}
	out, err = cliRun(t, d, sessionCmd, "close", "--json", prof.ID)
	if err != nil || !strings.Contains(out, `"closed"`) {
		t.Errorf("a second close of %s: %v %s", prof.ID, err, out)
	}
	out, _ = cliRun(t, d, sessionCmd, "ls", "--json")
	asJSON(t, out, &list)
	if len(list) != 0 {
		t.Errorf("sessions left: %v", list)
	}
	for _, bad := range [][]string{{}, {"wake", "s_1"}, {"close"}, {"ls", "extra"}} {
		if _, err := cliRun(t, d, sessionCmd, bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("session %v: %v", bad, err)
		}
	}
}

type session2 struct {
	ID      string `json:"id"`
	Profile string `json:"profile"`
	State   string `json:"state"`
}

func TestCommandsWithoutADaemon(t *testing.T) {
	d := startTrayDaemon(t)
	d.c.data = t.TempDir()
	_, err := cliRun(t, d, workspaceCmd, "ls")
	if err == nil || !strings.Contains(err.Error(), "no daemon runs on the data folder") {
		t.Errorf("no daemon: %v", err)
	}
}
