package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// What reaches a tool is built here from the workflow's data and the run's parameters as JSON values: a
// parameter is a string a tool takes as it takes any argument, never code and never a ref.

var (
	// maxRunTime bounds a run: the sum of what its steps may take, at most this.
	maxRunTime  = 60 * time.Second
	elementWait = 3 * time.Second
	// runPoll is how often the page is read while waiting.
	runPoll = 100 * time.Millisecond
)

const runSnapshot = 3000

const minRead = 500 * time.Millisecond

const snapTime = 3 * time.Second

type WorkflowRun struct {
	Session string
	// Name and Version are for the answer and the log.
	Name     string
	Version  int
	Params   []WorkflowParam
	Steps    []WorkflowStep
	Values   map[string]string
	Limit    time.Duration
	Deadline time.Time
}

type RunStop struct {
	// Step is the step's number from 1.
	Step   int    `json:"step"`
	Tool   string `json:"tool"`
	Looked string `json:"looked" doc:"what the step looked for: its element's locator, or what it expected of the page"`
	// Why is what it found instead.
	Why string `json:"why"`
}

type RunOutcome struct {
	// OK is whether every step ran and held.
	OK   bool
	Text string
	// Session is the session it ran on, "" when none could be used.
	Session string
	// Steps is how many the workflow has and Ran how many were done.
	Steps, Ran int
	// Stopped is where it stopped, nil when it did not.
	Stopped *RunStop
	// Took is how long it took and Limit what it was allowed.
	Took, Limit time.Duration
}

type RunValueError struct{ Field, Want string }

func (e *RunValueError) Error() string { return e.Field + ": " + e.Want }

// Every refusal names the parameter.
func runValues(params []WorkflowParam, given map[string]string) (map[string]string, error) {
	known := map[string]WorkflowParam{}
	var names []string
	for _, p := range params {
		known[p.Name] = p
		names = append(names, p.Name)
	}
	slices.Sort(names)
	for name := range given {
		if _, ok := known[name]; !ok {
			want := "this workflow has no parameters"
			if len(names) > 0 {
				want = "not one of its parameters: " + strings.Join(names, ", ")
			}
			return nil, &RunValueError{"params." + cut(name, 40), want}
		}
	}
	out := map[string]string{}
	for _, p := range params {
		v, ok := given[p.Name]
		if !ok || v == "" {
			v = p.Default
		}
		switch {
		case v == "":
			return nil, &RunValueError{"params." + p.Name, "this run needs a value" + aboutOf(p)}
		case utf8.RuneCountInString(v) > maxStepValue || strings.ContainsRune(v, 0):
			return nil, &RunValueError{"params." + p.Name, fmt.Sprintf("at most %d characters, no NUL", maxStepValue)}
		case p.Kind == store.ParamSecret && !secrets.ValidName(v):
			return nil, &RunValueError{"params." + p.Name, "a secret's name, never its value: 1 to 60 letters, digits, '.', '_' or '-'"}
		}
		out[p.Name] = v
	}
	return out, nil
}

func aboutOf(p WorkflowParam) string {
	if p.About == "" {
		return ""
	}
	return " (" + p.About + ")"
}

// Values are JSON strings, never spliced into text.
func flowArgs(st WorkflowStep, ref string, vals map[string]string) (json.RawMessage, error) {
	value := st.Value
	if st.Param != "" {
		value = vals[st.Param]
	}
	o := st.Options
	if o == nil {
		o = &WorkflowOptions{}
	}
	a := map[string]any{}
	if ref != "" {
		a["ref"] = ref
	}
	switch st.Tool {
	case "browser_navigate":
		a["url"] = value
	case "browser_click":
		if o.Double {
			a["double"] = true
		}
	case "browser_type":
		a["text"] = value
		if o.Clear {
			a["clear"] = true
		}
		if o.Submit {
			a["submit"] = true
		}
	case "browser_fill":
		delete(a, "ref")
		a["fields"] = []map[string]string{{"ref": ref, "value": value}}
	case "browser_select":
		a["values"] = []string{value}
	case "browser_press":
		a["key"] = value
	case "browser_hover":
	case "browser_fill_secret":
		a["secret"] = st.Secret
		if st.Param != "" {
			a["secret"] = vals[st.Param]
		}
		if o.Code {
			a["code"] = true
		}
	case "browser_dialog":
		a["accept"] = o.Accept
		if value != "" {
			a["text"] = value
		}
	default:
		return nil, fmt.Errorf("%s is no tool of a workflow", st.Tool)
	}
	return json.Marshal(a)
}

func runBudget(steps []WorkflowStep) time.Duration {
	var sum time.Duration
	for _, st := range steps {
		sum += stepTime
		if st.Tool == "browser_navigate" {
			sum += navigateTime - stepTime
		}
		if st.Locator != nil {
			sum += elementWait
		}
		if e := st.Expect; e != nil && (e.URL != "" || e.Shows != nil || e.Gone != nil) {
			sum += elementWait
		}
	}
	return min(sum, maxRunTime)
}

