package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeEnv(path string, err error) doctorEnv {
	return doctorEnv{
		FindChrome:    func() (string, error) { return path, err },
		ChromeVersion: func(string) string { return "126.0.1.2" },
	}
}

func byName(rs []result, name string) result {
	for _, r := range rs {
		if r.Name == name {
			return r
		}
	}
	return result{}
}

func portOf(t *testing.T, raw string) int {
	t.Helper()
	u, _ := url.Parse(raw)
	p, _ := strconv.Atoi(u.Port())
	return p
}

func TestDoctorNamesAMissingChrome(t *testing.T) {
	rs := runDoctor(context.Background(), common{data: t.TempDir(), port: freePort(t)}, fakeEnv("", errors.New("none")))
	b := byName(rs, "browser")
	if b.Status != statusFail || !strings.Contains(b.Fix, "DURABLEBROWSERS_CHROME") && !strings.Contains(b.Fix, "install Google Chrome") {
		t.Errorf("a missing Chrome: %+v", b)
	}
	var out bytes.Buffer
	if printResults(&out, rs) != 1 {
		t.Errorf("one failure expected:\n%s", out.String())
	}
}

func TestDoctorFindsChromeAndAFreePort(t *testing.T) {
	rs := runDoctor(context.Background(), common{data: t.TempDir(), port: freePort(t)}, fakeEnv("/x/chrome", nil))
	if b := byName(rs, "browser"); b.Status != statusOK || !strings.Contains(b.Detail, "126.0.1.2") {
		t.Errorf("browser: %+v", b)
	}
	if p := byName(rs, "port"); p.Status != statusInfo || !strings.Contains(p.Fix, "serve") {
		t.Errorf("a free port: %+v", p)
	}
	if m := byName(rs, "mcp"); m.Status != statusInfo {
		t.Errorf("mcp with no daemon: %+v", m)
	}
	if printResults(&bytes.Buffer{}, rs) != 0 {
		t.Error("no daemon is not a failure")
	}
}

func TestDoctorNamesATakenPort(t *testing.T) {
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	rs := runDoctor(context.Background(), common{data: t.TempDir(), port: portOf(t, other.URL)}, fakeEnv("/x/chrome", nil))
	p := byName(rs, "port")
	if p.Status != statusFail || !strings.Contains(p.Detail, "taken") || !strings.Contains(p.Fix, "--port") {
		t.Errorf("a taken port: %+v", p)
	}
	if m := byName(rs, "mcp"); m.Status != statusInfo {
		t.Errorf("mcp must not be asked of a stranger: %+v", m)
	}
}

func TestDoctorReachesMCPOfADaemon(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"version":"9.9.9"}`))
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	d := httptest.NewServer(mux)
	defer d.Close()
	rs := runDoctor(context.Background(), common{data: t.TempDir(), port: portOf(t, d.URL)}, fakeEnv("/x/chrome", nil))
	if p := byName(rs, "port"); p.Status != statusOK || !strings.Contains(p.Detail, "9.9.9") {
		t.Errorf("port: %+v", p)
	}
	if m := byName(rs, "mcp"); m.Status != statusOK {
		t.Errorf("mcp: %+v", m)
	}
}

func TestDoctorMCPInTheWay(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"version":"9.9.9"}`))
	})
	d := httptest.NewServer(mux)
	defer d.Close()
	rs := runDoctor(context.Background(), common{data: t.TempDir(), port: portOf(t, d.URL)}, fakeEnv("/x/chrome", nil))
	if m := byName(rs, "mcp"); m.Status != statusFail || m.Fix == "" {
		t.Errorf("mcp: %+v", m)
	}
}

