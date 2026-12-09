package api_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome/cfttest"
)

type browsersOut struct {
	Installed *struct{ Name, Path, Version string }
	Builds    []struct {
		Version, Path string
		SizeBytes     int64
		Profiles      []struct {
			ID, Name string
			Trashed  bool
		}
		Live []string
	}
	Platform string
}

type sessionBrowserOut struct {
	ID, State, Reason string
	Browser           *struct {
		Name, Version string
		Pinned        bool
	}
}

func TestBrowserRoutes(t *testing.T) {
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	dir := t.TempDir()
	d := start(t, dir, false)
	d.srv.Browser = func() (string, string) {
		return `C:\Program Files\Google\Chrome\Application\chrome.exe`, "158.0.8127.108"
	}
	owner := d.owner.Token()

	var list browsersOut
	if code := d.call("GET", "/api/v1/browsers", owner, nil, &list); code != 200 || list.Installed == nil || list.Installed.Name != "Chrome" ||
		list.Installed.Version != "158.0.8127.108" || len(list.Builds) != 0 || list.Platform != chrome.Platform() {
		t.Fatalf("browsers: %d %+v", code, list)
	}
	var made struct {
		Build struct{ Version, Path string }
		Fresh bool
	}
	if code := d.call("POST", "/api/v1/browsers", owner, map[string]any{"version": "131"}, &made); code != 201 || !made.Fresh || made.Build.Version != "131.0.6778.85" {
		t.Fatalf("install: %d %+v", code, made)
	}
	if code := d.call("POST", "/api/v1/browsers", owner, map[string]any{"version": "131.0.6778.85"}, &made); code != 200 || made.Fresh {
		t.Errorf("install again: %d %+v", code, made)
	}
	var bad errOut
	for in, want := range map[string]int{"latest": 400, "99": 404, "131.0.0.1": 404} {
		if code := d.call("POST", "/api/v1/browsers", owner, map[string]any{"version": in}, &bad); code != want {
			t.Errorf("install %q: %d %+v, want %d", in, code, bad, want)
		}
	}

	// A profile pins an installed build, a full one only.
	var shop profileOut
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop", "settings": map[string]any{"browser": "130.0.6723.116"}}, &bad); code != 400 || bad.Error.Field != "settings.browser" || !strings.Contains(bad.Error.Message, "browsers install 130.0.6723.116") {
		t.Errorf("a pin on a build that is not installed: %d %+v", code, bad)
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop", "mode": "light", "settings": map[string]any{"browser": "131.0.6778.85"}}, &bad); code != 400 || bad.Error.Field != "settings.browser" {
		t.Errorf("a pin on a light profile: %d %+v", code, bad)
	}
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop", "settings": map[string]any{"browser": "131.0.6778.85"}}, &shop); code != 201 {
		t.Fatalf("a pinned profile: %d %+v", code, shop)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"mode": "light"}, &bad); code != 400 || bad.Error.Field != "settings.browser" {
		t.Errorf("a pinned profile made light: %d %+v", code, bad)
	}
	var x sessionBrowserOut
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]any{"profile": "shop"}, &x); code != 201 {
		t.Fatalf("a session on it: %d %+v", code, x)
	}
	if code := d.call("GET", "/api/v1/sessions/"+x.ID, owner, nil, &x); code != 200 || x.Browser == nil || x.Browser.Name != "Chrome for Testing" ||
		x.Browser.Version != "131.0.6778.85" || !x.Browser.Pinned {
		t.Fatalf("its browser: %d %+v %+v", code, x, x.Browser)
	}
	if code := d.call("GET", "/api/v1/browsers", owner, nil, &list); code != 200 || len(list.Builds) != 1 || len(list.Builds[0].Profiles) != 1 ||
		list.Builds[0].Profiles[0].Name != "shop" || strings.Join(list.Builds[0].Live, ",") != x.ID || list.Builds[0].SizeBytes == 0 {
		t.Errorf("browsers with a pin: %d %+v", code, list)
	}
	if code := d.call("DELETE", "/api/v1/browsers/131.0.6778.85", owner, nil, &bad); code != 409 || bad.Error.Code != "in_use" || !strings.Contains(bad.Error.Message, "session "+x.ID) {
		t.Errorf("remove a build a browser runs on: %d %+v", code, bad)
	}

	// The pin goes: the next call replaces the browser with the installed Chrome.
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"settings": map[string]any{"browser": nil}}, &shop); code != 200 {
		t.Fatalf("unpin: %d", code)
	}
	if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_snapshot", owner, map[string]any{}, nil); code != 200 {
		t.Fatalf("a call after the pin went: %d", code)
	}
	if code := d.call("GET", "/api/v1/sessions/"+x.ID, owner, nil, &x); code != 200 || x.Browser == nil || x.Browser.Pinned || x.Browser.Name != "Chrome" {
		t.Errorf("its browser after the pin went: %d %+v %+v", code, x, x.Browser)
	}
	var log struct{ Events []struct{ Text string } }
	if code := d.call("GET", "/api/v1/sessions/"+x.ID+"/events", owner, nil, &log); code != 200 || !slices.ContainsFunc(log.Events, func(e struct{ Text string }) bool {
		return e.Text == "recycled: the profile runs on the installed Chrome now"
	}) {
		t.Errorf("no event says why the browser was replaced: %d %+v", code, log)
	}
	if code := d.call("DELETE", "/api/v1/browsers/131.0.6778.85", owner, nil, nil); code != 204 {
		t.Errorf("remove a build nothing runs on: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/browsers/131.0.6778.85", owner, nil, &bad); code != 404 {
		t.Errorf("remove it again: %d %+v", code, bad)
	}
}

