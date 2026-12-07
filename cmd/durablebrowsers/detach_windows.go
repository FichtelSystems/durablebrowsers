//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

const (
	createNoWindow      = 0x08000000
	createNewProcessGrp = 0x00000200
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

// CREATE_NO_WINDOW, never DETACHED_PROCESS.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow | createNewProcessGrp}
}
