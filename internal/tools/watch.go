package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// What they answer is the page's data and goes to the caller only: the activity log keeps the arguments'
// names (an expression is `expression=••••`) and never an answer, and the errors here do not quote
// what the browser said.

func init() {
	base = append(base, Tool{
		Name:  "browser_evaluate",
		Title: "Run JavaScript in the page",
		Description: "Run JavaScript in the page's own world and answer its value as JSON. An expression (a promise is awaited) or a function, which is called with the element of ref. " +
			"A throw is answered, not raised. Long results are cut at maxChars; offset reads on without running it again.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"expression": {"type": "string", "description": "Without it, offset reads the last result."},
			"ref": {"type": "string", "description": "A ref from a snapshot; expression is then a function: el => el.value."},
			"timeout": {"type": "number", "minimum": 0.1, "maximum": 30, "description": "Seconds. Default 10; the script is stopped."},
			"maxChars": {"type": "integer", "description": "Default 4000."},
			"offset": {"type": "integer"},
			` + sessionArg + `}}`),
		Full: true,
		run:  evaluate,
	}, Tool{
		Name:  "browser_console",
		Title: "Read the console",
		Description: "The page's console messages and uncaught errors since your last call. The first call starts recording: call it before what you want to see. " +
			"Keeps the last 200; a frame of another site is not seen.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"level": {"enum": ["debug", "log", "info", "warn", "error"], "description": "This level and worse."},
			"text": {"type": "string", "description": "Only messages with this text."},
			"since": {"type": "integer", "description": "Entries after this number, as an answer says; leaves your place."},
			"limit": {"type": "integer", "description": "Default 50, at most 200."},
			` + sessionArg + `}}`),
		Full: true,
		run:  console,
	}, Tool{
		Name:  "browser_network",
		Title: "Read the requests",
		Description: "The page's requests since your last call: method, status, type, size, time; failed and blocked ones say why. No bodies. " +
			"The first call starts recording: call it before what you want to see. Keeps the last 300.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"address": {"type": "string", "description": "Only requests whose address has this text."},
			"status": {"type": "string", "description": "404, 4xx, failed, blocked or pending."},
			"type": {"type": "string", "description": "document, script, xhr, fetch, image ..."},
			"method": {"type": "string"},
			"since": {"type": "integer", "description": "Entries after this number, as an answer says; leaves your place."},
			"limit": {"type": "integer", "description": "Default 50, at most 200."},
			` + sessionArg + `}}`),
		Full: true,
		run:  network,
	})
}

func evaluate(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Expression, Ref, Session string
		Timeout                  float64
		MaxChars, Offset         int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Expression) == "" && a.Offset == 0 {
		return nil, fmt.Errorf("give an expression, or an offset to read on in the last result")
	}
	if a.Timeout < 0 {
		return nil, fmt.Errorf("timeout is in seconds, 0.1 to %d", int(page.MaxEvalWait.Seconds()))
	}
	return k.on(ctx, a.Session, false, "browser_evaluate", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		var part page.EvalPage
		note := ""
		if strings.TrimSpace(a.Expression) == "" {
			var err error
			if part, err = p.EvalPart(a.Offset, a.MaxChars); err != nil {
				return "", err
			}
		} else {
			res, err := p.Evaluate(ctx, a.Expression, a.Ref, time.Duration(a.Timeout*float64(time.Second)))
			if err != nil {
				return "", err
			}
			if res.TimedOut {
				out.WriteString(res.Text + "\n")
				return "timed out", nil
			}
			if part, err = p.EvalPart(a.Offset, a.MaxChars); err != nil {
				return "", err
			}
		}
		out.WriteString(part.Text + "\n")
		if part.Threw {
			note = "threw"
		}
		if part.Next > 0 {
			fmt.Fprintf(out, "… %d of %d characters shown: browser_evaluate {\"offset\": %d", part.Next-part.Offset, part.Total, part.Next)
			if a.MaxChars > 0 {
				fmt.Fprintf(out, ", \"maxChars\": %d", a.MaxChars)
			}
			out.WriteString("}\n")
		} else if part.Cut {
			out.WriteString("… the result was longer than the 262144 characters the daemon keeps\n")
		}
		return note, nil
	})
}

// oneLine puts a message on a line.
func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ↵ ", "\n", " ↵ ", "\r", " ↵ ").Replace(s)
}

// footer says what a read left out and how to go on.
func footer(out *strings.Builder, tool string, more, next, missed, kept int, extra string) {
	if missed > 0 {
		fmt.Fprintf(out, "… %d earlier entries were dropped: the buffer keeps the last %d\n", missed, kept)
	}
	if more > 0 {
		fmt.Fprintf(out, "… %d more: %s {\"since\": %d%s}\n", more, tool, next, extra)
	}
}

func console(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Level, Text string
		Since                *int
		Limit                int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_console", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		r, err := p.Console(ctx, page.ConsoleQuery{Level: a.Level, Text: a.Text, Since: a.Since, Limit: a.Limit})
		if err != nil {
			return "", err
		}
		for _, e := range r.Entries {
			fmt.Fprintf(out, "#%d %s %s ago · %s", e.Seq, e.Level, ago(time.Since(e.At)), oneLine(e.Text))
			if e.Source != "" {
				fmt.Fprintf(out, " · %s:%d", e.Source, e.Line)
			}
			out.WriteByte('\n')
		}
		var extra strings.Builder
		for _, f := range []struct{ name, v string }{{"level", a.Level}, {"text", a.Text}} {
			if f.v != "" {
				b, _ := json.Marshal(f.v)
				fmt.Fprintf(&extra, ", %q: %s", f.name, b)
			}
		}
		footer(out, "browser_console", r.More, r.Next, r.Missed, 200, extra.String())
		switch {
		case r.Started:
			return "recording the console from now on: what the page said before is not kept", nil
		case len(r.Entries) == 0:
			return "no messages", nil
		}
		return plural(len(r.Entries), "message"), nil
	})
}

// size says bytes the way a person reads them.
func size(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 10<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1<<20:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

func network(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Address, Status, Type, Method string
		Since                                  *int
		Limit                                  int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_network", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		r, err := p.Network(ctx, page.NetworkQuery{URL: a.Address, Status: a.Status, Type: a.Type, Method: a.Method, Since: a.Since, Limit: a.Limit})
		if err != nil {
			return "", err
		}
		for _, q := range r.Requests {
			fmt.Fprintf(out, "#%d %s ", q.Seq, q.Method)
			switch {
			case q.Failed != "":
				fmt.Fprintf(out, "failed (%s)", q.Failed)
			case q.Status != 0:
				fmt.Fprintf(out, "%d", q.Status)
			case !q.Done:
				out.WriteString("pending")
			default:
				out.WriteString("no status")
			}
			if q.Type != "" {
				out.WriteString(" " + q.Type)
			}
			if q.Done && q.Failed == "" {
				fmt.Fprintf(out, " %s", size(q.Size))
			}
			if q.Done {
				fmt.Fprintf(out, " %d ms", q.Millis)
			}
			fmt.Fprintf(out, " %s\n", q.URL)
		}
		var extra strings.Builder
		for _, f := range []struct{ name, v string }{{"address", a.Address}, {"status", a.Status}, {"type", a.Type}, {"method", a.Method}} {
			if f.v != "" {
				b, _ := json.Marshal(f.v)
				fmt.Fprintf(&extra, ", %q: %s", f.name, b)
			}
		}
		footer(out, "browser_network", r.More, r.Next, r.Missed, 300, extra.String())
		switch {
		case r.Started:
			return "recording requests from now on: earlier ones are not known", nil
		case len(r.Requests) == 0:
			return "no requests", nil
		}
		return plural(len(r.Requests), "request"), nil
	})
}
