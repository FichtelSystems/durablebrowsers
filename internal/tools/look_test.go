package tools

import (
	"strings"
	"testing"
)

func TestFindAndRead(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	snap := g.call("browser_snapshot", `{}`).Text
	res := g.call("browser_find", `{"text": "next"}`)
	if res.IsError || !strings.Contains(res.Text, `link "Next page" [ref=e3]`) || !strings.Contains(snap, `link "Next page" [ref=e3]`) {
		t.Errorf("find: %+v\nsnapshot:\n%s", res, snap)
	}
	if res = g.call("browser_find", `{"text": "no such thing"}`); res.IsError || !strings.Contains(res.Text, "nothing found") {
		t.Errorf("find nothing: %+v", res)
	}
	if res = g.call("browser_find", `{}`); !res.IsError {
		t.Errorf("find without arguments: %+v", res)
	}
	res = g.call("browser_read", `{}`)
	if res.IsError || !strings.Contains(res.Text, "page 1 of 1") {
		t.Errorf("read: %+v", res)
	}
	if res = g.call("browser_read", `{"page": 4}`); !res.IsError || !strings.Contains(res.Text, "1 pages") {
		t.Errorf("read past the end: %+v", res)
	}
}
