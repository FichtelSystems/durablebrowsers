package page

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestEvaluateValues(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Script["1 + 1"] = cdptest.Script{Value: 2}
	b.Script["document.title"] = cdptest.Script{Value: "Shop"}
	b.Script["void 0"] = cdptest.Script{Undefined: true}
	b.Script["({a: [1, 2]})"] = cdptest.Script{JSON: `{"a":[1,2]}`}
	b.Script["boom()"] = cdptest.Script{Throw: "ReferenceError: boom is not defined\n    at <anonymous>:1:1\n    at b\n    at c\n    at d"}
	for expr, want := range map[string]string{
		"1 + 1": "2", "document.title": `"Shop"`, "void 0": "undefined", "({a: [1, 2]})": `{"a":[1,2]}`,
	} {
		r, err := p.Evaluate(ctx, expr, "", 0)
		if err != nil || r.Text != want || r.Threw {
			t.Errorf("%s: %+v, %v (want %s)", expr, r, err, want)
		}
	}
	r, err := p.Evaluate(ctx, "boom()", "", 0)
	if err != nil || !r.Threw || !strings.HasPrefix(r.Text, "threw: ReferenceError: boom is not defined\n") || strings.Contains(r.Text, " at d") {
		t.Errorf("a throw: %+v, %v", r, err)
	}
	if _, err := p.Evaluate(ctx, "  ", "", 0); err == nil {
		t.Error("an empty expression")
	}
	// The browser's words about a script that could not run stay out.
	b.Fail["Runtime.evaluate"] = "Uncaught hunter2"
	if _, err := p.Evaluate(ctx, "1 + 1", "", 0); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("an error that quotes: %v", err)
	}
}

func TestEvaluateOnARef(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	fn := "el => el.textContent"
	b.Script[fn] = cdptest.Script{JSON: `"Go"`}
	r, err := p.Evaluate(ctx, fn, "e2", 0)
	if err != nil || r.Text != `"Go"` {
		t.Fatalf("%+v, %v", r, err)
	}
	if len(b.EvalArgs) != 1 || b.EvalArgs[0] != "O"+strconv.Itoa(cdptest.NodeButton) {
		t.Errorf("the element it was given: %q", b.EvalArgs)
	}
	// A value that is no function cannot take the element.
	b.Script["1"] = cdptest.Script{Value: 1}
	if r, _ := p.Evaluate(ctx, "1", "e2", 0); !r.Threw {
		t.Errorf("a ref with a value: %+v", r)
	}
	if _, err := p.Evaluate(ctx, fn, "e99", 0); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Errorf("a ref that is not there: %v", err)
	}
	if _, err := p.Evaluate(ctx, fn, "nope", 0); err == nil {
		t.Error("not a ref")
	}
}

// A script that never ends is stopped inside the call's one deadline, and the caller's own cancellation is not taken for a timeout.
func TestEvaluateTimesOut(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Script["while(1);"] = cdptest.Script{Hang: true}
	start := time.Now()
	r, err := p.Evaluate(ctx, "while(1);", "", 200*time.Millisecond)
	if err != nil || !r.TimedOut || !strings.Contains(r.Text, "timed out") {
		t.Fatalf("%+v, %v", r, err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
	if b.Terminated != 1 {
		t.Errorf("terminateExecution sent %d times", b.Terminated)
	}
	// The result of a script that timed out is not what a later page reads.
	if _, err := p.EvalPart(0, 0); err == nil {
		t.Error("a timed out script left a result")
	}

	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	_, err = p.Evaluate(cctx, "while(1);", "", 5*time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled call: %v", err)
	}
}

// A long result is cut where it is made, kept for paging, and read in parts without running the script again.
func TestEvaluatePaging(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	long := `"` + strings.Repeat("é", 9000) + `"`
	b.Script["big()"] = cdptest.Script{JSON: long, Length: maxEvalChars + 5}
	r, err := p.Evaluate(ctx, "big()", "", 0)
	if err != nil || len([]rune(r.Text)) != 9002 {
		t.Fatalf("%d characters, %v", len([]rune(r.Text)), err)
	}
	first, err := pageText(r.Text, 0, 0, false, true)
	if err != nil || len([]rune(first.Text)) != DefaultEvalChars || first.Next != DefaultEvalChars || first.Total != 9002 || !first.Cut {
		t.Fatalf("%d %d %d %v", len([]rune(first.Text)), first.Next, first.Total, err)
	}
	more, err := p.EvalPart(first.Next, 0)
	if err != nil || more.Next != 2*DefaultEvalChars || more.Offset != DefaultEvalChars {
		t.Fatalf("%+v %v", more, err)
	}
	last, _ := p.EvalPart(8000, 5000)
	if len([]rune(last.Text)) != 1002 || last.Next != 0 {
		t.Errorf("the last part: %d, next %d", len([]rune(last.Text)), last.Next)
	}
	if len(b.Evaluated) != 1 {
		t.Errorf("the script ran %d times", len(b.Evaluated))
	}
	if _, err := p.EvalPart(99999, 0); err == nil {
		t.Error("an offset past the end")
	}
	// No part reaches 20000 characters whatever is asked.
	if x, _ := p.EvalPart(0, 1<<20); len([]rune(x.Text)) != 9002 {
		t.Errorf("%d", len([]rune(x.Text)))
	}
}
