package main

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func appKeyCmd(args []string, o *bytes.Buffer) error { return appKeyCommand(args, o) }

func TestAppKeyCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, appKeyCmd, "create", "--name", "softpipe", "--max-live", "2", "--max-workspaces", "3", "--json")
	var made struct {
		Key    apiKey `json:"key"`
		Secret string `json:"secret"`
	}
	asJSON(t, out, &made)
	if err != nil || made.Key.Kind != "app" || !strings.HasPrefix(made.Secret, "dbk_") || made.Key.Limits == nil ||
		made.Key.Limits.MaxLive != 2 || made.Key.Limits.MaxWorkspaces != 3 || made.Key.Limits.MaxSessions != 30 {
		t.Fatalf("create --json: %v %s", err, out)
	}
	out, err = cliRun(t, d, appKeyCmd, "create", "--name", "other")
	if err != nil || !strings.HasPrefix(out, "dbk_") || !strings.Contains(out, "Shown once") || !strings.Contains(out, "workspaces 20, sessions 30, live 4") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, appKeyCmd, "create", "--name", "narrow", "--tools", "core", "--json")
	var narrow struct{ Key apiKey }
	asJSON(t, out, &narrow)
	if err != nil || setText(narrow.Key.Tools) != "core" || setText(made.Key.Tools) != "full" {
		t.Fatalf("create --tools: %v %s", err, out)
	}
	if out, err = cliRun(t, d, appKeyCmd, "revoke", narrow.Key.ID); err != nil {
		t.Fatalf("revoke narrow: %v %s", err, out)
	}
	plain := strings.SplitN(out, "\n", 2)[0]

	// The app makes a workspace; ls names it and never shows a secret.
	req, _ := http.NewRequest(http.MethodPost, d.baseURL()+"/api/v1/workspaces", strings.NewReader(`{"name":"softpipe-1"}`))
	req.Header.Set("Authorization", "Bearer "+made.Secret)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("the app's workspace: %v %v", err, resp)
	}
	resp.Body.Close()

	out, err = cliRun(t, d, appKeyCmd, "ls")
	if err != nil || !strings.Contains(out, "softpipe-1") || !strings.Contains(out, "softpipe") || !strings.Contains(out, "other") ||
		strings.Contains(out, made.Secret) || strings.Contains(out, plain) {
		t.Fatalf("ls: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, appKeyCmd, "ls", "--json")
	var list []apiKey
	asJSON(t, out, &list)
	if err != nil || len(list) != 2 || strings.Contains(out, made.Secret) {
		t.Fatalf("ls --json: %v\n%s", err, out)
	}

	out, err = cliRun(t, d, appKeyCmd, "revoke", made.Key.ID)
	if err != nil || !strings.Contains(out, made.Key.ID+" revoked") || !strings.Contains(out, "stay with you") || !strings.Contains(out, "softpipe-1") {
		t.Fatalf("revoke: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, workspaceCmd, "ls", "--json")
	if err != nil || !strings.Contains(out, "softpipe-1") {
		t.Fatalf("the workspace stays: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, appKeyCmd, "revoke", list[0].ID+"x", "--json")
	if err == nil {
		t.Errorf("revoke of an unknown key: %s", out)
	}
	out, err = cliRun(t, d, appKeyCmd, "revoke", "--json", list[1].ID)
	var rv map[string]any
	asJSON(t, out, &rv)
	if rv["revoked"] != true {
		t.Fatalf("revoke --json: %v %s", err, out)
	}

	out, _ = cliRun(t, d, keyCmd, "create", "--name", "claude", "--json")
	var wk struct{ Key apiKey }
	asJSON(t, out, &wk)
	if _, err := cliRun(t, d, appKeyCmd, "revoke", wk.Key.ID); err == nil {
		t.Error("app-key revoke took a workspace key")
	}
	if _, err := cliRun(t, d, appKeyCmd, "create"); err == nil || !strings.Contains(err.Error(), "--name") {
		t.Errorf("create without a name: %v", err)
	}
	if _, err := cliRun(t, d, appKeyCmd, "create", "--name", "x", "--max-live", "-1"); err == nil {
		t.Error("a negative limit was taken")
	}
}
