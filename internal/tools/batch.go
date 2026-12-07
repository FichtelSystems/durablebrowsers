package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const (
	maxBatchSteps = 20
	// maxBatchTime caps the batch's one deadline, the sum of its steps' own.
	maxBatchTime = 60 * time.Second
	stepTime     = 8 * time.Second
	// navigateTime is what a navigation is given (page.Navigate waits 30 s).
	navigateTime = 35 * time.Second
	// tailTime is what reading the page after the last step may take.
	tailTime = 10 * time.Second
)

// Nor a fill of a secret: its own call keeps its site check, its masking and its log line whole, and a
// batch's steps after it would only meet a refusal of pictures and scripts.
var batchSteps = []string{
	"browser_navigate", "browser_snapshot", "browser_read", "browser_find",
	"browser_click", "browser_type", "browser_press", "browser_select", "browser_fill",
	"browser_hover", "browser_scroll", "browser_drag", "browser_upload",
	"browser_wait", "browser_tabs", "browser_evaluate", "browser_console", "browser_network",
	"browser_dialog",
}

var batchReads = []string{"browser_snapshot", "browser_read", "browser_find", "browser_evaluate", "browser_console", "browser_network"}

func init() {
	base = append(base, Tool{
		Name:  "browser_batch",
		Title: "Run several steps",
		Description: "Run steps in order, stopping at the first error. Answers with each step and what changed. " +
			"Refs of your last snapshot work until a step changes the document or tab.",
		Schema: json.RawMessage(`{"type": "object", "required": ["steps"], "properties": {
			"steps": {"type": "array", "maxItems": 20, "items": {"type": "object", "required": ["tool"], "properties": {
				"tool": {"type": "string", "description": "click, fill…"},
				"args": {"type": "object"}}}},
			` + sessionArg + `}}`),
		// Full: the core list is at its budget.
		Full: true,
		vet:  vetBatch,
		run:  batch,
	})
}

type batchStep struct {
	Tool string          `json:"tool"`
	Args json.RawMessage `json:"args"`
}

// Every refusal names the step.
func parseBatch(args json.RawMessage) (session string, steps []batchStep, err error) {
	var a struct {
		Session string
		Steps   []batchStep
	}
	if err := decode(args, &a); err != nil {
		return "", nil, err
	}
	if len(a.Steps) == 0 || len(a.Steps) > maxBatchSteps {
		return "", nil, fmt.Errorf("a batch has 1 to %d steps, this one has %d", maxBatchSteps, len(a.Steps))
	}
	for i := range a.Steps {
		s := &a.Steps[i]
		s.Tool = strings.TrimSpace(s.Tool)
		if s.Tool != "" && !strings.HasPrefix(s.Tool, "browser_") {
			s.Tool = "browser_" + s.Tool
		}
		switch {
		case s.Tool == "browser_batch":
			return "", nil, fmt.Errorf("step %d: a batch does not run a batch", i+1)
		case !slices.Contains(batchSteps, s.Tool):
			return "", nil, fmt.Errorf("step %d: %q is not a tool a step may be; they are %s", i+1, cut(s.Tool, 40), stepNames())
		}
		if len(s.Args) == 0 || string(s.Args) == "null" {
			s.Args = json.RawMessage(`{}`)
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(s.Args, &m) != nil {
			return "", nil, fmt.Errorf("step %d: args is an object", i+1)
		}
		if _, ok := m["session"]; ok {
			return "", nil, fmt.Errorf("step %d: a step runs on the batch's session: give session once, to browser_batch", i+1)
		}
	}
	return a.Session, a.Steps, nil
}

// stepNames lists the tools a step may be, without their prefix.
func stepNames() string {
	names := make([]string, len(batchSteps))
	for i, n := range batchSteps {
		names[i] = strings.TrimPrefix(n, "browser_")
	}
	return strings.Join(names, ", ")
}

// vetBatch holds every step to the caller's tool set, before anything runs and as a call of that tool would
// be: a step that is outside the set refuses the batch.
func vetBatch(c Caller, args json.RawMessage) error {
	if c.KeyID == "" {
		return nil
	}
	_, steps, err := parseBatch(args)
	if err != nil {
		return nil // run says what is wrong with the steps
	}
	for i, s := range steps {
		if !(Tool{Name: s.Tool, Full: fullTool(s.Tool)}).In(c.Tools) {
			return fmt.Errorf("step %d: %s is %w; the owner can add it to the key (durablebrowsers key tools)", i+1, s.Tool, ErrNotInSet)
		}
	}
	return nil
}

// fullTool says whether a registered tool is in the full set alone.
func fullTool(name string) bool {
	for _, t := range base {
		if t.Name == name {
			return t.Full
		}
	}
	return true
}

type batchRun struct {
	sel  func() *page.Page // the tab that is selected now
	keep bool              // the step that runs keeps its own answer
}

type batchKey struct{}

// inBatch tells a tool that its call is a step.
func inBatch(ctx context.Context) bool { return ctx.Value(batchKey{}) != nil }

func (b *batchRun) on(ctx context.Context, p *page.Page, action string, fn func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error)) (*Result, error) {
	if d, open := p.Dialog(); open && !dialogOK(action) {
		return nil, scrubErr(p, errors.New(d.Line()))
	}
	var body strings.Builder
	note, err := fn(context.WithValue(ctx, batchKey{}, true), p, &body)
	if err != nil && !dialogHandles(action) && dialogOpen(p) {
		body.Reset()
		note, err = "a dialog opened", nil
	}
	if err != nil {
		// A step that closed its own tab: see call.on.
		if !p.GoneAfter(err) {
			return nil, err
		}
		body.Reset()
		note = fmt.Sprintf("tab %s closed", p.TabID())
	}
	res := &Result{note: note}
	if b.keep {
		res.Text = body.String()
	}
	return res, nil
}

