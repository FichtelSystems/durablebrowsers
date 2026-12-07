package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

var animation = []Tool{{
	Name:  "browser_animation",
	Title: "Pictures of an animation",
	Description: "Click or hover a ref with its animations paused, then take pictures at positions of them (CSS and Web animations, exact). " +
		"For motion a script draws, give every ms and frames: the page's clock is stepped. Lists the animations; one film strip.",
	Schema: json.RawMessage(`{"type": "object", "properties": {
		"ref": {"type": "string", "description": "What to act on; without it, what runs already."},
		"do": {"enum": ["click", "hover"]},
		"positions": {"type": "array", "maxItems": 8, "items": {"type": "number"}, "description": "0 to 1. Default 0, .25, .5, .75, 1."},
		"every": {"type": "integer", "description": "Step the clock by this many ms."},
		"frames": {"type": "integer", "description": "At most 8."},
		"separate": {"type": "boolean", "description": "Pictures one by one."},
		` + sessionArg + `}}`),
	Full: true,
	run:  animate,
}}

func init() { base = append(base, animation...) }

func animate(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Ref, Do string
		Positions        []float64
		Every, Frames    int
		Separate         bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	o := page.AnimateOptions{
		Ref: a.Ref, Do: a.Do, Positions: a.Positions, Frames: a.Frames, Separate: a.Separate,
		Every: time.Duration(a.Every) * time.Millisecond,
	}
	var res page.Animated
	r, err := k.on(ctx, a.Session, false, withRef("browser_animation", a.Ref), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		var err error
		if res, err = p.Animate(ctx, o); err != nil {
			return "", err
		}
		writeAnimated(out, res, o)
		return "", nil
	})
	if err != nil {
		return nil, err
	}
	switch {
	case res.Strip != nil:
		r.Image = res.Strip
	case len(res.Frames) > 0:
		r.Image, r.Images = res.Frames[0], res.Frames[1:]
	}
	return r, nil
}

func writeAnimated(out *strings.Builder, res page.Animated, o page.AnimateOptions) {
	did := "running already"
	if res.Acted != "" {
		verb := "clicking"
		if o.Do == "hover" {
			verb = "hovering"
		}
		did = "after " + verb + " " + res.Acted
	}
	n := len(res.Animations)
	switch {
	case n == 0 && !res.Stepped:
		fmt.Fprintf(out, "no animation started %s: motion a script draws is not one; step the page's clock with every and frames\n", did)
		return
	case n == 0:
		fmt.Fprintf(out, "no animation on the timeline %s; the pictures step the page's clock\n", did)
	case n == 1:
		fmt.Fprintf(out, "1 animation %s:\n", did)
	default:
		fmt.Fprintf(out, "%d animations %s:\n", n, did)
	}
	for _, a := range res.Animations {
		fmt.Fprintf(out, "- %s\n", a)
	}
	if res.More > 0 {
		fmt.Fprintf(out, "(%d more not followed)\n", res.More)
	}
	shape := "one picture: %d frames side by side"
	if o.Separate {
		shape = "%d pictures, one by one"
	}
	fmt.Fprintf(out, "("+shape+": %s)\n", len(res.Labels), strings.Join(res.Labels, ", "))
	if res.Lifted {
		out.WriteString("(motion off was lifted for this call and is back)\n")
	}
}
