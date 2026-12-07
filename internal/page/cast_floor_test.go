package page

import (
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A small cast is a tile: its frame is not acknowledged sooner than smallInterval after it came, however fast its viewer took it.
func TestSmallCastHasAFloor(t *testing.T) {
	_, b, p := fakePage(t, cdptest.NoFrame)
	frames := make(chan func(), 8)
	stop := p.WatchFrames(480, func(_ []byte, taken func()) { frames <- taken })
	defer stop()
	taken := <-frames
	taken()
	time.Sleep(smallInterval / 3)
	if n := acks(b); n != 0 {
		t.Errorf("%d acks before the floor", n)
	}
	eventually(t, "the ack after the floor", func() bool { return acks(b) == 1 })
}
