package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	windowFile = "window.json"
	// windowLock is held by the one window of a data folder while it is open.
	windowLock = "window.lock"
	// webViewFolder is WebView2's own folder: its cache and the page's storage, which holds the window's
	// login.
	webViewFolder = "webview2"
	// windowLogFile is where the window's own lines and the standard error of WebView2's processes go:
	// Chromium writes its log lines there, which do not belong in a message box.
	windowLogFile = "window.log"
)

const (
	// The smallest window in logical pixels (96 DPI); a screen's scale makes it larger in pixels.
	minWindowWidth, minWindowHeight = 480, 360
	maxWindowSide                   = 32768
	// A first window takes this share of its screen's work area.
	windowShare = 0.85
	// A kept place is restored only when this much of its title bar is on a screen (logical pixels).
	titleBarHeight, titleBarGrip = 32, 120
)

type placement struct {
	Left      int32 `json:"left"`
	Top       int32 `json:"top"`
	Right     int32 `json:"right"`
	Bottom    int32 `json:"bottom"`
	Maximized bool  `json:"maximized"`
	// Zoom is the page's zoom (Ctrl+Plus, Ctrl+Minus, Ctrl+0); 0 is 100 %.
	Zoom float64 `json:"zoom,omitempty"`
}

// WebView2 takes zoom factors from 0.25 to 5.
const minZoom, maxZoom = 0.25, 5.0

// keptZoom is z when WebView2 takes it, else 0: a hand-edited file must not start the window unreadable.
func keptZoom(z float64) float64 {
	if z >= minZoom && z <= maxZoom && z != 1 {
		return z
	}
	return 0
}

// rasterScale is what WebView2 draws the page at: the screen's DPI and the Windows text size (percent,
// Settings > Accessibility > Text size), as Windows scales every other app.
func rasterScale(dpi, textPercent uint32) float64 {
	if dpi == 0 {
		dpi = 96
	}
	if textPercent < 100 || textPercent > 225 {
		textPercent = 100
	}
	return float64(dpi) / 96 * float64(textPercent) / 100
}

// valid is the floor of every screen: the minimum at 96 DPI. fitPlacement holds a place to its screen's scale.
func (p placement) valid() bool {
	w, h := int64(p.Right)-int64(p.Left), int64(p.Bottom)-int64(p.Top)
	return w >= minWindowWidth && h >= minWindowHeight && w <= maxWindowSide && h <= maxWindowSide
}

// screen is a monitor as the window sees it: its work area in physical pixels and its DPI.
type screen struct {
	Left, Top, Right, Bottom int32
	DPI                      uint32
}

func scaled(logical int32, dpi uint32) int32 {
	if dpi == 0 {
		dpi = 96
	}
	return int32((int64(logical)*int64(dpi) + 48) / 96)
}

// minWindowSize is the smallest window on a screen of dpi, in pixels.
func minWindowSize(dpi uint32) (w, h int32) {
	return scaled(minWindowWidth, dpi), scaled(minWindowHeight, dpi)
}

// reachable reports whether p's title bar lies on s enough to be grabbed, and p is at least s's minimum.
func (s screen) reachable(p placement) bool {
	mw, mh := minWindowSize(s.DPI)
	if !p.valid() || p.Right-p.Left < mw || p.Bottom-p.Top < mh {
		return false
	}
	left, right := max(p.Left, s.Left), min(p.Right, s.Right)
	top, bottom := max(p.Top, s.Top), min(p.Top+scaled(titleBarHeight, s.DPI), s.Bottom)
	return right-left >= scaled(titleBarGrip, s.DPI) && bottom-top >= scaled(titleBarHeight, s.DPI)/2
}