func (r *Registry) RunWorkflow(ctx context.Context, c Caller, run WorkflowRun) (*RunOutcome, error) {
	logged, _ := json.Marshal(map[string]string{"session": run.Session, "name": run.Name})
	k := &call{r: r, c: c, tool: "browser_workflow", args: logged, started: time.Now()}
	by, err := r.Actor(c)
	if err != nil {
		return nil, err
	}
	k.by = by
	res, out, err := k.runWorkflow(ctx, run)
	if err != nil {
		return nil, err
	}
	_ = r.store.AddEvent(callEvent(c, k.by, "browser_workflow", logged, res, res.cause, k.session, out.Took.Milliseconds()))
	r.Changed()
	return out, nil
}

func (k *call) runWorkflow(ctx context.Context, run WorkflowRun) (*Result, *RunOutcome, error) {
	c := k.c
	if c.KeyID != "" && c.View {
		return nil, nil, ErrViewRole
	}
	if err := CheckWorkflow(run.Params, run.Steps); err != nil {
		return nil, nil, err
	}
	if c.KeyID != "" {
		for i, st := range run.Steps {
			if !(Tool{Name: st.Tool, Full: fullTool(st.Tool)}).In(c.Tools) {
				return nil, nil, fmt.Errorf("step %d: %s is %w; the owner can add it to the key (durablebrowsers key tools)", i+1, st.Tool, ErrNotInSet)
			}
		}
	}
	vals, err := runValues(run.Params, run.Values)
	if err != nil {
		return nil, nil, err
	}
	start := time.Now()
	out := &RunOutcome{Steps: len(run.Steps), Limit: runBudget(run.Steps)}
	if run.Limit > 0 {
		out.Limit = min(out.Limit, run.Limit)
	}
	var cause error // why a run that stopped did, for the log's reason
	// A caller without a session (the tool's run, never the route's, which names one) gets a browser, as
	// browser_navigate does: a workflow starts by going to its site.
	res, err := k.on(withWait(ctx, k.args), run.Session, run.Session == "", "browser_workflow", func(ctx context.Context, p *page.Page, body *strings.Builder) (string, error) {
		var note string
		if left := time.Until(run.Deadline); !run.Deadline.IsZero() && left < out.Limit {
			out.Limit = max(left, leastRun)
		}
		note, cause = k.runFlow(ctx, p, run, vals, body, out)
		return note, nil
	})
	switch {
	case err != nil:
		res = &Result{Text: err.Error(), IsError: true, cause: err}
	case !out.OK:
		res.IsError, res.cause = true, cause
	}
	out.Text, out.Session, out.Took = res.Text, k.session, time.Since(start)
	return res, out, nil
}

var errRunStopped = errors.New("the workflow stopped at a step")

func (k *call) runFlow(ctx context.Context, p0 *page.Page, run WorkflowRun, vals map[string]string, body *strings.Builder, out *RunOutcome) (note string, cause error) {
	b := &batchRun{sel: func() *page.Page {
		if ts := p0.Tabs(); ts != nil {
			return ts.Selected()
		}
		return p0
	}}
	step := *k
	step.batch = b
	rctx, cancel := context.WithTimeoutCause(ctx, out.Limit, errRunTime)
	defer cancel()
	start := time.Now()
	name := run.Name
	if name == "" {
		name = "the workflow"
	}

	var stop *RunStop
	var why []string // lines under the stop: the candidates
	for i, st := range run.Steps {
		stop, why = k.runStep(rctx, &step, b, st, i+1, len(run.Steps), vals)
		switch {
		case stop != nil && ctx.Err() != nil:
			// The session closed or slept under the run.
			cause = context.Cause(ctx)
			stop.Why, why = cause.Error(), nil
		case stop != nil && rctx.Err() != nil:
			cause = fmt.Errorf("the run's time ran out: %w", context.DeadlineExceeded)
			stop.Why, why = fmt.Sprintf("the run's time (%d s) ran out", int(out.Limit.Seconds())), nil
		case stop != nil:
			cause = errRunStopped
		}
		if stop != nil {
			break
		}
		out.Ran++
	}
	took := time.Since(start)
	if stop == nil {
		out.OK = true
		return fmt.Sprintf("ran %s: %s in %s (limit %s)", name, plural(len(run.Steps), "step"), seconds(took), seconds(out.Limit)), nil
	}
	sc := b.sel().Scrub
	stop.Looked, stop.Why = sc(stop.Looked), sc(stop.Why)
	out.Stopped = stop
	fmt.Fprintf(body, "stopped at step %d of %d (%s)\n", stop.Step, len(run.Steps), short(stop.Tool))
	fmt.Fprintf(body, "looked for: %s\n", stop.Looked)
	fmt.Fprintf(body, "found: %s\n", stop.Why)
	for _, line := range why {
		body.WriteString(line + "\n")
	}
	if ctx.Err() == nil {
		tctx, done := context.WithTimeout(ctx, snapTime)
		defer done()
		s, err := b.sel().Snapshot(tctx, page.SnapshotOptions{Mode: page.ModeInteractive, MaxChars: runSnapshot})
		if err != nil {
			body.WriteString("the page could not be read afterwards\n")
		} else {
			body.WriteString("the page:\n")
			writeSnapshot(body, s, page.SnapshotOptions{Mode: page.ModeInteractive, MaxChars: runSnapshot})
		}
	}
	return fmt.Sprintf("%s stopped at step %d of %d after %s: %s ran", name, stop.Step, len(run.Steps), seconds(took), plural(out.Ran, "step")), cause
}

