package main

import (
	"context"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
)

// loopbackBase reads --url: http, an IP address of this machine's loopback (127/8 or ::1, never a
// name, which could resolve elsewhere) and a port, nothing else.
func loopbackBase(raw string) (string, error) {
	bad := func(why string) (string, error) {
		return "", fmt.Errorf("--url must be http://127.0.0.1:PORT, an address of this machine's loopback: %s", why)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return bad("it is not an address")
	}
	if u.Scheme != "http" {
		return bad("the scheme is http")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return bad("no login, path or query")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || !ip.IsLoopback() {
		return bad("the host is a loopback IP address")
	}
	if n, err := strconv.Atoi(u.Port()); err != nil || n < 1 || n > 65535 {
		return bad("a port is needed")
	}
	return "http://" + u.Host, nil
}

func (b *bridge) findGiven() (string, error) {
	base, err := loopbackBase(b.url)
	if err != nil {
		return "", err
	}
	p, err := b.prover(base)
	if err != nil {
		return "", err
	}
	c, err := p.dial(context.Background())
	if err != nil {
		return "", err
	}
	c.Close()
	return base, nil
}
