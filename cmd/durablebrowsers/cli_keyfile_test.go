package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestKeyCreateKeyFile(t *testing.T) {
	d := startTrayDaemon(t)
	file := filepath.Join(t.TempDir(), "claude.key")
	out, err := cliRun(t, d, keyCmd, "create", "--name", "claude", "--key-file", file)
	if err != nil {
		t.Fatalf("create --key-file: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.TrimSuffix(string(raw), "\n")
	if !strings.HasPrefix(secret, "dbk_") || !strings.HasSuffix(string(raw), "\n") || strings.Contains(secret, "\n") {
		t.Fatalf("the file holds %q", raw)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 {
			t.Errorf("mode %v", fi.Mode())
		}
	}
	if strings.Contains(out, secret) || strings.Contains(out, "dbk_") || strings.Contains(out, "Shown once") {
		t.Errorf("the secret is on stdout:\n%s", out)
	}
	if !strings.Contains(out, "DURABLEBROWSERS_KEY_FILE="+file+" -- durablebrowsers mcp --client claude-code") {
		t.Errorf("the bridge line names the file:\n%s", out)
	}
	bridge, http := strings.Index(out, "--scope user"), strings.Index(out, "--transport http")
	if bridge < 0 || http < bridge || !strings.Contains(out, `Durable-Project: $PWD`) {
		t.Errorf("order of the lines:\n%s", out)
	}

	before, _ := cliRun(t, d, keyCmd, "ls", "--json")
	out, err = cliRun(t, d, keyCmd, "create", "--name", "second", "--key-file", file)
	if err == nil || strings.Contains(out+err.Error(), secret) {
		t.Fatalf("an existing file: %v %s", err, out)
	}
	after, _ := cliRun(t, d, keyCmd, "ls", "--json")
	if before != after || strings.Contains(after, "second") {
		t.Errorf("a key was made for a refused file:\n%s", after)
	}
	if again, _ := os.ReadFile(file); string(again) != string(raw) {
		t.Error("the existing file was changed")
	}

	// A relative path becomes absolute, and --json shows no secret either.
	t.Chdir(t.TempDir())
	out, err = cliRun(t, d, keyCmd, "create", "--name", "rel", "--key-file", "rel.key", "--json")
	if err != nil || strings.Contains(out, "dbk_") {
		t.Fatalf("--json: %v\n%s", err, out)
	}
	if abs, _ := filepath.Abs("rel.key"); !strings.Contains(string(mustRead(t, abs)), "dbk_") {
		t.Error("rel.key holds no key")
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
