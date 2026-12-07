package tools

import (
	"testing"
	"time"
)

// Every request of a guarded browser now asks the rule, which reads the workspace's settings from the store:
// what one answer costs is measured on a real store, with the lists of a workspace that uses them.
func TestRuleCostWithTheStore(t *testing.T) {
	g := newRig(t)
	g.setSettings(`{"addresses":{"allowedHosts":["shop.test","*.cdn.test","api.test:8443"],"blockedHosts":["ads.test","*.track.test"]}}`)
	ws := g.c.WorkspaceID
	const n = 2000
	start := time.Now()
	for range n {
		if g.r.Refused(ws, "https://img.cdn.test/a.png") != "" {
			t.Fatal("an allowed host was refused")
		}
	}
	per := time.Since(start) / n
	t.Logf("one answer of the rule with a store: %v (%d answers)", per, n)
	if per > 5*time.Millisecond {
		t.Errorf("one answer of the rule takes %v", per)
	}
}
