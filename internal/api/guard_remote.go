package api

import (
	"context"
	"net"
	"net/http"
	"slices"
	"strings"
)

// A listener beyond loopback (#71): a chosen address of this machine (WSL's adapter, a VPN address) that
// clients on other machines reach. It serves TLS alone, and keys alone: the page, its sign-in, the owner's
// token and every route of the owner's stay on loopback, where the page's origin is (origin.go). What it
// answers is the API under /api/v1 and MCP under /mcp, each with a key.

// Remote is the listener beyond loopback.
type Remote struct {
	// Addr is the address it listens on: an IP address and a port, "100.64.0.5:4331".
	Addr string
	// Names are the host names its certificate is for, besides the IP address: a Host header may give one of
	// them, with the port.
	Names []string
}

type remoteKey struct{}

// RemoteHandler is the handler for the listener of s.Remote, which must serve TLS: the routes of Handler, each
// request marked as one of that listener.
func (s *Server) RemoteHandler() http.Handler {
	h := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteKey{}, true)))
	})
}

// onRemote reports whether the request came in on the listener beyond loopback.
func onRemote(r *http.Request) bool {
	on, _ := r.Context().Value(remoteKey{}).(bool)
	return on
}

// scheme is the scheme the request was served with: an origin of the daemon's is compared with it.
func scheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

// remoteName reports whether host (a Host header) names the listener beyond loopback: its IP address or one
// of its certificate's names, on its port. A Host without a port is the scheme's own, 443.
func (s *Server) remoteName(host string) bool {
	if s.Remote == nil {
		return false
	}
	ip, port, err := net.SplitHostPort(s.Remote.Addr)
	if err != nil {
		return false
	}
	name, p, err := net.SplitHostPort(host)
	if err != nil {
		name, p = host, "443"
	}
	if p != port || name == "" {
		return false
	}
	if a, b := net.ParseIP(strings.Trim(name, "[]")), net.ParseIP(ip); a != nil {
		return b != nil && a.Equal(b)
	}
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	return slices.ContainsFunc(s.Remote.Names, func(n string) bool { return nameMatches(strings.ToLower(n), name) })
}

// nameMatches reports whether a certificate's DNS name covers a host name: the same name, or a wildcard
// (*.example.net) for one label more, as a TLS client takes it.
func nameMatches(pattern, name string) bool {
	if rest, ok := strings.CutPrefix(pattern, "*."); ok {
		label, parent, found := strings.Cut(name, ".")
		return found && label != "" && parent == rest
	}
	return pattern == name
}

// loopbackConn reports whether the request came in on a loopback listener. A listener that is not known (a test's
// request handed to the handler directly) counts as loopback: http.Server always names it, so in the daemon a
// connection of another address is refused by the guard whenever it did not come in on the listener beyond
// loopback.
func loopbackConn(r *http.Request) bool {
	host, _, err := net.SplitHostPort(listener(r))
	if err != nil {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const (
	localOnlyMessage = "this address takes keys alone: the owner's token, the page and its sign-in are on the daemon's machine (127.0.0.1)"
	remotePaths      = "this address answers the API under /api/v1 and MCP under /mcp, with a key: the page is on the daemon's machine (127.0.0.1)"
)

// remoteGate is the guard's part for a request of the listener beyond loopback, after its Host was taken:
// TLS, the API's and MCP's paths, an Origin of this address in its scheme or none. false when it answered.
func (s *Server) remoteGate(w http.ResponseWriter, r *http.Request, kind int) bool {
	if r.TLS == nil {
		fail(w, http.StatusForbidden, "tls_required", "this address is served over TLS alone")
		return false
	}
	if !apiPath(r.URL.Path) {
		fail(w, http.StatusNotFound, "not_here", remotePaths)
		return false
	}
	// No page of the daemon's runs here, and no origin is allowed in (--allow-origin and the embedders are the
	// page's): a browser's request is refused, a client that sends its own address as its Origin is taken.
	if o := r.Header.Get("Origin"); o != "" && !ownClient(r, kind, o) {
		fail(w, http.StatusForbidden, "forbidden_origin", "this origin may not call the daemon")
		return false
	}
	if report(r) {
		fail(w, http.StatusForbidden, "forbidden_report", "the daemon takes no reports")
		return false
	}
	return true
}

// localOnly refuses a route of the owner's, or of the page's sign-in, on the listener beyond loopback.
func localOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if onRemote(r) {
			fail(w, http.StatusForbidden, "local_only", localOnlyMessage)
			return
		}
		next(w, r)
	}
}