func TestRemoveAPinnedBuild(t *testing.T) {
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	dir := t.TempDir()
	d := start(t, dir, false)
	owner := d.owner.Token()
	cfttest.Put(t, dir, "131.0.6778.85")
	var shop profileOut
	if code := d.call("POST", profiles, owner, map[string]any{"name": "shop", "settings": map[string]any{"browser": "131.0.6778.85"}}, &shop); code != 201 {
		t.Fatalf("a pinned profile: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/profiles/"+shop.ID, owner, nil, nil); code != 204 {
		t.Fatalf("trash it: %d", code)
	}
	var bad errOut
	if code := d.call("DELETE", "/api/v1/browsers/131.0.6778.85", owner, nil, &bad); code != 409 || !strings.Contains(bad.Error.Message, `profile "shop" of workspace default (in the trash)`) {
		t.Errorf("remove a build a profile in the trash pins: %d %+v", code, bad)
	}
	// A profile whose build went away still takes a change that leaves its pin as it is.
	if code := d.call("POST", "/api/v1/profiles/"+shop.ID+"/restore", owner, nil, nil); code != 200 {
		t.Fatalf("restore: %d", code)
	}
	if err := chrome.RemoveBuild(chrome.BuildsDir(dir), "131.0.6778.85"); err != nil {
		t.Fatal(err)
	}
	if code := d.call("PATCH", "/api/v1/profiles/"+shop.ID, owner, map[string]any{"name": "shop2"}, &bad); code != 200 {
		t.Errorf("rename a profile whose build is gone: %d %+v", code, bad)
	}
	var x sessionBrowserOut
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]any{"profile": "shop2"}, &bad); code < 400 || !strings.Contains(bad.Error.Message, "not installed") {
		t.Errorf("a session on a profile whose build is gone: %d %+v %+v", code, bad, x)
	}
}

func TestBrowsersAreTheOwners(t *testing.T) {
	d := start(t, t.TempDir(), false)
	w := d.world()
	for _, kind := range []string{"app", "key", "view"} {
		if code := d.call("GET", "/api/v1/browsers", w.callers[kind], nil, nil); code != 403 {
			t.Errorf("GET as %s: %d", kind, code)
		}
		if code := d.call("POST", "/api/v1/browsers", w.callers[kind], map[string]any{"version": "131"}, nil); code != 403 {
			t.Errorf("POST as %s: %d", kind, code)
		}
	}
}
