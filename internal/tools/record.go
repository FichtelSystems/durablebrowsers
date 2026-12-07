package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A recorder watches a tab from its first step on, at recordWidth, and goes on watching for lingerFor after
// its last step: Chrome sends a frame only when the page changed, so the newest frame is the page as it is
// now, and a step whose page did not change has no frame and costs nothing: its pictures are the ones it had.

const (
	// At this width or less a screencast's frames come at most every 200 ms (page's smallInterval): a page that
	// moves on its own costs five small frames a second while a recorder watches it.
	recordWidth = 640
	// settleQuiet and settleMost are when a step's after picture is taken.
	settleQuiet = 400 * time.Millisecond
	settleMost  = 3 * time.Second
	// lingerFor is how long a recorder watches a tab after its last step's pictures were taken: the next step's
	// before picture is then free.
	lingerFor = 20 * time.Second
	// stillTime is the most a screenshot of a step may take: a recording never holds a call up for long.
	stillTime = 3 * time.Second
	// readTime is the most reading an element or an address may take.
	readTime = 2 * time.Second
)

var clipCap = map[string]struct {
	frames int
	bytes  int
}{
	settings.RecordingStills:     {0, 0},
	settings.RecordingClips:      {30, 2 << 20},
	settings.RecordingEverything: {1200, 64 << 20},
}

var steps = []string{
	"browser_navigate", "browser_click", "browser_type", "browser_press", "browser_select", "browser_fill",
	"browser_hover", "browser_scroll", "browser_drag", "browser_upload", "browser_evaluate", "browser_dialog",
	"browser_fill_secret",
}

// heldWhy is a step's Held while a secret may be on its tab's screen.
const heldWhy = "pictures held: a secret is shown"

// stepArgs are a step's arguments as it keeps them: argsSummary's, and for a fill of a secret its ref and the
// secret's name, never a value.
func stepArgs(tool string, args json.RawMessage) string {
	if tool != "browser_fill_secret" {
		return withSwitches(tool, args, argsSummary(args))
	}
	var a struct {
		Ref, Secret string
		Code        bool
	}
	_ = json.Unmarshal(args, &a)
	var parts []string
	if shown["ref"].MatchString(a.Ref) {
		parts = append(parts, "ref="+a.Ref)
	}
	if secrets.ValidName(a.Secret) {
		parts = append(parts, "secret="+a.Secret)
	}
	if a.Code {
		parts = append(parts, "code=true")
	}
	return strings.Join(parts, " ")
}

var namedKey = regexp.MustCompile(`(?i)^(((ctrl|control|alt|option|meta|cmd|command|shift)\+)*(enter|return|tab|escape|esc|backspace|delete|del|insert|space|arrowup|arrowdown|arrowleft|arrowright|up|down|left|right|home|end|pageup|pagedown|f[1-9]|f1[0-2])|((ctrl|control|alt|option|meta|cmd|command)\+)+(shift\+)?[a-z0-9])$`)

func withSwitches(tool string, args json.RawMessage, summary string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal(args, &m) != nil {
		return summary
	}
	out := " " + summary
	for key, raw := range m {
		var b bool
		var s, shownAs string
		var list []json.RawMessage
		switch {
		case string(bytes.TrimSpace(raw)) == "null":
			// A null says nothing: left out, as an empty name is.
			out = strings.Replace(out, " "+key+"="+masked, "", 1)
		case tool == "browser_select" && key == "values" && json.Unmarshal(raw, &list) == nil && len(list) > 1:
			// How many options, never which: a workflow takes one.
			shownAs = fmt.Sprintf("%s(%d)", masked, len(list))
		case json.Unmarshal(raw, &b) == nil:
			shownAs = strconv.FormatBool(b)
		case tool == "browser_press" && key == "key" && json.Unmarshal(raw, &s) == nil && namedKey.MatchString(s):
			shownAs = s
		}
		if shownAs != "" {
			out = strings.Replace(out, " "+key+"="+masked, " "+key+"="+shownAs, 1)
		}
	}
	return strings.TrimPrefix(out, " ")
}

func actingStep(tool string, args json.RawMessage) bool {
	if slices.Contains(steps, tool) {
		return true
	}
	var a struct {
		Action, URL, Ref, Device string
		Width, Height            int
	}
	_ = json.Unmarshal(args, &a)
	switch tool {
	case "browser_open":
		return a.URL != ""
	case "browser_tabs":
		return a.Action == "open" || a.Action == "select" || a.Action == "close"
	case "browser_animation":
		return a.Ref != ""
	case "browser_viewport":
		return a.Device != "" || a.Width != 0 || a.Height != 0
	}
	return false
}

