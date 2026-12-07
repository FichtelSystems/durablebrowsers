package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func logCmd(args []string, out *bytes.Buffer) error { return logCommand(args, out) }

// A key gets a role and an end at create, ls shows both, expires changes the end and rotate gives a
// new secret, shown once, while the old one works for its grace.
func TestKeyRolesExpiryAndRotationCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, keyCmd, "create", "--name", "board", "--role", "view", "--expires", "30d")
	if err != nil || !strings.HasPrefix(out, "dbk_") || !strings.Contains(out, "view key") || strings.Contains(out, "/mcp") {
		t.Fatalf("create --role view: %v\n%s", err, out)
	}
	out, err = cliRun(t, d, keyCmd, "create", "--name", "agent", "--expires", "2099-01-31", "--json")
	var made struct {
		Key    apiKey `json:"key"`
		Secret string `json:"secret"`
	}
	asJSON(t, out, &made)
	want, _ := time.ParseInLocation("2006-01-02", "2099-01-31", time.Local)
	if err != nil || made.Key.Role != "control" || made.Key.ExpiresAt != want.UnixMilli() {
		t.Fatalf("create --expires: %v %s", err, out)
	}
	out, err = cliRun(t, d, keyCmd, "ls")
	if err != nil || !strings.Contains(out, "ROLE") || !strings.Contains(out, "EXPIRES") || !strings.Contains(out, "view") || !strings.Contains(out, "2099-01-31") {
		t.Fatalf("ls: %v\n%s", err, out)
	}
	if _, err := cliRun(t, d, keyCmd, "create", "--name", "x", "--expires", "soon"); err == nil || !strings.Contains(err.Error(), "no time") {
		t.Errorf("create --expires soon: %v", err)
	}
	if out, err = cliRun(t, d, keyCmd, "expires", made.Key.ID, "never"); err != nil || !strings.Contains(out, "expires: never") {
		t.Errorf("expires never: %v %q", err, out)
	}

	out, err = cliRun(t, d, keyCmd, "rotate", made.Key.ID, "--grace", "10m", "--json")
	var rotated struct {
		Key    apiKey `json:"key"`
		Secret string `json:"secret"`
	}
	asJSON(t, out, &rotated)
	if err != nil || rotated.Key.ID != made.Key.ID || !strings.HasPrefix(rotated.Secret, "dbk_") || rotated.Secret == made.Secret || rotated.Key.OldSecretUntil == 0 {
		t.Fatalf("rotate: %v %s", err, out)
	}
	if out, err = cliRun(t, d, keyCmd, "rotate", made.Key.ID, "--grace", "0s"); err != nil || !strings.Contains(out, "stopped working") {
		t.Errorf("rotate --grace 0s: %v %q", err, out)
	}
	if out, err = cliRun(t, d, keyCmd, "ls"); err != nil || strings.Contains(out, rotated.Secret) {
		t.Errorf("ls after a rotation: %v\n%s", err, out)
	}
}

func TestCutExport(t *testing.T) {
	var l lastLine
	l.Write([]byte(`{"id":"1"}` + "\n" + `{"id":"2"}` + "\n"))
	if err := l.cut(); err != nil {
		t.Errorf("a whole export: %v", err)
	}
	l.Write([]byte(`{"error":{"code":"failed","message":"the log could not be read to its end: this file is cut"}}` + "\n"))
	if err := l.cut(); err == nil || !strings.Contains(err.Error(), "cut") {
		t.Errorf("a cut export: %v", err)
	}
	var empty lastLine
	if err := empty.cut(); err != nil {
		t.Errorf("an empty export: %v", err)
	}
}

func TestLogExportCommand(t *testing.T) {
	d := startTrayDaemon(t)
	for _, name := range []string{"one", "two"} {
		if _, err := cliRun(t, d, workspaceCmd, "create", name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cliRun(t, d, sessionCmd, "open", "--workspace", "one"); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "log.jsonl")
	out, err := cliRun(t, d, logCmd, "export", "--since", "1d", "--out", file)
	if err != nil || !strings.Contains(out, file) {
		t.Fatalf("export: %v %q", err, out)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lines := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e struct{ ID, Kind string }
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.ID == "" {
			t.Fatalf("a line that is not an event: %q", sc.Text())
		}
		lines++
	}
	if lines == 0 {
		t.Error("the export is empty")
	}
	out, err = cliRun(t, d, logCmd, "export", "--workspace", "two")
	if err != nil || strings.TrimSpace(out) != "" {
		t.Errorf("the export of a workspace without events: %v %q", err, out)
	}
	if err := os.WriteFile(file, []byte("kept\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cliRun(t, d, logCmd, "export", "--workspace", "nowhere", "--out", file); err == nil {
		t.Error("the export of a workspace that is not there: no error")
	}
	if data, _ := os.ReadFile(file); string(data) != "kept\n" {
		t.Errorf("a refused export changed the file: %q", data)
	}
	if _, err := cliRun(t, d, logCmd, "dump"); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("log dump: %v", err)
	}
}