var errRunTime = errors.New("the run's time ran out")

func (k *call) runStep(ctx context.Context, step *call, b *batchRun, st WorkflowStep, n, of int, vals map[string]string) (*RunStop, []string) {
	stopped := func(looked, why string, cands []string) (*RunStop, []string) {
		return &RunStop{Step: n, Tool: st.Tool, Looked: looked, Why: why}, cands
	}
	ref, looked := "", ""
	if st.Locator != nil {
		looked = st.Locator.String()
		var found page.Located
		var err error
		ok := waitUntil(ctx, func(ctx context.Context) bool {
			found, err = b.sel().Locate(ctx, *st.Locator)
			return err == nil && found.Ref != ""
		})
		switch {
		case err != nil:
			return stopped(looked, "the page could not be read: "+err.Error(), nil)
		case !ok:
			var cands []string
			for _, c := range found.Candidates {
				cands = append(cands, "- "+c)
			}
			if found.Total > len(found.Candidates) {
				cands = append(cands, fmt.Sprintf("… %d more", found.Total-len(found.Candidates)))
			}
			return stopped(looked, found.Why, cands)
		}
		ref = found.Ref
	}
	args, err := flowArgs(st, ref, vals)
	if err != nil {
		return stopped(short(st.Tool), err.Error(), nil)
	}
	if looked == "" {
		looked = short(st.Tool)
	}
	tool := k.r.tool(st.Tool)
	step.tool, step.args, step.targets = st.Tool, args, nil
	b.keep = false
	began := time.Now()
	res, err := tool.run(ctx, step, args)
	k.stepEvent(batchStep{Tool: st.Tool, Args: args}, n, of, res, err, time.Since(began))
	if err != nil {
		return stopped(looked, "the step failed: "+err.Error(), nil)
	}
	if e := st.Expect; e != nil {
		if s, why := k.expected(ctx, b, e); s != "" {
			return stopped(s, why, nil)
		}
	}
	return nil, nil
}

func (k *call) expected(ctx context.Context, b *batchRun, e *WorkflowExpect) (looked, why string) {
	if e.URL != "" {
		at := ""
		if !waitUntil(ctx, func(ctx context.Context) bool {
			u, _, err := b.sel().Info(ctx)
			at = u
			return err == nil && urlHolds(e.URL, u)
		}) {
			return "the address to start with " + e.URL, "the page is at " + cut(at, 200)
		}
	}
	for _, c := range []struct {
		l    *page.Locator
		verb string
		want bool
	}{{e.Shows, "to show", true}, {e.Gone, "to be gone:", false}} {
		if c.l == nil {
			continue
		}
		if !waitUntil(ctx, func(ctx context.Context) bool {
			on, err := b.sel().Present(ctx, *c.l)
			return err == nil && on == c.want
		}) {
			if c.want {
				return "the page " + c.verb + " " + c.l.String(), "it is not on the page"
			}
			return "the page " + c.verb + " " + c.l.String(), "it is still on the page"
		}
	}
	return "", ""
}

func waitUntil(ctx context.Context, ok func(ctx context.Context) bool) bool {
	deadline := time.Now().Add(elementWait)
	for {
		pctx, cancel := context.WithTimeout(ctx, min(max(time.Until(deadline), minRead), readTime))
		done := ok(pctx)
		cancel()
		if done {
			return true
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(min(runPoll, time.Until(deadline))):
		}
	}
}

func urlHolds(want, got string) bool {
	w, err := url.Parse(want)
	if err != nil {
		return false
	}
	g, err := url.Parse(got)
	if err != nil {
		return false
	}
	rest := func(u *url.URL) string {
		if u.RawQuery != "" {
			return u.EscapedPath() + "?" + u.RawQuery
		}
		return u.EscapedPath()
	}
	return w.Scheme == g.Scheme && strings.EqualFold(w.Host, g.Host) && strings.HasPrefix(rest(g), rest(w))
}
