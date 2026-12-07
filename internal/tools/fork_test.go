package tools

import (
	"strings"
	"testing"
)

func TestOpenForkOfAProfileInUse(t *testing.T) {
	g := newRig(t)
	if res := g.call("browser_open", `{"profile": "shop"}`); res.IsError {
		t.Fatalf("open: %s", res.Text)
	}
	g.c.Client = "other"
	res := g.call("browser_open", `{"profile": "shop"}`)
	if !res.IsError || !strings.Contains(res.Text, `"fork": true`) {
		t.Fatalf("a profile in use: %s", res.Text)
	}
	res = g.call("browser_open", `{"profile": "shop", "fork": true}`)
	if res.IsError || !strings.Contains(res.Text, `a fork of profile "shop"`) || !strings.Contains(res.Text, "new browser") {
		t.Fatalf("a fork: %s", res.Text)
	}
	for _, tool := range Of(SetCore) {
		if tool.Name == "browser_open" && strings.Contains(string(tool.Schema), "fork") {
			t.Error("fork is shown in browser_open's schema: the core list has no room for it")
		}
	}
}
