//go:build windows

package main

import (
	"errors"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The icon in the notification area: Shell_NotifyIconW and a hidden window that gets its clicks,
// through user32 and shell32 as Windows has them.

// user32, kernel32 and what the window uses as well are in win32_windows.go.
var (
	shell32 = windows.NewLazySystemDLL("shell32.dll")

	procPostMessageW           = user32.NewProc("PostMessageW")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procLoadIconW              = user32.NewProc("LoadIconW")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procShellNotifyIconW       = shell32.NewProc("Shell_NotifyIconW")
	procGetConsoleProcessList  = kernel32.NewProc("GetConsoleProcessList")
	procFreeConsole            = kernel32.NewProc("FreeConsole")
)

const (
	wmNull        = 0x0000
	wmEndSession  = 0x0016
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmTrayRefresh = wmApp + 2

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x01
	nifIcon    = 0x02
	nifTip     = 0x04
	nifInfo    = 0x10

	niifInfo  = 0x1
	niifError = 0x3

	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	idiApplication = 32512
)

type notifyIconData struct {
	Size            uint32
	Wnd             uintptr
	ID              uint32
	Flags           uint32
	CallbackMessage uint32
	Icon            uintptr
	Tip             [128]uint16
	State           uint32
	StateMask       uint32
	Info            [256]uint16
	Version         uint32
	InfoTitle       [64]uint16
	InfoFlags       uint32
	GUIDItem        windows.GUID
	BalloonIcon     uintptr
}

func trayAvailable() error { return nil }

type note struct {
	text  string
	error bool
}

type winTray struct {
	app            *trayApp
	wnd            uintptr
	icon           uintptr
	taskbarCreated uint32
	poke           chan struct{}

	mu     sync.Mutex
	status trayStatus
	notes  []note
	acting sync.Mutex
}

func runTray(a *trayApp, first error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hideConsole()

	t := &winTray{app: a, poke: make(chan struct{}, 1), status: a.status()}
	if first != nil {
		t.notes = append(t.notes, note{first.Error(), true})
	}
	instance, _, _ := procGetModuleHandleW.Call(0)
	class, _ := windows.UTF16PtrFromString("durablebrowsers-tray")
	wc := wndClassEx{wndProc: windows.NewCallback(t.proc), instance: windows.Handle(instance), className: class}
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return errors.New("the tray's window class: " + err.Error())
	}
	title, _ := windows.UTF16PtrFromString("durablebrowsers")
	// A window that is never shown; it gets the icon's messages.
	wnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 0, 0, 0, 0, instance, 0)
	if wnd == 0 {
		return errors.New("the tray's window: " + err.Error())
	}
	t.wnd = wnd
	t.icon = appIcon(iconSmall)
	taskbar, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(taskbar)))
	t.taskbarCreated = uint32(r)
	if !t.notify(nimAdd, nil) {
		procDestroyWindow.Call(wnd)
		return errors.New("the notification area did not take the icon")
	}
	t.refresh()

	stop := make(chan struct{})
	defer close(stop)
	go t.poll(stop)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	go func() {
		select {
		case <-sig:
			procPostMessageW.Call(wnd, wmClose, 0, 0)
		case <-stop:
		}
	}()

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// hideConsole lets go of a console that is the tray's alone, the one Windows opens for the logon
// entry.
func hideConsole() {
	var ids [2]uint32
	if n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&ids[0])), 2); n == 1 {
		procFreeConsole.Call()
	}
}

func (t *winTray) poll(stop <-chan struct{}) {
	tick := time.NewTicker(trayPoll)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
		case <-t.poke:
		}
		s := t.app.status()
		if t.app.updated(s) {
			if err := t.app.restart(t.app.self.path, t.app.c); err == nil {
				procPostMessageW.Call(t.wnd, wmClose, 0, 0)
				return
			}
		}
		t.mu.Lock()
		t.status = s
		t.mu.Unlock()
		procPostMessageW.Call(t.wnd, wmTrayRefresh, 0, 0)
	}
}

func (t *winTray) proc(wnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case wmTrayIcon:
		switch uint32(lParam) & 0xffff {
		case wmLButtonUp, wmRButtonUp:
			t.menu()
		}
		return 0
	case wmTrayRefresh:
		t.refresh()
		return 0
	case wmClose:
		procDestroyWindow.Call(wnd)
		return 0
	case wmEndSession:
		if wParam != 0 {
			t.notify(nimDelete, nil)
		}
		return 0
	case wmDestroy:
		t.notify(nimDelete, nil)
		procPostQuitMessage.Call(0)
		return 0
	}
	if t.taskbarCreated != 0 && uint32(msg) == t.taskbarCreated {
		t.notify(nimAdd, nil)
		t.refresh()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(wnd, msg, wParam, lParam)
	return r
}

func (t *winTray) notify(op uintptr, n *note) bool {
	d := notifyIconData{Wnd: t.wnd, ID: 1, Flags: nifMessage | nifIcon | nifTip, CallbackMessage: wmTrayIcon, Icon: t.icon}
	d.Size = uint32(unsafe.Sizeof(d))
	t.mu.Lock()
	copyUTF16(d.Tip[:], t.status.tip())
	t.mu.Unlock()
	if n != nil {
		d.Flags |= nifInfo
		copyUTF16(d.Info[:], n.text)
		copyUTF16(d.InfoTitle[:], "durablebrowsers")
		d.InfoFlags = niifInfo
		if n.error {
			d.InfoFlags = niifError
		}
	}
	r, _, _ := procShellNotifyIconW.Call(op, uintptr(unsafe.Pointer(&d)))
	return r != 0
}

func (t *winTray) refresh() {
	t.mu.Lock()
	notes := t.notes
	t.notes = nil
	t.mu.Unlock()
	t.notify(nimModify, nil)
	for i := range notes {
		t.notify(nimModify, &notes[i])
	}
}

func (t *winTray) menu() {
	t.mu.Lock()
	items := trayMenu(t.status)
	t.mu.Unlock()
	m, _, _ := procCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer procDestroyMenu.Call(m)
	for _, it := range items {
		if it.Separator {
			procAppendMenuW.Call(m, mfSeparator, 0, 0)
			continue
		}
		flags := uintptr(mfString)
		if !it.Enabled {
			flags |= mfGrayed
		}
		label, _ := windows.UTF16PtrFromString(it.Label)
		procAppendMenuW.Call(m, flags, uintptr(it.ID), uintptr(unsafe.Pointer(label)))
	}
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	procSetForegroundWindow.Call(t.wnd)
	id, _, _ := procTrackPopupMenu.Call(m, tpmRightButton|tpmReturnCmd|tpmNoNotify, uintptr(p.X), uintptr(p.Y), 0, t.wnd, 0)
	procPostMessageW.Call(t.wnd, wmNull, 0, 0)
	if id != 0 && int(id) != itemStatus {
		go t.run(int(id))
	}
}

func (t *winTray) run(id int) {
	if !t.acting.TryLock() {
		return
	}
	defer t.acting.Unlock()
	text, exit, err := t.app.do(id)
	t.mu.Lock()
	if err != nil {
		t.notes = append(t.notes, note{err.Error(), true})
	} else if text != "" {
		t.notes = append(t.notes, note{text, false})
	}
	t.mu.Unlock()
	if exit {
		procPostMessageW.Call(t.wnd, wmClose, 0, 0)
		return
	}
	select {
	case t.poke <- struct{}{}:
	default:
	}
	procPostMessageW.Call(t.wnd, wmTrayRefresh, 0, 0)
}

func copyUTF16(dst []uint16, s string) {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}
