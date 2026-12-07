package host_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// keptBench is a bench whose browsers on a profile folder keep their cookies in the folder, as Chrome
// does: a browser that quits writes them, the next one on the folder starts with them.
type keptBench struct {
	*bench
	mu       sync.Mutex
	jars     map[string][]cdptest.Cookie
	launches int
	closeErr error
}

type folderBrowser struct {
	*browser
	save func() error
}

func (f *folderBrowser) Close(ctx context.Context) error {
	err := f.save()
	if cerr := f.browser.Close(ctx); err == nil {
		err = cerr
	}
	return err
}

func setupKept(t *testing.T) *keptBench {
	t.Helper()
	k := &keptBench{jars: map[string][]cdptest.Cookie{}}
	dir := t.TempDir()
	sealer, err := secrets.FileSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	k.bench = setupWith(t, 8, dir, func(c *host.Config) {
		inner := c.Launch
		c.Sealer = sealer
		// A folder that is deleted takes its cookies with it.
		c.RemoveAll = func(path string) error {
			k.mu.Lock()
			for folder := range k.jars {
				if folder == path || strings.HasPrefix(folder, path+string(os.PathSeparator)) {
					delete(k.jars, folder)
				}
			}
			k.mu.Unlock()
			return os.RemoveAll(path)
		}
		c.Launch = func(folder string) (host.Browser, error) {
			b, err := inner(folder)
			if err != nil || !strings.Contains(folder, "profiles") {
				return b, err
			}
			fb := b.(*browser)
			// Chrome makes its profile in the folder.
			if err := os.MkdirAll(filepath.Join(folder, "Default"), 0o700); err != nil {
				return nil, err
			}
			k.mu.Lock()
			k.launches++
			for _, c := range k.jars[folder] {
				fb.SetCookie("", c)
			}
			k.mu.Unlock()
			return &folderBrowser{browser: fb, save: func() error {
				k.mu.Lock()
				defer k.mu.Unlock()
				if k.closeErr != nil {
					return k.closeErr
				}
				k.jars[folder] = fb.Cookies("")
				return nil
			}}, nil
		}
	})
	return k
}

func (b *bench) where(id string) (*browser, string) {
	b.t.Helper()
	target := b.targetOf(id)
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.browsers) - 1; i >= 0; i-- {
		br := b.browsers[i]
		for _, tab := range br.Tabs() {
			if tab.ID == target {
				return br, tab.Context
			}
		}
	}
	b.t.Fatalf("no browser has the tab of %s", id)
	return nil, ""
}

func (b *bench) openAs(client, profile string, fork bool) (host.Opened, error) {
	return b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_" + client, Client: client, Profile: profile, Fork: fork, New: true})
}

func hasCookie(list []cdptest.Cookie, name, value string) bool {
	for _, c := range list {
		if c.Name == name && c.Value == value {
			return true
		}
	}
	return false
}

func (b *bench) lightProfile(name string) store.Profile {
	b.t.Helper()
	p, err := b.st.CreateProfileMode(b.ws, name, "", store.ModeLight)
	if err != nil {
		b.t.Fatal(err)
	}
	return p
}

