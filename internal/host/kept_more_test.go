package host_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (b *bench) events(id string) []string {
	b.t.Helper()
	list, err := b.st.Events(id, 100)
	if err != nil {
		b.t.Fatal(err)
	}
	var out []string
	for _, e := range list {
		out = append(out, e.Text)
	}
	return out
}

// A save over the file's size leaves out the sites read longest ago and keeps the cookies; one whose
// cookies alone are over it fails, keeps the file as it was and says so once in the session's log.
func TestLightSaveOverTheSizeLimit(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	b.navigate(x.ID, "https://one.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "kept", Domain: "one.test", Path: "/"})
	big := strings.Repeat("x", 3000)
	br.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://one.test": {{"a", big}}, "https://two.test": {{"b", big}}}
	})
	b.call(x.ID)
	if err := b.h.Close(host.Everywhere(), x.ID, true, "first"); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	b.navigate(x.ID, "https://two.test/")
	br, ctxID = b.where(x.ID)
	br.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://two.test": {{"b", big}}}
	})
	defer host.SetMaxLightPlain(5000)()
	if err := b.h.Close(host.Everywhere(), x.ID, true, "second"); err != nil {
		t.Fatal(err)
	}
	cookies, sites, ok, err := host.ReadLight(b.h, p.ID)
	if err != nil || !ok || !strings.Contains(string(cookies), "kept") {
		t.Fatalf("the cookies after a save over the size: %s %v %v", cookies, ok, err)
	}
	if len(sites) != 1 || sites[0].Origin != "https://two.test" {
		t.Errorf("the sites kept: %+v, want the newest only", sites)
	}
	left := false
	for _, e := range b.events(x.ID) {
		left = left || strings.HasPrefix(e, "its light profile was saved without the 1 sites used longest ago")
	}
	if !left {
		t.Errorf("the log does not say a site was left out: %q", b.events(x.ID))
	}

	// Cookies alone over it: the save fails, the file stays, the log says so.
	b.call(x.ID)
	br, ctxID = b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "huge", Value: strings.Repeat("y", 6000), Domain: "one.test", Path: "/"})
	before, _ := os.ReadFile(host.LightFile(b.h, p.ID))
	if err := b.h.Close(host.Everywhere(), x.ID, true, "third"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(host.LightFile(b.h, p.ID))
	if string(before) != string(after) {
		t.Error("a failed save changed the file")
	}
	said := 0
	for _, e := range b.events(x.ID) {
		if strings.HasPrefix(e, "its light profile was not saved: ") {
			said++
		}
	}
	if said != 1 {
		t.Errorf("the log says the failed save %d times: %q", said, b.events(x.ID))
	}
}

