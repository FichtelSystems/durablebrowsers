package page

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// browser_watch: a page followed over time instead of acted on.

const (
	// MaxWatchLimit and DefaultWatchLimit bound how long a watch runs.
	MaxWatchLimit     = 30 * time.Minute
	DefaultWatchLimit = time.Minute
	// MinWatchEvery is the shortest time between two pictures.
	MinWatchEvery = 250 * time.Millisecond
	// MaxWatchFrames is the most pictures a watch keeps.
	MaxWatchFrames = 36
	// MaxWatchPoints is the most points of a media's time a watch takes.
	MaxWatchPoints = 24
	// MinWatchRate and MaxWatchRate bound a media's playback rate.
	MinWatchRate = 0.25
	MaxWatchRate = 16.0

	watchWidth    = 640 // the widest picture, in pixels
	watchPictures = 12  // the pictures of a watch that names no every
	watchGroup    = "durablebrowsers-watch"
	thumbW        = 32 // the grey copy a change is measured on
	thumbH        = 24
	changedLevel  = 24 // of 255: a pixel of the copy that moved this much changed
)

// watchPause is the time between two looks; a test shortens it.
var watchPause = 250 * time.Millisecond

// ErrWatchStopped is the cause of a watch that its caller stopped: it ends with a last picture and its answer, as if a condition held.
var ErrWatchStopped = errors.New("stopped by browser_watch")

// MediaPoint is a point of a media's time: seconds, or a percent of its duration.
type MediaPoint struct {
	Value   float64
	Percent bool
}

// WatchOptions are what a watch looks at and when it ends.
type WatchOptions struct {
	Ref   string        // the element to picture, "" for the view
	Media string        // the ref of a video or audio, "" for the page's first when one is needed
	Every time.Duration // between two pictures: of the media's time when a media is watched
	At    []MediaPoint  // pictures at these points of the media's time, instead of Every
	Ended bool          // until the media ended
	Text  string        // until it appears
	Gone  string        // until it is not on the page
	URL   string        // until the address has it (or matches, with a *)
	Limit time.Duration // 0: DefaultWatchLimit, or the media's rest
	Play  bool          // start the media
	Rate  float64       // the media's playback rate for the watch, 0 to leave it
}

// WatchesMedia says whether the watch follows a video or an audio.
func (o WatchOptions) WatchesMedia() bool {
	return o.Media != "" || o.Ended || len(o.At) > 0 || o.Play || o.Rate != 0
}

// Check says whether the options fit together.
func (o WatchOptions) Check() error {
	switch {
	case o.Limit < 0 || o.Limit > MaxWatchLimit:
		return fmt.Errorf("limit is in seconds, up to %d", int(MaxWatchLimit.Seconds()))
	case o.Every < 0 || (o.Every > 0 && o.Every < MinWatchEvery):
		return fmt.Errorf("every is in seconds, at least %g", MinWatchEvery.Seconds())
	case o.Every > 0 && len(o.At) > 0:
		return errors.New("every and at are two ways to choose pictures: give one")
	case len(o.At) > MaxWatchPoints:
		return fmt.Errorf("at most %d points in at", MaxWatchPoints)
	case o.Rate != 0 && !(o.Rate >= MinWatchRate && o.Rate <= MaxWatchRate):
		return fmt.Errorf("rate is %g to %g", MinWatchRate, MaxWatchRate)
	case len(o.Text) > maxPattern || len(o.Gone) > maxPattern || len(o.URL) > maxPattern:
		return fmt.Errorf("a text or an address to watch for is at most %d characters", maxPattern)
	}
	for _, at := range o.At {
		if !(at.Value >= 0) || (at.Percent && at.Value > 100) {
			return errors.New("a point of at is seconds from 0, or a percent from 0% to 100%")
		}
	}
	return nil
}