func TestLightProfileSleepsAndWakesSignedIn(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	if x.Kind != store.KindTab {
		t.Fatalf("a light profile's session runs as %q", x.Kind)
	}
	other := b.open("b", "")
	b.navigate(x.ID, "https://mail.test/inbox")
	br, ctxID := b.where(x.ID)
	if _, otherCtx := b.where(other.ID); otherCtx == ctxID || ctxID == "" {
		t.Fatalf("the two sessions share a context: %q %q", ctxID, otherCtx)
	}
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "signed-in", Domain: "mail.test", Path: "/"})
	target := b.targetOf(x.ID)
	br.Edit(target, func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://mail.test": {{"token", "t1"}}}
		tab.IDB = map[string]json.RawMessage{"https://mail.test": json.RawMessage(`[{"name":"auth","version":1,"stores":[]}]`)}
	})
	_, otherCtx := b.where(other.ID)
	if hasCookie(br.Cookies(otherCtx), "sid", "signed-in") {
		t.Fatal("the ephemeral session sees the light session's cookie")
	}

	if err := b.h.Close(host.Everywhere(), x.ID, true, "test sleep"); err != nil {
		t.Fatal(err)
	}
	if s := b.session(x.ID); s.State != store.StateHibernated {
		t.Fatalf("after the sleep: %s %s", s.State, s.Reason)
	}
	raw, err := os.ReadFile(host.LightFile(b.h, p.ID))
	if err != nil {
		t.Fatalf("no file after the sleep: %v", err)
	}
	if bytes.Contains(raw, []byte("signed-in")) || bytes.Contains(raw, []byte("mail.test")) {
		t.Error("the file holds the login in the clear")
	}
	cookies, sites, ok, err := host.ReadLight(b.h, p.ID)
	if err != nil || !ok || !strings.Contains(string(cookies), "signed-in") || len(sites) != 1 || sites[0].Origin != "https://mail.test" {
		t.Fatalf("the file: %s %+v %v %v", cookies, sites, ok, err)
	}
	if got := b.h.ProfileSites(p.ID); len(got) != 1 || got[0] != "mail.test" {
		t.Errorf("the profile's sites: %v", got)
	}

	if seen := b.call(x.ID); !seen.Woke {
		t.Fatal("the call did not wake it")
	}
	br2, ctx2 := b.where(x.ID)
	if ctx2 == ctxID && br2 == br {
		t.Fatal("it woke in its old context")
	}
	if !hasCookie(br2.Cookies(ctx2), "sid", "signed-in") {
		t.Errorf("woke without its cookie: %+v", br2.Cookies(ctx2))
	}
	tab, ok := br2.TabAt("https://mail.test/inbox")
	if !ok {
		t.Fatal("it did not wake on its page")
	}
	if got := tab.Local["https://mail.test"]; len(got) != 1 || got[0] != [2]string{"token", "t1"} {
		t.Errorf("localStorage after the wake: %v", got)
	}
	if got := string(tab.IDB["https://mail.test"]); !strings.Contains(got, `"auth"`) {
		t.Errorf("databases after the wake: %s", got)
	}
	br2.Change(func() {})
	if err := br2.CDP().Browser().Call(context.Background(), "Storage.clearCookies", map[string]any{"browserContextId": ctx2}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, false, "test close"); err != nil {
		t.Fatal(err)
	}
	if cookies, _, _, _ := host.ReadLight(b.h, p.ID); strings.Contains(string(cookies), "signed-in") {
		t.Errorf("the sign-out before the close was not saved: %s", cookies)
	}
}

func TestLightProfileSavesOnTheInterval(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v1", Domain: "mail.test", Path: "/"})
	if _, err := os.Stat(host.LightFile(b.h, p.ID)); err == nil {
		t.Fatal("a file before any save")
	}
	b.clock.Advance(host.LightSaveEvery)
	waitFor(t, "the save on the interval", func() bool {
		c, _, ok, _ := host.ReadLight(b.h, p.ID)
		return ok && strings.Contains(string(c), "v1")
	})
	if s := b.session(x.ID); s.State != store.StateLive {
		t.Errorf("the save changed the session: %s", s.State)
	}
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "v2", Domain: "mail.test", Path: "/"})
	b.clock.Advance(host.LightSaveEvery)
	waitFor(t, "the second save", func() bool {
		c, _, _, _ := host.ReadLight(b.h, p.ID)
		return strings.Contains(string(c), "v2")
	})
}

