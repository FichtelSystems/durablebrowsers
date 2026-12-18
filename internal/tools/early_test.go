package tools

import (
	"bytes"
	"image/jpeg"
	"strings"
	"testing"
)

func TestNavigateTakesFramesAtTimes(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_navigate", `{"url": "https://shop.test/start", "frames": [300, 0, 100]}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	lines := strings.Split(res.Text, "\n")
	if !strings.Contains(lines[0], "shown at") || !strings.Contains(lines[0], "loaded at") {
		t.Errorf("the head line says nothing of the load: %s", lines[0])
	}
	i := strings.Index(res.Text, "frames, from the start of the navigation:\n- 0 ms")
	if i < 0 || !strings.Contains(res.Text[i:], "\n- 100 ms") || !strings.Contains(res.Text[i:], "\n- 300 ms") {
		t.Fatalf("the frames in order:\n%s", res.Text)
	}
	if n := len(shotLine.FindAllString(res.Text, -1)); n != 4 {
		t.Errorf("%d picture ids, want 3 frames and the sheet:\n%s", n, res.Text)
	}
	if !strings.Contains(res.Text, `textbox "Search"`) {
		t.Errorf("no snapshot:\n%s", res.Text)
	}
	if _, err := jpeg.Decode(bytes.NewReader(res.Image)); err != nil {
		t.Errorf("the sheet: %v", err)
	}
	shots := 0
	for _, c := range g.browser().Calls() {
		if c == "Page.captureScreenshot" {
			shots++
		}
	}
	if shots < 3 {
		t.Errorf("%d pictures taken, want 3 and the session's still", shots)
	}

	for args, want := range map[string]string{
		`{"url": "https://shop.test/", "frames": []}`:                                             "frames takes 1 to 8",
		`{"url": "https://shop.test/", "frames": [0,1,2,3,4,5,6,7,8]}`:                            "frames takes 1 to 8",
		`{"url": "https://shop.test/", "frames": [20000]}`:                                        "0 to 10000 ms",
		`{"steps": [{"tool": "navigate", "args": {"url": "https://shop.test/", "frames": [0]}}]}`: "a batch does not take",
	} {
		tool := "browser_navigate"
		if strings.Contains(args, "steps") {
			tool = "browser_batch"
		}
		if res := g.call(tool, args); !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("%s: %v %s, want %q", args, res.IsError, res.Text, want)
		}
	}
}
