package api_test

import (
	"context"
	"net"
	"net/http"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
)

// A browser takes every name under localhost for this machine's loopback (the page's origin is
// http://<label>.localhost:<port>, #108); Go's resolver does not, so the tests' clients connect to 127.0.0.1 for
// them, as a browser would when [::1] does not answer.
func init() {
	t := http.DefaultTransport.(*http.Transport)
	dial := t.DialContext
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, port, err := net.SplitHostPort(addr); err == nil && strings.HasSuffix(strings.ToLower(host), ".localhost") {
			addr = net.JoinHostPort("127.0.0.1", port)
		}
		return dial(ctx, network, addr)
	}
}

// pageOf is the page's origin of srv on the port of base ("http://127.0.0.1:<port>").
func pageOf(srv *api.Server, base string) string {
	return srv.PageOrigin(base[strings.LastIndex(base, ":")+1:])
}
