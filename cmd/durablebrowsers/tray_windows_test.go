//go:build windows

package main

import (
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray and the window show the mark the exe carries (rsrc_windows_amd64.syso, linked into the test
// binary too), not Windows' generic icon.
func TestAppIconIsTheExesOwn(t *testing.T) {
	generic, _, _ := procLoadIconW.Call(0, idiApplication)
	for _, size := range []int{iconSmall, iconLarge} {
		if icon := appIcon(size); icon == 0 || icon == generic {
			t.Errorf("size %d: icon %x, the generic one is %x", size, icon, generic)
		}
	}
}

func TestCopyUTF16CutsToFit(t *testing.T) {
	var tip [128]uint16
	copyUTF16(tip[:], trayStatus{Up: true, Err: strings.Repeat("x", 300)}.tip())
	if tip[127] != 0 {
		t.Error("a long tip has no terminating zero")
	}
	if got := windows.UTF16ToString(tip[:]); len(got) != 127 || !strings.HasPrefix(got, "durablebrowsers\nThe daemon answers") {
		t.Errorf("a long tip: %q", got)
	}
	var short [8]uint16
	copyUTF16(short[:], "ab")
	if windows.UTF16ToString(short[:]) != "ab" {
		t.Errorf("a short one: %v", short)
	}
}

// The struct Shell_NotifyIconW reads must have the size Windows expects of NOTIFYICONDATAW (with its
// GUID and balloon icon) on this architecture.
func TestNotifyIconDataSize(t *testing.T) {
	want := uintptr(976)
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = 956
	}
	if got := unsafe.Sizeof(notifyIconData{}); got != want {
		t.Errorf("NOTIFYICONDATAW is %d bytes, want %d", got, want)
	}
}
