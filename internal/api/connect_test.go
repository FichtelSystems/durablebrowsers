package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type connectStep struct {
	Name   string
	OK     bool
	Detail string
}

type connectAnswer struct {
	OK     bool
	Steps  []connectStep
	Target struct {
		ID    string
		Setup struct {
			State     string
			KeyID     string
			KeyName   string
			Workspace string
			KeyAlive  bool
			KeyFile   string
			Skill     bool
		}
	}
	Check *struct {
		OK    bool
		Tools int
	}
}

func (d *daemon) connectCall(method, path string, in any, out any) (int, string) {
	d.t.Helper()
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, _ := http.NewRequest(method, d.url+path, body)
	req.Header.Set("Authorization", "Bearer "+d.owner.Token())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil {
		_ = json.Unmarshal(data, out)
	}
	return res.StatusCode, string(data)
}

func stepNames(steps []connectStep) string {
	var n []string
	for _, s := range steps {
		n = append(n, s.Name)
	}
	return strings.Join(n, ",")
}

func TestConnectSetupAndRemove(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var list struct{ Targets []struct{ ID string } }
	if code, body := d.connectCall("GET", "/api/v1/connect", nil, &list); code != 200 || len(list.Targets) != 2 {
		t.Fatalf("list: %d %s", code, body)
	}

	var a connectAnswer
	code, body := d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default", "tools": "full"}, &a)
	if code != 200 || !a.OK || stepNames(a.Steps) != "key,key file,claude,skill,check" || a.Check == nil || a.Check.Tools != 12 {
		t.Fatalf("setup: %d %s", code, body)
	}
	s := a.Target.Setup
	if s.State != "ours" || !s.KeyAlive || s.KeyName != "Claude Code on Windows" || s.Workspace == "" || !s.Skill ||
		s.KeyFile != filepath.Join(d.dir, "clients", "claude-code.key") {
		t.Errorf("after setup: %+v", s)
	}
	if strings.Contains(body, "dbk_") || strings.Contains(d.connect.CommandLines(), "dbk_") {
		t.Errorf("a secret left the key file: %s\n%s", body, d.connect.CommandLines())
	}
	k, err := d.st.Key(s.KeyID)
	if err != nil || k.Tools != "full" {
		t.Errorf("the key: %+v %v", k, err)
	}
	first := s.KeyID

	var b connectAnswer
	d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default"}, &b)
	if !b.OK || stepNames(b.Steps) != "key,key file,remove,claude,skill,check,old key" || b.Target.Setup.KeyID == first {
		t.Fatalf("again: %+v", b)
	}
	// Claude Code sessions that run now hold the old key: it ends in a day, not at once.
	old, _ := d.st.Key(first)
	if day := time.Until(time.UnixMilli(old.ExpiresAt)); old.RevokedAt != 0 || day < 23*time.Hour || day > 25*time.Hour ||
		!strings.Contains(b.Steps[len(b.Steps)-1].Detail, "ends in 24 h") {
		t.Errorf("the key the file held before: revoked %d, ends in %v; %+v", old.RevokedAt, day, b.Steps[len(b.Steps)-1])
	}

	var c struct {
		OK    bool
		Tools int
	}
	if code, body := d.connectCall("POST", "/api/v1/connect/windows/check", nil, &c); code != 200 || !c.OK || c.Tools != 12 {
		t.Errorf("check: %d %s", code, body)
	}

	var r connectAnswer
	code, body = d.connectCall("DELETE", "/api/v1/connect/windows", nil, &r)
	if code != 200 || !r.OK || stepNames(r.Steps) != "claude,skill,key file,key" || r.Target.Setup.State != "none" {
		t.Fatalf("remove: %d %s", code, body)
	}
	if k, _ := d.st.Key(b.Target.Setup.KeyID); k.RevokedAt == 0 {
		t.Error("remove left the key working")
	}
}

func TestConnectWSLByHand(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var a struct {
		KeyID, KeyFile, Line string
		Steps                []connectStep
	}
	code, body := d.connectCall("POST", "/api/v1/connect/wsl%3AUbuntu/key", map[string]any{"workspace": "default"}, &a)
	if code != 200 || a.KeyID == "" || !strings.HasSuffix(a.KeyFile, "claude-code-wsl-ubuntu.key") || stepNames(a.Steps) != "key,key file" {
		t.Fatalf("%d %s", code, body)
	}
	// The key file's path is quoted where it needs it: a temporary folder of Windows has `\` and `:`, one of Linux nothing.
	if !strings.HasPrefix(a.Line, "claude mcp add --scope user durablebrowsers --env ") || !strings.Contains(a.Line, "DURABLEBROWSERS_KEY_FILE="+a.KeyFile) ||
		!strings.Contains(a.Line, "--env WSLENV=DURABLEBROWSERS_KEY_FILE -- /mnt/c/db/durablebrowsers.exe mcp --client claude-code-wsl-ubuntu") || strings.Contains(a.Line, "dbk_") {
		t.Errorf("line: %s", a.Line)
	}
	if !strings.HasPrefix(string(d.connect.Files[a.KeyFile]), "dbk_") || !d.connect.Private[a.KeyFile] {
		t.Error("the key file")
	}
	// Nothing ran in the distro but wslpath.
	if lines := d.connect.CommandLines(); strings.Contains(lines, "mcp add") {
		t.Errorf("the by-hand flow ran claude:\n%s", lines)
	}
}

