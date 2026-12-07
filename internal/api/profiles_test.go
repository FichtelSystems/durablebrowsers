package api_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
)

type profileOut struct {
	ID        string
	Name      string
	TrashedAt int64
	Settings  struct{ Device string }
	HeldBy    *struct{ Session, Client string }
}

type errOut struct {
	Error struct{ Code, Message, Field string }
}

func callAs(method, url, key, client, body string, out any) int {
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set(mcpserver.ClientHeader, client)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	_ = json.NewDecoder(res.Body).Decode(out)
	return res.StatusCode
}

const profiles = "/api/v1/workspaces/default/profiles"

func TestProfileRoutes(t *testing.T) {
	dir := t.TempDir()
	d := start(t, dir, false)
	owner := d.owner.Token()

	var shop profileOut
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop", "settings": map[string]any{"device": "iphone 15"}}, &shop); code != 201 || shop.Name != "shop" || shop.Settings.Device != "iPhone 15" {
		t.Fatalf("create: %d %+v", code, shop)
	}
	var bad errOut
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop"}, &bad); code != 409 || bad.Error.Code != "exists" {
		t.Errorf("a second shop: %d %+v", code, bad)
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": "x", "settings": map[string]any{"device": "no such thing"}}, &bad); code != 400 || bad.Error.Field != "settings.device" {
		t.Errorf("a wrong device: %d %+v", code, bad)
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": " "}, &bad); code != 400 {
		t.Errorf("an empty name: %d", code)
	}

	var list struct{ Profiles []profileOut }
	if code := d.call("GET", profiles, owner, nil, &list); code != 200 || len(list.Profiles) != 1 || list.Profiles[0].ID != shop.ID {
		t.Fatalf("list: %d %+v", code, list)
	}

	var renamed profileOut
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"name": "store", "settings": map[string]any{"device": nil}}, &renamed); code != 200 || renamed.Name != "store" || renamed.Settings.Device != "" {
		t.Fatalf("patch: %d %+v", code, renamed)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"colour": "red"}, &bad); code != 400 || bad.Error.Field != "colour" {
		t.Errorf("an unknown member: %d %+v", code, bad)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"settings": map[string]any{"size": 3}}, &bad); code != 400 {
		t.Errorf("an unknown setting: %d", code)
	}

	var x struct{ ID, State string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]string{"profile": "store"}, &x); code != 201 || x.State != "live" {
		t.Fatalf("open: %d %+v", code, x)
	}
	d.call("GET", profiles, owner, nil, &list)
	if h := list.Profiles[0].HeldBy; h == nil || h.Session != x.ID {
		t.Errorf("held by: %+v", h)
	}
	folder := filepath.Join(dir, "profiles", shop.ID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	if code := d.call("DELETE", "/api/v1/profiles/"+shop.ID+"?purge=1", owner, nil, &bad); code != 409 || bad.Error.Code != "not_trashed" {
		t.Errorf("a purge outside the trash: %d %+v", code, bad)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+shop.ID, owner, nil, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if s := d.state(owner); len(s.Sessions) != 0 {
		t.Errorf("the delete left sessions: %+v", s.Sessions)
	}
	d.call("GET", profiles, owner, nil, &list)
	if len(list.Profiles) != 0 {
		t.Errorf("the list after the delete: %+v", list)
	}
	var trash struct{ Profiles []profileOut }
	if d.call("GET", profiles+"?trashed=1", owner, nil, &trash); len(trash.Profiles) != 1 || trash.Profiles[0].TrashedAt == 0 || trash.Profiles[0].HeldBy != nil {
		t.Errorf("the trash: %+v", trash)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"name": "again"}, &bad); code != 409 || bad.Error.Code != "trashed" {
		t.Errorf("a change in the trash: %d %+v", code, bad)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Errorf("the trash took the folder: %v", err)
	}

	var second profileOut
	if code := d.call("POST", profiles, owner, map[string]any{"name": "store"}, &second); code != 201 {
		t.Fatalf("the name after the trash: %d", code)
	}
	if code := d.call("POST", "/api/v1/profiles/"+shop.ID+"/restore", owner, nil, &bad); code != 409 || bad.Error.Code != "exists" {
		t.Errorf("restore under a taken name: %d %+v", code, bad)
	}
	d.call("PATCH", "/api/v1/profiles/"+second.ID, owner, map[string]any{"name": "other"}, nil)
	var back profileOut
	if code := d.call("POST", "/api/v1/profiles/"+shop.ID+"/restore", owner, nil, &back); code != 200 || back.TrashedAt != 0 || back.Name != "store" {
		t.Errorf("restore: %d %+v", code, back)
	}

	// Purge: trash again, then delete for good.
	d.call("DELETE", "/api/v1/profiles/"+shop.ID, owner, nil, nil)
	if code := d.call("DELETE", "/api/v1/profiles/"+shop.ID+"?purge=1", owner, nil, nil); code != 204 {
		t.Fatalf("purge: %d", code)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder after the purge: %v", err)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+shop.ID, owner, nil, nil); code != 404 {
		t.Errorf("a purged profile: %d", code)
	}
}