func TestForksOfALightProfile(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("owner", "mail")
	b.navigate(x.ID, "https://mail.test/")
	br, ctxID := b.where(x.ID)
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "signed-in", Domain: "mail.test", Path: "/"})
	br.Edit(b.targetOf(x.ID), func(tab *cdptest.Tab) {
		tab.Local = map[string][][2]string{"https://mail.test": {{"token", "t1"}}}
	})
	if _, err := b.openAs("other", "mail", false); err == nil || !strings.Contains(err.Error(), `"fork": true`) {
		t.Errorf("a second open of the profile: %v", err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "save"); err != nil {
		t.Fatal(err)
	}
	b.call(x.ID)
	br, ctxID = b.where(x.ID)

	var forks []store.Session
	for _, c := range []string{"f1", "f2", "f3"} {
		o, err := b.openAs(c, "mail", true)
		if err != nil {
			t.Fatalf("fork %s: %v", c, err)
		}
		if o.ProfileID != "" || o.ForkOf != p.ID || o.Kind != store.KindTab || !o.New {
			t.Fatalf("fork %s: %+v", c, o.Session)
		}
		forks = append(forks, o.Session)
	}
	ctxs := map[string]*browser{}
	for _, f := range forks {
		fb, fc := b.where(f.ID)
		if fc == ctxID || ctxs[fc] != nil {
			t.Fatalf("fork %s shares a context", f.ID)
		}
		ctxs[fc] = fb
		if !hasCookie(fb.Cookies(fc), "sid", "signed-in") {
			t.Fatalf("fork %s is not signed in: %+v", f.ID, fb.Cookies(fc))
		}
	}
	fb, fc := b.where(forks[0].ID)
	if err := fb.CDP().Browser().Call(context.Background(), "Storage.clearCookies", map[string]any{"browserContextId": fc}, nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range forks[1:] {
		ob, oc := b.where(f.ID)
		if !hasCookie(ob.Cookies(oc), "sid", "signed-in") {
			t.Errorf("fork %s lost its login with the first's sign-out", f.ID)
		}
	}
	if !hasCookie(br.Cookies(ctxID), "sid", "signed-in") {
		t.Error("the profile's own session lost its login")
	}
	for _, f := range forks {
		if err := b.h.Close(host.Everywhere(), f.ID, true, "done"); err != nil {
			t.Fatal(err)
		}
		if s := b.session(f.ID); s.State != store.StateClosed {
			t.Errorf("a fork asked to sleep is %s: it has no profile", s.State)
		}
	}
	if c, _, _, _ := host.ReadLight(b.h, p.ID); !strings.Contains(string(c), "signed-in") {
		t.Errorf("a fork wrote back: %s", c)
	}
}

// A fork of a full profile copies its cookies: from its browser while it is live, from its folder
// while it sleeps (a browser started for the moment, the profile held so that it does not wake
// meanwhile).
func TestForksOfAFullProfile(t *testing.T) {
	b := setupKept(t)
	x := b.open("owner", "shop")
	if x.Kind != store.KindBrowser {
		t.Fatalf("a full profile runs as %q", x.Kind)
	}
	own, _ := b.where(x.ID)
	own.SetCookie("", cdptest.Cookie{Name: "cart", Value: "live", Domain: "shop.test", Path: "/"})
	f1, err := b.openAs("f1", "shop", true)
	if err != nil {
		t.Fatal(err)
	}
	fb, fc := b.where(f1.ID)
	if !hasCookie(fb.Cookies(fc), "cart", "live") {
		t.Errorf("a fork of a live full profile: %+v", fb.Cookies(fc))
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	f2, err := b.openAs("f2", "shop", true)
	if err != nil {
		t.Fatal(err)
	}
	fb, fc = b.where(f2.ID)
	if !hasCookie(fb.Cookies(fc), "cart", "live") {
		t.Errorf("a fork of a full profile asleep: %+v", fb.Cookies(fc))
	}
	if s := b.session(x.ID); s.State != store.StateHibernated {
		t.Errorf("the profile's session after the fork: %s", s.State)
	}
	if _, err := b.openAs("f3", "none", true); !errors.Is(err, host.ErrNoProfileToFork) {
		t.Errorf("a fork of no profile: %v", err)
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, Session: x.ID, Profile: "shop", Fork: true}); err == nil {
		t.Error("a fork that names a session")
	}
	ws2, err := b.st.CreateWorkspace("two", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: ws2.ID, KeyID: "k_z", Client: "z", Profile: "shop", Fork: true}); !errors.Is(err, host.ErrNoProfileToFork) {
		t.Errorf("a fork from another workspace: %v", err)
	}
}

