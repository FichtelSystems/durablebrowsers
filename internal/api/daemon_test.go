package api_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestStateCarriesNeedsYou(t *testing.T) {
	d := start(t, t.TempDir(), false)
	var raw map[string]json.RawMessage
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &raw); code != 200 {
		t.Fatalf("state: %d", code)
	}
	if got := string(raw["needsYou"]); got != `{"handoffs":[],"approvals":[],"quotas":[],"webhooks":[]}` {
		t.Fatalf("needsYou = %s", got)
	}
}

// What the daemon runs is the owner's to read, never a key's.
func TestDaemonRoute(t *testing.T) {
	dir := t.TempDir()
	d := start(t, dir, false)
	d.srv.Browser = func() (string, string) { return "/opt/chrome/chrome", "140.0.0.1" }
	key := d.key("agent")
	var out struct {
		Version, DataDir string
		Browser          struct{ Path, Version string }
	}
	if code := d.call("GET", "/api/v1/daemon", d.owner.Token(), nil, &out); code != 200 {
		t.Fatalf("owner: %d", code)
	}
	abs, _ := filepath.Abs(dir)
	if out.Version != "test" || out.DataDir != abs || out.Browser.Path != "/opt/chrome/chrome" || out.Browser.Version != "140.0.0.1" {
		t.Fatalf("daemon = %+v, want data %s", out, abs)
	}
	if code := d.call("GET", "/api/v1/daemon", key, nil, nil); code != 403 {
		t.Fatalf("key: %d, want 403", code)
	}
	if code := d.call("GET", "/api/v1/daemon", "", nil, nil); code != 401 {
		t.Fatalf("no bearer: %d, want 401", code)
	}
}

func TestDaemonWarmBrowser(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var out struct{ WarmBrowser bool }
	if code := d.call("GET", "/api/v1/daemon", owner, nil, &out); code != 200 || !out.WarmBrowser || !d.h.Warm() {
		t.Fatalf("default: %d %+v, host %v", code, out, d.h.Warm())
	}
	if code := d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"warmBrowser": "no", "embedOrigins": []string{"https://board.test"}}, nil); code != 400 {
		t.Fatalf("a string: %d, want 400", code)
	}
	var both struct {
		WarmBrowser  bool
		EmbedOrigins []string
	}
	if code := d.call("GET", "/api/v1/daemon", owner, nil, &both); code != 200 || !both.WarmBrowser || len(both.EmbedOrigins) != 0 {
		t.Fatalf("a refused patch changed something: %+v", both)
	}
	if code := d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"warmBrowser": false}, &out); code != 200 || out.WarmBrowser || d.h.Warm() {
		t.Fatalf("off: %d %+v, host %v", code, out, d.h.Warm())
	}
	if v, ok, err := d.st.DaemonSetting("warmBrowser"); err != nil || !ok || v != "false" {
		t.Fatalf("stored: %q %v %v", v, ok, err)
	}
	if code := d.call("PATCH", "/api/v1/daemon", d.key("agent"), map[string]any{"warmBrowser": true}, nil); code != 403 {
		t.Fatalf("a key: %d, want 403", code)
	}
	if code := d.call("PATCH", "/api/v1/daemon", owner, map[string]any{"warmBrowser": nil}, &out); code != 200 || !out.WarmBrowser || !d.h.Warm() {
		t.Fatalf("null: %d %+v, host %v", code, out, d.h.Warm())
	}
	if _, ok, _ := d.st.DaemonSetting("warmBrowser"); ok {
		t.Error("null left the setting stored")
	}
}

func TestWorkspaceSetAndDefaults(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	type answer struct {
		Set      json.RawMessage
		Defaults struct {
			Motion string
			Limits struct{ CurrentFor string }
		}
		Settings struct{ Motion string }
	}
	var ws answer
	if code := d.call("GET", "/api/v1/workspaces/default", owner, nil, &ws); code != 200 {
		t.Fatalf("get: %d", code)
	}
	if string(ws.Set) != `{}` || ws.Defaults.Motion != "page" || ws.Defaults.Limits.CurrentFor != "30m" {
		t.Fatalf("fresh: set %s defaults %+v", ws.Set, ws.Defaults)
	}
	patch := json.RawMessage(`{"settings": {"motion": "off", "limits": {"maxLive": 3}}}`)
	if code := d.call("PATCH", "/api/v1/workspaces/default", owner, patch, &ws); code != 200 {
		t.Fatalf("patch: %d", code)
	}
	var set map[string]any
	if err := json.Unmarshal(ws.Set, &set); err != nil || set["motion"] != "off" || set["limits"].(map[string]any)["maxLive"] != float64(3) {
		t.Fatalf("set = %s", ws.Set)
	}
	if ws.Settings.Motion != "off" || ws.Defaults.Motion != "page" {
		t.Fatalf("in force %q, default %q", ws.Settings.Motion, ws.Defaults.Motion)
	}
	reset := json.RawMessage(`{"settings": {"motion": null}}`)
	if code := d.call("PATCH", "/api/v1/workspaces/default", owner, reset, &ws); code != 200 {
		t.Fatalf("reset: %d", code)
	}
	set = nil
	_ = json.Unmarshal(ws.Set, &set)
	if _, still := set["motion"]; still || ws.Settings.Motion != "page" || set["limits"] == nil {
		t.Fatalf("after the reset: set = %s, motion %q", ws.Set, ws.Settings.Motion)
	}
}
