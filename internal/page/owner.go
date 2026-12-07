package page

import (
	"context"
	"errors"
	"fmt"
	"math"
	"unicode/utf8"
)

// What the owner does at a pane: the pointer, a key, text, the wheel.

// MaxOwnerText is the most text one paste into a pane carries.
const MaxOwnerText = 2000

type OwnerInput struct {
	Kind   string  `json:"kind"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Button string  `json:"button"`
	// Double is the second click of a double click: the first was sent as a click of its own, so only the press with a count of 2 follows.
	Double    bool     `json:"double"`
	Modifiers []string `json:"modifiers"`
	Key       string   `json:"key"`
	Text      string   `json:"text"`
	DX        float64  `json:"dx"` // wheel, in CSS pixels
	DY        float64  `json:"dy"`
}

// Check says what is wrong with an input before anything is sent.
func (in OwnerInput) Check() error {
	switch in.Kind {
	case "click", "wheel", "move", "down", "up":
		if !(in.X >= 0 && in.X <= 1 && in.Y >= 0 && in.Y <= 1) {
			return errors.New("x and y are fractions of the picture, 0 to 1")
		}
		if in.Kind == "wheel" && (math.Abs(in.DX) > 5000 || math.Abs(in.DY) > 5000 || math.IsNaN(in.DX+in.DY)) {
			return errors.New("a wheel turn is at most 5000 pixels")
		}
		if _, ok := mouseButtons[orLeft(in.Button)]; !ok {
			return errors.New("button is left, right or middle")
		}
		if len(in.Modifiers) > 4 {
			return errors.New("modifiers are Alt, Control, Meta and Shift")
		}
		if _, err := modifierBits(in.Modifiers); err != nil {
			return err
		}
	case "key":
		if _, err := parseChord(in.Key); err != nil {
			return err
		}
	case "text":
		if in.Text == "" || utf8.RuneCountInString(in.Text) > MaxOwnerText {
			return fmt.Errorf("text is 1 to %d characters", MaxOwnerText)
		}
	default:
		return errors.New(`kind is "click", "move", "down", "up", "key", "text" or "wheel"`)
	}
	return nil
}

func orLeft(b string) string {
	if b == "" {
		return "left"
	}
	return b
}

// Owner sends the owner's input to the page.
func (p *Page) Owner(ctx context.Context, in OwnerInput) error {
	if err := in.Check(); err != nil {
		return err
	}
	switch in.Kind {
	case "key":
		c, _ := parseChord(in.Key)
		return p.press(ctx, c)
	case "text":
		return p.s.Call(ctx, "Input.insertText", map[string]any{"text": in.Text}, nil)
	}
	// The size the page was given, never the page's own report of it: its main world is the page's to change, and it does not answer while the page is busy.
	v := p.Viewport()
	if v.Width <= 0 || v.Height <= 0 {
		v = DefaultViewport
	}
	x, y := in.X*float64(v.Width), in.Y*float64(v.Height)
	mods, _ := modifierBits(in.Modifiers)
	send := func(ev map[string]any) error {
		ev["x"], ev["y"], ev["modifiers"] = x, y, mods
		return p.s.Call(ctx, "Input.dispatchMouseEvent", ev, nil)
	}
	switch in.Kind {
	case "wheel":
		return send(map[string]any{"type": "mouseWheel", "deltaX": in.DX, "deltaY": in.DY})
	case "move":
		// With a button named it is a drag, without one a hover.
		ev := map[string]any{"type": "mouseMoved"}
		if in.Button != "" {
			ev["button"], ev["buttons"] = in.Button, mouseButtons[in.Button]
		}
		return send(ev)
	}
	button := orLeft(in.Button)
	bit := mouseButtons[button]
	count := 1
	if in.Double {
		count = 2
	}
	press := map[string]any{"type": "mousePressed", "button": button, "buttons": bit, "clickCount": count}
	release := map[string]any{"type": "mouseReleased", "button": button, "buttons": 0, "clickCount": count}
	var events []map[string]any
	switch in.Kind {
	case "down":
		events = []map[string]any{{"type": "mouseMoved"}, press}
	case "up":
		events = []map[string]any{release}
	default: // click
		events = []map[string]any{{"type": "mouseMoved"}, press, release}
	}
	for _, ev := range events {
		if err := send(ev); err != nil {
			return err
		}
	}
	return nil
}
