//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	procShowWindow                    = user32.NewProc("ShowWindow")
	procGetWindowPlacement            = user32.NewProc("GetWindowPlacement")
	procSetWindowPlacement            = user32.NewProc("SetWindowPlacement")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procFindWindowW                   = user32.NewProc("FindWindowW")
	procIsIconic                      = user32.NewProc("IsIconic")
	procIsWindowVisible               = user32.NewProc("IsWindowVisible")
	procGetClientRect                 = user32.NewProc("GetClientRect")
	procLoadCursorW                   = user32.NewProc("LoadCursorW")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procMonitorFromRect               = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	procEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	procGetDpiForMonitor              = windows.NewLazySystemDLL("shcore.dll").NewProc("GetDpiForMonitor")
)

const (
	wmMove          = 0x0003
	wmSize          = 0x0005
	wmActivate      = 0x0006
	wmGetMinMaxInfo = 0x0024
	wmDpiChanged    = 0x02E0
	wmSettingChange = 0x001A

	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000
	swShowNormal       = 1
	swShowMaximized    = 3
	swRestore          = 9
	wpfRestoreToMax    = 0x0002
	idcArrow           = 32512
	colorWindow        = 5
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010

	monitorDefaultToPrimary = 1
	mdtEffectiveDPI         = 0

	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2: the window draws sharp on every screen, and WebView2 is
	// told the scale.
	dpiPerMonitorAwareV2 = ^uintptr(3)
)

type rect struct{ Left, Top, Right, Bottom int32 }

type windowPlacement struct {
	length    uint32
	flags     uint32
	showCmd   uint32
	minPos    point
	maxPos    point
	normalPos rect
}

type minMaxInfo struct {
	reserved, maxSize, maxPosition, minTrackSize, maxTrackSize point
}

type monitorInfo struct {
	size          uint32
	monitor, work rect
	flags         uint32
}

// screenOf is a monitor's work area and DPI.
func screenOf(monitor uintptr) (screen, bool) {
	mi := monitorInfo{}
	mi.size = uint32(unsafe.Sizeof(mi))
	if ok, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&mi))); ok == 0 {
		return screen{}, false
	}
	s := screen{Left: mi.work.Left, Top: mi.work.Top, Right: mi.work.Right, Bottom: mi.work.Bottom, DPI: 96}
	if procGetDpiForMonitor.Find() == nil {
		var x, y uint32
		if hr, _, _ := procGetDpiForMonitor.Call(monitor, mdtEffectiveDPI, uintptr(unsafe.Pointer(&x)), uintptr(unsafe.Pointer(&y))); hr == 0 && x > 0 {
			s.DPI = x
		}
	}
	return s, true
}

// homeScreen is the monitor under the cursor, else the primary one.
func homeScreen() (screen, bool) {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	r := rect{p.X, p.Y, p.X + 1, p.Y + 1}
	monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), monitorDefaultToPrimary)
	if monitor == 0 {
		return screen{}, false
	}
	return screenOf(monitor)
}

func presentScreens() []screen {
	var list []screen
	each := syscall.NewCallback(func(monitor, _, _, _ uintptr) uintptr {
		if s, ok := screenOf(monitor); ok {
			list = append(list, s)
		}
		return 1
	})
	procEnumDisplayMonitors.Call(0, 0, each, 0)
	return list
}

// webView2Variables are what the binding's webviewloader sets at load, in every command, so that no
// variable or registry entry changes WebView2.
var webView2Variables = []string{
	"WEBVIEW2_PIPE_FOR_SCRIPT_DEBUGGER",
	"WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS",
	"WEBVIEW2_RELEASE_CHANNEL_PREFERENCE",
	"WEBVIEW2_BROWSER_EXECUTABLE_FOLDER",
	"WEBVIEW2_USER_DATA_FOLDER",
}

