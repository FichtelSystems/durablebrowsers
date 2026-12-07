//go:build windows

// Package winui is the little the launcher and the setup show and do of Windows' own.
package winui

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createNoWindow = 0x08000000
	mbOK           = 0x0
	mbIconError    = 0x10
	pmNoRemove     = 0x0
)

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procPeekMessage              = user32.NewProc("PeekMessageW")
	procMessageBox               = user32.NewProc("MessageBoxW")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
)

const asfwAny = ^uintptr(0)

// LetForward passes on the right to bring a window to the front, which Windows gives only to the process the owner just started.
func LetForward() {
	procAllowSetForegroundWindow.Call(asfwAny)
}

// CREATE_NO_WINDOW, never DETACHED_PROCESS.
func Hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

func Started() {
	var m [48]byte // MSG
	procPeekMessage.Call(uintptr(unsafe.Pointer(&m[0])), 0, 0, 0, pmNoRemove)
}

func Error(text string) {
	t, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	title, _ := windows.UTF16PtrFromString("durablebrowsers")
	procMessageBox.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(title)), mbOK|mbIconError)
}
