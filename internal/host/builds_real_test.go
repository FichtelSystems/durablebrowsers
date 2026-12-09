package host_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// realPin is the Chrome for Testing build the real tests pin: older than the installed Chrome, so the two
// differ in what they say.
const realPin = "157.0.8103.78"

// realBuilds is the folder of builds the real tests use, kept between runs and shared by every checkout and
// worktree (about 500 MB unpacked): DURABLEBROWSERS_CFT_DIR, else durablebrowsers-test/cft in the user's
// cache folder (%LocalAppData% on Windows), never the data folder of a daemon. The first run downloads
// realPin into it (about 200 MB; 70 to 200 s on this PC's line); later runs ask the network nothing.
func realBuilds(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("DURABLEBROWSERS_CFT_DIR")
	if dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(cache, "durablebrowsers-test", "cft")
	}
	if _, err := chrome.FindBuild(dir, realPin); err == nil {
		return dir
	}
	// What a run that was cut left: the package's own timeout ends a test without its defers.
	chrome.SweepBuilds(dir)
	// Within the 10 minutes `go test` gives the package, with the other real tests of it after.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	b, _, err := chrome.InstallBuild(ctx, chrome.Index{}, dir, realPin)
	if err != nil {
		t.Fatalf("Chrome for Testing %s into %s: %v", realPin, dir, err)
	}
	t.Logf("downloaded Chrome for Testing %s into %s", realPin, b.Dir)
	return dir
}

// A profile pinned to a build runs on it, signed in, while another runs on the installed Chrome beside it;
// a profile moved to the build later runs on it from its next call.
func TestRealPinnedProfileBesideTheInstalledChrome(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	builds := realBuilds(t)
	site := fixture.Start(t)
	var mu sync.Mutex
	procs := map[string]*chrome.Process{} // by profile folder, the last browser started on it
	keep := func(dir string, p *chrome.Process) {
		mu.Lock()
		procs[filepath.Base(dir)] = p
		mu.Unlock()
	}
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.BuildsDir = builds
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			keep(dir, p)
			return realChrome{p}, nil
		}
		c.LaunchPinned = func(dir, version string) (host.Browser, error) {
			build, err := chrome.FindBuild(builds, version)
			if err != nil {
				return nil, err
			}
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir, Path: build.Path})
			if err != nil {
				return nil, err
			}
			keep(dir, p)
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)
	pinned, err := b.st.CreateProfile(b.ws, "pinned", `{"browser":"`+realPin+`"}`)
	if err != nil {
		t.Fatal(err)
	}
	x := b.open("a", "pinned")
	y := b.open("b", "installed")
	for _, id := range []string{x.ID, y.ID} {
		b.navigate(id, site.URL+"/login/submit?user=dw")
	}
	installed, err := b.st.ProfileByName(b.ws, "installed")
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	onPin, onInstalled := procs[pinned.ID], procs[installed.ID]
	mu.Unlock()
	if onPin == nil || onInstalled == nil {
		t.Fatalf("browsers started: %v", procs)
	}
	if onPin.Version() != realPin || !strings.HasPrefix(onPin.Path(), builds) {
		t.Errorf("the pinned profile runs %s from %s", onPin.Version(), onPin.Path())
	}
	if v := onInstalled.Version(); v == "" || v == realPin || strings.HasPrefix(onInstalled.Path(), builds) {
		t.Errorf("the other profile runs %s from %s", v, onInstalled.Path())
	}
	t.Logf("pinned: %s %s; installed: %s %s", onPin.Version(), onPin.Path(), onInstalled.Version(), onInstalled.Path())
	if got, ok := b.h.BrowserOf(x); !ok || got != (host.BrowserInfo{Name: "Chrome for Testing", Version: realPin, Pinned: true}) {
		t.Errorf("BrowserOf the pinned = %+v", got)
	}
	if got, ok := b.h.BrowserOf(y); !ok || got.Pinned || got.Version != onInstalled.Version() {
		t.Errorf("BrowserOf the other = %+v", got)
	}
	signedIn := func(id string) string {
		t.Helper()
		var text string
		err := b.h.Call(context.Background(), host.Everywhere(), id, "browser_snapshot", b.session(id).By, func(ctx context.Context, p *page.Page, _ host.Seen) error {
			if _, err := p.Navigate(ctx, site.URL+"/account"); err != nil {
				return err
			}
			snap, err := p.Snapshot(ctx, page.SnapshotOptions{})
			text = snap.Text
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	for _, id := range []string{x.ID, y.ID} {
		if text := signedIn(id); !strings.Contains(text, "Signed in as dw") {
			t.Errorf("session %s is not signed in:\n%s", id, text)
		}
	}

	// The other profile moves to the build, which is older than the folder's Chrome: its next call runs on
	// the build. What Chrome does with a folder a newer Chrome wrote is what this logs.
	if _, err := b.st.UpdateProfile(installed.ID, "", func(string) (string, error) { return `{"browser":"` + realPin + `"}`, nil }); err != nil {
		t.Fatal(err)
	}
	text := signedIn(y.ID)
	mu.Lock()
	moved := procs[installed.ID]
	mu.Unlock()
	if moved == onInstalled || moved.Version() != realPin {
		t.Fatalf("after the pin the other profile runs %s", moved.Version())
	}
	select {
	case <-onInstalled.Exited():
	default:
		t.Error("the browser on the installed Chrome still runs")
	}
	if !b.hasEvent(y.ID, "recycled: the profile runs on Chrome for Testing "+realPin+" now") {
		t.Error("no event says why the browser was replaced")
	}
	t.Logf("after the move to %s, signed in: %v", realPin, strings.Contains(text, "Signed in as dw"))
	t.Logf("%s", text)
}
