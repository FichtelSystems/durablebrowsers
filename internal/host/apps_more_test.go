package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func appKey(t *testing.T, b *bench, id, limits string) store.Key {
	t.Helper()
	k := store.Key{ID: id, Kind: store.KeyApp, Name: id, Hash: []byte("h"), CreatedAt: store.Now(), Limits: limits}
	if err := b.st.CreateKey(k); err != nil {
		t.Fatal(err)
	}
	return k
}

func TestAppMaxSessionsHoldsForOpensAtOnce(t *testing.T) {
	b := setup(t, 10)
	k := appKey(t, b, "k_app", `{"maxSessions":1}`)
	ws, err := b.h.CreateWorkspace("a", k.ID)
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for _, client := range []string{"w1", "w2"} {
		go func() {
			_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: k.ID, Client: client, New: true})
			errs <- err
		}()
	}
	opened, refused := 0, 0
	for range 2 {
		var limit *host.LimitError
		switch err := within(t, "an open", errs); {
		case err == nil:
			opened++
		case errors.As(err, &limit) && limit.Setting == "maxSessions":
			refused++
		default:
			t.Errorf("an open: %v", err)
		}
	}
	if opened != 1 || refused != 1 {
		t.Errorf("%d opened and %d refused, want one each", opened, refused)
	}
}

func TestAppMaxLiveHoldsForAWake(t *testing.T) {
	b := setup(t, 10)
	k := appKey(t, b, "k_app", `{"maxLive":1}`)
	ws, err := b.h.CreateWorkspace("a", k.ID)
	if err != nil {
		t.Fatal(err)
	}
	open := func(client, profile string) (host.Opened, error) {
		return b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: k.ID, Client: client, Profile: profile, New: true})
	}
	sleeper, err := open("w1", "p1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), sleeper.ID, true, "rest"); err != nil {
		t.Fatal(err)
	}
	if _, err := open("w2", ""); err != nil {
		t.Fatal(err)
	}
	_, err = b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: k.ID, Client: "w1", Session: sleeper.ID})
	var limit *host.LimitError
	if !errors.As(err, &limit) || limit.Setting != "maxLive" {
		t.Errorf("a wake over maxLive: %v", err)
	}
	if x, _ := b.st.Session(sleeper.ID); x.State != store.StateHibernated {
		t.Errorf("the refused session is %s, want hibernated", x.State)
	}
}

func TestManagedWorkspacePurgesItsProfiles(t *testing.T) {
	b := setup(t, 10)
	k := appKey(t, b, "k_app", "")
	ws, err := b.h.CreateWorkspace("a", k.ID)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	var mu sync.Mutex
	b.setBefore(func(dir string) error {
		mu.Lock()
		dirs = append(dirs, dir)
		mu.Unlock()
		return os.MkdirAll(filepath.Join(dir, "Default"), 0o700)
	})
	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: k.ID, Client: "w", Profile: "shop", New: true})
	if err != nil {
		t.Fatal(err)
	}
	done, err := b.h.DeleteManagedWorkspace(ws.ID, "gone")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("the purge did not end")
	}
	if x, _ := b.st.Session(o.ID); x.State != store.StateClosed {
		t.Errorf("the session is %s after the delete", x.State)
	}
	if _, err := b.st.Profile(o.ProfileID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the profile's record after the purge: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dirs) == 0 {
		t.Fatal("no browser was started on a profile folder")
	}
	for _, d := range dirs {
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Errorf("the profile folder %s is still there: %v", d, err)
		}
	}
}

func TestARefusedOpenMakesNoProfile(t *testing.T) {
	b := setup(t, 10)
	k := appKey(t, b, "k_app", `{"maxSessions":1}`)
	ws, err := b.h.CreateWorkspace("a", k.ID)
	if err != nil {
		t.Fatal(err)
	}
	open := func(profile string) (host.Opened, error) {
		return b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws.ID, KeyID: k.ID, Client: "w", Profile: profile, New: true})
	}
	first, err := open("kept")
	if err != nil {
		t.Fatal(err)
	}
	var limit *host.LimitError
	if _, err := open("new"); !errors.As(err, &limit) {
		t.Fatalf("a second session: %v", err)
	}
	if p, err := b.st.ProfileByName(ws.ID, "new"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused open made profile %+v %v", p, err)
	}
	if again, err := open("kept"); err != nil || again.ID != first.ID {
		t.Errorf("the client's own session back at the cap: %+v %v", again.Session, err)
	}
}