// A Claude Code with the line and without the skill is named, with how to install it; one without a line is not.
func TestDoctorNamesAClientWithoutTheSkill(t *testing.T) {
	var targets []connectTarget
	if err := json.Unmarshal([]byte(`[
		{"id": "windows", "name": "Windows", "setup": {"state": "ours", "skill": true}},
		{"id": "wsl:Ubuntu", "name": "WSL Ubuntu", "distro": "Ubuntu", "setup": {"state": "other", "skill": false}},
		{"id": "wsl:Debian", "name": "WSL Debian", "distro": "Debian", "setup": {"state": "none"}}]`), &targets); err != nil {
		t.Fatal(err)
	}
	env := fakeEnv("/x/chrome", nil)
	env.Clients = func(common) ([]connectTarget, error) { return targets, nil }
	rs := checkClients(common{}, "http://127.0.0.1:1", env)
	if len(rs) != 2 || rs[0].Status != statusOK || !strings.Contains(rs[0].Detail, "Windows") {
		t.Fatalf("the clients: %+v", rs)
	}
	if r := rs[1]; r.Status != statusInfo || !strings.Contains(r.Detail, "WSL Ubuntu") || !strings.Contains(r.Detail, "not the durablebrowsers skill") ||
		!strings.Contains(r.Fix, "durablebrowsers connect claude --wsl Ubuntu") {
		t.Errorf("a line without the skill: %+v", r)
	}
	env.Clients = func(common) ([]connectTarget, error) { return targets[2:], nil }
	if rs := checkClients(common{}, "http://127.0.0.1:1", env); len(rs) != 1 || rs[0].Status != statusInfo || !strings.Contains(rs[0].Fix, "connect claude") {
		t.Errorf("no line anywhere: %+v", rs)
	}
	env.Clients = func(common) ([]connectTarget, error) { return nil, errors.New("no daemon") }
	if rs := checkClients(common{}, "http://127.0.0.1:1", env); len(rs) != 1 || rs[0].Status != statusInfo {
		t.Errorf("not asked: %+v", rs)
	}
	if rs := checkClients(common{}, "", env); len(rs) != 0 {
		t.Errorf("no daemon is asked nothing: %+v", rs)
	}
}

func TestDoctorDataFolder(t *testing.T) {
	dir := t.TempDir()
	if r := checkData(common{data: dir}); r.Status != statusOK {
		t.Errorf("a folder: %+v", r)
	}
	if r := checkData(common{data: filepath.Join(dir, "new")}); r.Status != statusInfo {
		t.Errorf("a folder to be made: %+v", r)
	}
	if r := checkData(common{data: filepath.Join(dir, "a", "b")}); r.Status != statusFail {
		t.Errorf("no parent: %+v", r)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r := checkData(common{data: file}); r.Status != statusFail {
		t.Errorf("a file: %+v", r)
	}
}

func TestChromeVersionReadsTheFolderNotTheBrowser(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "Locales"), 0o700)
	os.Mkdir(filepath.Join(dir, "126.0.6478.127"), 0o700)
	if v := chromeVersion(filepath.Join(dir, "chrome.exe")); v != "126.0.6478.127" {
		t.Errorf("version %q", v)
	}
	if v := chromeVersion(filepath.Join(t.TempDir(), "chrome")); v != "" {
		t.Errorf("version %q", v)
	}
}

func TestPasteLinesCarryTheLabel(t *testing.T) {
	s := pasteLines("http://127.0.0.1:4330", "SECRET", "cursor", "")
	for _, want := range []string{"/mcp/c/cursor", "claude mcp add --transport http", "mcpServers", "Bearer SECRET", "--client cursor", "Durable-Project: $PWD"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	bridge := strings.Index(s, "claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<file with the key> -- durablebrowsers mcp --client cursor")
	if bridge < 0 || bridge > strings.Index(s, "--transport http") || bridge > strings.Index(s, "mcpServers") {
		t.Errorf("the bridge line comes first:\n%s", s)
	}
	f := pasteLines("http://127.0.0.1:4330", "", "cursor", "/k/my key")
	if strings.Contains(f, "SECRET") || !strings.Contains(f, `DURABLEBROWSERS_KEY_FILE="/k/my key" --`) {
		t.Errorf("a key file is named, no secret:\n%s", f)
	}
	if strings.Contains(firstStart("http://127.0.0.1:4330", "/d", true), "SECRET") {
		t.Error("the first start never holds a key")
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
