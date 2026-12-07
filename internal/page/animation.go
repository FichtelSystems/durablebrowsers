package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// browser_animation: an action's animations, looked at instead of waited for.

const (
	// MaxAnimFrames is the most pictures a call takes.
	MaxAnimFrames = 8
	// maxAnimations is the most animations followed; the others are counted.
	maxAnimations = 20
	// DefaultEvery and MaxEvery bound a step of stepped motion.
	DefaultEvery = 50 * time.Millisecond
	MaxEvery     = 2 * time.Second
)

var DefaultPositions = []float64{0, 0.25, 0.5, 0.75, 1}

// AnimateOptions are what a call looks at.
type AnimateOptions struct {
	Ref       string // the element to act on, "" to look at what runs already
	Do        string // "click" (the default with a ref) or "hover"
	Positions []float64
	Every     time.Duration // the time between two pictures
	Frames    int           // how many pictures
	Separate  bool          // the pictures one by one, not as one strip
}

// Stepped reports whether the call steps the page's clock.
func (o AnimateOptions) Stepped() bool { return o.Every > 0 || o.Frames > 0 }

// norm checks the options and fills in what they leave out.
func (o AnimateOptions) norm() (AnimateOptions, error) {
	switch {
	case o.Do != "" && o.Do != "click" && o.Do != "hover":
		return o, fmt.Errorf("do %q is not known: it is click or hover", o.Do)
	case o.Do != "" && o.Ref == "":
		return o, errors.New("do needs a ref to act on")
	case o.Ref != "" && o.Do == "":
		o.Do = "click"
	}
	if o.Stepped() {
		if len(o.Positions) > 0 {
			return o, errors.New("positions and every/frames are two ways to choose pictures: give one")
		}
		if o.Every == 0 {
			o.Every = DefaultEvery
		}
		if o.Frames == 0 {
			o.Frames = MaxAnimFrames
		}
		if o.Every < time.Millisecond || o.Every > MaxEvery {
			return o, fmt.Errorf("every is 1 to %d ms", MaxEvery.Milliseconds())
		}
		if o.Frames < 1 || o.Frames > MaxAnimFrames {
			return o, fmt.Errorf("frames is 1 to %d", MaxAnimFrames)
		}
		return o, nil
	}
	if len(o.Positions) == 0 {
		o.Positions = DefaultPositions
	}
	if len(o.Positions) > MaxAnimFrames {
		return o, fmt.Errorf("at most %d positions", MaxAnimFrames)
	}
	for _, q := range o.Positions {
		if !(q >= 0 && q <= 1) {
			return o, errors.New("a position is 0 to 1")
		}
	}
	return o, nil
}

type AnimationInfo struct {
	Kind     string  // transition, animation, web animation
	What     string  // the property, or the animation's name and the properties it moves
	Duration float64 // ms
	Delay    float64 // ms
	Repeats  string  // "" for one run
	Easing   string
	Element  string // `button "Menu" [ref=e7]`, "" when it has none
}

// String is the animation's line: `transition opacity 300 ms ease-out on menu "Options" [ref=e5]`.
func (a AnimationInfo) String() string {
	s := a.Kind
	if a.What != "" {
		s += " " + a.What
	}
	s += " " + ms(a.Duration)
	if a.Delay != 0 {
		s += " after " + ms(a.Delay)
	}
	if a.Repeats != "" {
		s += " " + a.Repeats
	}
	if a.Easing != "" {
		s += " " + a.Easing
	}
	if a.Element != "" {
		s += " on " + a.Element
	}
	return s
}

func ms(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) + " ms" }

// Animated is what a call saw.
type Animated struct {
	Acted      string // what was clicked or hovered
	Stepped    bool
	Animations []AnimationInfo
	More       int      // animations beyond the listed ones, not followed
	Labels     []string // of the pictures, in order
	Strip      []byte   // the pictures side by side
	Frames     [][]byte // the pictures one by one, when asked
	Lifted     bool     // motion "off" was lifted for the call
}

// animRec is an animation as the Animation domain describes it.
type animRec struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Source struct {
		Delay         float64         `json:"delay"`
		EndDelay      float64         `json:"endDelay"`
		Duration      float64         `json:"duration"`
		Iterations    json.RawMessage `json:"iterations"`
		Easing        string          `json:"easing"`
		BackendNodeID int64           `json:"backendNodeId"`
		Keyframes     *struct {
			Keyframes []struct {
				Easing string `json:"easing"`
			} `json:"keyframes"`
		} `json:"keyframesRule"`
	} `json:"source"`
}

// cycles is how many runs an animation has; an endless one counts as one.
func (r *animRec) cycles() float64 {
	if f, err := strconv.ParseFloat(string(r.Source.Iterations), 64); err == nil && f > 0 && !math.IsInf(f, 0) {
		return f
	}
	return 1
}

// span is an animation's own time in ms, from its start to its end.
func (r *animRec) span() float64 {
	return r.Source.Delay + r.Source.Duration*r.cycles() + r.Source.EndDelay
}