// centred is a window of windowShare of s's work area in its middle, never below the minimum.
func (s screen) centred() placement {
	mw, mh := minWindowSize(s.DPI)
	w := max(int32(float64(s.Right-s.Left)*windowShare), mw)
	h := max(int32(float64(s.Bottom-s.Top)*windowShare), mh)
	left := s.Left + (s.Right-s.Left-w)/2
	top := max(s.Top+(s.Bottom-s.Top-h)/2, s.Top)
	return placement{Left: left, Top: top, Right: left + w, Bottom: top + h}
}

// fitPlacement is where the window opens: the kept place when a present screen shows it (its maximized
// flag kept), else centred on home, the screen it opens on. A place never holds a minimized window.
func fitPlacement(kept placement, screens []screen, home screen) placement {
	for _, s := range screens {
		if s.reachable(kept) {
			return kept
		}
	}
	p := home.centred()
	p.Maximized, p.Zoom = kept.Maximized, kept.Zoom
	return p
}

func loadPlacement(data string) placement {
	raw, err := os.ReadFile(filepath.Join(data, windowFile))
	if err != nil {
		return placement{}
	}
	var p placement
	if json.Unmarshal(raw, &p) != nil {
		return placement{}
	}
	p.Zoom = keptZoom(p.Zoom)
	if !p.valid() {
		return placement{Zoom: p.Zoom}
	}
	return p
}

// A file half written by a window that was killed must not stay: it is written aside and renamed.
func savePlacement(data string, p placement) error {
	if !p.valid() {
		return nil
	}
	p.Zoom = keptZoom(p.Zoom)
	raw, _ := json.MarshalIndent(p, "", "  ")
	tmp := filepath.Join(data, windowFile+".tmp")
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(data, windowFile))
}

type windowConfig struct {
	// daemon is the daemon's address (http://127.0.0.1:<port>); the page is at the page's origin of the daemon's
	// start, which signIn signs in at.
	daemon    string
	profile   string
	logFile   string
	title     string
	class     string
	placement placement

	// It is made only when the daemon of the data folder proves, now, that it answers on its address; an
	// error otherwise, and nothing was sent. The page's origin is the one the daemon names for its start.
	signIn func() (string, error)
	// The window asks it at every navigation of the page and its frames, so that it never loads a page
	// that a stranger on the daemon's port serves. again: the navigation is to the page's origin of an
	// earlier start of the daemon (the page reloads when the daemon started again): the window cancels it and
	// signs in anew with signIn.
	allow func(address string) (ok, again bool)
	// fallback opens the page as `open` does: for a WebView2 that fails before the window shows the page.
	fallback func() error
	// closed keeps the window's place (unless it is the zero placement) and ends the window's logins.
	closed func(placement)
}

type windowParts struct {
	startDaemon func(c common) error
	waitFor     time.Duration
	// startTray starts the tray of the data folder unless one runs (for --with-tray, the Start menu's
	// entry), and lets it go.
	startTray func(c common) error
	// webView is the installed WebView2 runtime's version, "" when there is none (and always "" where
	// there is no WebView2).
	webView func() string
	raise   func(class string) bool
	show    func(windowConfig) (placement, error)
	open    opener
}

func systemWindow() windowParts {
	return windowParts{
		startDaemon: spawnDaemon,
		waitFor:     30 * time.Second,
		startTray:   startTrayUnlessRuns,
		webView:     webViewVersion,
		raise:       raiseWindow,
		show:        showWindow,
		open:        systemOpener(),
	}
}

func window(args []string) error {
	return windowWith(args, systemWindow(), os.Stdout, os.Stderr)
}