type WatchFrame struct {
	At       time.Duration // since the watch began
	Media    float64       // the media's time, when HasMedia
	HasMedia bool
	Width    int // CSS pixels of what it shows
	JPEG     []byte
}

// Label is the frame's time as the sheet shows it: the media's when it follows one.
func (f WatchFrame) Label() string {
	if f.HasMedia {
		return MediaClock(f.Media)
	}
	return Seconds(f.At)
}

// WatchMoment is a change between two pictures in a row.
type WatchMoment struct {
	From, To WatchFrame // without their pictures
	Change   float64    // percent of the picture that changed
}

func (m WatchMoment) String() string {
	return fmt.Sprintf("%s to %s (%.0f%%)", m.From.Label(), m.To.Label(), m.Change)
}

type WatchMedia struct {
	Name     string  // the element as a snapshot names it, or its kind
	From     float64 // its time when the watch began
	Time     float64
	Duration float64 // below 0: not known (a stream)
	Paused   bool
	Ended    bool
	Rate     float64
}

// String is `video "Intro" [ref=e5] 0:00.0 to 0:12.0 of 0:12.0, ended`.
func (m WatchMedia) String() string {
	s := m.Name + " " + MediaClock(m.From) + " to " + MediaClock(m.Time)
	if m.Duration >= 0 {
		s += " of " + MediaClock(m.Duration)
	}
	switch {
	case m.Ended:
		s += ", ended"
	case m.Paused:
		s += ", paused"
	default:
		s += ", playing"
	}
	if m.Rate != 1 && m.Rate > 0 {
		s += fmt.Sprintf(" at %gx", m.Rate)
	}
	return s
}

// MediaClock says a media's time as m:ss.s.
func MediaClock(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return "?"
	}
	tenths := int(math.Round(sec * 10))
	return fmt.Sprintf("%d:%02d.%d", tenths/600, tenths/10%60, tenths%10)
}

// Seconds says a span to a tenth of a second, below a second to a hundredth.
func Seconds(d time.Duration) string {
	if d > 0 && d < time.Second && d%(100*time.Millisecond) != 0 {
		return fmt.Sprintf("%.2f s", d.Seconds())
	}
	return fmt.Sprintf("%.1f s", d.Seconds())
}

// WatchLog is what a watch saw so far, read while it runs and after.
type WatchLog struct {
	mu         sync.Mutex
	started    time.Time
	took       time.Duration
	limit      time.Duration
	every      time.Duration
	mediaEvery bool
	media      *WatchMedia
	frames     []WatchFrame
	lastAdded  WatchFrame
	moments    []WatchMoment
	thinned    bool
	notes      []string
	ended      string
	done       bool
	begun      chan struct{}
}

type WatchState struct {
	Started    bool
	Elapsed    time.Duration
	Limit      time.Duration
	Every      time.Duration // 0: at points of the media's time
	MediaEvery bool          // Every counts the media's time
	Frames     int
	Thinned    bool // pictures were dropped to keep MaxWatchFrames
	Media      *WatchMedia
	Moments    []WatchMoment // the most change first, at most three
	Notes      []string
	Ended      string // what ended the watch
	Done       bool
}

// State is the log's state now.
func (l *WatchLog) State() WatchState {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := WatchState{
		Started: !l.started.IsZero(), Limit: l.limit, Every: l.every, MediaEvery: l.mediaEvery,
		Frames: len(l.frames), Thinned: l.thinned, Notes: slices.Clone(l.notes), Ended: l.ended, Done: l.done,
	}
	switch {
	case l.done:
		s.Elapsed = l.took
	case s.Started:
		s.Elapsed = time.Since(l.started)
	}
	if l.media != nil {
		m := *l.media
		s.Media = &m
	}
	top := slices.Clone(l.moments)
	sort.SliceStable(top, func(i, j int) bool { return top[i].Change > top[j].Change })
	for _, m := range top {
		if len(s.Moments) == 3 || m.Change < 1 {
			break
		}
		s.Moments = append(s.Moments, m)
	}
	return s
}

