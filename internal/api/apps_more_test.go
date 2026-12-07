package api_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestAppMayNotWidenWhatAPageReaches(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	for _, patch := range []struct {
		body, field string
		code        int
	}{
		{`{"settings": {"allowSchemes": ["file"]}}`, "settings.allowSchemes", 403},
		{`{"settings": {"allowSchemes": null}}`, "settings.allowSchemes", 403},
		{`{"settings": {"retention": {"diskQuota": "none"}}}`, "settings.retention.diskQuota", 403},
		{`{"settings": {"uploadFolders": ["C:\\Users"]}}`, "settings.uploadFolders", 403},
		{`{"settings": {"uploadFolders": null}}`, "settings.uploadFolders", 403},
		{`{"name": "p2", "settings": {"motion": "off", "allowSchemes": ["file"]}}`, "settings.allowSchemes", 403},
		// The last of a member given twice is the one JSON keeps: both are refused.
		{`{"settings": {"allowSchemes": ["file"], "allowSchemes": null}}`, "settings.allowSchemes", 403},
		{`{"settings": {"allowSchemes": null, "allowSchemes": ["file"]}}`, "settings.allowSchemes", 403},
		// A member is named exactly: another case is no setting at all.
		{`{"settings": {"AllowSchemes": ["file"]}}`, "settings.AllowSchemes", 400},
		{`{"settings": {"retention": {"DiskQuota": "none"}}}`, "settings.retention.DiskQuota", 400},
	} {
		var refused struct {
			Error struct{ Code, Message, Field string }
		}
		code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, app.Secret, json.RawMessage(patch.body), &refused)
		if code != patch.code || !strings.Contains(refused.Error.Message, patch.field) {
			t.Errorf("the app patches %s: %d %+v, want %d naming %s", patch.body, code, refused, patch.code, patch.field)
		}
	}
	// What the owner set there, the app cannot reset with the rest.
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, d.owner.Token(), json.RawMessage(`{"settings": {"retention": {"diskQuota": "2GB"}}}`), nil); code != 200 {
		t.Fatalf("the owner sets a quota: %d", code)
	}
	for _, body := range []string{`{"settings": null}`, `{"settings": {"retention": null}}`} {
		if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, app.Secret, json.RawMessage(body), nil); code != 403 {
			t.Errorf("the app resets the owner's quota with %s: %d", body, code)
		}
	}
	folders, _ := json.Marshal(map[string]any{"settings": map[string]any{"uploadFolders": []string{t.TempDir()}}})
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, d.owner.Token(), json.RawMessage(folders), nil); code != 200 {
		t.Fatalf("the owner sets upload folders: %d", code)
	}
	for _, body := range []string{`{"settings": null}`, `{"settings": {"uploadFolders": null}}`, string(folders)} {
		var refused struct{ Error struct{ Message string } }
		if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, app.Secret, json.RawMessage(body), &refused); code != 403 || !strings.Contains(refused.Error.Message, "settings.") {
			t.Errorf("the app touches the owner's upload folders with %s: %d %+v", body, code, refused)
		}
	}
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, d.owner.Token(), json.RawMessage(`{"settings": {"uploadFolders": null}}`), nil); code != 200 {
		t.Errorf("the owner resets upload folders: %d", code)
	}
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws.ID, app.Secret, json.RawMessage(`{"settings": {"motion": "off"}}`), nil); code != 200 {
		t.Errorf("the app changes another setting: %d", code)
	}
	var detail struct {
		Settings struct{ AllowSchemes []string }
	}
	d.call("GET", "/api/v1/workspaces/"+ws.ID, app.Secret, nil, &detail)
	if len(detail.Settings.AllowSchemes) != 0 {
		t.Errorf("the app's workspace allows %v", detail.Settings.AllowSchemes)
	}
	x := d.openIn(app.Secret, ws.ID, map[string]string{})
	token := "file:///" + filepath.ToSlash(filepath.Join(d.dir, "owner.token"))
	var res struct {
		Text    string
		IsError bool
	}
	if code := d.call("POST", "/api/v1/sessions/"+x+"/tools/browser_navigate", app.Secret, map[string]string{"url": token}, &res); code != 200 ||
		!res.IsError || strings.Contains(res.Text, d.owner.Token()) {
		t.Errorf("the app's session opens the owner's token: %d %+v", code, res.IsError)
	}
}