// stepRefs are the refs a call acts on, in the order of its arguments.
func stepRefs(args json.RawMessage) []string {
	var a struct {
		Ref, From, To string
		Fields        []struct{ Ref string }
	}
	if json.Unmarshal(args, &a) != nil {
		return nil
	}
	var refs []string
	for _, r := range []string{a.Ref, a.From, a.To} {
		if r != "" {
			refs = append(refs, r)
		}
	}
	for _, f := range a.Fields {
		if f.Ref != "" {
			refs = append(refs, f.Ref)
		}
	}
	return refs
}

func stepAddress(raw string) string {
	u, err := url.Parse(address.Bare(raw))
	if err != nil {
		return ""
	}
	if u.RawQuery != "" {
		q := u.Query()
		names := make([]string, 0, len(q))
		for name := range q {
			names = append(names, name)
		}
		sort.Strings(names)
		for i, name := range names {
			names[i] = url.QueryEscape(name) + "=" + masked
		}
		u.RawQuery = strings.Join(names, "&")
	}
	if strings.Contains(u.Fragment, "=") {
		u.Fragment, u.RawFragment = "", ""
		return u.String() + "#" + masked
	}
	return u.String()
}

type stepFn = func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error)

// recorder is the registry's: the tabs it watches and each session's next step.
type recorder struct {
	mu    sync.Mutex
	tabs  map[*page.Page]*tabRec
	next  map[string]int
	spent []time.Duration
}

// tabRec is a tab a recorder watches.
type tabRec struct {
	r       *recorder
	p       *page.Page
	stop    func()
	mu      sync.Mutex
	busy    bool // a step's call runs on it
	gen     int  // frames that came
	cur     []byte
	curAt   time.Time
	stored  int    // the frame last written to a file, -1 for none
	file    string // its name
	open    *openStep
	settle  *time.Timer
	linger  *time.Timer
	dropped bool // the recorder forgot it
}

type openStep struct {
	session, workspace, dir string
	hst                     *host.Host // whose writers write its pictures
	n                       int
	from                    int    // the frame of the before picture
	before                  string // its file
	keep                    struct{ frames, bytes int }
	clip                    [][]byte // frames since the before picture
	gens                    []int
	bytes                   int
	ended                   time.Time // when its call ended, zero while it runs
}

// recording is the workspace's recording setting.
func (r *Registry) recording(workspaceID string) string {
	if ws, err := r.store.Workspace(workspaceID); err == nil {
		if set, _ := settings.Effective(ws.Settings); set.Recording != "" {
			return set.Recording
		}
	}
	return settings.RecordingStills
}

// Recording never fails the call: what it cannot read it leaves out.
func (k *call) recorded(tool string, args json.RawMessage, fn stepFn) stepFn {
	return func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		t0 := time.Now()
		st := k.beginStep(ctx, p, tool, args)
		spent := time.Since(t0)
		note, err := fn(ctx, p, out)
		t1 := time.Now()
		if st != nil {
			k.endStep(ctx, st, err, t1)
		}
		k.r.rec.measured(spent + time.Since(t1))
		return note, err
	}
}

type step struct {
	t        *tabRec
	p        *page.Page
	row      store.Step
	start    time.Time
	beforeAt int // bytes written for the before picture
	// els are the elements it acts on, read before the act, by refs.
	els  []page.Element
	refs []string
}

