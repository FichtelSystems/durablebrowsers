package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func profileBench(t *testing.T, removeAll func(string) error) (*host.Host, *store.Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	h, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, MaxLive: 4, RemoveAll: removeAll, RemoveWait: 10 * time.Second,
		Launch: func(string) (host.Browser, error) { return cdptest.New(), nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.Shutdown()
		st.Close()
	})
	return h, st, ws.ID, dir
}

func openProfile(t *testing.T, h *host.Host, ws, client, profile string) store.Session {
	t.Helper()
	o, err := h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws, KeyID: "k_" + client, Client: client, Profile: profile, New: true})
	if err != nil {
		t.Fatal(err)
	}
	return o.Session
}

func viewOf(t *testing.T, h *host.Host, id string) page.Viewport {
	t.Helper()
	var v page.Viewport
	if err := h.Do(context.Background(), host.Everywhere(), id, "", func(_ context.Context, p *page.Page, _ bool) error { v = p.Viewport(); return nil }); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTrashClosesTheSessionAndRestoreBringsTheProfileBack(t *testing.T) {
	h, st, ws, dir := profileBench(t, nil)
	x := openProfile(t, h, ws, "a", "shop")
	folder := filepath.Join(dir, "profiles", x.ProfileID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := h.TrashProfile(x.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.Session(x.ID); got.State != store.StateClosed || got.Reason != "deleted" {
		t.Errorf("the session after the trash: %+v", got)
	}
	if p, _ := st.Profile(x.ProfileID); p.TrashedAt == 0 {
		t.Error("the profile is not in the trash")
	}
	if _, err := os.Stat(folder); err != nil {
		t.Errorf("the trash took the folder: %v", err)
	}
	y := openProfile(t, h, ws, "a", "shop")
	if y.ProfileID == x.ProfileID {
		t.Fatal("an open used the profile in the trash")
	}
	if _, err := h.RestoreProfile(x.ProfileID); !errors.Is(err, store.ErrExists) {
		t.Errorf("restore under a taken name: %v", err)
	}
	if err := h.TrashProfile(y.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	if err := h.TrashProfile(y.ProfileID, "deleted"); err != nil {
		t.Errorf("a second trash: %v", err)
	}
	p, err := h.RestoreProfile(x.ProfileID)
	if err != nil || p.TrashedAt != 0 {
		t.Fatalf("restore: %+v %v", p, err)
	}
	z := openProfile(t, h, ws, "b", "shop")
	if z.ProfileID != x.ProfileID {
		t.Errorf("an open after the restore made %s, want the restored %s", z.ProfileID, x.ProfileID)
	}
}

func TestPurgeRetriesAHeldFolder(t *testing.T) {
	var tries atomic.Int32
	h, st, ws, dir := profileBench(t, func(path string) error {
		if tries.Add(1) <= 3 {
			return errors.New("the process cannot access the file: held by a browser")
		}
		return os.RemoveAll(path)
	})
	x := openProfile(t, h, ws, "a", "shop")
	folder := filepath.Join(dir, "profiles", x.ProfileID)
	if err := os.MkdirAll(filepath.Join(folder, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.PurgeProfile(context.Background(), x.ProfileID); !errors.Is(err, host.ErrNotTrashed) {
		t.Errorf("a purge outside the trash: %v", err)
	}
	if err := h.TrashProfile(x.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	if err := h.PurgeProfile(context.Background(), x.ProfileID); err != nil {
		t.Fatal(err)
	}
	if n := tries.Load(); n != 4 {
		t.Errorf("the folder was tried %d times, want 4", n)
	}
	if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the folder after the purge: %v", err)
	}
	if _, err := st.Profile(x.ProfileID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the profile after the purge: %v", err)
	}
}

func TestPurgeOfAFolderThatStaysHeldKeepsTheProfile(t *testing.T) {
	held := make(chan struct{}, 1)
	h, st, ws, _ := profileBench(t, func(string) error {
		select {
		case held <- struct{}{}:
		default:
		}
		return errors.New("held")
	})
	x := openProfile(t, h, ws, "a", "shop")
	if err := h.TrashProfile(x.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.PurgeProfile(ctx, x.ProfileID) }()
	<-held
	if _, err := h.RestoreProfile(x.ProfileID); !errors.Is(err, host.ErrPurging) {
		t.Errorf("a restore during the purge: %v", err)
	}
	if err := h.PurgeProfile(context.Background(), x.ProfileID); !errors.Is(err, host.ErrPurging) {
		t.Errorf("a second purge: %v", err)
	}
	cancel()
	if err := <-done; err == nil {
		t.Error("a purge of a held folder said it worked")
	}
	if p, err := st.Profile(x.ProfileID); err != nil || p.TrashedAt == 0 {
		t.Errorf("the profile after a purge that failed: %+v %v", p, err)
	}
	if _, err := h.RestoreProfile(x.ProfileID); err != nil {
		t.Errorf("a restore after it: %v", err)
	}
}

func TestProfileDeviceSitsBetweenTheSessionAndTheWorkspace(t *testing.T) {
	h, st, ws, _ := profileBench(t, nil)
	if _, err := st.UpdateWorkspace(ws, "", func(string) (string, error) { return `{"device": "ipad"}`, nil }); err != nil {
		t.Fatal(err)
	}
	phone := host.ViewOf(*devices.Find("iphone 15").Device)
	ipad := host.ViewOf(*devices.Find("ipad").Device)
	if _, err := st.CreateProfile(ws, "mobile", `{"device":"iphone 15"}`); err != nil {
		t.Fatal(err)
	}

	if v := viewOf(t, h, openProfile(t, h, ws, "a", "mobile").ID); v != phone {
		t.Errorf("a session on a profile with a device: %+v, want %+v", v, phone)
	}
	if v := viewOf(t, h, openProfile(t, h, ws, "a", "plain").ID); v != ipad {
		t.Errorf("a session on a profile without one: %+v, want the workspace's %+v", v, ipad)
	}

	x := openProfile(t, h, ws, "a", "mobile")
	err := h.Do(context.Background(), host.Everywhere(), x.ID, "browser_viewport", func(ctx context.Context, p *page.Page, _ bool) error {
		return p.SetViewport(ctx, page.DefaultViewport)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	if v := viewOf(t, h, x.ID); v != page.DefaultViewport {
		t.Errorf("a session that chose the desktop woke at %+v", v)
	}

	if _, err := st.CreateProfile(ws, "gone", `{"device":"a kiosk that was removed"}`); err != nil {
		t.Fatal(err)
	}
	if v := viewOf(t, h, openProfile(t, h, ws, "a", "gone").ID); v != ipad {
		t.Errorf("a profile with a device that is gone: %+v, want %+v", v, ipad)
	}
}

func TestMotionOfSessionProfileAndWorkspace(t *testing.T) {
	h, st, ws, _ := profileBench(t, nil)
	motion := func(id string) string {
		t.Helper()
		var m string
		if err := h.Do(context.Background(), host.Everywhere(), id, "", func(_ context.Context, p *page.Page, _ bool) error { m = p.Motion(); return nil }); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if _, err := st.UpdateWorkspace(ws, "", func(string) (string, error) { return `{"motion": "reduced"}`, nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateProfile(ws, "still", `{"motion":"off"}`); err != nil {
		t.Fatal(err)
	}
	plain := openProfile(t, h, ws, "a", "plain")
	if m := motion(plain.ID); m != page.MotionReduced {
		t.Errorf("a session on a profile without motion: %q, want the workspace's", m)
	}
	still := openProfile(t, h, ws, "b", "still")
	if m := motion(still.ID); m != page.MotionOff {
		t.Errorf("a session on a profile with motion off: %q", m)
	}
	if err := h.SetMotion(host.Everywhere(), still.ID, page.MotionPage); err != nil {
		t.Fatal(err)
	}
	if m := motion(still.ID); m != page.MotionPage {
		t.Errorf("a session's own motion: %q", m)
	}
	if err := h.SetMotion(host.Everywhere(), still.ID, "slow"); err == nil {
		t.Error("an unknown motion was taken")
	}
	if _, err := st.UpdateWorkspace(ws, "", func(string) (string, error) { return `{}`, nil }); err != nil {
		t.Fatal(err)
	}
	if m := motion(plain.ID); m != page.MotionPage {
		t.Errorf("after the workspace's setting was taken back: %q", m)
	}
}
