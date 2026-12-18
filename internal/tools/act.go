package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const refArg = `"ref": {"type": "string", "description": "From a snapshot, like e12."}`

// keyboard are the core set's actions beyond a click and typing: they join the base's behind browser_type, in
// the order of the plan's table.
var keyboard = []Tool{
	{
		Name:        "browser_press",
		Title:       "Press a key",
		Description: "Press a key or chord: Enter, Escape, Control+a. With ref, focus it first.",
		Schema: json.RawMessage(`{"type": "object", "required": ["key"], "properties": {
			"key": {"type": "string"},
			"ref": {"type": "string"},
			` + sessionArg + `}}`),
		run: press,
	},
	{
		Name:        "browser_select",
		Title:       "Choose options",
		Description: "Choose options of a select by value or label.",
		Schema: json.RawMessage(`{"type": "object", "required": ["ref", "values"], "properties": {
			"ref": {"type": "string"},
			"values": {"type": "array", "items": {"type": "string"}},
			` + sessionArg + `}}`),
		Full: true,
		run:  choose,
	},
	{
		Name:        "browser_fill",
		Title:       "Fill a form",
		Description: `Fill several fields at once. Text replaces what a field holds, a checkbox takes "true" or "false", a select an option.`,
		Schema: json.RawMessage(`{"type": "object", "required": ["fields"], "properties": {
			"fields": {"type": "array", "items": {"type": "object", "required": ["ref", "value"], "properties": {"ref": {"type": "string"}, "value": {"type": "string"}}}},
			` + sessionArg + `}}`),
		run: fill,
	},
}

// pointArgs are x and y, a point in a ref's box.
const pointArgs = `"x": {"type": "number"}, "y": {"type": "number"}`

const modifiersArg = `"modifiers": {"type": "array", "items": {"enum": ["Alt", "Control", "Meta", "Shift"]}}`

var pointing = []Tool{
	{
		Name:        "browser_hover",
		Title:       "Hover",
		Description: "Move the pointer onto the element with that ref, or x, y px into it. Answers with what changed.",
		Schema: json.RawMessage(`{"type": "object", "required": ["ref"], "properties": {
			` + refArg + `,
			` + pointArgs + `,
			` + sessionArg + `}}`),
		run: hoverOver,
	},
	{
		Name:  "browser_scroll",
		Title: "Scroll",
		Description: "Scroll the page, or the box under ref, in a direction; with only ref, scroll that element into view. Answers with where the box is. " +
			"deltaX/deltaY instead: one wheel turn over ref (or x, y px into it); Control zooms maps.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"direction": {"enum": ["up", "down", "left", "right"]},
			"pixels": {"type": "integer", "description": "Default: most of a screen."},
			` + refArg + `,
			"deltaX": {"type": "number"}, "deltaY": {"type": "number"},
			` + pointArgs + `,
			` + modifiersArg + `,
			` + sessionArg + `}}`),
		run: scroll,
	},
	{
		Name:  "browser_drag",
		Title: "Drag",
		Description: "Drag the element from onto the element to (or x, y px into it), or by dx, dy, in steps. " +
			"Answers whether the page took the drop.",
		Schema: json.RawMessage(`{"type": "object", "required": ["from"], "properties": {
			"from": {"type": "string"},
			"to": {"type": "string"},
			` + pointArgs + `,
			"dx": {"type": "number"}, "dy": {"type": "number"},
			"steps": {"type": "integer", "description": "Moves on the way. Default 10, at most 50."},
			"pause": {"type": "integer", "description": "Milliseconds at the end before letting go, at most 2000."},
			` + sessionArg + `}}`),
		Full: true,
		run:  drag,
	},
	{
		Name:  "browser_upload",
		Title: "Upload files",
		Description: "Give a file input (or the button or label that holds one) files: paths on this machine in a folder of the workspace's uploadFolders setting, " +
			"or the files' bytes. Without ref, answers the file chooser a click opened. Answers with what changed.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			` + refArg + `,
			"paths": {"type": "array", "items": {"type": "string"}, "description": "Absolute paths."},
			"files": {"type": "array", "items": {"type": "object", "required": ["name", "data"], "properties": {"name": {"type": "string"}, "data": {"type": "string", "description": "Base64."}}}},
			` + sessionArg + `}}`),
		Full: true,
		run:  upload,
	},
}

func init() {
	// The core actions go behind browser_type, the full ones at the end.
	at := len(base)
	for i, t := range base {
		if t.Name == "browser_type" {
			at = i + 1
		}
	}
	base = slices.Insert(base, at, keyboard...)
	base = append(base, pointing...)
}

func press(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Key, Ref, Session string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_press", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		pressed, desc, navigated, err := p.Press(ctx, a.Ref, a.Key)
		if err != nil {
			return "", err
		}
		note := "pressed " + pressed
		if desc != "" {
			note += " in " + desc
		}
		return acted(ctx, p, out, note, navigated)
	})
}

