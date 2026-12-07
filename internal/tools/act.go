package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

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

var pointing = []Tool{
	{
		Name:        "browser_hover",
		Title:       "Hover",
		Description: "Move the pointer onto the element with that ref. Answers with what changed.",
		Schema: json.RawMessage(`{"type": "object", "required": ["ref"], "properties": {
			` + refArg + `,
			` + sessionArg + `}}`),
		Full: true,
		run:  hoverOver,
	},
	{
		Name:        "browser_scroll",
		Title:       "Scroll",
		Description: "Scroll the page, or the box under ref, in a direction; with only ref, scroll that element into view. Answers with where the box is.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"direction": {"enum": ["up", "down", "left", "right"]},
			"pixels": {"type": "integer", "description": "Default: most of a screen."},
			` + refArg + `,
			` + sessionArg + `}}`),
		Full: true,
		run:  scroll,
	},
	{
		Name:        "browser_drag",
		Title:       "Drag",
		Description: "Drag one element onto another, by their refs.",
		Schema: json.RawMessage(`{"type": "object", "required": ["from", "to"], "properties": {
			"from": {"type": "string"},
			"to": {"type": "string"},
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

func hoverOver(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Session string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, withRef("browser_hover", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		desc, err := p.Hover(ctx, a.Ref)
		if err != nil {
			return "", err
		}
		return acted(ctx, p, out, "hovered "+desc, false)
	})
}

func scroll(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Ref, Direction, Session string
		Pixels                  int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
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
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_drag", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		from, to, navigated, err := p.Drag(ctx, a.From, a.To)
		if err != nil {
			return "", err
		}
		return acted(ctx, p, out, "dragged "+from+" onto "+to, navigated)
	})
}