// forgetWebView2 undoes, for a command that shows no window, what loading the binding did: pkg/edge's
// init locks the main goroutine to its thread and makes that thread a COM apartment of its own, and
// webviewloader's init sets webView2Variables, which every Chrome the daemon starts would inherit.
func forgetWebView2() {
	windows.CoUninitialize()
	runtime.UnlockOSThread()
	unsetWebView2Variables()
}

func unsetWebView2Variables() {
	for _, name := range webView2Variables {
		_ = os.Unsetenv(name)
	}
}

// webViewVersion is the installed WebView2 runtime's version, "" when there is none.
func webViewVersion() string {
	v, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil {
		return ""
	}
	return v
}

func raiseWindow(class string) bool {
	name, err := windows.UTF16PtrFromString(class)
	if err != nil {
		return false
	}
	hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(name)), 0)
	if hwnd == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
	return true
}

type win struct {
	hwnd     uintptr
	chromium *edge.Chromium
	ready    bool // the WebView is made and may be called
	failed   error
	last     placement
	cfg      windowConfig
	step     string // what the window is doing with WebView2, for a failure's message
	log      *os.File
	soft     map[string]bool
	drawn    float64 // the rasterization scale WebView2 was given last

	// The handlers the WebView holds: kept here, so that nothing collects them.
	starting, newWindow *comHandler
}

