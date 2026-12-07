package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func appInfoCmd(args []string, o *bytes.Buffer) error { return appInfoCommand(args, o) }

// app-key create --key-file writes the secret to a new file for the user only and prints it nowhere;
// an existing file is refused and no key is made.
func TestAppKeyCreateKeyFile(t *testing.T) {
	d := startTrayDaemon(t)
	file := filepath.Join(t.TempDir(), "app.key")
	out, err := cliRun(t, d, appKeyCmd, "create", "--name", "softpipe", "--key-file", file)
	if err != nil {
		t.Fatalf("create --key-file: %v\n%s", err, out)
	}
	raw := mustRead(t, file)
	secret := strings.TrimSuffix(string(raw), "\n")
	if !strings.HasPrefix(secret, "dbk_") || !strings.HasSuffix(string(raw), "\n") {
		t.Fatalf("the file holds %q", raw)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode())
		}
	}
	if strings.Contains(out, "dbk_") || strings.Contains(out, "Shown once") || !strings.Contains(out, file) {
		t.Errorf("the output:\n%s", out)
	}
	before, _ := cliRun(t, d, appKeyCmd, "ls", "--json")
	out, err = cliRun(t, d, appKeyCmd, "create", "--name", "second", "--key-file", file)
	if err == nil || strings.Contains(out+err.Error(), secret) {
		t.Fatalf("an existing file: %v %s", err, out)
	}
	if after, _ := cliRun(t, d, appKeyCmd, "ls", "--json"); after != before {
		t.Errorf("a key was made for a refused file:\n%s", after)
	}
	if string(mustRead(t, file)) != string(raw) {
		t.Error("the existing file was changed")
	}
	// --json shows no secret when a file holds it.
	file2 := filepath.Join(t.TempDir(), "app2.key")
	out, err = cliRun(t, d, appKeyCmd, "create", "--name", "third", "--key-file", file2, "--json")
	if err != nil || strings.Contains(out, "dbk_") || !strings.Contains(string(mustRead(t, file2)), "dbk_") {
		t.Errorf("--json with a file: %v\n%s", err, out)
	}
}

func TestKeyFileAccessIsRestricted(t *testing.T) {
	var got []string
	was := restrictKeyFile
	defer func() { restrictKeyFile = was }()
	restrictKeyFile = func(p string) error { got = append(got, p); return was(p) }
	path := filepath.Join(t.TempDir(), "k.key")
	f, abs, err := newKeyFile(path)
	if err != nil || len(got) != 1 || got[0] != abs {
		t.Fatalf("restricted %v: %v", got, err)
	}
	if err := f.write("dbk_x", "k_1", "key revoke"); err != nil {
		t.Fatalf("the user cannot write the restricted file: %v", err)
	}
	if string(mustRead(t, path)) != "dbk_x\n" {
		t.Error("the user cannot read the restricted file")
	}
	restrictKeyFile = func(string) error { return os.ErrPermission }
	bad := filepath.Join(t.TempDir(), "bad.key")
	if _, _, err := newKeyFile(bad); err == nil {
		t.Error("a file that cannot be closed was kept")
	}
	if _, err := os.Stat(bad); err == nil {
		t.Error("the unrestricted file was left")
	}
}

func TestKeyFileMakesItsFolders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps", "durablebrowsers", "app.key")
	f, _, err := newKeyFile(path)
	if err != nil {
		t.Fatalf("a key file in folders that are not there yet: %v", err)
	}
	if err := f.write("dbk_x", "k_1", "app-key revoke"); err != nil {
		t.Fatal(err)
	}
	if string(mustRead(t, path)) != "dbk_x\n" {
		t.Error("the key is not in the file")
	}
}

func TestKeyCreateDefaultProfile(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, keyCmd, "create", "--name", "agent", "--default-profile", "proj", "--json")
	if err != nil {
		t.Fatalf("create: %v\n%s", err, out)
	}
	var made struct{ Key apiKey }
	asJSON(t, out, &made)
	if made.Key.DefaultProfile != "proj" {
		t.Errorf("the key: %+v", made.Key)
	}
}

func TestAppInfoWithoutADaemon(t *testing.T) {
	dir := t.TempDir()
	var out bytes.Buffer
	if err := appInfoCommand([]string{"--data", dir, "--json"}, &out); err != nil {
		t.Fatalf("no daemon: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("%v in %s", err, out.String())
	}
	if got["running"] != false || got["daemon"] != nil || got["version"] != Version || got["binary"] == "" || got["mcp"] == "" {
		t.Errorf("app-info: %v", got)
	}
	if abs, _ := filepath.Abs(dir); got["data"] != abs {
		t.Errorf("data: %v, want %s", got["data"], abs)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("app-info left %d files in the data folder", len(entries))
	}
	if err := os.WriteFile(filepath.Join(dir, addrFile), []byte("127.0.0.1:1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := appInfoCommand([]string{"--data", dir, "--json"}, &out); err != nil || !strings.Contains(out.String(), `"running": false`) {
		t.Errorf("a stale address: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := appInfoCommand([]string{"--data", dir}, &out); err != nil || !strings.Contains(out.String(), "none runs") {
		t.Errorf("text: %v\n%s", err, out.String())
	}
}

// With a daemon app-info gives its address, proven, and no secret.
func TestAppInfoWithADaemon(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, appInfoCmd, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Running bool
		Daemon  *struct{ Address, URL, MCP string }
	}
	asJSON(t, out, &got)
	if !got.Running || got.Daemon == nil || !strings.HasPrefix(got.Daemon.URL, "http://127.0.0.1:") || !strings.HasSuffix(got.Daemon.MCP, "/mcp/c/<label>") {
		t.Errorf("app-info: %s", out)
	}
	if strings.Contains(out, d.token) || strings.Contains(out, "dbk_") {
		t.Errorf("a secret in app-info:\n%s", out)
	}
}