func TestLightSaveKeepsWhatItCannotRead(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v1", Domain: "mail.test", Path: "/"})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "one"); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	br, ctxID = b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v2", Domain: "mail.test", Path: "/"})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "two"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(host.LightPrev(b.h, p.ID)); err != nil {
		t.Fatalf("no file before the last: %v", err)
	}
	if err := os.WriteFile(host.LightFile(b.h, p.ID), []byte("DBLS"), 0o600); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	br, ctxID = b.where(x.ID)
	if !hasCookie(br.Cookies(ctxID), "sid", "v1") {
		t.Errorf("woke from the file before: %+v", br.Cookies(ctxID))
	}
	garbage := []byte("DBLS\x01\x04filegarbage")
	for _, f := range []string{host.LightFile(b.h, p.ID), host.LightPrev(b.h, p.ID)} {
		if err := os.WriteFile(f, garbage, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "three"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(host.LightFile(b.h, p.ID)); string(raw) != string(garbage) {
		t.Error("a save wrote over a file it could not read")
	}
}

// Light to full with a file of no cookies (the owner signed out of all while light): the folder's old
// cookies are cleared, not brought back.
func TestLightToFullWithNoCookies(t *testing.T) {
	b := setupKept(t)
	x := b.open("a", "shop")
	own, _ := b.where(x.ID)
	own.SetCookie("", cdptest.Cookie{Name: "sid", Value: "old", Domain: "shop.test", Path: "/"})
	ctx := context.Background()
	if _, _, err := b.h.SetProfileMode(ctx, x.ProfileID, store.ModeLight, store.Actor{}); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	br, ctxID := b.where(x.ID)
	if err := br.CDP().Browser().Call(ctx, "Storage.clearCookies", map[string]any{"browserContextId": ctxID}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.h.SetProfileMode(ctx, x.ProfileID, store.ModeFull, store.Actor{}); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	own, _ = b.where(x.ID)
	if hasCookie(own.Cookies(""), "sid", "old") {
		t.Errorf("the sign-out while light was undone: %+v", own.Cookies(""))
	}
}

// A browser on the folder that does not quit cleanly fails the change of mode: its cookies may not be
// on disk, and the profile stays as it was.
func TestModeChangeFailsWhenTheFolderIsNotWritten(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v", Domain: "mail.test", Path: "/"})
	b.mu.Lock()
	b.closeErr = errors.New("killed")
	b.mu.Unlock()
	if _, _, err := b.h.SetProfileMode(context.Background(), p.ID, store.ModeFull, store.Actor{}); err == nil || !strings.Contains(err.Error(), "did not quit cleanly") {
		t.Fatalf("a change whose folder was not written: %v", err)
	}
	if got, _ := b.st.Profile(p.ID); got.Mode != store.ModeLight {
		t.Errorf("the mode changed anyway: %s", got.Mode)
	}
}

func TestConcurrentForksOfASleepingFullProfile(t *testing.T) {
	b := setupKept(t)
	x := b.open("owner", "shop")
	own, _ := b.where(x.ID)
	own.SetCookie("", cdptest.Cookie{Name: "cart", Value: "v", Domain: "shop.test", Path: "/"})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	before := b.launches
	b.mu.Unlock()
	const n = 4
	var wg sync.WaitGroup
	ids := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Go(func() {
			o, err := b.openAs(fmt.Sprint("f", i), "shop", true)
			ids[i], errs[i] = o.ID, err
		})
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Fatalf("fork %d: %v", i, errs[i])
		}
		fb, fc := b.where(ids[i])
		if !hasCookie(fb.Cookies(fc), "cart", "v") {
			t.Errorf("fork %d is not signed in", i)
		}
	}
	b.mu.Lock()
	started := b.launches - before
	b.mu.Unlock()
	if started != 1 {
		t.Errorf("%d browsers were started on the folder for %d forks, want 1", started, n)
	}
}

func TestForkAgainAndTrash(t *testing.T) {
	b := setupKept(t)
	b.lightProfile("mail")
	own := b.open("owner", "mail")
	ask := func(client string) store.Session {
		t.Helper()
		o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_" + client, Client: client, Profile: "mail", Fork: true})
		if err != nil {
			t.Fatal(err)
		}
		return o.Session
	}
	first, again, other := ask("f"), ask("f"), ask("g")
	if first.ID != again.ID {
		t.Errorf("asked again: %s, then %s", first.ID, again.ID)
	}
	if other.ID == first.ID {
		t.Error("another client got the first's fork")
	}
	if err := b.h.TrashProfile(own.ProfileID, "deleted"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.ID, other.ID, own.ID} {
		if s := b.session(id); s.State != store.StateClosed {
			t.Errorf("%s after the trash: %s", id, s.State)
		}
	}
}

// A fork of a live light profile copies the storage its session holds now, not only what was saved
// last; a cookie the browser refuses is left out and the others still go in.
func TestForkReadsALiveLightProfileFresh(t *testing.T) {
	b := setupKept(t)
	b.lightProfile("mail")
	x := b.open("owner", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v", Domain: "mail.test", Path: "/"})
	br.SetCookie(ctxID, cdptest.Cookie{Name: "bad", Value: "v", Domain: "mail.test", Path: "/", SameSite: "None"})
	br.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://mail.test": {{"token", "fresh"}}}
		tab.IDB = map[string]json.RawMessage{}
	})
	f, err := b.openAs("f", "mail", true)
	if err != nil {
		t.Fatal(err)
	}
	fb, fc := b.where(f.ID)
	if !hasCookie(fb.Cookies(fc), "sid", "v") || hasCookie(fb.Cookies(fc), "bad", "v") {
		t.Errorf("the fork's cookies: %+v", fb.Cookies(fc))
	}
	b.navigate(f.ID, "https://mail.test/")
	tab, _ := fb.TabAt("https://mail.test/")
	for _, t2 := range fb.Tabs() {
		if t2.Context == fc && t2.URL == "https://mail.test/" {
			tab = t2
		}
	}
	if got := tab.Local["https://mail.test"]; len(got) != 1 || got[0][1] != "fresh" {
		t.Errorf("the fork's localStorage: %v", got)
	}
}