// Frame is the i-th picture, from 0.
func (l *WatchLog) Frame(i int) (WatchFrame, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i < 0 || i >= len(l.frames) {
		return WatchFrame{}, false
	}
	return l.frames[i], true
}

// Sheet is the contact sheet of the pictures so far: a grid, each under its time.
func (l *WatchLog) Sheet() ([]byte, error) {
	l.mu.Lock()
	frames := slices.Clone(l.frames)
	l.mu.Unlock()
	if len(frames) == 0 {
		return nil, nil
	}
	list := make([]Frame, len(frames))
	aspect := 0.0
	for i, f := range frames {
		list[i] = Frame{Label: f.Label(), Width: f.Width, JPEG: f.JPEG}
		if cfg, err := jpeg.DecodeConfig(bytes.NewReader(f.JPEG)); err == nil && cfg.Width > 0 {
			aspect = max(aspect, float64(cfg.Height)/float64(cfg.Width))
		}
	}
	if aspect == 0 {
		aspect = 0.75
	}
	// As many columns as make the sheet about square.
	cols := int(math.Ceil(math.Sqrt(float64(len(list)) * aspect)))
	return Grid(list, cols)
}

// End ends a log that its watch did not end: it never began, or was interrupted.
func (l *WatchLog) End(reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.endLocked(reason)
}

func (l *WatchLog) endLocked(reason string) {
	if l.done {
		return
	}
	l.done, l.ended = true, reason
	if !l.started.IsZero() {
		l.took = time.Since(l.started)
	}
	l.beginLocked()
}

// Begun is closed once the watch began, with its limit set, or ended.
func (l *WatchLog) Begun() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.begun == nil {
		l.begun = make(chan struct{})
		if !l.started.IsZero() || l.done {
			close(l.begun)
		}
	}
	return l.begun
}

func (l *WatchLog) beginLocked() {
	if l.begun == nil {
		l.begun = make(chan struct{})
	}
	select {
	case <-l.begun:
	default:
		close(l.begun)
	}
}

func (l *WatchLog) note(s string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.notes = append(l.notes, s)
}

// add keeps a picture, and the change from the one before it.
func (l *WatchLog) add(f WatchFrame, change float64, measured bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if measured && len(l.frames) > 0 {
		from, to := l.lastAdded, f
		from.JPEG, to.JPEG = nil, nil
		l.moments = append(l.moments, WatchMoment{From: from, To: to, Change: change})
	}
	l.lastAdded = f
	l.frames = append(l.frames, f)
	if len(l.frames) > MaxWatchFrames {
		kept := l.frames[:0:0]
		for i := 0; i < len(l.frames); i += 2 {
			kept = append(kept, l.frames[i])
		}
		l.frames = kept
		l.every *= 2
		l.thinned = true
	}
}

// watchState is a media's state as the probe reads it.
type watchState struct {
	No     bool    `json:"no"`
	T      float64 `json:"t"`
	D      float64 `json:"d"`
	Paused bool    `json:"paused"`
	Ended  bool    `json:"ended"`
	Rate   float64 `json:"rate"`
	Kind   string  `json:"kind"`
}