// stepTimeOf is what a step may take: its own deadline.
func stepTimeOf(s batchStep) time.Duration {
	var a struct {
		Timeout *float64
		Time    *float64
		Action  string
	}
	_ = json.Unmarshal(s.Args, &a)
	secs := func(v *float64, def, most float64) time.Duration {
		if v == nil || *v <= 0 {
			return time.Duration(def * float64(time.Second))
		}
		return time.Duration(min(*v, most) * float64(time.Second))
	}
	switch s.Tool {
	case "browser_navigate":
		return navigateTime
	case "browser_tabs":
		if a.Action == "open" {
			return navigateTime
		}
	case "browser_wait":
		d := secs(a.Timeout, defaultWaitTimeout.Seconds(), maxWaitTimeout.Seconds())
		if a.Time != nil {
			d = max(d, secs(a.Time, 0, maxWaitTimeout.Seconds()))
		}
		return d + stepTime
	case "browser_evaluate":
		return secs(a.Timeout, 10, 30) + stepTime
	}
	return stepTime
}

func batchTime(steps []batchStep) time.Duration {
	var sum time.Duration
	for _, s := range steps {
		sum += stepTimeOf(s)
	}
	return min(sum, maxBatchTime)
}

// usesRef says whether a step's arguments name a ref.
func usesRef(args json.RawMessage) bool {
	var a struct {
		Ref, From, To string
		Fields        []struct{ Ref string }
	}
	if json.Unmarshal(args, &a) != nil {
		return false
	}
	if a.Ref != "" || a.From != "" || a.To != "" {
		return true
	}
	for _, f := range a.Fields {
		if f.Ref != "" {
			return true
		}
	}
	return false
}

// keepsAnswer says whether a step's own answer is kept in the batch's.
func keepsAnswer(s batchStep) bool {
	if s.Tool == "browser_tabs" {
		var a struct{ Action string }
		_ = json.Unmarshal(s.Args, &a)
		return a.Action == "" || a.Action == "list"
	}
	return slices.Contains(batchReads, s.Tool)
}

func batch(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	session, steps, err := parseBatch(args)
	if err != nil {
		return nil, err
	}
	var failed bool
	var cause error
	res, err := k.on(ctx, session, false, "browser_batch", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		var note string
		note, failed, cause = k.runSteps(ctx, p, steps, out)
		return note, nil
	})
	if err != nil {
		return nil, err
	}
	res.IsError, res.cause = failed, cause
	return res, nil
}

