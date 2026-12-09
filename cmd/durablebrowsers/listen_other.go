//go:build !windows

package main

import "syscall"

// No IPv6, or no [::1].
var noIPv6Errnos = []syscall.Errno{syscall.EAFNOSUPPORT, syscall.EADDRNOTAVAIL, syscall.EPROTONOSUPPORT}
