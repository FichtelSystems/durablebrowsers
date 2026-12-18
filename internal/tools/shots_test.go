package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

var shotLine = regexp.MustCompile(`picture id (s_[a-z0-9]+-p[0-9]+)`)

func lastShot(t *testing.T, g *rig) string {
	t.Helper()
	var last string
	for _, s := range g.browser().Sent() {
		if strings.HasPrefix(s, "Page.captureScreenshot ") {
			last = s
		}
	}
	return last
}

func TestScreenshotOfARefAClipAndAnID(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)

	res := g.call("browser_screenshot", `{"ref": "e2"}`)
	if res.IsError || !strings.Contains(res.Text, `button "Go"`) || !bytes.Equal(res.Image, cdptest.JPEG) {
		t.Fatalf("%v %s", res.IsError, res.Text)
	}
	// The element's box, in the document's pixels.
	if sent := lastShot(t, g); !strings.Contains(sent, `"clip":{"height":8,"scale":1,"width":8,"x":120,"y":0}`) {
		t.Errorf("the picture of e2 was asked as %s", sent)
	}
	if !strings.Contains(strings.Join(g.browser().Calls(), " "), "DOM.scrollIntoViewIfNeeded") {
		t.Error("the element was not scrolled into view")
	}
	m := shotLine.FindStringSubmatch(res.Text)
	if m == nil {
		t.Fatalf("no picture id in %s", res.Text)
	}
	id := m[1]

	res = g.call("browser_screenshot", `{"clip": {"x": 10, "y": 20, "width": 300, "height": 200}}`)
	if res.IsError {
		t.Fatal(res.Text)
	}
	if sent := lastShot(t, g); !strings.Contains(sent, `"clip":{"height":200,"scale":1,"width":300,"x":10,"y":20}`) {
		t.Errorf("the clip was asked as %s", sent)
	}
	if m := shotLine.FindStringSubmatch(res.Text); m == nil || m[1] == id {
		t.Errorf("the second picture's id: %s", res.Text)
	}

	res = g.call("browser_screenshot", `{"id": "`+id+`"}`)
	if res.IsError || !bytes.Equal(res.Image, cdptest.JPEG) || !strings.Contains(res.Text, "picture id "+id) {
		t.Errorf("given back: %v %s", res.IsError, res.Text)
	}
	// The REST route and an agent that names its session send the session beside the id.
	res = g.call("browser_screenshot", `{"session": "`+id[:strings.LastIndex(id, "-p")]+`", "id": "`+id+`"}`)
	if res.IsError || !bytes.Equal(res.Image, cdptest.JPEG) {
		t.Errorf("given back with its session: %v %s", res.IsError, res.Text)
	}

	// Another workspace's key does not see it.
	other, err := g.r.store.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	c := g.c
	c.WorkspaceID = other.ID
	res, err = g.r.Call(context.Background(), c, "browser_screenshot", json.RawMessage(`{"id": "`+id+`"}`))
	if err != nil || !res.IsError || res.Image != nil || !strings.Contains(res.Text, "no such picture") {
		t.Errorf("another workspace: %v %s", err, res.Text)
	}

	for args, want := range map[string]string{
		`{"id": "` + id + `", "ref": "e2"}`:                                             "id takes no other argument",
		`{"ref": "e2", "fullPage": true}`:                                               "takes no clip, fullPage or devices",
		`{"clip": {"x": 0, "y": 0, "width": 0, "height": 10}}`:                          "width and height are 1 or more",
		`{"clip": {"x": 0, "y": 0, "width": 10, "height": 10}, "devices": ["desktop"]}`: "clip takes no devices",
		`{"ref": "e99"}`:      "e99",
		`{"id": "s_none-p1"}`: "no such picture",
	} {
		if res := g.call("browser_screenshot", args); !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("%s: %v %s, want %q", args, res.IsError, res.Text, want)
		}
	}
}
