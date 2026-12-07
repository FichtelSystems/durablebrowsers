//go:build !windows

package main

import (
	"os"
	"syscall"
)

// lockFile takes the whole file for this process, or fails at once when another process has it.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
