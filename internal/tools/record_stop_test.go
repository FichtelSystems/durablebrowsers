package tools

import (
	"os"
	"testing"
	"time"
)

func TestStoppedHostGetsNoLatePicture(t *testing.T) {
	g := newRig(t)
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	dir := g.r.host.ReplayDir(g.current())
	g.r.host.Shutdown()
	count := func() int {
		left, _ := os.ReadDir(dir)
		return len(left)
	}
	at := count()
	time.Sleep(settleQuiet + 600*time.Millisecond)
	if got := count(); got != at {
		t.Errorf("written after the stop: %d files, then %d, in %s", at, got, dir)
	}
}
