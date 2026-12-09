package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"syscall"
)

// listenAttempts is how often port 0 is tried again when [::1] has the port 127.0.0.1 got.
const listenAttempts = 20

// listenLoopback listens on 127.0.0.1 and on [::1] on the same port, the first listener 127.0.0.1's. The page's
// origin is a name under localhost (#108), which a browser connects to on [::1] first: another program that held
// [::1] on the daemon's port would get the page's requests. So the daemon holds both, and does not start when it
// cannot hold [::1] on a machine that has it. Only a machine without IPv6 on loopback starts on 127.0.0.1 alone
// (v6 false): there no program can listen on [::1], and a browser falls back to 127.0.0.1.
func listenLoopback(port int) (lns []net.Listener, v6 bool, err error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for attempt := 1; ; attempt++ {
		v4, err := net.Listen("tcp", addr)
		if err != nil {
			return nil, false, fmt.Errorf("%s is taken: is durablebrowsers running already? (%w)", addr, err)
		}
		has, err := loopbackV6()
		if err != nil {
			v4.Close()
			return nil, false, fmt.Errorf("whether this machine has [::1] could not be found out, so the daemon does not start: a browser reaches the page's address there first (%w)", err)
		}
		if !has {
			return []net.Listener{v4}, false, nil
		}
		got := v4.Addr().(*net.TCPAddr).Port
		ln6, err := net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(got)))
		if err == nil {
			return []net.Listener{v4, ln6}, true, nil
		}
		v4.Close()
		if port == 0 && attempt < listenAttempts {
			continue
		}
		return nil, false, fmt.Errorf("[::1]:%d is taken by another program: a browser would reach it at the page's address (a name under localhost), so the daemon does not start; end that program or take another --port (%w)", got, err)
	}
}

// loopbackV6 reports whether this machine has IPv6 on loopback: whether anything can listen on [::1]. It fails
// closed: only an error that says there is no such address or family is "no"; any other is an error.
func loopbackV6() (bool, error) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err == nil {
		ln.Close()
		return true, nil
	}
	if noIPv6(err) {
		return false, nil
	}
	return false, err
}

// noIPv6 reports whether err says the machine has no [::1] to listen on.
func noIPv6(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	for _, e := range noIPv6Errnos {
		if errno == e {
			return true
		}
	}
	return false
}