// Follow watches the page until a condition of o holds, its limit passed, or ctx ends, and writes what it saw into log.
func (p *Page) Follow(ctx context.Context, o WatchOptions, log *WatchLog) error {
	if err := o.Check(); err != nil {
		return err
	}
	if p.SecretShown() {
		return ErrSecretShown
	}
	if o.Ref != "" {
		if _, err := p.node(o.Ref); err != nil {
			return err
		}
	}
	var probe *mediaProbe
	var ms watchState
	limit, every := o.Limit, o.Every
	var points []float64
	if o.WatchesMedia() {
		var err error
		if probe, err = p.findMedia(ctx, o.Media); err != nil {
			return err
		}
		if ms, err = probe.read(ctx, false, 0); err != nil {
			return err
		}
		before := ms.Rate
		if o.Play || o.Rate != 0 {
			if ms, err = probe.read(ctx, o.Play, o.Rate); err != nil {
				return err
			}
		}
		if o.Rate != 0 && before > 0 && before != o.Rate {
			// The rate is the page's again at the end, however the watch ends.
			defer func() {
				rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer cancel()
				if _, err := probe.read(rctx, false, before); err == nil {
					log.note(fmt.Sprintf("the media's rate is back at %gx", before))
				}
			}()
		}
		if o.Play && ms.Paused && !ms.Ended {
			log.note("the media did not start: the page or the browser refused to play it")
		}
		rate := ms.Rate
		if rate <= 0 {
			rate = 1
		}
		for _, at := range o.At {
			v := at.Value
			if at.Percent {
				if ms.D < 0 {
					return errors.New("the media's duration is not known (a stream): give at in seconds")
				}
				v = ms.D * at.Value / 100
			}
			if v >= ms.T-0.05 {
				points = append(points, v)
			}
		}
		sort.Float64s(points)
		if len(o.At) > 0 && len(points) == 0 {
			return fmt.Errorf("every point of at is behind the media's time (%s)", MediaClock(ms.T))
		}
		if limit == 0 {
			limit = DefaultWatchLimit
			if ms.D >= 0 && (o.Ended || len(points) > 0) {
				end := ms.D
				if len(points) > 0 && !o.Ended {
					end = points[len(points)-1]
				}
				limit = min(MaxWatchLimit, time.Duration((end-ms.T)/rate*float64(time.Second))+10*time.Second)
			}
		}
		if (o.Ended || len(points) > 0) && ms.Paused && !ms.Ended {
			log.note("the media is paused: its time moves only when the page plays it (play: true starts it)")
		}
		if every == 0 && len(points) == 0 && ms.D >= 0 {
			every = max(MinWatchEvery, time.Duration((ms.D-ms.T)/watchPictures*float64(time.Second)))
		}
	}
	if limit == 0 {
		limit = DefaultWatchLimit
	}
	mediaEvery := probe != nil && len(points) == 0 && (o.Every > 0 || ms.D >= 0)
	if every == 0 && len(points) == 0 {
		every = max(MinWatchEvery, limit/watchPictures)
	}

	start := time.Now()
	log.mu.Lock()
	log.started, log.limit, log.mediaEvery = start, limit, mediaEvery
	if len(points) == 0 {
		log.every = every
	}
	if probe != nil {
		log.media = &WatchMedia{Name: probe.name, From: ms.T, Time: ms.T, Duration: ms.D, Paused: ms.Paused, Ended: ms.Ended, Rate: ms.Rate}
	}
	log.beginLocked()
	log.mu.Unlock()

	var last []uint8 // the grey copy of the last picture
	noBox := false
	take := func(ctx context.Context) error {
		at := time.Since(start)
		jpg, width, boxed, err := p.watchShot(ctx, o.Ref)
		if err != nil {
			return err
		}
		if !boxed && !noBox && o.Ref != "" {
			noBox = true
			log.note(fmt.Sprintf("%s had no box on the page from %s on: the view was pictured", o.Ref, Seconds(at)))
		}
		f := WatchFrame{At: at, Width: width, JPEG: jpg}
		if probe != nil {
			f.Media, f.HasMedia = ms.T, true
		}
		thumb := greyThumb(jpg)
		change, measured := 0.0, false
		if thumb != nil && last != nil {
			change, measured = changed(last, thumb), true
		}
		if thumb != nil {
			last = thumb
		}
		log.add(f, change, measured)
		return nil
	}
	finish := func(ctx context.Context, reason string) error {
		// The end is always pictured: it is what the watch waited for.
		if err := take(ctx); err != nil && !errors.Is(err, ErrSecretShown) {
			reason += "; the last picture failed"
		}
		log.End(reason)
		return nil
	}

	var nextWall time.Duration
	nextMedia := ms.T
	pi := 0
	tick := time.NewTicker(watchPause)
	defer tick.Stop()
	for first := true; ; first = false {
		if d, open := p.Dialog(); open {
			log.End("a dialog opened: " + d.Line())
			return nil
		}
		now := time.Since(start)
		if probe != nil {
			s, err := probe.read(ctx, false, 0)
			switch {
			case err != nil && ctx.Err() == nil:
				return finish(ctx, "the media is gone from the page")
			case err == nil:
				ms = s
				log.mu.Lock()
				log.media.Time, log.media.Duration, log.media.Paused, log.media.Ended, log.media.Rate = s.T, s.D, s.Paused, s.Ended, s.Rate
				log.mu.Unlock()
			}
		}
		if ctx.Err() == nil {
			due := first
			switch {
			case len(points) > 0:
				for pi < len(points) && ms.T >= points[pi]-0.01 {
					due = true
					pi++
				}
			case mediaEvery:
				log.mu.Lock()
				step := log.every.Seconds()
				log.mu.Unlock()
				if ms.T < nextMedia-2*step { // sought back, or a loop began again
					nextMedia = ms.T
				}
				if ms.T+0.01 >= nextMedia {
					due = true
					for nextMedia <= ms.T+0.01 {
						nextMedia += step
					}
				}
			default:
				log.mu.Lock()
				step := log.every
				log.mu.Unlock()
				if now >= nextWall {
					due = true
					for nextWall <= now {
						nextWall += step
					}
				}
			}
			reason, err := p.watchEnded(ctx, o, ms, now, limit, start)
			if err != nil && ctx.Err() == nil {
				return finish(ctx, "the page could not be read: "+err.Error())
			}
			if reason == "" && len(points) > 0 && pi == len(points) && !o.Ended && o.Text == "" && o.Gone == "" && o.URL == "" {
				reason = "the media passed the last point of at"
			}
			if reason != "" {
				return finish(ctx, reason)
			}
			if due {
				if err := take(ctx); err != nil && ctx.Err() == nil {
					if errors.Is(err, ErrSecretShown) {
						log.End(err.Error())
						return nil
					}
					return finish(ctx, "a picture failed: "+err.Error())
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
			continue
		}
		cause := context.Cause(ctx)
		if errors.Is(cause, ErrWatchStopped) {
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			return finish(fctx, ErrWatchStopped.Error())
		}
		return cause
	}
}

// watchEnded is what ends the watch now, "" for nothing yet.
func (p *Page) watchEnded(ctx context.Context, o WatchOptions, ms watchState, now, limit time.Duration, start time.Time) (string, error) {
	if o.Ended && ms.Ended {
		return "the media ended", nil
	}
	var res WaitResult
	for _, w := range []struct {
		cond WaitFor
		said string
	}{
		{WaitFor{Text: o.Text}, fmt.Sprintf("text %q appeared", o.Text)},
		{WaitFor{Gone: o.Gone}, fmt.Sprintf("text %q is gone", o.Gone)},
		{WaitFor{URL: o.URL}, "the address matches"},
	} {
		if w.cond == (WaitFor{}) {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		met, err := p.waitCheck(cctx, w.cond, start, &res)
		cancel()
		if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			continue // a slow read is no answer: the next look tries again
		}
		if err != nil {
			return "", err
		}
		if met {
			return w.said, nil
		}
	}
	if now >= limit {
		return "the time limit of " + Seconds(limit), nil
	}
	return "", nil
}

// watchShot is a small picture of the view, or of what of a ref's element is in it, and its width in CSS pixels. boxed is false when a ref was asked for and the view was taken instead: the element has no box in the view.
func (p *Page) watchShot(ctx context.Context, ref string) (jpg []byte, width int, boxed bool, err error) {
	if p.SecretShown() {
		return nil, 0, false, ErrSecretShown
	}
	var m struct {
		CSSVisualViewport struct {
			PageX        float64 `json:"pageX"`
			PageY        float64 `json:"pageY"`
			ClientWidth  float64 `json:"clientWidth"`
			ClientHeight float64 `json:"clientHeight"`
		} `json:"cssVisualViewport"`
	}
	if err := p.s.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
		return nil, 0, false, err
	}
	vv := m.CSSVisualViewport
	params := map[string]any{"format": "jpeg", "quality": 70, "optimizeForSpeed": true}
	width = p.Viewport().Width
	if vv.ClientWidth > 0 && vv.ClientHeight > 0 {
		x, y, w, h := vv.PageX, vv.PageY, vv.ClientWidth, vv.ClientHeight
		if ref != "" {
			if box := p.refBox(ctx, ref); box != nil {
				// What of the element is in the view.
				x0, y0 := max(box.X, 0), max(box.Y, 0)
				x1, y1 := min(box.X+box.Width, vv.ClientWidth), min(box.Y+box.Height, vv.ClientHeight)
				if x1-x0 >= 1 && y1-y0 >= 1 {
					x, y, w, h, boxed = vv.PageX+x0, vv.PageY+y0, x1-x0, y1-y0, true
				}
			}
		}
		params["clip"] = map[string]any{"x": x, "y": y, "width": w, "height": h, "scale": min(1, watchWidth/w)}
		width = int(math.Round(w))
	}
	if width <= 0 {
		width = watchWidth
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.captureScreenshot", params, &res); err != nil {
		return nil, 0, false, err
	}
	jpg, err = base64.StdEncoding.DecodeString(res.Data)
	return jpg, width, boxed, err
}

// refBox is where a ref's element is in the view, nil when it has none.
func (p *Page) refBox(ctx context.Context, ref string) *Box {
	n, err := p.node(ref)
	if err != nil {
		return nil
	}
	box, err := p.stepBox(ctx, n)
	if err != nil || box == nil {
		return nil
	}
	return box
}

// greyThumb is a picture as a tiny grey copy, nil when it does not decode.
func greyThumb(jpg []byte) []uint8 {
	pic, _, err := image.Decode(bytes.NewReader(jpg))
	if err != nil {
		return nil
	}
	small := shrink(pic, thumbW, thumbH)
	out := make([]uint8, thumbW*thumbH)
	for i := range out {
		r, g, b := small.Pix[4*i], small.Pix[4*i+1], small.Pix[4*i+2]
		out[i] = uint8((299*int(r) + 587*int(g) + 114*int(b)) / 1000)
	}
	return out
}

// changed is the percent of two grey copies' pixels that differ by more than changedLevel.
func changed(a, b []uint8) float64 {
	n := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d > changedLevel || d < -changedLevel {
			n++
		}
	}
	return 100 * float64(n) / float64(len(a))
}