func TestConnectRefusals(t *testing.T) {
	d := start(t, t.TempDir(), false)
	for _, c := range []struct {
		method, path string
		in           any
		want         int
	}{
		{"POST", "/api/v1/connect/windows", map[string]any{"workspace": "nope"}, 400},
		{"POST", "/api/v1/connect/windows", map[string]any{}, 400},
		{"POST", "/api/v1/connect/windows", map[string]any{"workspace": "default", "tools": "most"}, 400},
		{"POST", "/api/v1/connect/wsl%3ANope", map[string]any{"workspace": "default"}, 404},
		{"POST", "/api/v1/connect/local", map[string]any{"workspace": "default"}, 404},
		{"POST", "/api/v1/connect/wsl%3AUbuntu%3B%20rm%20-rf%20~/probe", nil, 404},
	} {
		if code, body := d.connectCall(c.method, c.path, c.in, nil); code != c.want {
			t.Errorf("%s %s: %d %s, want %d", c.method, c.path, code, body, c.want)
		}
	}
	release, _ := d.srv.Connect.Hold("windows")
	if code, _ := d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default"}, nil); code != 409 {
		t.Errorf("a second setup: %d", code)
	}
	if code, _ := d.connectCall("DELETE", "/api/v1/connect/windows", nil, nil); code != 409 {
		t.Errorf("a removal during a setup: %d", code)
	}
	release()
	if len(d.connect.Ran) != 0 && strings.Contains(d.connect.CommandLines(), "Nope") {
		t.Error("a target nobody lists reached a command line")
	}
}

func TestConnectReplaceAndUnreadConfig(t *testing.T) {
	d := start(t, t.TempDir(), false)
	config := filepath.Join(d.connect.HomeDir, ".claude.json")
	d.connect.Files[config] = []byte(`{"mcpServers":{"durablebrowsers":{"command":"x","env":{"DURABLEBROWSERS_KEY":"mine"}}}}`)
	var a connectAnswer
	d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default"}, &a)
	if a.OK || stepNames(a.Steps) != "remove" || !strings.Contains(a.Steps[0].Detail, "replace") {
		t.Fatalf("without replace: %+v", a)
	}
	if all, _ := d.st.Keys(); len(all) != 0 {
		t.Error("a refused setup made a key")
	}
	d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default", "replace": true}, &a)
	if !a.OK {
		t.Fatalf("with replace: %+v", a)
	}
	keyID := a.Target.Setup.KeyID

	d.connect.Files[config] = []byte("{broken")
	var r connectAnswer
	d.connectCall("DELETE", "/api/v1/connect/windows", nil, &r)
	if r.OK || stepNames(r.Steps) != "claude" {
		t.Fatalf("remove of an unread config: %+v", r)
	}
	if k, _ := d.st.Key(keyID); k.RevokedAt != 0 || !d.connect.Exists(filepath.Join(d.dir, "clients", "claude-code.key")) {
		t.Error("remove of an unread config revoked the key or deleted its file")
	}
}

func TestConnectFailedSetupRevokesItsKey(t *testing.T) {
	d := start(t, t.TempDir(), false)
	d.connect.FailAdd = true
	var a connectAnswer
	code, body := d.connectCall("POST", "/api/v1/connect/windows", map[string]any{"workspace": "default"}, &a)
	if code != 200 || a.OK || stepNames(a.Steps) != "key,key file,claude" || !strings.Contains(a.Steps[0].Detail, "revoked again") {
		t.Fatalf("%d %s", code, body)
	}
	all, _ := d.st.Keys()
	for _, k := range all {
		if k.RevokedAt == 0 && k.Name == "Claude Code on Windows" {
			t.Error("the key of a failed setup works")
		}
	}
	if d.connect.Exists(filepath.Join(d.dir, "clients", "claude-code.key")) {
		t.Error("the key file of a failed setup stayed")
	}
}