// The binding ends the process (os.Exit(1)) after every call of it, and calls it without ending for a
// runtime that does not start, so it never returns: before the page is shown the page opens as `open`
// opens it; after, the window's place is kept.
func (w *win) bindingFailed(e error) {
	msg := w.failure(webViewStep(e, w.step), e)
	fmt.Fprintln(os.Stderr, "durablebrowsers:", msg)
	if !w.ready {
		w.cfg.closed(placement{})
		if err := w.cfg.fallback(); err != nil {
			fmt.Fprintln(os.Stderr, "durablebrowsers:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	w.keep()
	w.cfg.closed(w.last)
	os.Exit(1)
}

func (w *win) failure(step string, err error) string {
	msg := webViewFailure(step, err, w.cfg.profile, w.cfg.logFile)
	w.logf("%s", msg)
	return msg
}

func (w *win) stepErr(step string, err error) error {
	return errors.New(w.failure(step, err))
}

// resize puts the WebView into the window's client area.
func (w *win) resize() {
	if !w.ready {
		return
	}
	var r rect
	if ok, _, err := procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
		w.softFailure(stepResize, err)
		return
	}
	if r.Right < r.Left || r.Bottom < r.Top {
		return
	}
	if err := w.chromium.GetController().PutBounds(edge.Rect{Left: r.Left, Top: r.Top, Right: r.Right, Bottom: r.Bottom}); err != nil {
		w.softFailure(stepResize, err)
	}
}

// focus gives the WebView the keyboard when the window is activated; a refusal is logged once and
// nothing else.
func (w *win) focus() {
	if !w.ready {
		return
	}
	// MoveFocus refuses (E_INVALIDARG) a window that is minimized or hidden.
	if iconic, _, _ := procIsIconic.Call(w.hwnd); iconic != 0 {
		return
	}
	if visible, _, _ := procIsWindowVisible.Call(w.hwnd); visible == 0 {
		return
	}
	if err := w.chromium.GetController().MoveFocus(edge.COREWEBVIEW2_MOVE_FOCUS_REASON_PROGRAMMATIC); err != nil {
		w.softFailure(stepFocus, err)
	}
}

func (w *win) softFailure(step string, err error) {
	if w.soft == nil {
		w.soft = map[string]bool{}
	}
	if !w.soft[step] {
		w.soft[step] = true
		w.failure(step, err)
	}
}

func (w *win) logf(format string, args ...any) {
	if w.log != nil {
		fmt.Fprintf(w.log, "%s durablebrowsers: %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
	}
}

const maxWindowLog = 256 << 10

// openWindowLog opens the window's log and makes it what WebView2's processes write their standard
// error to: they inherit the process's, which is the launcher's pipe, and what Chromium writes there
// ends in a message box.
func openWindowLog(path string) *os.File {
	if path == "" {
		return nil
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxWindowLog {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil
	}
	h := windows.Handle(f.Fd())
	if windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT) == nil {
		_ = windows.SetStdHandle(windows.STD_ERROR_HANDLE, h)
	}
	return f
}

var theWindow *win

// showWindow opens the page in a WebView2 window and returns when the window was closed, with where it
// was then.
func showWindow(cfg windowConfig) (placement, error) {
	if theWindow != nil {
		return placement{}, errors.New("one window per process")
	}
	// A window belongs to the thread that made it, and so does WebView2.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	log.SetOutput(io.Discard)
	if procSetProcessDpiAwarenessContext.Find() == nil {
		procSetProcessDpiAwarenessContext.Call(dpiPerMonitorAwareV2)
	}

	w := &win{cfg: cfg}
	theWindow = w
	w.log = openWindowLog(cfg.logFile)
	w.logf("the window starts, pid %d, user data folder %s", os.Getpid(), cfg.profile)
	instance, _, _ := procGetModuleHandleW.Call(0)
	className, err := windows.UTF16PtrFromString(cfg.class)
	if err != nil {
		return placement{}, err
	}
	title, err := windows.UTF16PtrFromString(cfg.title)
	if err != nil {
		return placement{}, err
	}
	cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
	class := wndClassEx{
		wndProc:    syscall.NewCallback(windowProc),
		instance:   windows.Handle(instance),
		cursor:     windows.Handle(cursor),
		background: windows.Handle(colorWindow + 1),
		className:  className,
		icon:       windows.Handle(appIcon(iconLarge)),
		iconSm:     windows.Handle(appIcon(iconSmall)),
	}
	class.size = uint32(unsafe.Sizeof(class))
	if atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&class))); atom == 0 {
		return placement{}, fmt.Errorf("the window class: %w", err)
	}
	p, kept := cfg.placement, cfg.placement.valid()
	if home, ok := homeScreen(); ok {
		p = fitPlacement(cfg.placement, presentScreens(), home)
		kept = p == cfg.placement
	}
	// Made where it opens, so that it is born with that screen's DPI.
	x, y, cx, cy := uintptr(cwUseDefault), uintptr(cwUseDefault), uintptr(cwUseDefault), uintptr(cwUseDefault)
	if p.valid() {
		x, y, cx, cy = uintptr(p.Left), uintptr(p.Top), uintptr(p.Right-p.Left), uintptr(p.Bottom-p.Top)
	}
	hwnd, _, err := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), wsOverlappedWindow,
		x, y, cx, cy, 0, 0, instance, 0)
	if hwnd == 0 {
		return placement{}, fmt.Errorf("the window: %w", err)
	}
	w.hwnd = hwnd
	w.last = p

	// A kept place goes back as GetWindowPlacement gave it (workspace coordinates); a new one is in screen
	// coordinates, where the window was made.
	if kept {
		wp := windowPlacement{showCmd: swShowNormal, normalPos: rect{p.Left, p.Top, p.Right, p.Bottom}}
		if p.Maximized {
			wp.showCmd = swShowMaximized
		}
		wp.length = uint32(unsafe.Sizeof(wp))
		procSetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp)))
	} else if p.Maximized {
		procShowWindow.Call(hwnd, swShowMaximized)
	} else {
		procShowWindow.Call(hwnd, swShowNormal)
	}

	if err := w.embed(cfg.profile); err != nil {
		procDestroyWindow.Call(hwnd)
		w.loop()
		return placement{}, err
	}
	w.loop()
	return w.last, w.failed
}

