//go:build !windows && !linux

package chrome

import "syscall"

func procAttr() *syscall.SysProcAttr { return nil }
