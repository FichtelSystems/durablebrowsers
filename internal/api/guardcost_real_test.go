package api_test

import (
	"sort"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// TestRealGuardCostWithStore is TestRealGuardCost's variant on the daemon's own rule: every request of a page
// is stopped to ask it, and each answer reads the workspace's settings from the real store.
func TestRealGuardCostWithStore(t *testing.T) {
	_, site, cs := startReal(t, "guardcost")
	tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/rules/images"})
	var times []time.Duration
	for i := range 9 {
		start := time.Now()
		tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/rules/images?again=" + string(rune('a'+i))})
		times = append(times, time.Since(start))
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	median := times[len(times)/2]
	t.Logf("%d pictures, every request asked of the rule with the store: %v (median of 9), %v a request", fixture.Images, median, median/fixture.Images)
	if median > 10*time.Second {
		t.Errorf("a page of %d pictures took %v", fixture.Images, median)
	}
}