// embed makes the WebView in the window and starts the page, at the address with the window's ticket,
// once the handlers that guard its navigations are set.
func (w *win) embed(profile string) (err error) {
	// WebView2 makes its folder itself, but a folder that cannot be made is the first thing to name when
	// it does not start.
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return w.stepErr(stepEnvironment, err)
	}
	w.step = stepStart
	c := edge.NewChromium()
	c.DataPath = profile
	c.SetErrorCallback(w.bindingFailed)
	w.chromium = c
	defer func() {
		// Embed calls into a WebView that is not there when its loop ended without one; what ended it says
		// more than the panic.
		if r := recover(); r != nil {
			if w.failed != nil {
				err = fmt.Errorf("WebView2 did not start: %w", w.failed)
			} else if err == nil {
				err = fmt.Errorf("WebView2 did not start: %v", r)
			}
		}
	}()
	c.Embed(w.hwnd)
	if w.failed != nil {
		return fmt.Errorf("WebView2 did not start: %w", w.failed)
	}
	w.ready = true
	w.scale()
	w.zoom()
	w.resize()

	w.step = stepSettings
	settings, err := c.GetSettings()
	if err != nil {
		return w.stepErr(stepSettings, err)
	}
	for _, put := range []func(bool) error{
		settings.PutAreDevToolsEnabled,
		settings.PutAreHostObjectsAllowed,
		settings.PutIsStatusBarEnabled,
		settings.PutIsWebMessageEnabled,
	} {
		if err := put(false); err != nil {
			return w.stepErr(stepSettings, err)
		}
	}

	w.step = stepHandlers
	view, err := c.GetController().GetCoreWebView2()
	if err != nil {
		return w.stepErr(stepHandlers, err)
	}
	obj := unsafe.Pointer(view)
	var token int64
	w.starting = newComHandler(iidNavigationStartingHandler, navigationStarting)
	if err := comCall(obj, vtAddNavigationStarting, uintptr(unsafe.Pointer(w.starting)), uintptr(unsafe.Pointer(&token))); err != nil {
		return w.stepErr(stepHandlers, fmt.Errorf("add_NavigationStarting: %w", err))
	}
	if err := comCall(obj, vtAddFrameNavigationStarting, uintptr(unsafe.Pointer(w.starting)), uintptr(unsafe.Pointer(&token))); err != nil {
		return w.stepErr(stepHandlers, fmt.Errorf("add_FrameNavigationStarting: %w", err))
	}
	w.newWindow = newComHandler(iidNewWindowRequestedHandler, newWindowRequested)
	if err := comCall(obj, vtAddNewWindowRequested, uintptr(unsafe.Pointer(w.newWindow)), uintptr(unsafe.Pointer(&token))); err != nil {
		return w.stepErr(stepHandlers, fmt.Errorf("add_NewWindowRequested: %w", err))
	}
	first, err := w.cfg.signIn()
	if err != nil {
		return fmt.Errorf("the window could not be signed in: %w", err)
	}
	w.step = stepNavigation
	if err := view.Navigate(first); err != nil {
		return w.stepErr(stepNavigation, err)
	}
	w.step = stepPage
	return nil
}

