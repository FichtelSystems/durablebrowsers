package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const (
	defaultWaitTimeout = 10 * time.Second
	maxWaitTimeout     = 12 * time.Second
)

func init() {
	base = append(base, Tool{
		Name:        "browser_wait",
		Title:       "Wait",
		Description: "Wait for one condition, then say what changed.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"text": {"type": "string", "description": "Appears."},
			"gone": {"type": "string", "description": "Is gone."},
			"address": {"type": "string", "description": "Address has this; * is any run."},
			"quiet": {"type": "integer", "description": "Network idle, ms."},
			"time": {"type": "number", "description": "Seconds."},
			"timeout": {"type": "number", "description": "Default 10, most 12."},
			` + sessionArg + `}}`),
		run: waitFor,
	})
}

func waitFor(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Text, Gone, Address, Session string
		Quiet                        *int
		Time, Timeout                *float64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	w := page.WaitFor{Text: a.Text, Gone: a.Gone, URL: a.Address}
	if a.Quiet != nil {
		w.Quiet = 1 // set: its value is read below
	}
	if a.Time != nil {
		w.After = 1
	}
	if err := w.Check(); err != nil {
		return nil, err
	}
	w.Quiet, w.After = 0, 0
	what := ""
	switch {
	case a.Text != "":
		what = "text appeared"
	case a.Gone != "":
		what = "text is gone"
	case a.Address != "":
		what = "address matches"
	case a.Quiet != nil:
		w.Quiet = min(max(time.Duration(*a.Quiet)*time.Millisecond, page.MinQuiet), page.MaxQuiet)
		if *a.Quiet == 0 {
			w.Quiet = page.DefaultQuiet
		}
		what = fmt.Sprintf("network quiet for %d ms", w.Quiet.Milliseconds())
	case a.Time != nil:
		if *a.Time <= 0 || *a.Time > maxWaitTimeout.Seconds() {
			return nil, fmt.Errorf("time is in seconds, up to %d", int(maxWaitTimeout.Seconds()))
		}
		w.After = time.Duration(*a.Time * float64(time.Second))
		what = "time passed"
	}
	timeout := defaultWaitTimeout
	if a.Timeout != nil {
		if *a.Timeout <= 0 {
			return nil, fmt.Errorf("timeout is in seconds, up to %d", int(maxWaitTimeout.Seconds()))
		}
		timeout = min(time.Duration(*a.Timeout*float64(time.Second)), maxWaitTimeout)
	}
	if w.After > timeout {
		timeout = w.After
	}
	return k.on(ctx, a.Session, false, "browser_wait", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		r, err := p.Wait(ctx, w, timeout)
		if err != nil {
			return "", err
		}
		note := fmt.Sprintf("waited %s · %s", seconds(r.Waited), what)
		if !r.Met {
			note = fmt.Sprintf("timed out after %s: the condition did not hold", seconds(r.Waited))
			if r.Pending > 0 {
				note = fmt.Sprintf("timed out after %s: %d requests still in flight", seconds(r.Waited), r.Pending)
			}
		}
		return acted(ctx, p, out, note, false)
	})
}

// seconds says a span to a tenth of a second.
func seconds(d time.Duration) string {
	return fmt.Sprintf("%.1f s", d.Seconds())
}
