package api_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type acts struct {
	Acts []struct{ Rule, WorkspaceID, SessionID, ProfileID, Text string }
}

func TestJanitorRoutes(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	cs := d.agent(key, "worker-1")
	id := sessionOf(t, tool(t, cs, false, "browser_open", map[string]any{"profile": "gitlab", "url": "https://git.test/"}))
	d.later(8 * 24 * time.Hour) // asleep after 10 min, unused for 7 d after that

	for _, route := range []struct{ method, path string }{{"GET", "/api/v1/janitor/plan"}, {"POST", "/api/v1/janitor/run"}} {
		if code := d.call(route.method, route.path, key, nil, nil); code != 403 {
			t.Errorf("%s %s with a key: %d", route.method, route.path, code)
		}
		if code := d.call(route.method, route.path, "", nil, nil); code != 401 {
			t.Errorf("%s %s by nobody: %d", route.method, route.path, code)
		}
	}
	var plan acts
	if code := d.call("GET", "/api/v1/janitor/plan", d.owner.Token(), nil, &plan); code != 200 || len(plan.Acts) != 1 {
		t.Fatalf("plan: %d %+v", code, plan)
	}
	if a := plan.Acts[0]; a.Rule != "hibernatedClose" || a.SessionID != id || a.Text != "closed "+id+": hibernated 7d without use" {
		t.Errorf("the planned act: %+v", a)
	}
	if state, _ := d.stateOf(id); state != "hibernated" {
		t.Fatalf("after the plan: %s", state)
	}
	var did acts
	if code := d.call("POST", "/api/v1/janitor/run", d.owner.Token(), nil, &did); code != 200 || len(did.Acts) != 1 || did.Acts[0] != plan.Acts[0] {
		t.Fatalf("run: %d %+v, the plan said %+v", code, did, plan)
	}
	for _, x := range d.state(d.owner.Token()).Sessions {
		if x.ID == id {
			t.Errorf("the session is still open: %+v", x)
		}
	}
	if code := d.call("POST", "/api/v1/janitor/run", d.owner.Token(), nil, &did); code != 200 || did.Acts == nil || len(did.Acts) != 0 {
		t.Errorf("a run with nothing to do: %d %+v", code, did)
	}
}

// Above the disk quota, needsYou shows it and a new profile is refused.
func TestDiskQuotaInNeedsYou(t *testing.T) {
	dir := t.TempDir()
	d := start(t, dir, false)
	if code := d.call("PATCH", "/api/v1/workspaces/default", d.owner.Token(), map[string]any{"settings": map[string]any{"retention": map[string]any{"diskQuota": "1MB"}}}, nil); code != 200 {
		t.Fatalf("set the quota: %d", code)
	}
	var made struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/default/profiles", d.owner.Token(), map[string]string{"name": "big"}, &made); code != 201 {
		t.Fatalf("a profile: %d", code)
	}
	big := filepath.Join(dir, "profiles", made.ID, "Default", "IndexedDB", "x.leveldb", "000005.ldb")
	if err := os.MkdirAll(filepath.Dir(big), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, make([]byte, 2<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := d.call("POST", "/api/v1/janitor/run", d.owner.Token(), nil, nil); code != 200 {
		t.Fatalf("run: %d", code)
	}
	var st struct {
		NeedsYou struct {
			Quotas []struct{ ID, WorkspaceID, Setting, Used, Limit string }
		}
	}
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &st); code != 200 || len(st.NeedsYou.Quotas) != 1 {
		t.Fatalf("state: %d %+v", code, st)
	}
	if q := st.NeedsYou.Quotas[0]; q.Setting != "retention.diskQuota" || q.Used != "2.0MB" || q.Limit != "1MB" || q.WorkspaceID == "" {
		t.Errorf("the quota: %+v", q)
	}
	// An app sees the quotas of its own workspaces only: not the owner's.
	app := d.appKey("softpipe", nil)
	d.workspace(app.Secret, "app-ws")
	var appState struct {
		NeedsYou struct {
			Quotas []struct{ WorkspaceID string }
		}
	}
	if code := d.call("GET", "/api/v1/state", app.Secret, nil, &appState); code != 200 || len(appState.NeedsYou.Quotas) != 0 {
		t.Errorf("an app's state: %d %+v", code, appState)
	}
	var e struct{ Error struct{ Code string } }
	if code := d.call("POST", "/api/v1/workspaces/default/profiles", d.owner.Token(), map[string]string{"name": "another"}, &e); code != 507 || e.Error.Code != "quota" {
		t.Errorf("a new profile above the quota: %d %+v", code, e)
	}
}