func (k *call) beginStep(ctx context.Context, p *page.Page, tool string, args json.RawMessage) *step {
	r := k.r
	session := k.session
	if session == "" || r.host == nil {
		return nil
	}
	n, ok := r.rec.number(r.store, session)
	if !ok {
		return nil
	}
	t := r.rec.tab(p)
	// The tab's last step ends here, if the page did not settle before.
	t.finish(r.store, true)

	st := &step{t: t, p: p, start: time.Now()}
	st.row = store.Step{SessionID: session, N: n, Tool: tool, Args: stepArgs(tool, args), Tab: tabOf(p), At: store.Now()}
	held := p.SecretShown()
	if held {
		st.row.Held = heldWhy
	}
	rctx, cancel := context.WithTimeout(ctx, readTime)
	defer cancel()
	dialog := dialogOpen(p)
	if !dialog {
		if u, _, err := p.Info(rctx); err == nil {
			st.row.URLBefore = stepAddress(u)
		}
		st.refs = stepRefs(args)
		for _, ref := range st.refs {
			e, _ := p.Element(rctx, ref)
			st.els = append(st.els, e)
		}
		if len(st.els) > 0 {
			if b, err := json.Marshal(st.els); err == nil {
				st.row.Elements = string(b)
			}
		}
	}
	dir := r.host.ReplayDir(session)
	o := &openStep{hst: r.host, session: session, workspace: k.c.WorkspaceID, dir: dir, n: n}
	mode := r.recording(k.c.WorkspaceID)
	o.keep.frames, o.keep.bytes = clipCap[mode].frames, clipCap[mode].bytes

	t.mu.Lock()
	gen, cur, stored, file := t.gen, t.cur, t.stored, t.file
	t.mu.Unlock()
	switch {
	case held:
		// No picture while a secret may be on screen.
	case gen > 0 && stored == gen:
		// Nothing changed since the last picture: it is this one's too.
		o.before = file
	case gen > 0:
		o.before = fmt.Sprintf("%04d-b.jpg", n)
		if writePicture(r.host, session, dir, o.before, cur) {
			st.beforeAt = len(cur)
		} else {
			o.before = ""
		}
	case !dialog:
		sctx, cancel := context.WithTimeout(ctx, stillTime)
		jpeg, err := p.Still(sctx, recordWidth)
		cancel()
		if err == nil {
			o.before = fmt.Sprintf("%04d-b.jpg", n)
			if writePicture(r.host, session, dir, o.before, jpeg) {
				st.beforeAt = len(jpeg)
			} else {
				o.before = ""
			}
		}
	}
	t.mu.Lock()
	o.from = t.gen
	if gen > 0 && o.before != "" {
		o.from = gen
		t.stored, t.file = gen, o.before
	}
	t.open = o
	t.mu.Unlock()
	st.row.Before = o.before
	return st
}

func (k *call) endStep(ctx context.Context, st *step, err error, end time.Time) {
	r, t, p := k.r, st.t, st.p
	st.row.Millis = end.Sub(st.start).Milliseconds()
	st.row.Failed = err != nil && !p.GoneAfter(err)
	v := p.Viewport()
	st.row.Width, st.row.Height = v.Width, v.Height
	gone := err != nil && p.GoneAfter(err)
	markPasswords(st)
	dialog := !gone && dialogOpen(p)
	if !gone && !dialog {
		rctx, cancel := context.WithTimeout(ctx, readTime)
		if u, _, err := p.Info(rctx); err == nil {
			st.row.URLAfter = stepAddress(u)
		}
		cancel()
	}
	t.mu.Lock()
	o := t.open
	noFrame := t.gen == 0
	t.mu.Unlock()
	if o == nil || o.n != st.row.N {
		t.idle(r.store)
		return
	}
	written := int64(st.beforeAt)
	if st.row.Held != "" || (!gone && p.SecretShown()) {
		// A secret may be on screen now (this step filled one, or it was before): no after picture and no clip.
		st.row.Held = heldWhy
		t.mu.Lock()
		if t.open == o {
			t.open = nil
		}
		t.stored, t.file = -1, ""
		t.mu.Unlock()
		_ = r.store.AddStep(o.workspace, st.row, written)
		t.idle(r.store)
		return
	}
	if noFrame && !gone && !dialog {
		sctx, cancel := context.WithTimeout(ctx, stillTime)
		jpeg, err := p.Still(sctx, recordWidth)
		cancel()
		t.mu.Lock()
		if t.open == o {
			t.open = nil
		}
		t.mu.Unlock()
		if err == nil {
			name := fmt.Sprintf("%04d-a.jpg", st.row.N)
			if writePicture(r.host, o.session, o.dir, name, jpeg) {
				st.row.After = name
				written += int64(len(jpeg))
			}
		}
		_ = r.store.AddStep(o.workspace, st.row, written)
		t.idle(r.store)
		return
	}
	_ = r.store.AddStep(o.workspace, st.row, written)
	t.mu.Lock()
	o.ended = time.Now()
	t.busy = false
	t.armSettle(r.store)
	t.mu.Unlock()
}

// markPasswords marks the elements of a typing step that took a password, as the page knows once the text
// went in: a workflow made from the step keeps no value for them.
func markPasswords(st *step) {
	if t := st.row.Tool; t != "browser_type" && t != "browser_fill" {
		return
	}
	marked := false
	for i, ref := range st.refs {
		if i < len(st.els) && st.p.TypedPassword(ref) {
			st.els[i].Password, marked = true, true
		}
	}
	if marked {
		if b, err := json.Marshal(st.els); err == nil {
			st.row.Elements = string(b)
		}
	}
}

// tabOf is the tab's id among its session's, "" for a session's only tab.
func tabOf(p *page.Page) string {
	if ts := p.Tabs(); ts == nil || ts.Count() < 2 {
		return ""
	}
	return p.TabID()
}

