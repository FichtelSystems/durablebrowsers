package page

import (
	"slices"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A hover is a move with no button; a drag is a down, moves with the button held and an up; modifiers go with every pointer event.
func TestOwnerPointerMovesAndDrags(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	for _, in := range []OwnerInput{
		{Kind: "move", X: 0.1, Y: 0.1},
		{Kind: "down", X: 0.1, Y: 0.1, Button: "left", Modifiers: []string{"Shift"}},
		{Kind: "move", X: 0.5, Y: 0.5, Button: "left", Modifiers: []string{"Shift"}},
		{Kind: "up", X: 0.6, Y: 0.6, Button: "left", Modifiers: []string{"Shift"}},
		{Kind: "down", X: 0.2, Y: 0.2, Button: "right", Double: true},
		{Kind: "up", X: 0.2, Y: 0.2, Button: "right", Double: true},
		{Kind: "click", X: 0.3, Y: 0.3, Button: "middle", Modifiers: []string{"Control", "Alt"}},
	} {
		if err := p.Owner(ctx, in); err != nil {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	want := []string{
		"mouseMoved  0 0",
		"mouseMoved  0 8", "mousePressed left 1 8", "mouseMoved left 0 8", "mouseReleased left 1 8",
		"mouseMoved  0 0", "mousePressed right 2 0", "mouseReleased right 2 0",
		"mouseMoved  0 3", "mousePressed middle 1 3", "mouseReleased middle 1 3",
	}
	got := tab(t, b).Mouse
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("mouse events %q, want %q", got, want)
	}
	for _, bad := range []OwnerInput{
		{Kind: "move", X: 2, Y: 0},
		{Kind: "down", X: 0, Y: 0, Button: "back"},
		{Kind: "up", X: 0, Y: 0, Modifiers: []string{"Hyper"}},
		{Kind: "move", X: 0, Y: 0, Modifiers: []string{"Alt", "Alt", "Alt", "Alt", "Alt"}},
	} {
		if bad.Check() == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
}