// mediaProbe reads a video's or an audio's state in the daemon's isolated world of its frame.
type mediaProbe struct {
	p       *Page
	s       *cdp.Session
	frameID string
	backend int64
	world   int
	name    string
}

// findMedia is the probe of the media a ref names, or of the page's first (one that plays, else the first video, else the first audio).
func (p *Page) findMedia(ctx context.Context, ref string) (*mediaProbe, error) {
	if ref != "" {
		n, err := p.node(ref)
		if err != nil {
			return nil, err
		}
		m := &mediaProbe{p: p, s: n.session(p), frameID: p.frameOf(n.fr), backend: n.backend, name: p.scrubText(n.desc)}
		st, err := m.read(ctx, false, 0)
		if err != nil {
			return nil, gone(ref, n, err)
		}
		if st.No {
			return nil, fmt.Errorf("%s (%s) is not a video or an audio", ref, n.desc)
		}
		return m, nil
	}
	m := &mediaProbe{p: p, s: p.s, frameID: p.frameOf(nil)}
	world, err := m.ensureWorld(ctx)
	if err != nil {
		return nil, err
	}
	var obj struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": findMedia, "contextId": world, "objectGroup": watchGroup}, &obj); err != nil {
		return nil, err
	}
	defer m.release(ctx)
	if obj.Result.ObjectID == "" {
		return nil, errors.New("the page has no video or audio (one in a frame needs its ref: media)")
	}
	var desc struct {
		Node struct {
			BackendNodeID int64  `json:"backendNodeId"`
			NodeName      string `json:"nodeName"`
		} `json:"node"`
	}
	if err := p.s.Call(ctx, "DOM.describeNode", map[string]any{"objectId": obj.Result.ObjectID}, &desc); err != nil {
		return nil, err
	}
	m.backend = desc.Node.BackendNodeID
	st, err := m.read(ctx, false, 0)
	if err != nil {
		return nil, err
	}
	if m.name = p.scrubText(p.nameOf(ctx, p.s, nil, m.backend)); m.name == "" {
		m.name = st.Kind
	}
	return m, nil
}

