package tools

import (
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A password typed with browser_type, browser_fill or a batch step is said to be masked in the answer, is in
// no answer after it, and its field shows a mask.
func TestTypedPasswordIsMasked(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:password" })
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	const note = "(a password: its value is masked from now on)"

	res := g.call("browser_type", `{"ref": "e1", "text": "Hunter-22", "clear": true}`)
	if res.IsError || !strings.Contains(res.Text, "typed into textbox") || !strings.Contains(res.Text, note) {
		t.Fatalf("type:\n%s", res.Text)
	}
	if strings.Contains(res.Text, "Hunter-22") {
		t.Errorf("the answer holds the password:\n%s", res.Text)
	}
	res = g.call("browser_fill", `{"fields": [{"ref": "e1", "value": "Other-33"}]}`)
	if res.IsError || !strings.Contains(res.Text, note) || strings.Contains(res.Text, "Other-33") {
		t.Fatalf("fill:\n%s", res.Text)
	}
	res = g.call("browser_batch", `{"steps": [{"tool": "type", "args": {"ref": "e1", "text": "Batch-44"}}]}`)
	if res.IsError || !strings.Contains(res.Text, note) || strings.Contains(res.Text, "Batch-44") {
		t.Fatalf("batch:\n%s", res.Text)
	}
	if s := g.call("browser_snapshot", `{}`).Text; strings.Contains(s, "-44") || !strings.Contains(s, ": ••••") {
		t.Errorf("snapshot:\n%s", s)
	}
	// The field takes more typing, and a key that edits it is refused.
	if res := g.call("browser_type", `{"ref": "e1", "text": "Again-55", "clear": true}`); res.IsError {
		t.Errorf("typing again: %s", res.Text)
	}
	if res := g.call("browser_press", `{"ref": "e1", "key": "Backspace"}`); !res.IsError || !strings.Contains(res.Text, "typed password") {
		t.Errorf("a key: %s", res.Text)
	}
}

// A field that is no password field is typed as before, with no note.
func TestTypedTextIsNotMasked(t *testing.T) {
	g, _, _ := secretRig(t, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:text" })
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	res := g.call("browser_type", `{"ref": "e1", "text": "shoes", "clear": true}`)
	if res.IsError || strings.Contains(res.Text, "masked") {
		t.Errorf("type:\n%s", res.Text)
	}
}