// The window is a process of its own: the daemon does not start it (its job object would end the
// window with it), and a daemon the window starts outlives it.
func windowWith(args []string, parts windowParts, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("window", flag.ExitOnError)
	var c common
	c.add(fs)
	withTray := fs.Bool("with-tray", false, "also start the tray unless it runs (the Start menu's entry)")
	_ = fs.Parse(args)
	var err error
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b := &bridge{common: c, waitFor: parts.waitFor, startDaemon: parts.startDaemon}
	base, err := b.ensureDaemon(ctx)
	stop()
	if err != nil {
		return err
	}
	if *withTray {
		// After the daemon answers, so that the tray finds it and starts none.
		if err := parts.startTray(c); err != nil {
			fmt.Fprintln(stderr, "durablebrowsers: the tray did not start:", err)
		}
	}

	fallback := func(why string) error {
		fmt.Fprintln(stderr, why+": the page opens in the program that opens http addresses instead.")
		return openWith([]string{"--data", c.data}, parts.open, stdout, stderr)
	}
	if parts.webView() == "" {
		return fallback("WebView2 is not installed")
	}

	port, _ := strconv.Atoi(base[strings.LastIndex(base, ":")+1:])
	cfg := windowConfig{
		daemon:   base,
		profile:  filepath.Join(c.data, webViewFolder),
		logFile:  filepath.Join(c.data, windowLogFile),
		title:    "durablebrowsers",
		class:    "durablebrowsers.window." + strconv.Itoa(port),
		fallback: func() error { return fallback("WebView2 did not start") },
	}
	if port != 4330 {
		cfg.title += " (port " + strconv.Itoa(port) + ")"
	}
	release, err := lockWindow(c.data)
	if err != nil {
		if errors.Is(err, errWindowOpen) && parts.raise(cfg.class) {
			return nil
		}
		return err
	}
	defer release()

	endWindowLogins(c, stderr, "of an earlier window")
	in := &windowSignIn{c: c, base: base}
	cfg.signIn, cfg.allow = in.signIn, in.allow
	var once sync.Once
	cfg.closed = func(p placement) {
		once.Do(func() {
			if err := savePlacement(c.data, p); err != nil {
				fmt.Fprintln(stderr, "durablebrowsers: the window's place was not kept:", err)
			}
			endWindowLogins(c, stderr, "of the window")
		})
	}
	cfg.placement = loadPlacement(c.data)
	last, err := parts.show(cfg)
	cfg.closed(last)
	return err
}

// The steps WebView2 starts in, as a failure names them.
const (
	stepEnvironment = "environment"
	stepController  = "controller" // the WebView on the window's handle
	stepStart       = "start"
	stepResize      = "resize"
	stepScale       = "scale"
	stepFocus       = "focus"
	stepSettings    = "settings"
	stepHandlers    = "handlers"
	stepNavigation  = "navigation"
	stepPage        = "page"
)

func hresultOf(err error) (uint32, bool) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return uint32(errno), true
	}
	return 0, false
}

// webViewStep is the step a failure of the binding belongs to: the binding words its own two first
// steps, and any other belongs to the step the window was in, current.
func webViewStep(err error, current string) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "WebView2 environment"), strings.Contains(text, "Webview2Loader"),
		strings.Contains(text, "runtime version"), strings.Contains(text, "browser path"):
		return stepEnvironment
	case strings.Contains(text, "creating controller"):
		return stepController
	}
	if current == "" {
		return stepStart
	}
	return current
}

// webViewFailure is what a failed WebView2 says: the step, the HRESULT in hex, the user data folder
// and where the details are.
func webViewFailure(step string, err error, folder, logFile string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "WebView2 failed in step %q: %v", step, err)
	if hr, ok := hresultOf(err); ok {
		fmt.Fprintf(&b, " (HRESULT 0x%08X)", hr)
	}
	if folder != "" {
		fmt.Fprintf(&b, "\nUser data folder: %s", folder)
	}
	if logFile != "" {
		fmt.Fprintf(&b, "\nDetails: %s", logFile)
	}
	return b.String()
}

var errWindowOpen = errors.New("a window is open on this data folder already")

// lockWindow makes this process the one window of a data folder until release is called or the process
// ends.
func lockWindow(data string) (release func(), err error) {
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(data, windowLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, errWindowOpen
	}
	return func() { f.Close() }, nil
}

