package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type lineOut struct {
	Limits struct {
		MaxLive, Live int
		Line          []struct {
			SessionID, WorkspaceID, KeyID, Client string
			Since, Until                          int64
			Place                                 int
		}
	}
}

func TestStateShowsTheLine(t *testing.T) {
	d := start(t, t.TempDir(), false)
	owner := d.owner.Token()
	wsKey := d.key("ci")
	app := d.appKey("softpipe", map[string]int{"maxLive": 1})
	ws := d.workspace(app.Secret, "p1")
	d.openIn(app.Secret, ws.ID, map[string]string{})
	for range 3 {
		d.openIn(owner, "default", map[string]string{})
	}
	var def struct{ ID string }
	d.call("GET", "/api/v1/workspaces/default", owner, nil, &def)

	errs := make(chan error, 2)
	wait := func(r host.OpenRequest) {
		go func() {
			_, err := d.h.Open(host.WithWait(context.Background(), time.Hour), r)
			errs <- err
		}()
	}
	wait(host.OpenRequest{WorkspaceID: ws.ID, KeyID: app.Key.ID, Client: "agent", New: true})
	for deadline := time.Now().Add(5 * time.Second); len(d.h.Line()) < 1 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}
	wait(host.OpenRequest{WorkspaceID: def.ID, Client: "me", New: true})
	for deadline := time.Now().Add(5 * time.Second); len(d.h.Line()) < 2 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
	}

	var st lineOut
	if code := d.call("GET", "/api/v1/state", owner, nil, &st); code != 200 || len(st.Limits.Line) != 2 {
		t.Fatalf("the owner's line: %d %+v", code, st.Limits)
	}
	first := st.Limits.Line[0]
	if first.WorkspaceID != ws.ID || first.KeyID != app.Key.ID || first.Client != "agent" || first.SessionID == "" || first.Place != 1 ||
		first.Since == 0 || first.Until != first.Since+time.Hour.Milliseconds() {
		t.Errorf("the first in line: %+v", first)
	}
	if second := st.Limits.Line[1]; second.WorkspaceID != def.ID || second.Place != 2 || second.KeyID != "" {
		t.Errorf("the second in line: %+v", second)
	}
	if code := d.call("GET", "/api/v1/state", app.Secret, nil, &st); code != 200 || len(st.Limits.Line) != 1 || st.Limits.Line[0].WorkspaceID != ws.ID {
		t.Errorf("the app's line: %d %+v", code, st.Limits)
	}
	if code := d.call("GET", "/api/v1/state", wsKey, nil, &st); code != 200 || len(st.Limits.Line) != 1 || st.Limits.Line[0].WorkspaceID != def.ID || st.Limits.Line[0].Place != 2 {
		t.Errorf("the workspace key's line: %d %+v", code, st.Limits)
	}

	d.stop()
	for range 2 {
		select {
		case err := <-errs:
			if err == nil {
				t.Error("a wait got a browser from a daemon that stopped")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a wait did not end with the daemon")
		}
	}
}
