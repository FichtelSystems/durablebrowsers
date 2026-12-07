package host_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestDeleteReplayRefusesALiveSession(t *testing.T) {
	b := setup(t, 2)
	x := b.open("worker", "")
	for _, id := range []string{x.ID, "r_import1"} {
		if err := b.st.AddStep(b.ws, store.Step{SessionID: id, N: 1, Tool: "browser_click", At: 1000, Before: "0001-b.jpg"}, 10); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(b.h.ReplayDir(id), "0001-b.jpg"), 10)
	}
	if err := b.h.DeleteReplay(x.ID); !errors.Is(err, host.ErrReplayLive) {
		t.Fatalf("the replay of a live session: %v", err)
	}
	if _, err := b.st.Replay(x.ID); err != nil || !exists(filepath.Join(b.h.ReplayDir(x.ID), "0001-b.jpg")) {
		t.Errorf("a refused delete took something: %v", err)
	}
	if err := b.h.DeleteReplay("r_import1"); err != nil {
		t.Fatalf("an import: %v", err)
	}
	if _, err := b.st.Replay("r_import1"); !errors.Is(err, store.ErrNotFound) || exists(b.h.ReplayDir("r_import1")) {
		t.Errorf("the import is still there: %v", err)
	}
	if err := b.h.DeleteReplay("r_none"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("none: %v", err)
	}
}

// At the start the files a crash left of an import or an export are gone, and so is the folder of an
// import that never got its rows; a replay with rows and a session's own folder stay.
func TestStartSweepsWhatAnImportLeft(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("earlier", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddReplay(store.Replay{SessionID: "r_kept", WorkspaceID: ws.ID, StartedAt: 1, LastAt: 1, SavedAt: 1}, []store.Step{{N: 1, Tool: "browser_click", At: 1}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	replays := filepath.Join(dir, "replays")
	for _, f := range []string{".incoming/.import-123", ".incoming/.export-456", "r_kept/0001-a.jpg", "r_orphan/0001-a.jpg", "s_own/0001-a.jpg"} {
		write(t, filepath.Join(replays, filepath.FromSlash(f)), 5)
	}
	setupWith(t, 2, dir, nil)
	for f, want := range map[string]bool{".incoming/.import-123": false, ".incoming/.export-456": false, "r_orphan": false, "r_kept/0001-a.jpg": true, "s_own/0001-a.jpg": true} {
		if _, err := os.Stat(filepath.Join(replays, filepath.FromSlash(f))); (err == nil) != want {
			t.Errorf("%s: exists %v, want %v", f, err == nil, want)
		}
	}
}