func choose(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Session string
		Values       []string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_select", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, chosen, err := p.Select(ctx, a.Ref, a.Values)
		if err != nil {
			return "", err
		}
		q := make([]string, len(chosen))
		for i, c := range chosen {
			q[i] = fmt.Sprintf("%q", c)
		}
		return acted(ctx, p, out, "chose "+strings.Join(q, ", ")+" in "+desc, false)
	})
}

func fill(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session string
		Fields  []struct{ Ref, Value string }
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	fields := make([]page.Field, len(a.Fields))
	for i, f := range a.Fields {
		fields[i] = page.Field{Ref: f.Ref, Value: f.Value}
	}
	return k.on(ctx, a.Session, false, "browser_fill", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		filled, masked, err := p.FillMasking(ctx, fields)
		if err != nil {
			return "", err
		}
		note := fmt.Sprintf("filled %d fields", len(filled))
		if len(filled) == 1 {
			note = "filled " + filled[0]
		}
		if masked > 0 {
			note += typedMasked
		}
		return acted(ctx, p, out, note, false)
	})
}

// pointOf reads x and y, a point in a ref's box: both or neither.
func pointOf(x, y *float64) (*page.Point, error) {
	switch {
	case x == nil && y == nil:
		return nil, nil
	case x == nil || y == nil:
		return nil, fmt.Errorf("give x and y together: a point in the element's box, in CSS px from its top-left corner")
	}
	return &page.Point{X: *x, Y: *y}, nil
}

// atPoint ends a note on an act at a point.
func atPoint(at *page.Point) string {
	if at == nil {
		return ""
	}
	return " at " + at.String()
}

func hoverOver(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Session string
		X, Y         *float64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	at, err := pointOf(a.X, a.Y)
	if err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_hover", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, err := p.HoverAt(ctx, a.Ref, at)
		if err != nil {
			return "", err
		}
		return acted(ctx, p, out, "hovered "+desc+atPoint(at), false)
	})
}

func scroll(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Direction, Session string
		Pixels                  int
		DeltaX, DeltaY          float64
		X, Y                    *float64
		Modifiers               []string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	at, err := pointOf(a.X, a.Y)
	if err != nil {
		return nil, err
	}
	if a.DeltaX != 0 || a.DeltaY != 0 {
		if a.Direction != "" || a.Pixels != 0 {
			return nil, fmt.Errorf("give a direction (and pixels), or deltaX and deltaY: not both")
		}
		return k.on(ctx, a.Session, false, "browser_scroll", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
			desc, took, err := p.Wheel(ctx, page.WheelOptions{Ref: a.Ref, At: at, DeltaX: a.DeltaX, DeltaY: a.DeltaY, Modifiers: a.Modifiers})
			if err != nil {
				return "", err
			}
			note := fmt.Sprintf("turned the wheel by %g, %g", a.DeltaX, a.DeltaY)
			if desc != "" {
				note += " over " + desc + atPoint(at)
			}
			if len(a.Modifiers) > 0 {
				note += " with " + strings.Join(a.Modifiers, "+")
			}
			if took != "" {
				note += ": " + took
			}
			return acted(ctx, p, out, note, false)
		})
	}
	if at != nil || len(a.Modifiers) > 0 {
		return nil, fmt.Errorf("x, y and modifiers go with deltaX or deltaY, a turn of the wheel")
	}
	return k.on(ctx, a.Session, false, "browser_scroll", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, where, err := p.Scroll(ctx, a.Ref, a.Direction, a.Pixels)
		if err != nil {
			return "", err
		}
		note := "scrolled " + desc + " into view"
		if a.Direction != "" {
			note = "scrolled " + a.Direction + ": " + where
		}
		return acted(ctx, p, out, note, false)
	})
}

func drag(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		From, To, Session string
		X, Y, DX, DY      *float64
		Steps, Pause      int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	at, err := pointOf(a.X, a.Y)
	if err != nil {
		return nil, err
	}
	o := page.DragOptions{From: a.From, To: a.To, At: at, Steps: a.Steps, Pause: time.Duration(a.Pause) * time.Millisecond}
	if a.DX != nil || a.DY != nil {
		o.By = &page.Point{}
		if a.DX != nil {
			o.By.X = *a.DX
		}
		if a.DY != nil {
			o.By.Y = *a.DY
		}
	}
	return k.on(ctx, a.Session, false, "browser_drag", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		d, err := p.Drag(ctx, o)
		if err != nil {
			return "", err
		}
		note := "dragged " + d.From + " onto " + d.To + atPoint(at)
		if o.By != nil {
			note = "dragged " + d.From + " by " + o.By.String()
		}
		if d.Took != "" {
			note += ": " + d.Took
		}
		return acted(ctx, p, out, note, d.Navigated)
	})
}
