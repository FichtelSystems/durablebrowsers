package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func idle(context.Context, *page.Page, bool) error { return nil }

func TestSessionOfATrashedProfileDoesNotWakeAndBlocksThePurge(t *testing.T) {
	var launched atomic.Int32
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := st.CreateWorkspace("default", "")
	h, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, MaxLive: 4,
		Launch: func(string) (host.Browser, error) { launched.Add(1); return cdptest.New(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.Shutdown()
		st.Close()
	})
	x := openProfile(t, h, ws.ID, "a", "shop")
	folder := filepath.Join(dir, "profiles", x.ProfileID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	// The trash marks the profile and the close that follows never happens.
	if err := st.TrashProfile(x.ProfileID, store.Now()); err != nil {
		t.Fatal(err)
	}

	err = h.PurgeProfile(context.Background(), x.ProfileID)
	if !errors.Is(err, store.ErrOpenSession) || !strings.Contains(err.Error(), x.ID) {
		t.Errorf("a purge under a session: %v", err)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Errorf("the refused purge touched the folder: %v", err)
	}
	if err := st.PurgeProfile(x.ProfileID); !errors.Is(err, store.ErrOpenSession) {
		t.Errorf("the store's purge under a session: %v", err)
	}

	before := launched.Load()
	if err := h.Do(context.Background(), host.Everywhere(), x.ID, "", idle); !errors.Is(err, host.ErrClosed) {
		t.Errorf("a wake on a trashed profile: %v", err)
	}
	if launched.Load() != before {
		t.Error("a browser started on a trashed profile")
	}
	if got, _ := st.Session(x.ID); got.State != store.StateClosed {
		t.Errorf("the session: %+v", got)
	}
	if err := h.PurgeProfile(context.Background(), x.ProfileID); err != nil {
		t.Errorf("the purge after the session closed: %v", err)
	}
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder: %v", err)
	}
}

func TestWakeDuringAPurgeIsClosed(t *testing.T) {
	removing := make(chan struct{})
	release := make(chan struct{})
	h, st, ws, dir := profileBench(t, func(path string) error {
		close(removing)
		<-release
		return os.RemoveAll(path)
	})
	x := openProfile(t, h, ws, "a", "shop")
	if err := h.TrashProfile(x.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- h.PurgeProfile(context.Background(), x.ProfileID) }()
	<-removing
	y, err := st.CreateSession(store.Session{WorkspaceID: ws, ProfileID: x.ProfileID, Kind: store.KindBrowser, State: store.StateHibernated})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Do(context.Background(), host.Everywhere(), y.ID, "", idle); !errors.Is(err, host.ErrClosed) {
		t.Errorf("a wake during the purge: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Errorf("the purge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "profiles", x.ProfileID)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder after the purge: %v", err)
	}
}
