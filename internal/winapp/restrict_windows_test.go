//go:build windows

package winapp

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRestrictFileClosesTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "k")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestrictFile(path); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("icacls.exe", path).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	for _, who := range []string{"Everyone", `BUILTIN\Users`, "Authenticated Users"} {
		if strings.Contains(string(out), who) {
			t.Fatalf("%s still has access:\n%s", who, out)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "x" {
		t.Errorf("the user cannot read it: %v", err)
	}
}

func TestRestrictDirClosesTheFolder(t *testing.T) {
	dir := t.TempDir()
	if err := RestrictDir(dir); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("icacls.exe", dir).CombinedOutput()
	if err != nil {
		t.Fatal(err, string(out))
	}
	for _, who := range []string{"Everyone", `BUILTIN\Users`, "Authenticated Users"} {
		if strings.Contains(string(out), who) {
			t.Fatalf("%s still has access:\n%s", who, out)
		}
	}
}
