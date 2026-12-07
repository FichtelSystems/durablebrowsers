package api_test

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func (d *daemon) rawGet(path, auth string) (int, string, []byte) {
	d.t.Helper()
	req, _ := http.NewRequest("GET", d.url+path, nil)
	if auth != "" {
		req.Header.Set("Authorization", "Bearer "+auth)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header.Get("Content-Type"), b
}

type pageRow struct {
	ID, Profile, State, Client, KeyID string
}

func (d *daemon) listSessions(auth, query string) []string {
	d.t.Helper()
	var out struct{ Sessions []pageRow }
	if code := d.call("GET", "/api/v1/sessions"+query, auth, nil, &out); code != 200 {
		d.t.Fatalf("sessions%s: %d", query, code)
	}
	ids := []string{}
	for _, x := range out.Sessions {
		ids = append(ids, x.ID)
	}
	return ids
}

func same(a []string, b ...string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAppNeeds(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	k1 := d.makeKey(owner, "default", map[string]any{"name": "one", "defaultProfile": "proj"}, 201)
	k2 := d.makeKey(owner, "default", map[string]any{"name": "two"}, 201)
	d.makeKey(owner, "default", map[string]any{"name": "v", "role": "view", "defaultProfile": "proj"}, 400)
	d.makeKey(owner, "default", map[string]any{"name": "w", "defaultProfile": 3}, 400)

	s1 := sessionOf(t, tool(t, d.agent(k1.Secret, "worker-1"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))
	s2 := sessionOf(t, tool(t, d.agent(k2.Secret, "worker-2"), false, "browser_navigate", map[string]any{"url": "https://shop.test/"}))

	var one, two pageRow
	d.call("GET", "/api/v1/sessions/"+s1, owner, nil, &one)
	d.call("GET", "/api/v1/sessions/"+s2, owner, nil, &two)
	if one.Profile != "proj" || two.Profile != "" {
		t.Errorf("profiles: %q and %q", one.Profile, two.Profile)
	}
	// A profile the call names wins over the default.
	named := sessionOf(t, tool(t, d.agent(k1.Secret, "worker-3"), false, "browser_open", map[string]any{"profile": "other"}))
	var third pageRow
	d.call("GET", "/api/v1/sessions/"+named, owner, nil, &third)
	if third.Profile != "other" {
		t.Errorf("a named profile: %q", third.Profile)
	}

	// Filters.
	if got := d.listSessions(owner, "?client=worker-1"); !same(got, s1) {
		t.Errorf("client=worker-1: %v", got)
	}
	if got := d.listSessions(owner, "?key="+k2.Key.ID); !same(got, s2) {
		t.Errorf("key=k2: %v", got)
	}
	if got := d.listSessions(owner, "?key="+k1.Key.ID+"&client=worker-2"); len(got) != 0 {
		t.Errorf("key and client that meet nowhere: %v", got)
	}
	if got := d.listSessions(owner, "?key="+k1.Key.ID+"&state=hibernated"); len(got) != 0 {
		t.Errorf("state and key: %v", got)
	}
	if got := d.listSessions(k1.Secret, "?client=worker-2"); !same(got, s2) {
		t.Errorf("a workspace key's filter: %v", got)
	}
	if got := d.listSessions(owner, "?key=nobody"); len(got) != 0 {
		t.Errorf("a key that is none: %v", got)
	}

	// The picture: live, then asleep.
	code, typ, b := d.rawGet("/api/v1/sessions/"+s1+"/picture", k1.Secret)
	if code != 200 || typ != "image/jpeg" || !bytes.Equal(b, cdptest.JPEG) {
		t.Fatalf("a live picture: %d %s %d bytes", code, typ, len(b))
	}
	if code := d.call("DELETE", "/api/v1/sessions/"+s1+"?keep=1", owner, nil, nil); code != 204 {
		t.Fatalf("sleep: %d", code)
	}
	if state, _ := d.stateOf(s1); state != "hibernated" {
		t.Fatalf("s1 is %s", state)
	}
	if code, _, b := d.rawGet("/api/v1/sessions/"+s1+"/picture", owner); code != 200 || !bytes.Equal(b, cdptest.JPEG) {
		t.Errorf("a picture while it sleeps: %d %d bytes", code, len(b))
	}
	view := d.makeKey(owner, "default", map[string]any{"name": "board", "role": "view"}, 201)
	if code, _, _ := d.rawGet("/api/v1/sessions/"+s1+"/picture", view.Secret); code != 200 {
		t.Errorf("a view key's picture: %d", code)
	}
	if code, _, _ := d.rawGet("/api/v1/sessions/"+s1+"/picture", ""); code != 401 {
		t.Errorf("a picture for nobody: %d", code)
	}
	// None yet: 404.
	if err := os.Remove(filepath.Join(d.dir, "sessions", s1, "last.jpg")); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := d.rawGet("/api/v1/sessions/"+s1+"/picture", owner); code != 404 {
		t.Errorf("no picture yet: %d", code)
	}
	// A key of another workspace does not see it.
	other := d.workspace(owner, "elsewhere")
	ok := d.makeKey(owner, other.ID, map[string]any{"name": "x"}, 201)
	if code, _, _ := d.rawGet("/api/v1/sessions/"+s2+"/picture", ok.Secret); code != 404 {
		t.Errorf("a picture of another workspace: %d", code)
	}

	var patched struct{ DefaultProfile string }
	if code := d.call("PATCH", "/api/v1/keys/"+k2.Key.ID, owner, map[string]any{"defaultProfile": "later"}, &patched); code != 200 || patched.DefaultProfile != "later" {
		t.Errorf("set the default: %d %+v", code, patched)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+k2.Key.ID, owner, map[string]any{"defaultProfile": nil}, &patched); code != 200 || patched.DefaultProfile != "" {
		t.Errorf("clear the default: %d %+v", code, patched)
	}
	if code := d.call("PATCH", "/api/v1/keys/"+view.Key.ID, owner, map[string]any{"defaultProfile": "x"}, nil); code != 400 {
		t.Errorf("a default on a view key: %d", code)
	}

	// A plain revoke leaves the sessions; closeSessions=1 closes them.
	if code := d.call("DELETE", "/api/v1/keys/"+k2.Key.ID, owner, nil, nil); code != 204 {
		t.Fatalf("revoke: %d", code)
	}
	if got := d.listSessions(owner, "?key="+k2.Key.ID); !same(got, s2) {
		t.Errorf("a revoked key's session stays: %v", got)
	}
	if code := d.call("DELETE", "/api/v1/keys/"+k1.Key.ID+"?closeSessions=1", owner, nil, nil); code != 204 {
		t.Fatalf("revoke and close: %d", code)
	}
	if got := d.listSessions(owner, "?key="+k1.Key.ID); len(got) != 0 {
		t.Errorf("the sessions of a revoked key after closeSessions: %v", got)
	}
	if got := d.listSessions(owner, ""); !same(got, s2) {
		t.Errorf("what is left: %v", got)
	}
	var profiles struct{ Profiles []struct{ Name string } }
	d.call("GET", "/api/v1/workspaces/default/profiles", owner, nil, &profiles)
	names := map[string]bool{}
	for _, p := range profiles.Profiles {
		names[p.Name] = true
	}
	if !names["proj"] || !names["other"] {
		t.Errorf("the profiles after the close: %v", names)
	}
	if code := d.call("DELETE", "/api/v1/keys/"+k1.Key.ID+"?closeSessions=1", owner, nil, nil); code != 404 {
		t.Errorf("revoking twice: %d", code)
	}
}

func TestAppRevokesWithSessions(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	app := d.appKey("softpipe", nil)
	ws := d.workspace(app.Secret, "p1")
	k := d.makeKey(app.Secret, ws.ID, map[string]any{"name": "s1", "defaultProfile": "main"}, 201)
	id := d.openIn(k.Secret, ws.ID, map[string]string{})
	var x pageRow
	d.call("GET", "/api/v1/sessions/"+id, app.Secret, nil, &x)
	if x.Profile != "main" {
		t.Errorf("a session opened over REST without a profile: %q", x.Profile)
	}
	if code, _, b := d.rawGet("/api/v1/sessions/"+id+"/picture", app.Secret); code != 200 || !bytes.Equal(b, cdptest.JPEG) {
		t.Errorf("the app's picture: %d", code)
	}
	foreign := d.makeKey(owner, "default", map[string]any{"name": "mine"}, 201)
	if code := d.call("DELETE", "/api/v1/keys/"+foreign.Key.ID+"?closeSessions=1", app.Secret, nil, nil); code != 404 {
		t.Errorf("an app revokes the owner's key: %d", code)
	}
	if code := d.call("DELETE", "/api/v1/keys/"+k.Key.ID+"?closeSessions=1", app.Secret, nil, nil); code != 204 {
		t.Fatalf("the app revokes its key: %d", code)
	}
	if got := d.listSessions(app.Secret, ""); len(got) != 0 {
		t.Errorf("sessions after the app's revoke: %v", got)
	}
}
