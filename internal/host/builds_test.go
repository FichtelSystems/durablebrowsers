package host_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome/cfttest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// pinBench is a bench whose browsers say what they were started on: the installed Chrome as version
// "158.0.0.1", a build as its own version.
type pinBench struct {
	*bench
	dir string

	mu   sync.Mutex
	runs []string // by launch: the build's version, "" for the installed Chrome
}

func setupPins(t *testing.T) *pinBench {
	t.Helper()
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	p := &pinBench{dir: t.TempDir()}
	p.bench = setupWith(t, 4, p.dir, func(c *host.Config) {
		launch := c.Launch
		c.Launch = func(dir string) (host.Browser, error) {
			hb, err := launch(dir)
			if err != nil {
				return nil, err
			}
			p.mu.Lock()
			p.runs = append(p.runs, "")
			p.mu.Unlock()
			return versioned{hb.(*browser), "158.0.0.1"}, nil
		}
		c.LaunchPinned = func(dir, version string) (host.Browser, error) {
			hb, err := launch(dir)
			if err != nil {
				return nil, err
			}
			p.mu.Lock()
			p.runs = append(p.runs, version)
			p.mu.Unlock()
			return versioned{hb.(*browser), version}, nil
		}
		c.Installed = func(string) chrome.Install { return chrome.Install{Version: "158.0.0.1"} }
	})
	return p
}

func (p *pinBench) launched() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.runs...)
}

