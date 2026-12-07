package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const (
	defaultHandoffWait = 20 * time.Second
	maxHandoffWait     = 40 * time.Second
)

func init() {
	base = append(base, Tool{
		Name:        "browser_handoff",
		Title:       "Ask the owner",
		Description: "Ask the owner to act in the page (log in, a code, a captcha) and wait for Done. On \"still waiting\" call again to keep waiting.",
		Schema: json.RawMessage(`{"type": "object", "required": ["reason"], "properties": {
			"reason": {"type": "string", "description": "What the owner is to do."},
			"timeout": {"type": "number", "description": "Seconds to wait. Default 20, most 40."},
			` + sessionArg + `}}`),
		Full: true,
		run:  handoffTool,
	})
}

func handoffTool(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	start := time.Now()
	var a struct {
		Reason, Session string
		Timeout         *float64
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Reason) == "" {
		return nil, errors.New("reason: say what the owner is to do")
	}
	timeout := defaultHandoffWait
	if a.Timeout != nil {
		if *a.Timeout <= 0 {
			return nil, fmt.Errorf("timeout is in seconds, up to %d", int(maxHandoffWait.Seconds()))
		}
		timeout = min(time.Duration(*a.Timeout*float64(time.Second)), maxHandoffWait)
	}
	h := k.r.host
	o, err := h.Use(ctx, host.UseRequest{WorkspaceID: k.c.WorkspaceID, By: k.by, Session: a.Session})
	if err != nil {
		return nil, err
	}
	id := o.Session.ID
	k.session = id
	if err := h.Call(ctx, k.scope(), id, "browser_handoff", k.by, func(context.Context, *page.Page, host.Seen) error { return nil }); err != nil {
		return nil, fmt.Errorf("%s · %w", id, err)
	}
	hd, err := h.RaiseHandoff(k.scope(), id, a.Reason, k.by)
	if err != nil {
		return nil, fmt.Errorf("%s · %w", id, err)
	}
	switch h.AwaitHandoff(ctx, k.scope(), id, hd.ID, timeout-time.Since(start)) {
	case host.HandoffDone:
		return k.on(ctx, id, false, "browser_handoff", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
			return acted(ctx, p, out, "the owner is done", false)
		})
	case host.HandoffCancelled:
		return &Result{Text: id + " · the owner cancelled the hand-off: do not rely on it; the page is as they left it (browser_snapshot)"}, nil
	case host.HandoffClosed:
		return &Result{Text: id + " · the session ended, and the hand-off with it"}, nil
	}
	return &Result{Text: id + " · still waiting: the owner has not said Done; call browser_handoff again to keep waiting"}, nil
}
