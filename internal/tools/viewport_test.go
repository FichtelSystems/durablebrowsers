package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image/jpeg"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type rig struct {
	t        *testing.T
	r        *Registry
	c        Caller
	mu       sync.Mutex
	browsers []*cdptest.Browser
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{t: t, c: Caller{WorkspaceID: ws.ID, Client: "test", Tools: SetFull}}
	h, err := host.New(host.Config{Store: st, DataDir: dir, MaxLive: 4, Launch: func(string) (host.Browser, error) {
		b := cdptest.New()
		g.mu.Lock()
		g.browsers = append(g.browsers, b)
		g.mu.Unlock()
		return b, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Shutdown(); st.Close() })
	g.r = New(h, st)
	g.r.packs = nil // the shipped packs are for their own sites: a test of packs gives its own
	return g
}

func (g *rig) call(tool string, args string) *Result {
	g.t.Helper()
	res, err := g.r.Call(context.Background(), g.c, tool, json.RawMessage(args))
	if err != nil {
		g.t.Fatal(err)
	}
	return res
}

func (g *rig) tab() cdptest.Tab {
	g.t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.browsers) != 1 {
		g.t.Fatalf("%d browsers", len(g.browsers))
	}
	var tab cdptest.Tab
	for _, t := range g.browsers[0].Tabs() {
		if t.ViewWidth != 0 {
			tab = t
		}
	}
	return tab
}

func TestViewportSeveralPanelsAreListed(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_viewport", `{"device": "acer extensa"}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	for _, want := range []string{"1366x768", "1536x864", "Acer Extensa 15 1920x1080", "Nothing was changed"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("the answer lacks %q:\n%s", want, res.Text)
		}
	}
	g.mu.Lock()
	n := len(g.browsers)
	g.mu.Unlock()
	if n != 0 {
		t.Error("a list to choose from started a browser")
	}
}

func TestViewportOneDeviceChangesThePage(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_viewport", `{"device": "acer extensa 15 1920x1080"}`)
	if res.IsError || !strings.Contains(res.Text, "viewport 1536x864 at scale 1.25") {
		t.Fatalf("%v: %s", res.IsError, res.Text)
	}
	if tab := g.tab(); tab.ViewWidth != 1536 || tab.ViewHeight != 864 || tab.ViewScale != 1.25 || tab.ViewTouch || tab.ViewMobile {
		t.Errorf("the page got %+v", tab)
	}
	// A phone is touched, mobile and says so.
	res = g.call("browser_viewport", `{"device": "iphone 15"}`)
	if !strings.Contains(res.Text, "viewport 393x852 at scale 3, touch (iPhone 15)") {
		t.Errorf("%s", res.Text)
	}
	if tab := g.tab(); !tab.ViewTouch || !tab.ViewMobile || !strings.Contains(tab.UserAgent, "iPhone") {
		t.Errorf("the page got %+v", tab)
	}
	// Back to a desktop: no user agent of a phone stays.
	g.call("browser_viewport", `{"device": "desktop"}`)
	if tab := g.tab(); tab.UserAgent != "" || tab.ViewTouch || tab.ViewWidth != 1440 {
		t.Errorf("the page got %+v", tab)
	}
	// No arguments: what the page is now.
	if res := g.call("browser_viewport", `{}`); !strings.Contains(res.Text, "viewport 1440x900") {
		t.Errorf("%s", res.Text)
	}
}

func TestViewportAnySizeAndItsLimits(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_viewport", `{"viewport": {"width": 820, "height": 1180, "scale": 2, "touch": true}}`)
	if res.IsError || !strings.Contains(res.Text, "viewport 820x1180 at scale 2, touch") {
		t.Fatalf("%s", res.Text)
	}
	for in, want := range map[string]string{
		`{"viewport": {"width": 20, "height": 900}}`:                    "100 to 8000",
		`{"viewport": {"width": 900, "height": 900, "scale": 9}}`:       "scale",
		`{"viewport": {"width": 900, "height": 900}, "device": "ipad"}`: "not both",
		`{"device": "nokia 3310"}`:                                      "no device is called",
		`{"viewport": {"width": 900, "height": 900}, "device": ""}`:     "",
		`{"viewport": "wide"}`:                                          "schema",
	} {
		res := g.call("browser_viewport", in)
		if want == "" {
			if res.IsError {
				t.Errorf("%s: %s", in, res.Text)
			}
			continue
		}
		if !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("%s: error %v: %s; want %q", in, res.IsError, res.Text, want)
		}
	}
}

