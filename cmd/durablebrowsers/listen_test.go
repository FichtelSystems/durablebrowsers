package main

import (
	"errors"
	"net"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The daemon holds its port on 127.0.0.1 and on [::1]: a browser reaches the page's origin, a name under localhost,
// on [::1] first (#108).
func TestTheDaemonHoldsBothLoopbacks(t *testing.T) {
	if has, err := loopbackV6(); err != nil || !has {
		t.Skip("this machine has no IPv6 on loopback: ", err)
	}
	lns, v6, err := listenLoopback(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(lns) != 2 || !v6 {
		t.Fatalf("%d listeners, [::1] %v", len(lns), v6)
	}
	a4, a6 := lns[0].Addr().(*net.TCPAddr), lns[1].Addr().(*net.TCPAddr)
	if !a4.IP.Equal(net.IPv4(127, 0, 0, 1)) || !a6.IP.Equal(net.IPv6loopback) || a4.Port != a6.Port {
		t.Errorf("listens on %s and %s", a4, a6)
	}
	port := a4.Port
	for _, ln := range lns {
		ln.Close()
	}

	// Another program on [::1] at the port: the daemon does not start there.
	other, err := net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(port)))
	if err != nil {
		t.Skip("the port went elsewhere: ", err)
	}
	defer other.Close()
	if lns, _, err := listenLoopback(port); err == nil || !strings.Contains(err.Error(), "[::1]") {
		for _, ln := range lns {
			ln.Close()
		}
		t.Errorf("the daemon starts while another program holds [::1]:%d: %v", port, err)
	}
	// 127.0.0.1 is let go again: nothing holds it after the refusal.
	if ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err != nil {
		t.Errorf("127.0.0.1:%d stays held after the refusal: %v", port, err)
	} else {
		ln.Close()
	}
}

// Only an error that says there is no [::1] lets the daemon start on 127.0.0.1 alone; any other failure to find
// out stops it, since a program could then hold [::1] and get the page's requests.
func TestNoIPv6IsOnlyWhatSaysSo(t *testing.T) {
	for _, e := range noIPv6Errnos {
		if !noIPv6(&net.OpError{Op: "listen", Err: e}) {
			t.Errorf("%v is not read as no IPv6", e)
		}
	}
	for _, err := range []error{errors.New("too many open files"), &net.OpError{Op: "listen", Err: syscall.Errno(10048)}, &net.OpError{Op: "listen", Err: syscall.Errno(10055)}} {
		if noIPv6(err) {
			t.Errorf("%v is read as no IPv6", err)
		}
	}
}
