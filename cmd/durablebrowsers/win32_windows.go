//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// What the window (window_windows.go) and the tray (tray_windows.go) both need of Win32: a window
// class, a window, its message loop.

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procLoadIconMetric      = windows.NewLazySystemDLL("comctl32.dll").NewProc("LoadIconMetric")
)

const (
	wmDestroy = 0x0002
	wmClose   = 0x0010
	// wmApp is WM_APP, the first message of an application's own: the tray's, then the window's.
	wmApp = 0x8000
)

const iconResource = 1

const (
	iconSmall = 0
	iconLarge = 1
)

// appIcon is the exe's icon at a size for the screen's scale, or Windows' generic application icon
// when the exe has none (a build for which no resources were linked).
func appIcon(size int) uintptr {
	instance, _, _ := procGetModuleHandleW.Call(0)
	var icon uintptr
	if procLoadIconMetric.Find() == nil {
		if hr, _, _ := procLoadIconMetric.Call(instance, iconResource, uintptr(size), uintptr(unsafe.Pointer(&icon))); hr == 0 && icon != 0 {
			return icon
		}
	}
	const (
		imageIcon  = 1
		smCxIcon   = 11
		smCxSmIcon = 49
	)
	metric := uintptr(smCxIcon)
	if size == iconSmall {
		metric = smCxSmIcon
	}
	cx, _, _ := procGetSystemMetrics.Call(metric)
	cy, _, _ := procGetSystemMetrics.Call(metric + 1)
	if icon, _, _ = procLoadImageW.Call(instance, iconResource, imageIcon, cx, cy, 0); icon != 0 {
		return icon
	}
	icon, _, _ = procLoadIconW.Call(0, idiApplication)
	return icon
}

type point struct{ X, Y int32 }

type msg struct {
	hwnd    windows.HWND
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
	private uint32
}

type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   windows.Handle
	icon       windows.Handle
	cursor     windows.Handle
	background windows.Handle
	menuName   *uint16
	className  *uint16
	iconSm     windows.Handle
}