// runSteps runs the steps in order and stops at the first that fails.
func (k *call) runSteps(ctx context.Context, p0 *page.Page, steps []batchStep, out *strings.Builder) (note string, failed bool, cause error) {
	b := &batchRun{sel: func() *page.Page {
		if ts := p0.Tabs(); ts != nil {
			return ts.Selected()
		}
		return p0
	}}
	step := *k
	step.batch = b
	budget := batchTime(steps)
	bctx, cancel := context.WithTimeoutCause(ctx, budget, errBatchTime)
	defer cancel()

	var ended error // the session closed or slept under the batch
	endedAt := 0    // the step that refs ended at, 0 while they hold
	ran := 0
	for i, s := range steps {
		n := i + 1
		b.keep = keepsAnswer(s)
		before := b.sel()
		epoch := before.RefEpoch()
		start := time.Now()
		var res *Result
		var err error
		switch {
		case endedAt != 0 && usesRef(s.Args):
			err = fmt.Errorf("a ref ends with the document or the tab it was taken in, and step %d changed one: the page is shown below with its refs; call again with them", endedAt)
		default:
			tool := k.r.tool(s.Tool)
			step.tool, step.args, step.targets = s.Tool, s.Args, nil
			res, err = tool.run(bctx, &step, s.Args)
		}
		if err != nil && ctx.Err() == nil && bctx.Err() != nil {
			// The batch's own deadline, not the step's.
			err = fmt.Errorf("the batch's time (%d s) ran out during this step: %w", int(budget.Seconds()), context.DeadlineExceeded)
		} else if err != nil && ctx.Err() != nil {
			ended = context.Cause(ctx)
			err = ended
		}
		k.stepEvent(s, n, len(steps), res, err, time.Since(start))
		if after := b.sel(); endedAt == 0 && (after != before || after.RefEpoch() != epoch) {
			endedAt = n
		}
		if err != nil {
			fmt.Fprintf(out, "%d %s · failed: %s\n", n, short(s.Tool), err)
			failed, cause = true, err
			break
		}
		ran++
		fmt.Fprintf(out, "%d %s", n, short(s.Tool))
		if res.note != "" {
			out.WriteString(" · " + res.note)
		}
		out.WriteString("\n")
		if res.Text != "" {
			out.WriteString(res.Text)
			if !strings.HasSuffix(res.Text, "\n") {
				out.WriteString("\n")
			}
		}
	}

	switch {
	case !failed:
		note = fmt.Sprintf("batch: %d of %d steps ran", ran, len(steps))
	default:
		note = fmt.Sprintf("batch stopped at step %d of %d", ran+1, len(steps))
		switch ran {
		case 0:
			note += ": no step ran"
		case 1:
			note += ": step 1 ran"
		default:
			note += fmt.Sprintf(": steps 1-%d ran", ran)
		}
	}
	if ended != nil {
		// Nothing can be read of a session that was closed.
		return note, failed, cause
	}

	tctx, stop := context.WithTimeout(ctx, tailTime)
	defer stop()
	p := b.sel()
	var err error
	if endedAt != 0 {
		for _, line := range p.TakeNotices() {
			out.WriteString(line + "\n")
		}
		var s page.Snapshot
		if s, err = p.Snapshot(tctx, page.SnapshotOptions{}); err == nil {
			writeSnapshot(out, s, page.SnapshotOptions{})
		}
	} else {
		var s page.Snapshot
		if s, err = p.Changes(tctx); err == nil {
			writeSnapshot(out, s, page.SnapshotOptions{})
		}
	}
	if err != nil {
		out.WriteString("the page could not be read afterwards\n")
	}
	return note, failed, cause
}

var errBatchTime = errors.New("the batch's time ran out")

// short is a tool's name without its prefix.
func short(tool string) string { return strings.TrimPrefix(tool, "browser_") }

// tool is the registered tool of a name.
func (r *Registry) tool(name string) *Tool {
	for i := range r.tools {
		if r.tools[i].Name == name {
			return &r.tools[i]
		}
	}
	return nil
}

func (k *call) stepEvent(s batchStep, n, of int, res *Result, err error, took time.Duration) {
	if res == nil || err != nil {
		res = &Result{IsError: true}
	}
	e := callEvent(k.c, k.by, s.Tool, s.Args, res, err, k.session, took.Milliseconds())
	e.Args = strings.TrimSpace(fmt.Sprintf("step=%d/%d %s", n, of, e.Args))
	_ = k.r.store.AddEvent(e)
}
