package page

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestOwnerInputCheck(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	for name, in := range map[string]OwnerInput{
		"click":              {Kind: "click", X: 0.5, Y: 0.5},
		"click at a corner":  {Kind: "click", X: 1, Y: 0},
		"right click":        {Kind: "click", X: 0.1, Y: 0.1, Button: "right"},
		"wheel":              {Kind: "wheel", X: 0.5, Y: 0.5, DY: 120},
		"wheel at the limit": {Kind: "wheel", X: 0.5, Y: 0.5, DX: -5000, DY: 5000},
		"key":                {Kind: "key", Key: "Control+a"},
		"text":               {Kind: "text", Text: "@€{[]}\\~|"},
	} {
		if err := in.Check(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]OwnerInput{
		"x out":            {Kind: "click", X: 1.01, Y: 0.5},
		"y below":          {Kind: "click", X: 0.5, Y: -0.01},
		"x NaN":            {Kind: "click", X: nan, Y: 0.5},
		"y NaN":            {Kind: "wheel", X: 0.5, Y: nan},
		"x Inf":            {Kind: "click", X: inf, Y: 0.5},
		"y -Inf":           {Kind: "click", X: 0.5, Y: -inf},
		"wheel too far":    {Kind: "wheel", X: 0.5, Y: 0.5, DY: 5001},
		"wheel Inf":        {Kind: "wheel", X: 0.5, Y: 0.5, DX: inf},
		"wheel NaN":        {Kind: "wheel", X: 0.5, Y: 0.5, DY: nan},
		"wheel -Inf":       {Kind: "wheel", X: 0.5, Y: 0.5, DX: -inf},
		"a button unknown": {Kind: "click", X: 0.5, Y: 0.5, Button: "back"},
		"a key unknown":    {Kind: "key", Key: "Hyper+x"},
		"a key empty":      {Kind: "key"},
		"text empty":       {Kind: "text"},
		"text too long":    {Kind: "text", Text: strings.Repeat("x", MaxOwnerText+1)},
		"a kind unknown":   {Kind: "drag"},
		"no kind":          {},
	} {
		if err := in.Check(); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// A click lands where the picture was clicked, scaled by the size the page was given; the second click of a double click is the press with a count of 2.
func TestOwnerClickScalesByTheViewport(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	v := p.Viewport()
	if err := p.Owner(ctx, OwnerInput{Kind: "click", X: 0.25, Y: 0.5}); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`"x":%g,"y":%g`, 0.25*float64(v.Width), 0.5*float64(v.Height))
	var pressed []string
	for _, c := range b.Sent() {
		if strings.HasPrefix(c, "Input.dispatchMouseEvent") && strings.Contains(c, "mousePressed") {
			pressed = append(pressed, c)
		}
	}
	if len(pressed) != 1 || !strings.Contains(pressed[0], `"x":`) {
		t.Fatalf("presses: %q", pressed)
	}
	for _, part := range strings.Split(want, ",") {
		if !strings.Contains(pressed[0], part) {
			t.Errorf("press %s lacks %s", pressed[0], part)
		}
	}
	if err := p.Owner(ctx, OwnerInput{Kind: "click", X: 0.5, Y: 0.5, Double: true}); err != nil {
		t.Fatal(err)
	}
	got := tab(t, b).Mouse
	if tail := got[len(got)-3:]; !slices.Equal(tail, []string{"mouseMoved  0 0", "mousePressed left 2 0", "mouseReleased left 2 0"}) {
		t.Errorf("the second click of a double click: %q", tail)
	}
}
