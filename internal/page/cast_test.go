package page

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func acks(b *cdptest.Browser) int {
	n := 0
	for _, c := range b.Calls() {
		if c == "Page.screencastFrameAck" {
			n++
		}
	}
	return n
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A frame is acknowledged when its viewer says it took it, not before and not on a timer: a viewer that holds a frame holds the screencast.
func TestFrameAckedWhenTaken(t *testing.T) {
	_, b, p := fakePage(t, cdptest.NoFrame)
	frames := make(chan func(), 8)
	stop := p.WatchFrames(480, func(_ []byte, taken func()) { frames <- taken })
	defer stop()
	var taken func()
	select {
	case taken = <-frames: // the fake sends a frame when the cast starts
	case <-time.After(3 * time.Second):
		t.Fatal("no frame")
	}
	time.Sleep(150 * time.Millisecond)
	if n := acks(b); n != 0 {
		t.Fatalf("%d acks before the viewer took the frame", n)
	}
	taken()
	taken() // again: still one ack
	eventually(t, "the ack", func() bool { return acks(b) == 1 })
	time.Sleep(50 * time.Millisecond)
	if n := acks(b); n != 1 {
		t.Errorf("%d acks for one frame", n)
	}
}

// With several viewers the first to take a frame lets the next come.
func TestFastestViewerSetsThePace(t *testing.T) {
	_, b, p := fakePage(t, cdptest.NoFrame)
	slow := make(chan func(), 8)
	fast := make(chan func(), 8)
	stopSlow := p.WatchFrames(480, func(_ []byte, taken func()) { slow <- taken })
	defer stopSlow()
	<-slow
	stopFast := p.WatchFrames(480, func(_ []byte, taken func()) { fast <- taken })
	defer stopFast()
	<-fast // the frame it joined on: no ack is owed for it
	if n := acks(b); n != 0 {
		t.Fatalf("%d acks while nobody took a frame", n)
	}
	b.Screencast("T0")
	// The slow viewer holds the new frame, the fast one takes it.
	select {
	case taken := <-fast:
		taken()
	case <-time.After(3 * time.Second):
		t.Fatal("no new frame")
	}
	eventually(t, "the ack of the fast viewer", func() bool { return acks(b) == 1 })
}

// A frame nobody watches is acknowledged at once: Chrome sends no more until it is.
func TestFrameWithoutViewerIsAcked(t *testing.T) {
	_, b, p := fakePage(t, cdptest.NoFrame)
	stop := p.WatchFrames(480, func(_ []byte, taken func()) { taken() })
	eventually(t, "the cast", func() bool { return b.Casting("T0") })
	stop()
	eventually(t, "the cast to stop", func() bool { return !b.Casting("T0") })
}

// The screencast runs while someone watches and stops with the last viewer.
func TestCastStopsWithTheLastViewer(t *testing.T) {
	_, b, p := fakePage(t, cdptest.NoFrame)
	if b.Casting("T0") {
		t.Fatal("a cast with no viewer")
	}
	stopA := p.Watch(480, func([]byte) {})
	eventually(t, "the cast to start", func() bool { return b.Casting("T0") })
	stopB := p.Watch(1280, func([]byte) {})
	// The wider viewer restarts the cast at its width; it runs still.
	eventually(t, "the wide cast", func() bool {
		return slices.ContainsFunc(b.Sent(), func(s string) bool { return containsAll(s, "startScreencast", "1280") })
	})
	stopB()
	eventually(t, "the narrow cast again", func() bool {
		sent := b.Sent()
		for i := len(sent) - 1; i >= 0; i-- {
			if strings.Contains(sent[i], "startScreencast") {
				return strings.Contains(sent[i], "480")
			}
		}
		return false
	})
	if !b.Casting("T0") {
		t.Fatal("the cast stopped while a viewer is left")
	}
	stopA()
	eventually(t, "the cast to stop with the last viewer", func() bool { return !b.Casting("T0") })
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