func (w *win) loop() {
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// textScalePercent is the Windows text size (Settings > Accessibility > Text size), 100 when unset.
func textScalePercent() uint32 {
	k, err := registry.OpenKey(registry.CURRENT_USER, `SOFTWARE\Microsoft\Accessibility`, registry.QUERY_VALUE)
	if err != nil {
		return 100
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("TextScaleFactor")
	if err != nil {
		return 100
	}
	return uint32(v)
}

// scale tells WebView2 the scale of the screen the window is on: the binding keeps the WebView in
// pixels and does not follow the screen itself.
func (w *win) scale() {
	if !w.ready {
		return
	}
	var dpi uintptr
	if procGetDpiForWindow.Find() == nil {
		dpi, _, _ = procGetDpiForWindow.Call(w.hwnd)
	}
	text := textScalePercent()
	s := rasterScale(uint32(dpi), text)
	c3 := w.chromium.GetController().GetICoreWebView2Controller3()
	if c3 == nil {
		return
	}
	if s == w.drawn {
		return
	}
	// put_RasterizationScale takes the double itself; the binding's PutRasterizationScale passes its
	// address, which WebView2 reads as a scale near 0: the page drawn tiny, and zoom with no effect.
	if hr, _, _ := c3.Vtbl.PutRasterizationScale.Call(uintptr(unsafe.Pointer(c3)), uintptr(math.Float64bits(s))); int32(hr) < 0 {
		w.softFailure(stepScale, syscall.Errno(hr))
		return
	}
	w.drawn = s
	w.logf("the page is drawn at scale %.2f (%d DPI, text size %d %%)", s, dpi, text)
}

// zoom gives the page the zoom it had when the window closed last.
func (w *win) zoom() {
	if z := keptZoom(w.cfg.placement.Zoom); z != 0 {
		if err := w.chromium.GetController().PutZoomFactor(z); err != nil {
			w.softFailure(stepScale, err)
		}
	}
}

func (w *win) keep() {
	wp := windowPlacement{}
	wp.length = uint32(unsafe.Sizeof(wp))
	if ok, _, _ := procGetWindowPlacement.Call(w.hwnd, uintptr(unsafe.Pointer(&wp))); ok == 0 {
		return
	}
	n := wp.normalPos
	maximized := wp.showCmd == swShowMaximized || (wp.flags&wpfRestoreToMax != 0)
	zoom := w.last.Zoom
	if w.ready {
		if z, err := w.chromium.GetController().GetZoomFactor(); err == nil {
			zoom = keptZoom(z)
		}
	}
	w.last = placement{Left: n.Left, Top: n.Top, Right: n.Right, Bottom: n.Bottom, Maximized: maximized, Zoom: zoom}
}

func windowProc(hwnd, message, wParam, lParam uintptr) uintptr {
	w := theWindow
	if w == nil || (w.hwnd != 0 && hwnd != w.hwnd) {
		r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
		return r
	}
	switch message {
	case wmSize:
		w.resize()
	case wmMove:
		if w.ready {
			_ = w.chromium.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		if wParam&0xffff != 0 {
			w.focus()
		}
	case wmGetMinMaxInfo:
		mm := *(**minMaxInfo)(unsafe.Pointer(&lParam))
		var dpi uintptr = 96
		if procGetDpiForWindow.Find() == nil {
			if d, _, _ := procGetDpiForWindow.Call(hwnd); d > 0 {
				dpi = d
			}
		}
		mw, mh := minWindowSize(uint32(dpi))
		mm.minTrackSize = point{mw, mh}
		return 0
	case wmDpiChanged:
		r := *(**rect)(unsafe.Pointer(&lParam))
		procSetWindowPos.Call(hwnd, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), swpNoZOrder|swpNoActivate)
		w.scale()
		return 0
	case wmSettingChange:
		// The text size changed, among other settings.
		w.scale()
	case wmSignInAgain:
		w.signInAgain()
		return 0
	case wmClose:
		w.keep()
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		w.ready = false
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

// The WebView's handlers of the two events the window needs are written here: the binding's package
// that has them (pkg/webview2) panics when it is loaded, and its pkg/edge has no way to register them.

// Places in the vtables of WebView2's interfaces (WebView2.idl), counted from 0 with IUnknown's three
// first.
const (
	vtAddNavigationStarting        = 7  // ICoreWebView2::add_NavigationStarting
	vtAddFrameNavigationStarting   = 17 // ICoreWebView2::add_FrameNavigationStarting
	vtAddNewWindowRequested        = 44 // ICoreWebView2::add_NewWindowRequested
	vtNavigationStartingGetURI     = 3  // ICoreWebView2NavigationStartingEventArgs::get_Uri
	vtNavigationStartingPutCancel  = 8  // ICoreWebView2NavigationStartingEventArgs::put_Cancel
	vtNewWindowRequestedPutHandled = 6  // ICoreWebView2NewWindowRequestedEventArgs::put_Handled
)

// The interfaces the handlers are (WebView2.h of the SDK), and IUnknown.
var (
	iidIUnknown                  = windows.GUID{Data1: 0x00000000, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidNavigationStartingHandler = windows.GUID{Data1: 0x9adbe429, Data2: 0xf36d, Data3: 0x432b, Data4: [8]byte{0x9d, 0xdc, 0xf8, 0x88, 0x1f, 0xbd, 0x76, 0xe3}}
	iidNewWindowRequestedHandler = windows.GUID{Data1: 0xd4c185fe, Data2: 0xc81c, Data3: 0x4989, Data4: [8]byte{0x97, 0xaf, 0x2d, 0x3f, 0xa7, 0xab, 0x56, 0x51}}
)

const eNoInterface = 0x80004002

//go:uintptrescapes
func comCall(obj unsafe.Pointer, index int, args ...uintptr) error {
	vtbl := *(**[64]uintptr)(obj)
	hr, _, _ := syscall.SyscallN(vtbl[index], append([]uintptr{uintptr(obj)}, args...)...)
	if int32(hr) < 0 {
		return syscall.Errno(hr)
	}
	return nil
}

type comHandler struct {
	vtbl *[4]uintptr
	iid  windows.GUID
}

var comIUnknown struct {
	once                            sync.Once
	queryInterface, addRef, release uintptr
}

func newComHandler(iid windows.GUID, invoke any) *comHandler {
	u := &comIUnknown
	u.once.Do(func() {
		u.queryInterface = syscall.NewCallback(func(this *comHandler, riid *windows.GUID, object *uintptr) uintptr {
			if *riid != iidIUnknown && *riid != this.iid {
				*object = 0
				return eNoInterface
			}
			*object = uintptr(unsafe.Pointer(this))
			return 0
		})
		u.addRef = syscall.NewCallback(func(uintptr) uintptr { return 1 })
		u.release = syscall.NewCallback(func(uintptr) uintptr { return 1 })
	})
	return &comHandler{vtbl: &[4]uintptr{u.queryInterface, u.addRef, u.release, syscall.NewCallback(invoke)}, iid: iid}
}

// A navigation of the daemon's origin goes on only when the daemon proves, now, that it answers there
// (windowConfig.allow): a stranger that took the port while the daemon was away never has a page of
// its own loaded in the window. One to the page's origin of an earlier start of the daemon is cancelled too,
// and the window signs in at the new one, from its loop.
func navigationStarting(_, _ uintptr, args unsafe.Pointer) uintptr {
	var uri *uint16
	allowed, again := false, false
	if comCall(args, vtNavigationStartingGetURI, uintptr(unsafe.Pointer(&uri))) == nil && uri != nil {
		allowed, again = theWindow.cfg.allow(windows.UTF16PtrToString(uri))
		windows.CoTaskMemFree(unsafe.Pointer(uri))
	}
	if !allowed {
		_ = comCall(args, vtNavigationStartingPutCancel, 1)
	}
	if again {
		procPostMessageW.Call(theWindow.hwnd, wmSignInAgain, 0, 0)
	}
	return 0
}

// wmSignInAgain asks the window to sign in at the page's origin of the daemon's new start.
const wmSignInAgain = wmApp + 16

// signInAgain opens the page at the daemon's new origin with a new window ticket: the daemon started again, and
// the page of its earlier start reloaded (allow's again).
func (w *win) signInAgain() {
	if !w.ready {
		return
	}
	address, err := w.cfg.signIn()
	if err != nil {
		w.logf("the window could not sign in at the daemon's new address: %v", err)
		return
	}
	view, err := w.chromium.GetController().GetCoreWebView2()
	if err != nil {
		w.logf("the window could not sign in at the daemon's new address: %v", err)
		return
	}
	if err := view.Navigate(address); err != nil {
		w.logf("the window could not open the daemon's new address: %v", err)
	}
}

func newWindowRequested(_, _ uintptr, args unsafe.Pointer) uintptr {
	_ = comCall(args, vtNewWindowRequestedPutHandled, 1)
	return 0
}
