package keys

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestAppKeys(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owned, err := st.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	app, secret, err := MintApp(st, "softpipe", `{"maxLive":3}`, "full")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Check(st, secret)
	if err != nil || got.ID != app.ID || got.Kind != store.KeyApp || got.WorkspaceID != "" || got.Limits != `{"maxLive":3}` {
		t.Fatalf("the app key: %+v %v", got, err)
	}
	ws, err := st.CreateManagedWorkspace("p-1", app.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	k, worker, err := MintManaged(st, app.ID, ws.ID, "worker", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Check(st, worker); err != nil || got.ID != k.ID || got.Kind != store.KeyWorkspace || got.WorkspaceID != ws.ID {
		t.Errorf("the worker's key: %+v %v", got, err)
	}
	if _, _, err := MintManaged(st, app.ID, owned.ID, "steal", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an app's key for the owner's workspace: %v", err)
	}
	if err := st.RevokeKey(app.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(st, secret); !errors.Is(err, ErrInvalid) {
		t.Errorf("a revoked app key: %v", err)
	}
	if _, err := Check(st, worker); err != nil {
		t.Errorf("a key of a revoked app's workspace stopped working: %v", err)
	}
	if _, _, err := MintManaged(st, app.ID, ws.ID, "late", ""); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a key made by a revoked app: %v", err)
	}
}