// findMedia runs in the isolated world: the page's first video or audio.
const findMedia = `(() => { // durablebrowsers media find
	const all = [...document.querySelectorAll('video, audio')]
	return all.find(m => !m.paused && !m.ended) || all.find(m => m.localName === 'video') || all[0] || null
})()`

// readMedia runs on the element: it plays it and sets its rate when asked, then says its state.
const readMedia = `function(play, rate) { // durablebrowsers media
	const m = this
	if (!(m instanceof HTMLMediaElement)) return {no: true}
	if (rate > 0) m.playbackRate = rate
	if (play && m.paused) { const r = m.play(); if (r) r.catch(() => {}) }
	return {t: m.currentTime, d: Number.isFinite(m.duration) ? m.duration : -1, paused: m.paused, ended: m.ended, rate: m.playbackRate, kind: m.localName}
}`

func (m *mediaProbe) ensureWorld(ctx context.Context) (int, error) {
	if m.world != 0 {
		return m.world, nil
	}
	var w struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	if err := m.s.Call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": m.frameID, "worldName": worldName}, &w); err != nil {
		return 0, err
	}
	m.world = w.ExecutionContextID
	return m.world, nil
}

func (m *mediaProbe) release(ctx context.Context) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_ = m.s.Call(rctx, "Runtime.releaseObjectGroup", map[string]any{"objectGroup": watchGroup}, nil)
}

