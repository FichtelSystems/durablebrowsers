package main

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type inProcessDaemon struct {
	dir   string
	port  int
	st    *store.Store
	token string
	srv   *httptest.Server
	api   *api.Server
}

// page is the page's origin of the daemon's start (#108).
func (d *inProcessDaemon) page() string { return d.api.PageOrigin(strconv.Itoa(d.port)) }

func newInProcessDaemon(t *testing.T, dir string) *inProcessDaemon {
	t.Helper()
	st, err := store.Open(filepath.Join(dir, "durablebrowsers.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	token, err := os.ReadFile(filepath.Join(dir, "owner.token"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &api.Server{Store: st, Owner: owner, Version: "test", Page: http.NotFoundHandler(), MCP: http.NotFoundHandler(), DataDir: dir}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewUnstartedServer(srv.Handler())
	hs.Listener.Close()
	hs.Listener = ln
	t.Cleanup(hs.Close)
	return &inProcessDaemon{dir: dir, port: ln.Addr().(*net.TCPAddr).Port, st: st, token: strings.TrimSpace(string(token)), srv: hs, api: srv}
}

func (d *inProcessDaemon) start(t *testing.T) {
	t.Helper()
	d.srv.Start()
	announce(t, d.dir, d.srv.URL)
}

func (d *inProcessDaemon) logins(t *testing.T) []store.Login {
	t.Helper()
	list, err := d.st.Logins(store.Now())
	if err != nil {
		t.Fatal(err)
	}
	return list
}

type fakeWindow struct {
	t               *testing.T
	webView         string
	shown           []windowConfig
	close           placement
	raised          []string
	raises          bool
	starts          int
	trays           int
	trayFoundDaemon bool
	daemon          *inProcessDaemon
	browser         *fake
	fails           bool
	open            [][]string
	during          func(windowConfig)
	firsts          []string
	signInErrs      []error
}

func (d *inProcessDaemon) windowLogins(t *testing.T) (ids []string) {
	for _, l := range d.logins(t) {
		if l.MadeBy == keys.MadeByWindow {
			ids = append(ids, l.ID)
		}
	}
	return ids
}

func (f *fakeWindow) parts() windowParts {
	return windowParts{
		startDaemon: func(c common) error {
			f.starts++
			if c.port != f.daemon.port {
				return errors.New("another port")
			}
			f.daemon.start(f.t)
			return nil
		},
		waitFor: 5 * time.Second,
		startTray: func(c common) error {
			f.trays++
			f.trayFoundDaemon = answers(c)
			return nil
		},
		webView: func() string { return f.webView },
		raise: func(class string) bool {
			f.raised = append(f.raised, class)
			return f.raises
		},
		show: func(cfg windowConfig) (placement, error) {
			f.shown = append(f.shown, cfg)
			if f.during != nil {
				f.during(cfg)
			}
			// What the native window does once WebView2 is there: it opens the address of signIn, and the page
			// trades the ticket in it.
			var first string
			var err error
			if !f.fails {
				first, err = cfg.signIn()
				f.firsts, f.signInErrs = append(f.firsts, first), append(f.signInErrs, err)
			}
			if err == nil && !f.fails {
				if ok, again := cfg.allow(first); !ok || again {
					f.t.Errorf("the window may not open the address it signs in at")
				}
				if code := pageSignsIn(f.t, first); code != 201 {
					f.t.Errorf("the page traded the window's ticket: %d", code)
				}
			}
			f.open = append(f.open, f.daemon.windowLogins(f.t))
			if f.fails {
				cfg.closed(placement{})
				return placement{}, cfg.fallback()
			}
			if err != nil {
				return placement{}, err
			}
			return f.close, nil
		},
		open: f.browser.opener(),
	}
}

func TestWindowStartsTheDaemonAndSignsInAsWindow(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	if _, err := keys.RegisterLogin(d.st, keys.MadeByPage, pageKeySPKI(t), "127.0.0.1:"+strconv.Itoa(d.port)); err != nil {
		t.Fatal(err)
	}
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{found: true}, close: placement{Left: 10, Top: 20, Right: 1210, Bottom: 820, Maximized: true}}
	args := []string{"--data", dir, "--port", strconv.Itoa(d.port)}
	var out, errs bytes.Buffer
	if err := windowWith(args, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if f.starts != 1 {
		t.Errorf("the daemon was started %d times", f.starts)
	}
	if len(f.shown) != 1 || len(f.browser.started)+len(f.browser.addresses) != 0 {
		t.Fatalf("shown %d windows, started %v, opened %v", len(f.shown), f.browser.started, f.browser.addresses)
	}
	first := f.shown[0]
	if first.daemon != "http://127.0.0.1:"+strconv.Itoa(d.port) || first.profile != filepath.Join(dir, webViewFolder) {
		t.Errorf("the window's daemon %q, folder %q", first.daemon, first.profile)
	}
	if first.logFile != filepath.Join(dir, windowLogFile) {
		t.Errorf("the window's log %q", first.logFile)
	}
	if first.class != "durablebrowsers.window."+strconv.Itoa(d.port) || !strings.Contains(first.title, strconv.Itoa(d.port)) {
		t.Errorf("class %q, title %q", first.class, first.title)
	}
	if first.placement != (placement{}) {
		t.Errorf("a first window has a place: %+v", first.placement)
	}
	if len(f.firsts) != 1 || !regexp.MustCompile(`^`+regexp.QuoteMeta(d.page())+`/\?v=[0-9a-f]{16}#ticket=[0-9a-f]+&key=[A-Za-z0-9_-]+$`).MatchString(f.firsts[0]) {
		t.Errorf("the window opened %q", f.firsts)
	}
	for _, said := range []string{f.firsts[0], out.String(), errs.String()} {
		if strings.Contains(said, d.token) {
			t.Errorf("the owner's token is handed on: %q", said)
		}
	}
	if _, tk, _ := strings.Cut(f.firsts[0], "#ticket="); strings.Contains(out.String()+errs.String(), tk) {
		t.Errorf("the ticket was printed: %q %q", out.String(), errs.String())
	}
	madeBy := func() (page, window []string) {
		for _, l := range d.logins(t) {
			if l.MadeBy == keys.MadeByWindow {
				window = append(window, l.ID)
			} else {
				page = append(page, l.ID)
			}
		}
		return page, window
	}
	pages, windows := madeBy()
	if len(f.open[0]) != 1 || len(pages) != 1 || len(windows) != 0 {
		t.Fatalf("logins: while open %v, after: page %v, window %v", f.open[0], pages, windows)
	}
	if _, err := os.Stat(filepath.Join(dir, pageFile)); !os.IsNotExist(err) {
		t.Errorf("the window left a page for a browser: %v", err)
	}
	if got := loadPlacement(dir); got != f.close {
		t.Errorf("the place kept is %+v, want %+v", got, f.close)
	}

	left, err := keys.RegisterLogin(d.st, keys.MadeByWindow, pageKeySPKI(t), "127.0.0.1:"+strconv.Itoa(d.port))
	if err != nil {
		t.Fatal(err)
	}
	f.close = placement{Left: -1900, Top: 40, Right: -300, Bottom: 1000}
	if err := windowWith(args, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if f.starts != 1 || len(f.shown) != 2 {
		t.Fatalf("started %d, shown %d", f.starts, len(f.shown))
	}
	second := f.shown[1]
	if second.placement != (placement{Left: 10, Top: 20, Right: 1210, Bottom: 820, Maximized: true}) {
		t.Errorf("the second window's place: %+v", second.placement)
	}
	if len(f.firsts) != 2 || f.firsts[1] == f.firsts[0] {
		t.Error("the second window has the first one's ticket")
	}
	if len(f.open[1]) != 1 || f.open[1][0] == left.ID || f.open[1][0] == f.open[0][0] {
		t.Errorf("the second window's logins while open: %v (left %s, first %v)", f.open[1], left.ID, f.open[0])
	}
	pages2, windows2 := madeBy()
	if len(pages2) != 1 || pages2[0] != pages[0] || len(windows2) != 0 {
		t.Errorf("logins after a second window: page %v, window %v", pages2, windows2)
	}
	if got := loadPlacement(dir); got != f.close {
		t.Errorf("a place on a screen left of the main one: %+v", got)
	}
}

// The Start menu's entry (`window --with-tray`) also starts the tray, once the daemon answers, so that
// the tray starts no second daemon; a `window` from a terminal starts none.
func TestWindowWithTrayStartsTheTrayAfterTheDaemon(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{found: true}}
	args := []string{"--data", dir, "--port", strconv.Itoa(d.port)}
	var out, errs bytes.Buffer
	if err := windowWith(append([]string{"--with-tray"}, args...), f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if f.starts != 1 || f.trays != 1 || !f.trayFoundDaemon {
		t.Fatalf("daemons started %d, trays %d, the daemon answered the tray: %v", f.starts, f.trays, f.trayFoundDaemon)
	}
	if err := windowWith(args, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if f.trays != 1 {
		t.Fatalf("a window without --with-tray started a tray")
	}
}

// Without WebView2 the page opens as `open` opens it: through a file, in the program for http
// addresses, signed in by the page itself.
func TestWindowFallsBackToTheBrowser(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	d.start(t)
	f := &fakeWindow{t: t, daemon: d, browser: &fake{found: true}}
	var out, errs bytes.Buffer
	if err := windowWith([]string{"--data", dir, "--port", strconv.Itoa(d.port)}, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if f.starts != 0 || len(f.shown) != 0 {
		t.Errorf("started %d daemons, shown %d windows", f.starts, len(f.shown))
	}
	if len(f.browser.started) != 1 || f.browser.started[0][len(f.browser.started[0])-1] != fileURL(filepath.Join(dir, pageFile)) {
		t.Errorf("the browser was started on %v", f.browser.started)
	}
	if !strings.Contains(errs.String(), "WebView2 is not installed") {
		t.Errorf("the fallback was not told: %q", errs.String())
	}
	if list := d.logins(t); len(list) != 0 {
		t.Errorf("the fallback made logins itself: %v", list)
	}
}

// A WebView2 that fails before the page is shown (the binding's error callback): the window's login
// ends, no place is written, and the page opens as `open` opens it.
func TestWindowFallsBackWhenWebView2Fails(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	d.start(t)
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{found: true}, fails: true}
	var out, errs bytes.Buffer
	if err := windowWith([]string{"--data", dir, "--port", strconv.Itoa(d.port)}, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if len(f.shown) != 1 || len(f.open[0]) != 0 {
		t.Fatalf("shown %d, logins while open %v", len(f.shown), f.open)
	}
	if len(f.browser.started) != 1 || f.browser.started[0][len(f.browser.started[0])-1] != fileURL(filepath.Join(dir, pageFile)) {
		t.Errorf("the browser was started on %v", f.browser.started)
	}
	if !strings.Contains(errs.String(), "WebView2 did not start") {
		t.Errorf("the fallback was not told: %q", errs.String())
	}
	if ids := d.windowLogins(t); len(ids) != 0 {
		t.Errorf("the window's login stays: %v", ids)
	}
	if _, err := os.Stat(filepath.Join(dir, windowFile)); !os.IsNotExist(err) {
		t.Errorf("a place was written for a window that never showed: %v", err)
	}
}

func TestWindowRaisesTheOpenOne(t *testing.T) {
	dir := t.TempDir()
	d := newInProcessDaemon(t, dir)
	d.start(t)
	release, err := lockWindow(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	f := &fakeWindow{t: t, webView: "150.0.3000.1", daemon: d, browser: &fake{}, raises: true}
	args := []string{"--data", dir, "--port", strconv.Itoa(d.port)}
	var out, errs bytes.Buffer
	if err := windowWith(args, f.parts(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if len(f.raised) != 1 || f.raised[0] != "durablebrowsers.window."+strconv.Itoa(d.port) || len(f.shown) != 0 {
		t.Errorf("raised %v, shown %d", f.raised, len(f.shown))
	}
	f.raises = false
	if err := windowWith(args, f.parts(), &out, &errs); !errors.Is(err, errWindowOpen) {
		t.Errorf("a window that is locked and not found: %v", err)
	}
	if list := d.logins(t); len(list) != 0 {
		t.Errorf("logins were made: %v", list)
	}
}

func TestFitPlacement(t *testing.T) {
	// A 4K screen at 150 % with the taskbar below, and a 1080p screen at 100 % to its left.
	big := screen{Left: 0, Top: 0, Right: 3840, Bottom: 2088, DPI: 144}
	small := screen{Left: -1920, Top: 0, Right: 0, Bottom: 1040, DPI: 96}
	screens := []screen{big, small}

	first := fitPlacement(placement{}, screens, big)
	if w, h := first.Right-first.Left, first.Bottom-first.Top; w != 3264 || h != 1774 {
		t.Errorf("a first window is %dx%d, not 85 %% of 3840x2088", w, h)
	}
	if first.Left != 288 || first.Top != 157 || first.Maximized {
		t.Errorf("a first window is not centred: %+v", first)
	}

	onSmall := placement{Left: -1800, Top: 100, Right: -1000, Bottom: 700}
	if got := fitPlacement(onSmall, screens, big); got != onSmall {
		t.Errorf("a place on the second screen: %+v", got)
	}
	// 600x500 pixels is below the minimum at 150 % (720x540), not at 100 %.
	cramped := placement{Left: 100, Top: 100, Right: 700, Bottom: 600, Maximized: true}
	got := fitPlacement(cramped, screens, big)
	if got == cramped || !got.Maximized || got.Right-got.Left != 3264 {
		t.Errorf("a place below the screen's scaled minimum: %+v", got)
	}
	if got := fitPlacement(cramped, []screen{{Right: 1920, Bottom: 1040, DPI: 96}}, big); got != cramped {
		t.Errorf("the same place at 100 %%: %+v", got)
	}
	gone := placement{Left: 4000, Top: 100, Right: 5200, Bottom: 900}
	if got := fitPlacement(gone, screens, small); got == gone || got.Left < small.Left || got.Right > small.Right {
		t.Errorf("a place on a screen that is gone: %+v", got)
	}
	// Only a sliver of the title bar on a screen, or the title bar above it: not reachable.
	for _, p := range []placement{
		{Left: 3800, Top: 100, Right: 5000, Bottom: 900},
		{Left: 100, Top: -800, Right: 1300, Bottom: 10},
		{Left: 100, Top: 2080, Right: 1300, Bottom: 2900},
	} {
		if got := fitPlacement(p, screens, big); got == p {
			t.Errorf("%+v was restored", p)
		}
	}
	// A screen smaller than the minimum gets the minimum, not less.
	tiny := screen{Right: 400, Bottom: 300, DPI: 96}
	if got := fitPlacement(placement{}, nil, tiny); got.Right-got.Left != 480 || got.Bottom-got.Top != 360 || got.Top != 0 {
		t.Errorf("on a tiny screen: %+v", got)
	}
	if w, h := minWindowSize(192); w != 960 || h != 720 {
		t.Errorf("the minimum at 200 %%: %dx%d", w, h)
	}
	if w, h := minWindowSize(0); w != minWindowWidth || h != minWindowHeight {
		t.Errorf("the minimum without a DPI: %dx%d", w, h)
	}
}

func TestPlacementFile(t *testing.T) {
	dir := t.TempDir()
	if got := loadPlacement(dir); got != (placement{}) {
		t.Errorf("no file: %+v", got)
	}
	for _, bad := range []string{"{", `{"left": 0, "top": 0, "right": 100, "bottom": 100}`, `{"left": 0, "top": 0, "right": 99999, "bottom": 800}`, `{"left": 10, "top": 0, "right": 0, "bottom": 800}`} {
		os.WriteFile(filepath.Join(dir, windowFile), []byte(bad), 0o600)
		if got := loadPlacement(dir); got != (placement{}) {
			t.Errorf("%s: %+v", bad, got)
		}
	}
	good := placement{Left: 0, Top: 0, Right: 800, Bottom: 600}
	if err := savePlacement(dir, good); err != nil {
		t.Fatal(err)
	}
	if err := savePlacement(dir, placement{}); err != nil {
		t.Fatal(err)
	}
	if got := loadPlacement(dir); got != good {
		t.Errorf("got %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, windowFile+".tmp")); !os.IsNotExist(err) {
		t.Errorf("a file aside stays: %v", err)
	}
}

func TestZoomIsKept(t *testing.T) {
	dir := t.TempDir()
	zoomed := placement{Right: 800, Bottom: 600, Zoom: 1.25}
	if err := savePlacement(dir, zoomed); err != nil {
		t.Fatal(err)
	}
	if got := loadPlacement(dir); got != zoomed {
		t.Errorf("got %+v", got)
	}
	// A place that is no longer valid keeps its zoom; the window opens centred at it.
	os.WriteFile(filepath.Join(dir, windowFile), []byte(`{"right": 10, "bottom": 10, "zoom": 1.5}`), 0o600)
	if got := loadPlacement(dir); got != (placement{Zoom: 1.5}) {
		t.Errorf("an invalid place: %+v", got)
	}
	home := screen{Right: 1920, Bottom: 1040, DPI: 96}
	if got := fitPlacement(placement{Zoom: 1.5}, []screen{home}, home); got.Zoom != 1.5 || !got.valid() {
		t.Errorf("centred: %+v", got)
	}
	for _, bad := range []string{"0.01", "9", "-1", "1"} {
		os.WriteFile(filepath.Join(dir, windowFile), []byte(`{"right": 800, "bottom": 600, "zoom": `+bad+`}`), 0o600)
		if got := loadPlacement(dir); got.Zoom != 0 {
			t.Errorf("zoom %s: %+v", bad, got)
		}
	}
}

func TestRasterScaleFollowsWindows(t *testing.T) {
	for _, c := range []struct {
		dpi, text uint32
		want      float64
	}{
		{96, 100, 1}, {120, 100, 1.25}, {144, 100, 1.5}, {96, 150, 1.5}, {144, 200, 3},
		{0, 0, 1}, {96, 50, 1}, {96, 300, 1},
	} {
		if got := rasterScale(c.dpi, c.text); got != c.want {
			t.Errorf("%d DPI, text %d %%: %v, want %v", c.dpi, c.text, got, c.want)
		}
	}
}

// The binding's PutRasterizationScale passes the scale's address where WebView2 takes the value: the
// page came out tiny and did not zoom.
func TestTheWindowSetsItsScaleByValue(t *testing.T) {
	src, err := os.ReadFile("window_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`\.PutRasterizationScale\(`).Match(src) {
		t.Error("window_windows.go calls the binding's PutRasterizationScale")
	}
	if !strings.Contains(string(src), "math.Float64bits(s)") {
		t.Error("window_windows.go no longer passes the scale as its bits")
	}
}

func TestSameOrigin(t *testing.T) {
	const o = "http://127.0.0.1:4331"
	for address, want := range map[string]bool{
		o + "/":                      true,
		o + "/#sessions":             true,
		o:                            true,
		"http://127.0.0.1:4330/":     false,
		"http://localhost:4331/":     false,
		"https://127.0.0.1:4331/":    false,
		"http://127.0.0.1:4331@x/":   false,
		"https://example.com/":       false,
		"file:///C:/Windows/":        false,
		"data:text/html,hello":       false,
		"http://127.0.0.1:43310/":    false,
		"http://127.0.0.1:4331.evil": false,
	} {
		if got := sameOrigin(address, o); got != want {
			t.Errorf("sameOrigin(%q) = %v", address, got)
		}
	}
	const o80 = "http://127.0.0.1:80"
	for address, want := range map[string]bool{
		"http://127.0.0.1/":       true,
		"http://127.0.0.1:80/x":   true,
		"http://127.0.0.1:8080/":  false,
		"https://127.0.0.1/":      false,
		"http://127.0.0.1:443/":   false,
		"http://127.0.0.1.evil/":  false,
		"http://127.0.0.1:80@x/":  false,
		"http://user@127.0.0.1/":  false,
		"HTTP://127.0.0.1:80/abc": true,
	} {
		if got := sameOrigin(address, o80); got != want {
			t.Errorf("sameOrigin(%q, port 80) = %v", address, got)
		}
	}
}
