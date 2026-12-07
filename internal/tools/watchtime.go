package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const (
	watchAnswerWait = 10 * time.Second
	maxWatchJobs    = 4 // running at once in a workspace
	keptWatches     = 16
	keepWatch       = 30 * time.Minute
)

func init() {
	base = append(base, Tool{
		Name:  "browser_watch",
		Title: "Watch a page over time",
		Description: "Pictures of the page or a ref every few seconds or at points of a video's time, until the media ended, a text appears or goes, an address, or limit. " +
			"One contact sheet, the moments of most change, what ended it. Over 10 s it answers its id at once; {id} reads it, waiting up to 10 s. The session waits for it.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"id": {"type": "string", "description": "Read a watch; stop ends it, frame shows one picture."},
			"ref": {"type": "string", "description": "Picture this element only."},
			"every": {"type": "number", "description": "Seconds between pictures, of the media's time when watching one."},
			"at": {"type": "array", "maxItems": 24, "items": {"type": ["number", "string"]}, "description": "Media times: seconds or \"25%\"."},
			"media": {"type": "string", "description": "Ref of a video or audio; default the page's first."},
			"ended": {"type": "boolean", "description": "Until the media ended."},
			"play": {"type": "boolean"},
			"rate": {"type": "number", "description": "Playback rate, 0.25 to 16."},
			"text": {"type": "string", "description": "Until it appears."},
			"gone": {"type": "string", "description": "Until it is gone."},
			"address": {"type": "string", "description": "Until the address has it; * is any run."},
			"limit": {"type": "number", "description": "Seconds; default 60 or the media's rest, most 1800."},
			"stop": {"type": "boolean"},
			"frame": {"type": "integer", "description": "From 1."},
			` + sessionArg + `}}`),
		Full: true,
		run:  watchOver,
	})
}

type watchJob struct {
	id, workspace, session string
	log                    page.WatchLog
	cancel                 context.CancelCauseFunc
	state                  atomic.Int32
	started                chan struct{}
	done                   chan struct{}
	err                    error // why it did not begin, when it did not

	mu    sync.Mutex
	head  string // the session's head line, at the start and then at the end
	sheet []byte
	ended time.Time
}

func (j *watchJob) setHead(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.head = line
}

func (j *watchJob) result() *Result {
	s := j.log.State()
	j.mu.Lock()
	headLine := j.head
	if s.Done && j.sheet == nil && s.Frames > 0 {
		j.sheet, _ = j.log.Sheet()
	}
	sheet := j.sheet
	j.mu.Unlock()
	var b strings.Builder
	if headLine == "" {
		headLine = j.session
	}
	b.WriteString(headLine + "\n")
	if s.Done {
		fmt.Fprintf(&b, "watch %s ended after %s: %s\n", j.id, page.Seconds(s.Elapsed), s.Ended)
	} else {
		fmt.Fprintf(&b, "watch %s runs: %s of at most %s\n", j.id, page.Seconds(s.Elapsed), page.Seconds(s.Limit))
	}
	if s.Media != nil {
		b.WriteString("media: " + s.Media.String() + "\n")
	}
	if s.Started {
		pics := fmt.Sprintf("%d pictures", s.Frames)
		switch {
		case s.Every == 0:
			pics += ", at the points of at"
		case s.MediaEvery:
			pics += ", every " + page.Seconds(s.Every) + " of the media's time"
		default:
			pics += ", every " + page.Seconds(s.Every)
		}
		if s.Thinned {
			pics += fmt.Sprintf(" (every second one dropped to keep %d)", page.MaxWatchFrames)
		}
		b.WriteString(pics + "\n")
	}
	if len(s.Moments) > 0 {
		var ms []string
		for _, m := range s.Moments {
			ms = append(ms, m.String())
		}
		b.WriteString("most change: " + strings.Join(ms, ", ") + "\n")
	} else if s.Done && s.Frames > 1 {
		b.WriteString("no picture changed much from the one before\n")
	}
	for _, n := range s.Notes {
		b.WriteString("(" + n + ")\n")
	}
	res := &Result{Text: b.String()}
	switch {
	case s.Done && sheet != nil:
		fmt.Fprintf(&b, "(one picture: the %d pictures in a grid, each under its time; browser_watch {\"id\": %q, \"frame\": n} shows one)\n", s.Frames, j.id)
		res.Text, res.Image = b.String(), sheet
	case !s.Done:
		fmt.Fprintf(&b, "(browser_watch {\"id\": %q} waits up to %d s for its end, with \"stop\": true ends it now; calls on %s wait for it)\n", j.id, int(watchAnswerWait.Seconds()), j.session)
		res.Text = b.String()
	}
	return res
}

type watchJobs struct {
	mu   sync.Mutex
	n    int
	list []*watchJob
}

// add makes a watch of a session, or says why not.
func (w *watchJobs) add(workspace, session string) (*watchJob, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tidyLocked()
	running := 0
	for _, j := range w.list {
		if j.ended.IsZero() && j.workspace == workspace {
			running++
			if j.session == session {
				return nil, fmt.Errorf("watch %s runs on session %s: read it with browser_watch {\"id\": %q}, or stop it with \"stop\": true", j.id, session, j.id)
			}
		}
	}
	if running >= maxWatchJobs {
		return nil, fmt.Errorf("%d watches run in this workspace, the most at once: stop one or wait for its end", running)
	}
	w.n++
	j := &watchJob{id: "w" + strconv.Itoa(w.n), workspace: workspace, session: session, started: make(chan struct{}), done: make(chan struct{})}
	w.list = append(w.list, j)
	return j, nil
}

func (w *watchJobs) tidyLocked() {
	finished := 0
	for _, j := range w.list {
		if !j.ended.IsZero() {
			finished++
		}
	}
	kept := w.list[:0]
	for _, j := range w.list {
		if !j.ended.IsZero() && (time.Since(j.ended) > keepWatch || finished > keptWatches) {
			finished--
			continue
		}
		kept = append(kept, j)
	}
	clear(w.list[len(kept):])
	w.list = kept
}

func (w *watchJobs) finish(j *watchJob, drop bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	j.ended = time.Now()
	if drop {
		for i, o := range w.list {
			if o == j {
				w.list = append(w.list[:i], w.list[i+1:]...)
				break
			}
		}
	}
}

// find is a watch of a workspace by its id.
func (w *watchJobs) find(workspace, id string) *watchJob {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tidyLocked()
	for _, j := range w.list {
		if j.id == id && j.workspace == workspace {
			return j
		}
	}
	return nil
}

// on is the watch that runs on a session, nil for none.
func (w *watchJobs) on(session string) *watchJob {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, j := range w.list {
		if j.session == session && j.ended.IsZero() {
			return j
		}
	}
	return nil
}

func (r *Registry) busyNote(session string) string {
	if j := r.watches.on(session); j != nil {
		return fmt.Sprintf(" · watch %s has it: browser_watch {\"id\": %q} reads it, with \"stop\": true ends it", j.id, j.id)
	}
	return ""
}

func watchOver(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		ID, Ref, Media, Text, Gone, Address, Session string
		Every, Rate, Limit                           float64
		At                                           []json.RawMessage
		Ended, Play, Stop                            bool
		Frame                                        int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if a.ID != "" {
		return k.readWatch(ctx, a.ID, a.Stop, a.Frame)
	}
	if a.Stop || a.Frame != 0 {
		return nil, errors.New("stop and frame are for a watch that runs or ran: give its id")
	}
	o := page.WatchOptions{
		Ref: a.Ref, Media: a.Media, Ended: a.Ended, Play: a.Play, Rate: a.Rate,
		Text: a.Text, Gone: a.Gone, URL: a.Address,
		Every: time.Duration(a.Every * float64(time.Second)),
		Limit: time.Duration(a.Limit * float64(time.Second)),
	}
	if a.Every < 0 || a.Limit < 0 {
		return nil, errors.New("every and limit are seconds above 0")
	}
	for _, raw := range a.At {
		pt, err := mediaPoint(raw)
		if err != nil {
			return nil, err
		}
		o.At = append(o.At, pt)
	}
	if err := o.Check(); err != nil {
		return nil, err
	}
	use, err := k.r.host.Use(ctx, host.UseRequest{WorkspaceID: k.c.WorkspaceID, By: k.by, Session: a.Session})
	if err != nil {
		return nil, err
	}
	x := use.Session
	k.session = x.ID
	j, err := k.r.watches.add(k.c.WorkspaceID, x.ID)
	if err != nil {
		return nil, err
	}
	jctx, cancel := context.WithCancelCause(context.WithoutCancel(page.WithCause(ctx, "browser_watch", k.c.Client)))
	j.cancel = cancel
	h, scope, by := k.r.host, k.scope(), k.by
	go func() {
		defer close(j.done)
		defer cancel(nil)
		err := h.Call(jctx, scope, x.ID, "browser_watch", by, func(ctx context.Context, p *page.Page, seen host.Seen) error {
			if !j.state.CompareAndSwap(0, 1) {
				return errors.New("given up before it began")
			}
			close(j.started)
			var notes []string
			if seen.Woke {
				notes = append(notes, woke(seen.Slept, seen.Unkept))
			}
			line, _ := head(ctx, x, p, notes...)
			j.setHead(p.Scrub(line))
			ferr := p.Follow(ctx, o, &j.log)
			hctx, hcancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer hcancel()
			line, _ = head(hctx, x, p, notes...)
			j.setHead(p.Scrub(line))
			return scrubErr(p, ferr)
		})
		begun := j.state.Load() == 1
		switch {
		case err != nil && !begun:
			j.err = err
			if errors.Is(context.Cause(jctx), page.ErrWatchStopped) {
				j.err = errors.New("stopped before it began")
			}
			j.log.End(j.err.Error())
		case errors.Is(err, host.ErrInterrupted):
			j.log.End("the session was closed or put to sleep, or its browser ended")
		case err != nil:
			j.log.End(err.Error())
		default:
			j.log.End("ended") // Follow ended it; this changes nothing then
		}
		// A watch that never began (it waited in vain, or its options did not fit the page) is no watch to read:
		// its call says why.
		k.r.watches.finish(j, !begun || !j.log.State().Started)
	}()

	select {
	case <-j.started:
	case <-j.done:
	case <-ctx.Done():
		if j.state.CompareAndSwap(0, 2) {
			cancel(context.Cause(ctx))
			<-j.done
			return nil, context.Cause(ctx)
		}
		<-j.started
	}
	if j.state.Load() != 1 {
		return nil, fmt.Errorf("%s · %w", x.ID, j.err)
	}
	// The call that started it answers when the watch's limit fits its wait.
	select {
	case <-j.log.Begun():
	case <-j.done:
	case <-ctx.Done():
	}
	if s := j.log.State(); s.Done && !s.Started {
		<-j.done
		return nil, fmt.Errorf("%s · %s", x.ID, s.Ended)
	} else if s.Done || s.Limit <= watchAnswerWait {
		select {
		case <-j.done:
		case <-ctx.Done():
		case <-time.After(s.Limit + watchAnswerWait):
		}
	}
	return j.result(), nil
}

func (k *call) readWatch(ctx context.Context, id string, stop bool, frame int) (*Result, error) {
	j := k.r.watches.find(k.c.WorkspaceID, id)
	if j == nil {
		return nil, fmt.Errorf("no watch %s in this workspace: a watch is kept %d minutes after its end", id, int(keepWatch.Minutes()))
	}
	k.session = j.session
	if frame != 0 {
		if stop {
			return nil, errors.New("stop or frame: give one")
		}
		f, ok := j.log.Frame(frame - 1)
		if !ok {
			return nil, fmt.Errorf("watch %s has %d pictures: frame is 1 to %d", id, j.log.State().Frames, j.log.State().Frames)
		}
		return &Result{Text: fmt.Sprintf("watch %s · picture %d of %d, at %s\n", id, frame, j.log.State().Frames, f.Label()), Image: f.JPEG}, nil
	}
	if stop {
		j.cancel(page.ErrWatchStopped)
	}
	select {
	case <-j.done:
	case <-ctx.Done():
	case <-time.After(watchAnswerWait):
	}
	return j.result(), nil
}

// mediaPoint reads a point of at: seconds, or "25%".
func mediaPoint(raw json.RawMessage) (page.MediaPoint, error) {
	var n float64
	if json.Unmarshal(raw, &n) == nil {
		return page.MediaPoint{Value: n}, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		s = strings.TrimSpace(s)
		pct := strings.HasSuffix(s, "%")
		if v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 64); err == nil {
			return page.MediaPoint{Value: v, Percent: pct}, nil
		}
	}
	return page.MediaPoint{}, errors.New(`a point of at is seconds (12.5) or a percent of the media ("25%")`)
}
