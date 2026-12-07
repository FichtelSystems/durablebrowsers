package tools

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestUploadJunctionStaysInItsFolder(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	g.browser().Change(func() { g.browser().Kinds[cdptest.NodeLink] = "file" })
	allowed, other := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(allowed, "j")
	cmd := exec.Command("cmd", "/c", "mklink", "/J", junction, other)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v %s", err, out)
	}
	setting, _ := json.Marshal(map[string]any{"uploadFolders": []string{allowed}})
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return string(setting), nil }); err != nil {
		t.Fatal(err)
	}
	args, _ := json.Marshal(map[string]any{"ref": "e3", "paths": []string{filepath.Join(junction, "secret.txt")}})
	if res := g.call("browser_upload", string(args)); !res.IsError || res.Text != notInFolder {
		t.Errorf("a junction out of the folder: %+v", res)
	}
	// An allowed folder that is itself a junction is where it leads.
	setting, _ = json.Marshal(map[string]any{"uploadFolders": []string{junction}})
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return string(setting), nil }); err != nil {
		t.Fatal(err)
	}
	if res := g.call("browser_upload", string(args)); res.IsError {
		t.Errorf("a file in a folder that is a junction: %+v", res)
	}
}
