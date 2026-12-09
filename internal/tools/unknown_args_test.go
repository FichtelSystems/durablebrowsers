package tools

import (
	"strings"
	"testing"
)

func TestAnArgumentTheToolDoesNotTakeIsRefused(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_viewport", `{"width": 1600, "height": 1000}`)
	if !res.IsError || !strings.Contains(res.Text, "no argument height, width") || !strings.Contains(res.Text, "viewport") {
		t.Fatalf("a guessed argument: %s", res.Text)
	}
	if res := g.call("browser_viewport", `{"viewport": {"width": 1600, "height": 1000}, "wait": 5}`); res.IsError {
		t.Fatalf("the schema's arguments and a wait: %s", res.Text)
	}
}