func TestOpenWithADeviceLoadsAtItsSize(t *testing.T) {
	g := newRig(t)
	// A device that fits several opens nothing.
	if res := g.call("browser_open", `{"device": "iphone"}`); res.IsError || !strings.Contains(res.Text, "fits") {
		t.Fatalf("%s", res.Text)
	}
	g.mu.Lock()
	n := len(g.browsers)
	g.mu.Unlock()
	if n != 0 {
		t.Error("an unanswered device started a browser")
	}
	res := g.call("browser_open", `{"device": "ipad", "url": "about:blank"}`)
	if res.IsError || !strings.Contains(res.Text, "viewport 810x1080 at scale 2, touch (iPad)") {
		t.Fatalf("%s", res.Text)
	}
	calls := g.browsers[0].Calls()
	sized, navigated := -1, -1
	for i, c := range calls {
		if c == "Emulation.setDeviceMetricsOverride" {
			sized = i // the last size
		}
		if c == "Page.navigate" && navigated < 0 {
			navigated = i
		}
	}
	if navigated >= 0 && sized > navigated {
		t.Error("the page was sized after it was sent to the address")
	}
}

func TestScreenshotAtSeveralDevicesIsOnePictureAndTheSizeComesBack(t *testing.T) {
	g := newRig(t)
	g.call("browser_viewport", `{"viewport": {"width": 1000, "height": 700}}`)
	res := g.call("browser_screenshot", `{"devices": ["desktop", "ipad", "iphone 15"]}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	for _, want := range []string{"Desktop 1440x900", "iPad 810x1080", "iPhone 15 393x852", "back at 1000x700"} {
		if !strings.Contains(res.Text, want) {
			t.Errorf("no %q:\n%s", want, res.Text)
		}
	}
	img, err := jpeg.Decode(bytes.NewReader(res.Image))
	if err != nil {
		t.Fatal(err)
	}
	// Three frames side by side, a label band over them, scaled to fit the sheet.
	if b := img.Bounds(); b.Dx() < 2000 || b.Dx() > 2420 || b.Dy() < 900 {
		t.Errorf("the sheet is %v", b)
	}
	if tab := g.tab(); tab.ViewWidth != 1000 || tab.ViewHeight != 700 || tab.ViewTouch || tab.ViewMobile || tab.UserAgent != "" {
		t.Errorf("the session's size did not come back: %+v", tab)
	}
	// An ambiguous name stops before anything is resized.
	if res := g.call("browser_screenshot", `{"devices": ["desktop", "surface"]}`); res.IsError || !strings.Contains(res.Text, "fits") || res.Image != nil {
		t.Errorf("%v %s", res.IsError, res.Text)
	}
	if res := g.call("browser_screenshot", `{"devices": ["a","b","c","d","e","f","g"]}`); !res.IsError {
		t.Error("seven devices were taken")
	}
}

func TestSizeSurvivesASleep(t *testing.T) {
	g := newRig(t)
	g.call("browser_open", `{"profile": "p", "device": "pixel 7"}`)
	g.call("browser_close", `{"keep": true}`)
	// The close let go of it: naming the profile wakes it.
	res := g.call("browser_open", `{"profile": "p"}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	if res := g.call("browser_viewport", `{}`); !strings.Contains(res.Text, "viewport 412x915 at scale 2.625") {
		t.Errorf("the woken page lost its size: %s", res.Text)
	}
}

func TestOwnDevicesAreSearched(t *testing.T) {
	g := newRig(t)
	g.r.OwnDevices = func(ws string) []devices.Device {
		if ws != g.c.WorkspaceID {
			return nil
		}
		return []devices.Device{{Name: "Lobby wall", Kind: devices.Own, Width: 3840, Height: 1080, Scale: 1}}
	}
	if res := g.call("browser_viewport", `{"device": "lobby"}`); !strings.Contains(res.Text, "viewport 3840x1080") {
		t.Errorf("%s", res.Text)
	}
}

func TestViewportToolCountsItsTokens(t *testing.T) {
	for _, tool := range base {
		if tool.Name == "browser_viewport" {
			chars := len(tool.Name) + len(tool.Description) + len(tool.Schema)
			t.Logf("browser_viewport: description %d characters, about %d tokens; with name and schema %d characters, about %d tokens",
				len(tool.Description), len(tool.Description)/4, chars, chars/4)
			if chars > 4*400 {
				t.Errorf("browser_viewport is about %d tokens: the plan says 400", chars/4)
			}
		}
	}
}