func TestProfileRoutesAndKeys(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	key := d.key("claude")
	var p profileOut
	if code := d.call("POST", profiles, key, map[string]string{"name": "shop"}, &p); code != 201 {
		t.Fatalf("a key makes a profile: %d", code)
	}
	if code := d.call("GET", profiles, key, nil, nil); code != 200 {
		t.Errorf("a key lists: %d", code)
	}
	for _, c := range [][2]string{{"PATCH", ""}, {"DELETE", ""}, {"POST", "/restore"}} {
		if code := d.call(c[0], "/api/v1/profiles/"+p.ID+c[1], key, map[string]string{}, nil); code != 403 {
			t.Errorf("%s as a key: %d", c[0], code)
		}
	}
	var other struct{ ID string }
	d.call("POST", "/api/v1/workspaces", owner, map[string]string{"name": "other"}, &other)
	if code := d.call("GET", "/api/v1/workspaces/other/profiles", key, nil, nil); code != 404 {
		t.Errorf("a key lists another workspace's profiles: %d", code)
	}
	if code := d.call("GET", profiles, "", nil, nil); code != 401 {
		t.Errorf("without a key: %d", code)
	}
}

func TestTrashOfADeletedWorkspace(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	var ws struct{ ID string }
	d.call("POST", "/api/v1/workspaces", owner, map[string]string{"name": "shop"}, &ws)
	var made profileOut
	if code := d.call("POST", "/api/v1/workspaces/shop/profiles", owner, map[string]string{"name": "login"}, &made); code != 201 {
		t.Fatalf("create: %d", code)
	}
	key := d.key("claude")
	if code := d.call("DELETE", "/api/v1/workspaces/"+ws.ID, owner, nil, nil); code != 204 {
		t.Fatalf("delete workspace: %d", code)
	}
	path := "/api/v1/workspaces/" + ws.ID + "/profiles?trashed=1"
	var list struct{ Profiles []profileOut }
	if code := d.call("GET", path, owner, nil, &list); code != 200 || len(list.Profiles) != 1 || list.Profiles[0].ID != made.ID {
		t.Errorf("the trash of a deleted workspace: %d %+v", code, list)
	}
	if code := d.call("GET", path, key, nil, nil); code != 404 {
		t.Errorf("a key of another workspace lists it: %d", code)
	}
	if code := d.call("GET", "/api/v1/workspaces/"+ws.ID+"/profiles", owner, nil, nil); code != 404 {
		t.Errorf("the live list of a deleted workspace: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+made.ID+"?purge=1", owner, nil, nil); code != 204 {
		t.Errorf("purge from a deleted workspace: %d", code)
	}
}

func TestTwoOpensOfOneProfileAtOnce(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	var made profileOut
	d.call("POST", profiles, key, map[string]string{"name": "shop"}, &made)

	const clients = 6
	codes := make([]int, clients)
	ids := make([]string, clients)
	fails := make([]errOut, clients)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Go(func() {
			var x struct {
				ID    string
				Error struct{ Code, Message, Field string }
			}
			codes[i] = callAs("POST", d.url+"/api/v1/workspaces/default/sessions", key, "worker-"+string(rune('a'+i)), `{"profile": "shop"}`, &x)
			ids[i], fails[i].Error = x.ID, x.Error
		})
	}
	wg.Wait()
	made201, held := 0, ""
	for i, code := range codes {
		switch code {
		case 201:
			made201++
			held = ids[i]
		case 409:
			if fails[i].Error.Code != "in_use" {
				t.Errorf("client %d: 409 %+v", i, fails[i])
			}
		default:
			t.Errorf("client %d: %d", i, code)
		}
	}
	if made201 != 1 {
		t.Fatalf("%d clients got the profile: %v", made201, codes)
	}
	for i, f := range fails {
		if codes[i] == 409 && !strings.Contains(f.Error.Message, held) {
			t.Errorf("the answer does not name the session %s: %s", held, f.Error.Message)
		}
	}
	if s := d.state(d.owner.Token()); len(s.Sessions) != 1 {
		t.Errorf("sessions: %+v", s.Sessions)
	}
	var list struct{ Profiles []profileOut }
	d.call("GET", profiles, key, nil, &list)
	if len(list.Profiles) != 1 || list.Profiles[0].HeldBy == nil || list.Profiles[0].HeldBy.Session != held {
		t.Errorf("the profile list: %+v", list)
	}
}