// provesAt reports whether the daemon of the data folder answers on base and proves it holds the folder's
// owner.token (proveDaemon), now, and gives the page's origin of its start.
func provesAt(c common, base string) (origin string, err error) {
	got, origin, err := proveDaemon(c)
	if err != nil {
		return "", err
	}
	if got != base {
		return "", fmt.Errorf("the daemon of the data folder %s answers on %s now, not on the window's %s", c.data, got, base)
	}
	if origin == "" {
		origin = base
	}
	return origin, nil
}

// windowSignIn is how the window signs in and where it may go: the page's origin it signed in at last. Every
// start of the daemon has a new one (#108), so the window signs in anew when the daemon started again.
type windowSignIn struct {
	c    common
	base string

	mu     sync.Mutex
	origin string
}

func (w *windowSignIn) signIn() (string, error) {
	address, origin, err := windowTicket(w.c, w.base)
	if err != nil {
		return "", err
	}
	w.mu.Lock()
	w.origin = origin
	w.mu.Unlock()
	return address, nil
}

func (w *windowSignIn) allow(address string) (ok, again bool) {
	w.mu.Lock()
	origin := w.origin
	w.mu.Unlock()
	same := origin != "" && sameOrigin(address, origin)
	if !same && !earlierPage(address, w.base) {
		return false, false
	}
	now, err := provesAt(w.c, w.base)
	if err != nil {
		return false, false
	}
	if now != origin {
		// The daemon started again: its page has a new origin, where the window signs in anew.
		return false, true
	}
	return same, false
}

// earlierPage reports whether address is on a page's origin of the daemon's port that may be of an earlier start:
// a name under localhost on that port, over http.
func earlierPage(address, base string) bool {
	a, err := url.Parse(address)
	if err != nil || a.Opaque != "" || a.User != nil || !strings.EqualFold(a.Scheme, "http") {
		return false
	}
	b, err := url.Parse(base)
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(a.Hostname()), ".localhost") && effectivePort(a) == effectivePort(b)
}

// The owner's token stays in this process.
func windowTicket(c common, base string) (address, origin string, err error) {
	if _, err := provesAt(c, base); err != nil {
		return "", "", err
	}
	var t loginTicket
	if err := ownerCall(c, http.MethodPost, "/api/v1/owner/ticket", map[string]string{"madeBy": "window"}, &t); err != nil {
		return "", "", err
	}
	if t.Ticket == "" {
		return "", "", errors.New("the daemon made no ticket for the window")
	}
	return pageAddress(base, t)
}

func endWindowLogins(c common, stderr io.Writer, what string) {
	var list struct {
		Logins []struct {
			ID     string `json:"id"`
			MadeBy string `json:"madeBy"`
		} `json:"logins"`
	}
	if err := ownerCall(c, http.MethodGet, "/api/v1/owner/logins", nil, &list); err != nil {
		fmt.Fprintf(stderr, "durablebrowsers: the logins %s stay: %v\n", what, err)
		return
	}
	for _, l := range list.Logins {
		if l.MadeBy != "window" {
			continue
		}
		if err := ownerCall(c, http.MethodDelete, "/api/v1/owner/logins/"+url.PathEscape(l.ID), nil, nil); err != nil {
			fmt.Fprintf(stderr, "durablebrowsers: the login %s %s stays: %v\n", l.ID, what, err)
		}
	}
}

func sameOrigin(address, origin string) bool {
	a, err := url.Parse(address)
	if err != nil || a.Opaque != "" || a.User != nil {
		return false
	}
	o, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(a.Scheme, o.Scheme) && strings.EqualFold(a.Hostname(), o.Hostname()) && effectivePort(a) == effectivePort(o)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	return defaultPort(u.Scheme)
}

func defaultPort(scheme string) string {
	switch strings.ToLower(scheme) {
	case "http":
		return "80"
	case "https":
		return "443"
	}
	return ""
}