var (
	safeEasing   = regexp.MustCompile(`^[a-z0-9(),. \-]{1,60}$`)
	safeName     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	safeProperty = regexp.MustCompile(`^[A-Za-z][A-Za-z-]{0,39}$`)
)

// Animate acts on an element (or not) with the page's animations paused, and takes a picture of the page at each position, or at each step of the page's clock.
func (p *Page) Animate(ctx context.Context, o AnimateOptions) (res Animated, err error) {
	if o, err = o.norm(); err != nil {
		return res, err
	}
	if p.SecretShown() {
		return res, ErrSecretShown
	}
	res.Stepped = o.Stepped()
	// What puts things back runs on a time of its own: a call that was cancelled must not leave the page paused, or with the daemon's clock.
	end := func(f func(ctx context.Context)) {
		ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		f(ectx)
	}
	if p.Motion() == MotionOff {
		if err := p.SetMotion(ctx, MotionReduced); err != nil {
			return res, err
		}
		res.Lifted = true
		defer end(func(c context.Context) { _ = p.SetMotion(c, MotionOff) })
	}

	// Handlers first: an event without one is dropped.
	var mu sync.Mutex
	var recs []*animRec
	offStart := p.s.On("Animation.animationStarted", func(e cdp.Event) {
		var ev struct {
			Animation animRec `json:"animation"`
		}
		if json.Unmarshal(e.Params, &ev) != nil || ev.Animation.ID == "" {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for _, r := range recs {
			if r.ID == ev.Animation.ID {
				return
			}
		}
		recs = append(recs, &ev.Animation)
	})
	defer offStart()
	offCancel := p.s.On("Animation.animationCanceled", func(e cdp.Event) {
		var ev struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(e.Params, &ev) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		for i, r := range recs {
			if r.ID == ev.ID {
				recs = append(recs[:i], recs[i+1:]...)
				return
			}
		}
	})
	defer offCancel()
	if err := p.s.Call(ctx, "Animation.enable", nil, nil); err != nil {
		return res, fmt.Errorf("page: animations: %w", err)
	}
	defer end(func(c context.Context) {
		_ = p.s.Call(c, "Animation.setPlaybackRate", map[string]any{"playbackRate": 1}, nil)
		_ = p.s.Call(c, "Animation.disable", nil, nil)
	})
	if err := p.s.Call(ctx, "Animation.setPlaybackRate", map[string]any{"playbackRate": 0}, nil); err != nil {
		return res, fmt.Errorf("page: animations: %w", err)
	}
	// The page's clock is the daemon's before the action: the script the action starts then begins at a time the daemon holds.
	var clock *clock
	if res.Stepped {
		if clock, err = p.startClock(ctx); err != nil {
			return res, err
		}
		defer end(func(c context.Context) { clock.stop(c) })
	}

	switch o.Do {
	case "click":
		res.Acted, _, err = p.ClickWith(ctx, o.Ref, ClickOptions{})
	case "hover":
		res.Acted, err = p.Hover(ctx, o.Ref)
	}
	if err != nil {
		return res, err
	}
	frames := p.frameWaiter(ctx)
	frames() // the animations an action starts are announced with a frame
	mu.Lock()
	list := append([]*animRec(nil), recs...)
	mu.Unlock()
	if len(list) > maxAnimations {
		res.More = len(list) - maxAnimations
		list = list[:maxAnimations]
	}
	if len(list) == 0 && !res.Stepped {
		return res, nil
	}
	// What an animation is on is read at its end: at its start the element may be hidden (a menu that is about to open), and has no place in the accessibility tree to be named from.
	longest := 0.0
	for _, r := range list {
		params := map[string]any{"animations": []string{r.ID}, "currentTime": r.span()}
		if err := p.s.Call(ctx, "Animation.seekAnimations", params, nil); err != nil {
			return res, fmt.Errorf("page: seek: %w", err)
		}
		longest = max(longest, r.span())
	}
	frames()
	for _, r := range list {
		res.Animations = append(res.Animations, p.describeAnimation(ctx, r))
	}

	n := len(o.Positions)
	if res.Stepped {
		n = o.Frames
	}
	pics := make([]Frame, 0, n)
	view := p.Viewport()
	for i := 0; i < n; i++ {
		var at func(r *animRec) float64
		var label string
		if res.Stepped {
			t := float64(i) * float64(o.Every.Milliseconds())
			if i > 0 {
				if err := clock.step(ctx, o.Every); err != nil {
					return res, err
				}
			}
			at = func(r *animRec) float64 { return min(t, r.span()) }
			label = ms(t)
		} else {
			q := o.Positions[i]
			at = func(r *animRec) float64 { return q * r.span() }
			label = fmt.Sprintf("%g%% %s", math.Round(q*1000)/10, ms(math.Round(q*longest)))
		}
		for _, r := range list {
			params := map[string]any{"animations": []string{r.ID}, "currentTime": at(r)}
			if err := p.s.Call(ctx, "Animation.seekAnimations", params, nil); err != nil {
				return res, fmt.Errorf("page: seek: %w", err)
			}
		}
		frames()
		jpeg, err := p.shot(ctx, false, view.Scale)
		if err != nil {
			return res, err
		}
		res.Labels = append(res.Labels, label)
		pics = append(pics, Frame{Label: label, Width: view.Width, JPEG: jpeg})
	}
	if o.Separate {
		for _, f := range pics {
			one, err := Sheet([]Frame{f})
			if err != nil {
				return res, err
			}
			res.Frames = append(res.Frames, one)
		}
		return res, nil
	}
	res.Strip, err = Sheet(pics)
	return res, err
}

// frameWaiter returns a function that waits for the page to draw two frames, at most frameWait: a seek shows in the next frame.
func (p *Page) frameWaiter(ctx context.Context) func() {
	var w struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	wctx, cancel := context.WithTimeout(ctx, frameWait)
	defer cancel()
	if p.s.Call(wctx, "Page.createIsolatedWorld", map[string]any{"frameId": p.frameOf(nil), "worldName": worldName}, &w) != nil {
		return func() {}
	}
	return func() {
		fctx, cancel := context.WithTimeout(ctx, frameWait)
		defer cancel()
		_ = p.s.Call(fctx, "Runtime.evaluate", map[string]any{"expression": twoFrames, "contextId": w.ExecutionContextID, "awaitPromise": true}, nil)
	}
}

func (p *Page) describeAnimation(ctx context.Context, r *animRec) AnimationInfo {
	a := AnimationInfo{Duration: r.Source.Duration, Delay: r.Source.Delay}
	if raw := string(r.Source.Iterations); raw != "" {
		switch f, err := strconv.ParseFloat(raw, 64); {
		case err != nil || math.IsInf(f, 0):
			a.Repeats = "endless" // null: Infinity does not go in JSON
		case f != 1:
			a.Repeats = "x" + strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	easing := r.Source.Easing
	if r.Source.Keyframes != nil && easing == "linear" && len(r.Source.Keyframes.Keyframes) > 0 && r.Source.Keyframes.Keyframes[0].Easing != "" {
		easing = r.Source.Keyframes.Keyframes[0].Easing
	}
	if safeEasing.MatchString(easing) {
		a.Easing = easing
	}
	name := r.Name
	if !safeName.MatchString(name) {
		name = "" // a name is an identifier; anything else is text, and stays out of the answer
	}
	switch r.Type {
	case "CSSTransition":
		a.Kind, a.What = "transition", name
	case "CSSAnimation":
		a.Kind, a.What = "animation", name
		if props := p.keyframeProperties(ctx, r.ID); len(props) > 0 {
			a.What = strings.TrimSpace(name + " (" + strings.Join(props, ", ") + ")")
		}
	default:
		a.Kind = "web animation"
		if props := p.keyframeProperties(ctx, r.ID); len(props) > 0 {
			a.What = strings.Join(props, ", ")
		} else {
			a.What = name
		}
	}
	if r.Source.BackendNodeID != 0 {
		a.Element = p.nameOf(ctx, p.s, nil, r.Source.BackendNodeID)
	}
	return a
}

// keyframeProperties are the properties an animation's keyframes set, in CSS spelling, at most four.
func (p *Page) keyframeProperties(ctx context.Context, id string) []string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var obj struct {
		RemoteObject struct {
			ObjectID string `json:"objectId"`
		} `json:"remoteObject"`
	}
	if p.s.Call(ctx, "Animation.resolveAnimation", map[string]any{"animationId": id}, &obj) != nil || obj.RemoteObject.ObjectID == "" {
		return nil
	}
	defer func() {
		rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer rcancel()
		_ = p.s.Call(rctx, "Runtime.releaseObject", map[string]any{"objectId": obj.RemoteObject.ObjectID}, nil)
	}()
	var out callResult
	params := map[string]any{"objectId": obj.RemoteObject.ObjectID, "functionDeclaration": keyframeNames, "returnByValue": true}
	var names []string
	if p.s.Call(ctx, "Runtime.callFunctionOn", params, &out) != nil || out.read(&names) != nil {
		return nil
	}
	var props []string
	for _, n := range names {
		if !safeProperty.MatchString(n) {
			continue
		}
		props = append(props, kebab(n))
		if len(props) == 4 {
			break
		}
	}
	return props
}

// keyframeNames runs on an animation: the properties its keyframes set.
const keyframeNames = `function() {
	try {
		const seen = new Set()
		for (const k of this.effect.getKeyframes()) for (const p in k) if (!['offset', 'easing', 'composite', 'computedOffset'].includes(p)) seen.add(p)
		return [...seen].slice(0, 8)
	} catch (e) { return [] }
}`

// kebab spells a JavaScript style property the CSS way: backgroundColor as background-color.
func kebab(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 'A' && r <= 'Z' {
			b.WriteByte('-')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