func (p *pinBench) sleep(id string) {
	p.t.Helper()
	if err := p.h.Close(host.Everywhere(), id, true, "test"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pinBench) pin(profile, version string) {
	p.t.Helper()
	pr, err := p.st.ProfileByName(p.ws, profile)
	if err != nil {
		p.t.Fatal(err)
	}
	set := `{}`
	if version != "" {
		set = `{"browser":"` + version + `"}`
	}
	if _, err := p.st.UpdateProfile(pr.ID, "", func(string) (string, error) { return set, nil }); err != nil {
		p.t.Fatal(err)
	}
}

func TestAPinnedProfileRunsOnItsBuild(t *testing.T) {
	p := setupPins(t)
	cfttest.Put(t, p.dir, "131.0.6778.85")
	shop := p.open("a", "shop")
	p.pin("shop", "131.0.6778.85")
	p.sleep(shop.ID)
	other := p.open("b", "mail")
	p.navigate(shop.ID, "https://shop.test/")
	if got := strings.Join(p.launched(), ","); got != ",,131.0.6778.85" {
		t.Fatalf("launched on %q", got)
	}
	if b, ok := p.h.BrowserOf(shop); !ok || b != (host.BrowserInfo{Name: "Chrome for Testing", Version: "131.0.6778.85", Pinned: true}) {
		t.Errorf("BrowserOf the pinned = %+v %v", b, ok)
	}
	if b, ok := p.h.BrowserOf(other); !ok || b != (host.BrowserInfo{Name: "Chrome", Version: "158.0.0.1"}) {
		t.Errorf("BrowserOf the other = %+v %v", b, ok)
	}
	all, err := p.h.Builds()
	if err != nil || len(all) != 1 || len(all[0].Pinned) != 1 || all[0].Pinned[0].Name != "shop" || strings.Join(all[0].Live, ",") != shop.ID {
		t.Fatalf("Builds = %+v %v", all, err)
	}
	if err := p.h.RemoveBuild("131.0.6778.85"); !errors.Is(err, host.ErrBuildInUse) || !strings.Contains(err.Error(), shop.ID) {
		t.Errorf("RemoveBuild of a build a browser runs on = %v", err)
	}
	p.sleep(shop.ID)
	if err := p.h.RemoveBuild("131.0.6778.85"); !errors.Is(err, host.ErrBuildPinned) || !strings.Contains(err.Error(), `"shop" of workspace default`) {
		t.Errorf("RemoveBuild of a pinned build = %v", err)
	}
	if !p.h.HasBuild("131.0.6778.85") {
		t.Error("a refused removal took the build")
	}
}

func TestAPinThatChangesReplacesTheBrowser(t *testing.T) {
	p := setupPins(t)
	cfttest.Put(t, p.dir, "131.0.6778.85")
	cfttest.Put(t, p.dir, "130.0.6723.116")
	p.set(noIdle)
	x := p.open("a", "shop")
	p.navigate(x.ID, "https://shop.test/")
	p.pin("shop", "131.0.6778.85")
	p.navigate(x.ID, "https://shop.test/2")
	if !p.hasEvent(x.ID, "recycled: the profile runs on Chrome for Testing 131.0.6778.85 now") {
		t.Error("no event says the browser was replaced for the pin")
	}
	p.navigate(x.ID, "https://shop.test/3")
	p.pin("shop", "130.0.6723.116")
	p.navigate(x.ID, "https://shop.test/4")
	p.pin("shop", "")
	p.navigate(x.ID, "https://shop.test/5")
	if !p.hasEvent(x.ID, "recycled: the profile runs on the installed Chrome now") {
		t.Error("no event says the browser was replaced when the pin went")
	}
	if got := strings.Join(p.launched(), ","); got != ",131.0.6778.85,130.0.6723.116," {
		t.Errorf("launched on %q", got)
	}
	// A pin that is the same as before replaces nothing.
	p.navigate(x.ID, "https://shop.test/6")
	if n := len(p.launched()); n != 4 {
		t.Errorf("%d launches after a call with the pin unchanged", n)
	}
}

func TestAPinOnABuildThatIsGone(t *testing.T) {
	p := setupPins(t)
	shop := p.open("a", "shop")
	p.sleep(shop.ID)
	p.pin("shop", "131.0.6778.85")
	err := p.h.Do(context.Background(), host.Everywhere(), shop.ID, "wake", func(context.Context, *page.Page, bool) error { return nil })
	if !errors.Is(err, host.ErrNoBuild) || !strings.Contains(err.Error(), "browsers install 131.0.6778.85") {
		t.Errorf("a wake on a build that is not installed = %v", err)
	}
	if got := strings.Join(p.launched(), ","); got != "" {
		t.Errorf("launched on %q", got)
	}
	// A light profile runs in the shared browser, whatever its settings say.
	light, err := p.st.CreateProfileMode(p.ws, "light", `{"browser":"131.0.6778.85"}`, store.ModeLight)
	if err != nil {
		t.Fatal(err)
	}
	x := p.open("b", light.Name)
	if b, ok := p.h.BrowserOf(x); !ok || b.Pinned {
		t.Errorf("BrowserOf a light profile that says it pins = %+v %v", b, ok)
	}
}

func TestInstallAndRemoveABuild(t *testing.T) {
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	srv := cfttest.New(t, "131.0.6778.85")
	dir := t.TempDir()
	b := setupWith(t, 4, dir, func(c *host.Config) { c.BuildIndex = srv.Index() })
	got, fresh, err := b.h.InstallBuild(context.Background(), "stable")
	if err != nil || !fresh || got.Version != "131.0.6778.85" || got.Dir != filepath.Join(dir, "browsers", "131.0.6778.85") {
		t.Fatalf("InstallBuild = %+v %v %v", got, fresh, err)
	}
	if err := b.h.RemoveBuild("131.0.6778.85"); err != nil {
		t.Fatal(err)
	}
	if err := b.h.RemoveBuild("131.0.6778.85"); !errors.Is(err, host.ErrNoBuild) {
		t.Errorf("RemoveBuild of none = %v", err)
	}
}

// The first Chrome of an install that starts while none of it runs swaps in an update that waited, starts
// itself again without the pipe and ends (Chromium's DoUpgradeTasks): a shared browser is started once
// more on a folder of its own, and what holds the first folder is ended.
func TestASharedBrowserThatSwapsInAnUpdate(t *testing.T) {
	var mu sync.Mutex
	var ended []string
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.EndHolders = func(dir string) (int, error) {
			mu.Lock()
			ended = append(ended, dir)
			mu.Unlock()
			return 1, nil
		}
	})
	var tried []string
	b.setBefore(func(dir string) error {
		mu.Lock()
		defer mu.Unlock()
		tried = append(tried, dir)
		if len(tried) == 1 {
			return fmt.Errorf("%w: the pipe closed", chrome.ErrNoAnswer)
		}
		return nil
	})
	x := b.open("a", "")
	b.navigate(x.ID, "https://a.test/")
	mu.Lock()
	tried = slices.Clone(tried)
	mu.Unlock()
	if len(tried) != 2 || tried[0] == tried[1] || filepath.Base(filepath.Dir(tried[1])) != "pool" {
		t.Fatalf("started on %v", tried)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := slices.Clone(ended)
		mu.Unlock()
		if slices.Contains(got, tried[0]) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ended what holds %v, not the first folder %s", got, tried[0])
		}
		time.Sleep(10 * time.Millisecond)
	}
}
