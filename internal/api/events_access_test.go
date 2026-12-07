package api_test

import (
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestAKeyReadsNoOtherWorkspacesEvents(t *testing.T) {
	d := start(t, t.TempDir(), false)
	key := d.key("claude")
	other, err := d.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := d.st.CreateSession(store.Session{WorkspaceID: other.ID, Kind: store.KindBrowser, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.st.EnsureProject(other.ID, "/src/other", "other", "")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]int{
		"/api/v1/sessions/" + x.ID + "/events":       404,
		"/api/v1/projects/" + p.ID + "/events":       404,
		"/api/v1/workspaces/" + other.ID + "/events": 404,
	} {
		if code := d.call("GET", path, key, nil, nil); code != want {
			t.Errorf("a key reads %s: %d, want %d", path, code, want)
		}
		if code := d.call("GET", path, d.owner.Token(), nil, nil); code != 200 {
			t.Errorf("the owner reads %s: %d", path, code)
		}
	}
}
