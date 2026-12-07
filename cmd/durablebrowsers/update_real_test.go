package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

func exeName() string {
	if runtime.GOOS == "windows" {
		return "durablebrowsers.exe"
	}
	return "durablebrowsers"
}

func buildAt(t *testing.T, dir, version string) string {
	t.Helper()
	out := filepath.Join(dir, exeName())
	cmd := exec.Command("go", "build", "-ldflags", "-X main.Version="+version, "-o", out, ".")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", version, err, b)
	}
	return out
}

func buildBroken(t *testing.T, dir string) string {
	t.Helper()
	src := t.TempDir()
	files := map[string]string{
		"go.mod": "module broken\n\ngo 1.22\n",
		"main.go": "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\n" +
			"func main() {\n\tif len(os.Args) > 1 && os.Args[1] == \"version\" {\n\t\tfmt.Println(\"9.9.9\")\n\t\treturn\n\t}\n\tos.Exit(3)\n}\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, exeName())
	cmd := exec.Command("go", "build", "-o", out, ".")
	cmd.Dir = src
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build of the broken binary: %v\n%s", err, b)
	}
	return out
}

// installedDaemon is a binary in a folder of the test's, its daemon on a data folder of the test's and
// port 0, a key, and a profile session signed in by a cookie of the fixture site.
type installedDaemon struct {
	*daemonProc
	exe     string
	key     string
	session string
}

func startInstalled(t *testing.T, version string) *installedDaemon {
	t.Helper()
	site := fixture.Start(t)
	exe := buildAt(t, t.TempDir(), version)
	dir := t.TempDir()

	logs, err := os.OpenFile(filepath.Join(t.TempDir(), "first.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logs.Close() })
	cmd := exec.Command(exe, "serve", "--data", dir, "--port", "0")
	cmd.Stdout, cmd.Stderr = logs, logs
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	first := launch(cmd)
	t.Cleanup(func() {
		stop := exec.Command(exe, "stop", "--data", dir)
		hideWindow(stop)
		if b, err := stop.CombinedOutput(); err != nil && answers(common{data: dir}) {
			t.Errorf("the daemon did not stop: %v\n%s", err, b)
		}
		select {
		case <-first.exited():
		case <-time.After(30 * time.Second):
			first.kill()
		}
	})
	d := &installedDaemon{daemonProc: &daemonProc{t: t, dir: dir, cmd: cmd}, exe: exe}
	d.base = d.waitFor(version)

	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	token := owner.Token()
	var state struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if code := d.call("GET", "/api/v1/state", token, nil, &state); code != 200 || len(state.Workspaces) == 0 {
		t.Fatalf("state: %d %+v", code, state)
	}
	var made struct {
		Secret string `json:"secret"`
	}
	if code := d.call("POST", "/api/v1/workspaces/"+state.Workspaces[0].ID+"/keys", token, map[string]any{"name": "update"}, &made); code != 201 || made.Secret == "" {
		t.Fatalf("key: %d", code)
	}
	d.key = made.Secret
	var session struct {
		ID string `json:"id"`
	}
	// The sign-in sets the cookie and leads to /account, which shows it: a wake loads /account again,
	// signed in only by the cookie.
	if code := d.call("POST", "/api/v1/workspaces/"+state.Workspaces[0].ID+"/sessions", d.key,
		map[string]any{"profile": "shop", "url": site.URL + "/login/submit?user=dw"}, &session); code != 201 || session.ID == "" {
		t.Fatalf("open: %d", code)
	}
	d.session = session.ID
	if got := d.tool(d.key, d.session, "browser_snapshot", nil); !strings.Contains(got, "Signed in as dw") {
		t.Fatalf("after the sign-in:\n%s", got)
	}
	return d
}

func (d *installedDaemon) waitFor(version string) string {
	d.t.Helper()
	c := common{data: d.dir}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if v, ok := daemonVersion(c); ok && v == version {
			base, err := findDaemon(c)
			if err == nil {
				return base
			}
		}
	}
	d.t.Fatalf("no daemon %s answers on %s within 30 s", version, d.dir)
	return ""
}

// The target is always named: the default is the owner's install, which a test never touches.
func (d *installedDaemon) update(path string, extra ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	args := append([]string{"update", "--data", d.dir, "--target", d.exe}, extra...)
	cmd := exec.CommandContext(ctx, d.exe, append(args, path)...)
	hideWindow(cmd)
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func (d *installedDaemon) version() string {
	d.t.Helper()
	v, err := binaryVersion(d.exe)
	if err != nil {
		d.t.Fatal(err)
	}
	return v
}

func TestRealUpdateKeepsASignedInSession(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	d := startInstalled(t, "9.0.1")
	next := buildAt(t, t.TempDir(), "9.0.2")
	before := d.base

	out, err := d.update(next)
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	t.Logf("update said:\n%s", out)
	if got := d.version(); got != "9.0.2" {
		t.Fatalf("version after the update: %s", got)
	}
	d.base = d.waitFor("9.0.2")
	if d.base != before {
		t.Errorf("the new daemon serves on %s, the old one on %s", d.base, before)
	}
	got := d.tool(d.key, d.session, "browser_snapshot", nil)
	if !strings.Contains(got, "woke") || !strings.Contains(got, "Signed in as dw") {
		t.Fatalf("the session after the update:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(d.dir, dbFile+preUpdate)); !os.IsNotExist(err) {
		t.Error("the database's copy is left")
	}
}

func TestRealUpdateRollsBackABinaryThatDoesNotStart(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	d := startInstalled(t, "9.0.1")
	broken := buildBroken(t, t.TempDir())

	out, err := d.update(broken)
	if err == nil || !strings.Contains(out, "ended at its start") || !strings.Contains(out, "Rolled back: 9.0.1 is back and its daemon answers") {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if got := d.version(); got != "9.0.1" {
		t.Fatalf("version after the rollback: %s", got)
	}
	d.base = d.waitFor("9.0.1")
	got := d.tool(d.key, d.session, "browser_snapshot", nil)
	if !strings.Contains(got, "Signed in as dw") {
		t.Fatalf("the session after the rollback:\n%s", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(d.exe))
	for _, e := range entries {
		if e.Name() != exeName() {
			t.Errorf("left beside the binary: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(d.dir, dbFile+preUpdate)); !os.IsNotExist(err) {
		t.Error("the database's copy is left")
	}
}
