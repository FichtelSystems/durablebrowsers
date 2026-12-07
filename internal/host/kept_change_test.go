package host_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestForkAfterResetGetsNoOldCookies(t *testing.T) {
	b := setupKept(t)
	x := b.open("owner", "shop")
	own, _ := b.where(x.ID)
	own.SetCookie("", cdptest.Cookie{Name: "sid", Value: "old", Domain: "shop.test", Path: "/"})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	f1, err := b.openAs("f1", "shop", true)
	if err != nil {
		t.Fatal(err)
	}
	if fb, fc := b.where(f1.ID); !hasCookie(fb.Cookies(fc), "sid", "old") {
		t.Fatal("the first fork is not signed in")
	}
	if err := b.h.ResetProfile(context.Background(), x.ProfileID, "reset"); err != nil {
		t.Fatal(err)
	}
	if s := b.session(f1.ID); s.State != store.StateClosed {
		t.Errorf("a fork after its profile's reset is %s", s.State)
	}
	f2, err := b.openAs("f2", "shop", true)
	if err != nil {
		t.Fatal(err)
	}
	if fb, fc := b.where(f2.ID); hasCookie(fb.Cookies(fc), "sid", "old") {
		t.Errorf("a fork after the reset got the old login: %+v", fb.Cookies(fc))
	}
}

func TestForkRacingATrash(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("owner", "mail")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v", Domain: "mail.test", Path: "/"})
	defer host.SetForkCopied(func(id string) {
		if id == p.ID {
			if err := b.h.TrashProfile(id, "deleted"); err != nil {
				t.Errorf("trash: %v", err)
			}
		}
	})()
	_, err := b.openAs("f", "mail", true)
	if !errors.Is(err, host.ErrProfileChanged) {
		t.Fatalf("a fork across a trash: %v", err)
	}
	open, err := b.st.OpenSessions(b.ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range open {
		if s.ForkOf == p.ID {
			t.Errorf("a fork of the trashed profile is open: %s %s", s.ID, s.State)
		}
	}
}

func TestRestoreThatMissesIsTold(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, _ := b.where(x.ID)
	br.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://mail.test": {{"token", "saved"}}}
	})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	was := page.RestoreAll
	page.RestoreAll = 0
	defer func() { page.RestoreAll = was }()
	b.call(x.ID)
	told := 0
	for _, e := range b.events(x.ID) {
		if strings.HasPrefix(e, "storage not put back for 1 sites") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("the log: %q", b.events(x.ID))
	}
	b.navigate(x.ID, "https://mail.test/")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "again"); err != nil {
		t.Fatal(err)
	}
	_, sites, _, _ := host.ReadLight(b.h, p.ID)
	if len(sites) != 1 || len(sites[0].LocalStorage) != 1 || sites[0].LocalStorage[0].Value != "saved" {
		t.Errorf("the saved site after a wake that missed it: %+v", sites)
	}
}
