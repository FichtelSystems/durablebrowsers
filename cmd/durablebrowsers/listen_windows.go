package main

import "syscall"

// WSAEAFNOSUPPORT and WSAEADDRNOTAVAIL: no IPv6, or no [::1].
var noIPv6Errnos = []syscall.Errno{10047, 10049}
