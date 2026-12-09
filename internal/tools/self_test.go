package tools

import (
	"strings"
	"testing"
)

// The daemon's address beyond loopback (serve --listen) is the daemon's in every form of it: an IPv4 address
// inside IPv6 or written short is that address, and a session opens none of them, private networks allowed or
// not.
func TestSelfBeyondLoopback(t *testing.T) {
	g := newRig(t)
	g.r.Self = []string{"127.0.0.1:4331", "100.64.0.5:4432", "[fd00::5]:4433"}
	ws := g.c.WorkspaceID
	for _, allow := range []string{"true", "false"} {
		g.setSettings(`{"addresses":{"allowPrivate":` + allow + `}}`)
		for _, u := range []string{
			"https://100.64.0.5:4432/api/v1/health", "https://[::ffff:100.64.0.5]:4432/", "https://[::ffff:6440:5]:4432/",
			"https://1681915909:4432/", "https://0x64.0x40.0.5:4432/", "https://[fd00:0::5]:4433/", "https://[FD00::0005]:4433/",
			"wss://100.64.0.5:4432/mcp",
		} {
			if got := g.r.Refused(ws, u); got != isSelf {
				t.Errorf("allowPrivate %s: Refused(%q) = %q, want the daemon itself", allow, u, got)
			}
		}
		// Another port of that address is not the daemon.
		if got := g.r.Refused(ws, "https://100.64.0.5:443/"); strings.HasPrefix(got, isSelf) {
			t.Errorf("allowPrivate %s: another port is taken for the daemon: %q", allow, got)
		}
	}
}