// read says the media's state; play and rate are done first when given.
func (m *mediaProbe) read(ctx context.Context, play bool, rate float64) (watchState, error) {
	var err error
	for try := 0; try < 2; try++ {
		var st watchState
		if st, err = m.readOnce(ctx, play, rate); err == nil {
			return st, nil
		}
		if ctx.Err() != nil {
			break
		}
		m.world = 0
	}
	return watchState{}, err
}

func (m *mediaProbe) readOnce(ctx context.Context, play bool, rate float64) (watchState, error) {
	var st watchState
	world, err := m.ensureWorld(ctx)
	if err != nil {
		return st, err
	}
	defer m.release(ctx)
	var obj struct {
		Object struct {
			ObjectID string `json:"objectId"`
		} `json:"object"`
	}
	if err := m.s.Call(ctx, "DOM.resolveNode", map[string]any{"backendNodeId": m.backend, "executionContextId": world, "objectGroup": watchGroup}, &obj); err != nil {
		return st, err
	}
	params := map[string]any{
		"objectId": obj.Object.ObjectID, "functionDeclaration": readMedia, "returnByValue": true,
		"arguments": []map[string]any{{"value": play}, {"value": rate}},
		// A play needs a user's gesture where the media has sound.
		"userGesture": play,
	}
	var res callResult
	if err := m.s.Call(ctx, "Runtime.callFunctionOn", params, &res); err != nil {
		return st, err
	}
	err = res.read(&st)
	return st, err
}
