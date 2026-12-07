package tools

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

func TestRealWatch(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	s := g.open("watch")
	on := fmt.Sprintf(`"session": %q`, s)

	// The text appears 3 s after the load.
	g.ok("browser_navigate", `{"url": "`+site.URL+`/watch?after=3000", `+on+`}`)
	start := time.Now()
	text := g.ok("browser_watch", `{"text": "Build finished", "every": 0.5, "limit": 10, `+on+`}`)
	took := time.Since(start)
	if !strings.Contains(text, `: text "Build finished" appeared`) || took < 1500*time.Millisecond || took > 8*time.Second {
		t.Errorf("after %v:\n%s", took, text)
	}
	t.Logf("the text, after %v:\n%s", took, text)

	// The video: the page films its canvas for 3 s first.
	g.ok("browser_wait", `{"text": "Clip ready", "timeout": 12, `+on+`}`)
	started := g.call("browser_watch", `{"ended": true, "play": true, "every": 0.5, `+on+`}`)
	if started.IsError || !strings.Contains(started.Text, "watch w2 runs") {
		t.Fatalf("the video's watch did not run as a job:\n%s", started.Text)
	}
	var end *Result
	for range 3 {
		if end = g.call("browser_watch", `{"id": "w2"}`); strings.Contains(end.Text, "ended after") {
			break
		}
	}
	t.Logf("the video:\n%s", end.Text)
	for _, want := range []string{": the media ended", "media: ", " to 0:0", ", ended", "of the media's time"} {
		if !strings.Contains(end.Text, want) {
			t.Errorf("no %q:\n%s", want, end.Text)
		}
	}
	if _, err := jpeg.Decode(bytes.NewReader(end.Image)); err != nil {
		t.Errorf("the sheet: %v", err)
	}
	if !strings.Contains(end.Text, "most change: ") {
		t.Errorf("no change between the video's pictures:\n%s", end.Text)
	}
	if one := g.call("browser_watch", `{"id": "w2", "frame": 3}`); one.IsError || len(one.Image) == 0 {
		t.Errorf("frame 3: %s", one.Text)
	}
}