// A profile that changes its mode changes its session: the live one sleeps, its cookies go to what the
// new mode keeps, and it wakes in the new kind of runtime; back again the same way.
func TestModeChangeChangesTheSession(t *testing.T) {
	b := setupKept(t)
	x := b.open("a", "shop")
	own, _ := b.where(x.ID)
	b.navigate(x.ID, "https://shop.test/")
	own.SetCookie("", cdptest.Cookie{Name: "sid", Value: "full", Domain: "shop.test", Path: "/"})

	p, note, err := b.h.SetProfileMode(context.Background(), x.ProfileID, store.ModeLight, store.Actor{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != store.ModeLight || !strings.Contains(note, "cookies") {
		t.Errorf("the change: %+v %q", p, note)
	}
	s := b.session(x.ID)
	if s.State != store.StateHibernated || s.Reason != "its profile became light" || s.Kind != store.KindTab {
		t.Fatalf("the session after the change: %s %q %s", s.State, s.Reason, s.Kind)
	}
	if c, _, ok, _ := host.ReadLight(b.h, x.ProfileID); !ok || !strings.Contains(string(c), `"full"`) {
		t.Fatalf("the file after the change: %s %v", c, ok)
	}
	b.call(x.ID)
	br, ctxID := b.where(x.ID)
	if ctxID == "" || !hasCookie(br.Cookies(ctxID), "sid", "full") {
		t.Fatalf("woke light without its cookie: %q %+v", ctxID, br.Cookies(ctxID))
	}
	br.SetCookie(ctxID, cdptest.Cookie{Name: "sid", Value: "light", Domain: "shop.test", Path: "/"})

	if _, _, err := b.h.SetProfileMode(context.Background(), x.ProfileID, store.ModeFull, store.Actor{}); err != nil {
		t.Fatal(err)
	}
	if s := b.session(x.ID); s.State != store.StateHibernated || s.Kind != store.KindBrowser {
		t.Fatalf("after going full: %s %s", s.State, s.Kind)
	}
	if c, _, _, _ := host.ReadLight(b.h, x.ProfileID); !strings.Contains(string(c), `"light"`) {
		t.Fatalf("the light session's sleep did not save it: %s", c)
	}
	b.call(x.ID)
	own, ctxID = b.where(x.ID)
	if ctxID != "" || !hasCookie(own.Cookies(""), "sid", "light") || hasCookie(own.Cookies(""), "sid", "full") {
		t.Errorf("woke full without the light session's cookie: %q %+v", ctxID, own.Cookies(""))
	}
	if _, _, err := b.h.SetProfileMode(context.Background(), x.ProfileID, "half", store.Actor{}); !errors.Is(err, store.ErrBadMode) {
		t.Errorf("an unknown mode: %v", err)
	}
}

func TestLightFileThatDoesNotOpen(t *testing.T) {
	b := setupKept(t)
	p := b.lightProfile("mail")
	x := b.open("a", "mail")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "sleep"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(host.LightFile(b.h, p.ID), []byte("DBLS\x01\x04filegarbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := b.h.Call(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", store.Actor{}, func(context.Context, *page.Page, host.Seen) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "could not be opened") {
		t.Fatalf("a call on a profile whose file does not open: %v", err)
	}
	if raw, _ := os.ReadFile(host.LightFile(b.h, p.ID)); string(raw) != "DBLS\x01\x04filegarbage" {
		t.Error("the file was written over")
	}
}