func TestWorkspaceNames(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	var bad struct{ Error struct{ Code, Field string } }
	if code := d.call("POST", "/api/v1/workspaces", app.Secret, map[string]string{"name": "Default"}, &bad); code != 400 || bad.Error.Field != "name" {
		t.Errorf("an app takes default: %d %+v", code, bad)
	}
	for _, auth := range []string{owner, app.Secret} {
		if code := d.call("POST", "/api/v1/workspaces", auth, map[string]string{"name": "ws_x"}, &bad); code != 400 || bad.Error.Field != "name" {
			t.Errorf("a name like an id: %d %+v", code, bad)
		}
	}
	shop := d.workspace(owner, "shop")
	if code := d.call("POST", "/api/v1/workspaces", app.Secret, map[string]string{"name": "shop"}, &bad); code != 409 || bad.Error.Code != "exists" {
		t.Errorf("an app takes the owner's name: %d %+v", code, bad)
	}
	mine := d.workspace(app.Secret, "p1")
	for _, c := range []struct {
		auth, ws, name string
	}{{owner, shop.ID, "ws_y"}, {app.Secret, mine.ID, "ws_y"}, {app.Secret, mine.ID, "default"}} {
		if code := d.call("PATCH", "/api/v1/workspaces/"+c.ws, c.auth, map[string]string{"name": c.name}, &bad); code != 400 || bad.Error.Field != "name" {
			t.Errorf("a rename to %s: %d %+v", c.name, code, bad)
		}
	}
	if code := d.call("GET", "/api/v1/workspaces/ws_nowhere", owner, nil, nil); code != 404 {
		t.Errorf("an id of no workspace: %d", code)
	}
}

func TestAppSocketsAndPurges(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	foreign := d.openIn(owner, "default", map[string]string{"profile": "gitlab"})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// A page cannot read a refused upgrade: the socket opens and closes 4404.
	c, code, err := d.socket("/api/v1/sessions/"+foreign+"/live", app.Secret)
	if err != nil {
		t.Fatalf("the app on another's live socket: %d %v", code, err)
	}
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != 4404 {
		t.Errorf("the app on another's live socket: %v", err)
	}
	c.CloseNow()
	var profiles struct{ Profiles []struct{ ID, Name string } }
	d.call("GET", "/api/v1/workspaces/default/profiles", owner, nil, &profiles)
	if len(profiles.Profiles) != 1 {
		t.Fatalf("the owner's profiles: %+v", profiles)
	}
	p := profiles.Profiles[0].ID
	if code := d.call("DELETE", "/api/v1/profiles/"+p, owner, nil, nil); code != 204 {
		t.Fatalf("trash: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+p+"?purge=1", app.Secret, nil, nil); code != 404 {
		t.Errorf("the app purges the owner's profile: %d", code)
	}

	ws := d.workspace(app.Secret, "p1")
	own := d.openIn(app.Secret, ws.ID, map[string]string{})
	state, _, err := d.socket("/api/v1/state/socket", app.Secret)
	if err != nil {
		t.Fatal(err)
	}
	defer state.CloseNow()
	if _, _, err := state.Read(ctx); err != nil {
		t.Fatal(err)
	}
	live, _, err := d.socket("/api/v1/sessions/"+own+"/live", app.Secret)
	if err != nil {
		t.Fatal(err)
	}
	defer live.CloseNow()
	if code := d.call("DELETE", "/api/v1/keys/"+app.Key.ID, owner, nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	for name, c := range map[string]*websocket.Conn{"state": state, "live": live} {
		for {
			if _, _, err := c.Read(ctx); err != nil {
				if websocket.CloseStatus(err) != 4401 {
					t.Errorf("the app's %s socket after its revoke: %v", name, err)
				}
				break
			}
		}
	}
}

func TestAppDeletePurgesItsProfiles(t *testing.T) {
	d := start(t, t.TempDir(), false)
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	d.openIn(app.Secret, ws.ID, map[string]string{"profile": "shop"})
	d.mu.Lock()
	dirs := append([]string{}, d.dirs...)
	d.mu.Unlock()
	if len(dirs) == 0 {
		t.Fatal("no profile folder")
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(filepath.Join(dir, "Default"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if code := d.call("DELETE", "/api/v1/workspaces/"+ws.ID, app.Secret, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	deadline := time.Now().Add(30 * time.Second)
	for _, dir := range dirs {
		for {
			if _, err := os.Stat(dir); os.IsNotExist(err) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the profile folder %s is still there", dir)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	var trash struct{ Profiles []struct{ ID string } }
	for time.Now().Before(deadline) {
		trash.Profiles = nil
		d.call("GET", "/api/v1/workspaces/"+ws.ID+"/profiles?trashed=1", d.owner.Token(), nil, &trash)
		if len(trash.Profiles) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Errorf("the trash of the deleted workspace still holds %+v", trash.Profiles)
}

func TestAppStateShowsItsOwnLimits(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	d.openIn(owner, "default", map[string]string{})
	d.openIn(owner, "default", map[string]string{})
	app := d.appKey("softpipe", map[string]int{"maxLive": 2})
	ws := d.workspace(app.Secret, "p1")
	d.openIn(app.Secret, ws.ID, map[string]string{})
	var st struct{ Limits struct{ MaxLive, Live int } }
	if code := d.call("GET", "/api/v1/state", app.Secret, nil, &st); code != 200 || st.Limits.Live != 1 || st.Limits.MaxLive != 2 {
		t.Errorf("the app's limits: %d %+v", code, st.Limits)
	}
	if code := d.call("GET", "/api/v1/state", owner, nil, &st); code != 200 || st.Limits.Live != 3 || st.Limits.MaxLive != 4 {
		t.Errorf("the owner's limits: %d %+v", code, st.Limits)
	}
}