func (rec *recorder) number(st *store.Store, session string) (int, bool) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.next == nil {
		rec.next = map[string]int{}
	}
	n, ok := rec.next[session]
	if !ok {
		var err error
		if n, err = st.NextStep(session); err != nil {
			return 0, false
		}
	}
	rec.next[session] = n + 1
	return n, true
}

// measured keeps what recording added to a call.
func (rec *recorder) measured(d time.Duration) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.spent = append(rec.spent, d)
	if len(rec.spent) > 1000 {
		rec.spent = rec.spent[len(rec.spent)-1000:]
	}
}

// last is what recording added to the newest step's call.
func (rec *recorder) last() time.Duration {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.spent) == 0 {
		return 0
	}
	return rec.spent[len(rec.spent)-1]
}

// tab is the recorder of a tab, watching it from now on, and busy with a step until endStep.
func (rec *recorder) tab(p *page.Page) *tabRec {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.tabs == nil {
		rec.tabs = map[*page.Page]*tabRec{}
	}
	t := rec.tabs[p]
	if t == nil {
		t = &tabRec{r: rec, p: p, stored: -1}
		rec.tabs[p] = t
		t.stop = p.WatchFrames(recordWidth, t.frame)
	}
	t.mu.Lock()
	t.busy = true
	if t.linger != nil {
		t.linger.Stop()
		t.linger = nil
	}
	t.mu.Unlock()
	return t
}

func (t *tabRec) frame(jpeg []byte, taken func()) {
	t.mu.Lock()
	t.gen++
	t.cur, t.curAt = jpeg, time.Now()
	if o := t.open; o != nil && len(o.clip) < o.keep.frames && o.bytes+len(jpeg) <= o.keep.bytes {
		o.clip = append(o.clip, jpeg)
		o.gens = append(o.gens, t.gen)
		o.bytes += len(jpeg)
	}
	t.mu.Unlock()
	taken()
}

func (t *tabRec) armSettle(st *store.Store) {
	if t.settle != nil {
		t.settle.Stop()
	}
	t.settle = time.AfterFunc(settleQuiet, func() {
		t.mu.Lock()
		o := t.open
		if o == nil || o.ended.IsZero() {
			t.mu.Unlock()
			return
		}
		last := o.ended
		if t.curAt.After(last) {
			last = t.curAt
		}
		if time.Since(last) < settleQuiet && time.Since(o.ended) < settleMost {
			t.armSettle(st)
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()
		t.finish(st, false)
	})
}

func (t *tabRec) finish(st *store.Store, now bool) {
	t.mu.Lock()
	o := t.open
	if o == nil || o.ended.IsZero() {
		if now {
			t.open = nil
		}
		t.mu.Unlock()
		return
	}
	t.open = nil
	if t.settle != nil {
		t.settle.Stop()
		t.settle = nil
	}
	gen, cur := t.gen, t.cur
	after := o.before
	if gen != o.from {
		after = fmt.Sprintf("%04d-a.jpg", o.n)
		t.stored, t.file = gen, after
	}
	t.mu.Unlock()

	var written int64
	if after != o.before {
		if writePicture(o.hst, o.session, o.dir, after, cur) {
			written += int64(len(cur))
		} else {
			after = ""
		}
	}
	clip := 0
	for i, f := range o.clip {
		if o.gens[i] == gen {
			break // the last frame is the after picture
		}
		if writePicture(o.hst, o.session, o.dir, fmt.Sprintf("%04d-c%03d.jpg", o.n, clip+1), f) {
			clip++
			written += int64(len(f))
		}
	}
	_ = st.FinishStep(o.session, o.n, after, clip, written)
	if !now {
		t.idle(st)
	}
}

// idle lets the tab's watch end lingerFor after its last step.
func (t *tabRec) idle(st *store.Store) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.busy = false
	if t.linger != nil {
		t.linger.Stop()
	}
	t.linger = time.AfterFunc(lingerFor, t.forget)
}

// forget stops watching a tab that had no step for lingerFor.
func (t *tabRec) forget() {
	rec := t.r
	rec.mu.Lock()
	t.mu.Lock()
	if t.busy || t.open != nil || t.dropped {
		t.mu.Unlock()
		rec.mu.Unlock()
		return
	}
	t.dropped = true
	if rec.tabs[t.p] == t {
		delete(rec.tabs, t.p)
	}
	stop := t.stop
	t.mu.Unlock()
	rec.mu.Unlock()
	stop()
}

func writePicture(h *host.Host, session, dir, name string, jpeg []byte) bool {
	if len(jpeg) == 0 {
		return false
	}
	end, ok := h.BeginWrite(session)
	if !ok {
		return false
	}
	defer end()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false
	}
	return os.WriteFile(filepath.Join(dir, name), jpeg, 0o600) == nil
}
