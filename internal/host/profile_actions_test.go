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
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestCloneLeavesASleepingSessionAlone(t *testing.T) {
	dir := t.TempDir()
	b := setupWith(t, 4, dir, nil)
	x := b.open("a", "shop")
	b.navigate(x.ID, "https://shop.test/account")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, "profiles", x.ProfileID)
	if err := os.MkdirAll(filepath.Join(folder, "Default"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "Default", "Preferences"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}

	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	defer host.SetCopying(func(string) {
		once.Do(func() {
			close(started)
			<-release
		})
	})()
	cloned := make(chan error, 1)
	go func() {
		_, err := b.h.CloneProfile(context.Background(), x.ProfileID, "copy")
		cloned <- err
	}()
	<-started

	called := make(chan error, 1)
	go func() { called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", idle) }()
	select {
	case err := <-called:
		t.Fatalf("a call on the sleeping session did not wait for the copy: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Profile: "shop", New: true}); !errors.Is(err, host.ErrProfileBusy) {
		t.Errorf("an open during the clone: %v", err)
	}
	if _, err := b.h.CloneProfile(context.Background(), x.ProfileID, "again"); !errors.Is(err, host.ErrProfileBusy) {
		t.Errorf("a second clone during the first: %v", err)
	}

	close(release)
	if err := within(t, "the clone", cloned); err != nil {
		t.Fatalf("the clone: %v", err)
	}
	if err := within(t, "the call", called); err != nil {
		t.Fatalf("the call after the copy: %v", err)
	}
	got := b.session(x.ID)
	if got.State != store.StateLive || got.URL != "https://shop.test/account" {
		t.Errorf("the session after the call: %+v", got)
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Profile: "shop", New: true}); errors.Is(err, host.ErrProfileBusy) {
		t.Errorf("the mark stayed after the clone")
	}
}

func TestResetClosesTheSleepingSessionAndClearsTheMark(t *testing.T) {
	dir := t.TempDir()
	b := setupWith(t, 4, dir, nil)
	x := b.open("a", "shop")
	folder := filepath.Join(dir, "profiles", x.ProfileID)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.h.ResetProfile(context.Background(), x.ProfileID, "test"); !errors.Is(err, store.ErrOpenSession) {
		t.Fatalf("a reset under a live session: %v", err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	if err := b.h.ResetProfile(context.Background(), x.ProfileID, "test"); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the folder: %v", err)
	}
	if got := b.session(x.ID); got.State != store.StateClosed {
		t.Errorf("the session: %+v", got)
	}
	if err := b.h.ResetProfile(context.Background(), x.ProfileID, "test"); err != nil {
		t.Errorf("a second reset: %v", err)
	}
}

func TestHandsRunOnTheShownTabAndWakeNothing(t *testing.T) {
	dir := t.TempDir()
	b := setupWith(t, 4, dir, nil)
	x := b.open("a", "shop")
	b.navigate(x.ID, "https://shop.test/")
	ran := func(tab string) error {
		return b.h.Hands(context.Background(), host.Everywhere(), x.ID, tab, func(context.Context, *page.Page) error { return nil })
	}
	var tab string
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(_ context.Context, p *page.Page, _ bool) error { tab = p.TabID(); return nil }); err != nil {
		t.Fatal(err)
	}
	before := b.session(x.ID)
	if err := ran(tab); err != nil {
		t.Errorf("hands on the shown tab: %v", err)
	}
	if err := ran("t99"); !errors.Is(err, host.ErrTabMoved) {
		t.Errorf("hands on another tab: %v", err)
	}
	if after := b.session(x.ID); after.LastUsedAt != before.LastUsedAt || after.LastAction != before.LastAction {
		t.Errorf("hands wrote a record: %+v -> %+v", before, after)
	}

	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	launched := b.launched()
	if err := ran(tab); !errors.Is(err, host.ErrNotLive) {
		t.Errorf("hands on a session that sleeps: %v", err)
	}
	if got := b.session(x.ID); got.State != store.StateHibernated || b.launched() != launched {
		t.Errorf("hands woke the session: %+v, %d browsers", got, b.launched())
	}
}

func (b *bench) launched() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.browsers)
}
