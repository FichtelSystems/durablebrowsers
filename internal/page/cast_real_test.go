package page

import (
	"sync/atomic"
	"testing"
	"time"
)

// A page that paints all the time: a CSS animation of the background.
const paintingPage = "data:text/html,<body style='margin:0'><style>@keyframes c{from{background:red}to{background:blue}}body{animation:c 1s linear infinite alternate;height:100vh}</style>"

// TestRealCastFollowsTheViewer: a page that paints all the time, a large cast and a viewer that holds each frame for 300 ms.
func TestRealCastFollowsTheViewer(t *testing.T) {
	count := func(hold time.Duration) int32 {
		ctx, p := realPage(t)
		if _, err := p.Navigate(ctx, paintingPage); err != nil {
			t.Fatal(err)
		}
		var n atomic.Int32
		stop := p.WatchFrames(1280, func(_ []byte, taken func()) {
			n.Add(1)
			if hold == 0 {
				taken()
			} else {
				time.AfterFunc(hold, taken)
			}
		})
		time.Sleep(3 * time.Second)
		stop()
		return n.Load()
	}
	fast, slow := count(0), count(300*time.Millisecond)
	t.Logf("frames in 3 s: %d taken at once, %d held 300 ms", fast, slow)
	if slow < 5 || slow > 60 {
		t.Errorf("a viewer that takes a frame in 300 ms got %d frames in 3 s", slow)
	}
	// A loaded machine renders too few frames for the quick viewer to show the difference (58 and 75
	// seen against 155 alone).
	if fast < 100 {
		t.Skipf("the machine was too slow to tell: a quick viewer got only %d frames", fast)
	}
	if fast < 3*slow {
		t.Errorf("a quick viewer got %d frames, a slow one %d: the pace does not follow the viewer", fast, slow)
	}
}
