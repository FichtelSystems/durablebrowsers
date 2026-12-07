package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const maxLooks = 6

const deviceArgs = `"device": {"type": "string", "description": "A device by any part of its name: iphone 15, ipad, pixel 7, acer extensa 15, 4k monitor 27, desktop. Several matches are listed to choose from."},
			"viewport": {"type": "object", "description": "Any size instead of a device. Width and height in CSS pixels.", "required": ["width", "height"], "properties": {
				"width": {"type": "integer"}, "height": {"type": "integer"},
				"scale": {"type": "number", "description": "Pixel ratio. Default 1."},
				"touch": {"type": "boolean", "description": "A touch screen laid out as a phone's is."}}}`

type viewportArg struct {
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Scale  float64 `json:"scale"`
	Touch  bool    `json:"touch"`
}

type sizeArgs struct {
	Device   string       `json:"device"`
	Viewport *viewportArg `json:"viewport"`
}

// view is a device as the page is given it.
func view(d devices.Device) page.Viewport { return host.ViewOf(d) }

func (r *Registry) size(c Caller, a sizeArgs) (v *page.Viewport, name string, answer *Result, err error) {
	switch {
	case a.Device != "" && a.Viewport != nil:
		return nil, "", nil, errors.New("give a device or a viewport, not both")
	case a.Viewport != nil:
		vp := page.Viewport{Width: a.Viewport.Width, Height: a.Viewport.Height, Scale: a.Viewport.Scale, Touch: a.Viewport.Touch, Mobile: a.Viewport.Touch}
		if vp.Scale == 0 {
			vp.Scale = 1
		}
		if err := vp.Check(); err != nil {
			return nil, "", nil, err
		}
		return &vp, "", nil, nil
	case a.Device == "":
		return nil, "", nil, nil
	}
	d, answer, err := r.device(c, a.Device)
	if d == nil {
		return nil, "", answer, err
	}
	vp := view(*d)
	return &vp, d.Name, nil, nil
}

func (r *Registry) device(c Caller, query string) (*devices.Device, *Result, error) {
	var own []devices.Device
	if r.OwnDevices != nil {
		own = r.OwnDevices(c.WorkspaceID)
	}
	found := devices.Find(query, own...)
	switch {
	case found.Device != nil:
		return found.Device, nil, nil
	case len(found.Matches) > 0:
		return nil, &Result{Text: fmt.Sprintf("%q fits %d devices. Nothing was changed: name one of them, or more of its name.\n%s", query, len(found.Matches), devices.List(found.Matches))}, nil
	}
	return nil, nil, fmt.Errorf("no device is called like %q: try a phone (iphone 15, pixel 7), a tablet (ipad), a laptop by model (thinkpad t14, acer extensa 15) or a monitor (4k monitor 27); or give a viewport", query)
}

// resize gives the page a size and says what the page reports of it.
func resize(ctx context.Context, p *page.Page, v page.Viewport, name string) (string, error) {
	if err := p.SetViewport(ctx, v); err != nil {
		return "", err
	}
	return report(ctx, p, v, name)
}

// report says what size a page has, as it was given and as it measures it.
func report(ctx context.Context, p *page.Page, v page.Viewport, name string) (string, error) {
	w, h, err := p.Size(ctx)
	if err != nil {
		return "", err
	}
	note := fmt.Sprintf("viewport %dx%d", w, h)
	if w != v.Width || h != v.Height {
		note += fmt.Sprintf(" (asked for %dx%d)", v.Width, v.Height)
	}
	if v.Scale != 1 {
		note += fmt.Sprintf(" at scale %g", v.Scale)
	}
	if v.Touch {
		note += ", touch"
	}
	if name != "" {
		note += " (" + name + ")"
	}
	return note, nil
}

func viewport(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		sizeArgs
		Session string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	v, name, answer, err := k.r.size(k.c, a.sizeArgs)
	if answer != nil || err != nil {
		return answer, err
	}
	return k.on(ctx, a.Session, v != nil, "browser_viewport", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		if v == nil {
			return report(ctx, p, p.Viewport(), "")
		}
		return resize(ctx, p, *v, name)
	})
}

func (r *Registry) looks(c Caller, names []string) (looks []page.Look, answer *Result, err error) {
	if len(names) > maxLooks {
		return nil, nil, fmt.Errorf("at most %d devices in one picture", maxLooks)
	}
	for _, n := range names {
		d, answer, err := r.device(c, n)
		if d == nil {
			return nil, answer, err
		}
		looks = append(looks, page.Look{Label: fmt.Sprintf("%s %dx%d", d.Name, d.Width, d.Height), View: view(*d)})
	}
	return looks, nil, nil
}
