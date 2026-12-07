package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// tabs is browser_tabs, in the order of the plan's table behind browser_screenshot: the core set's, so its
// text is the shortest that says the tool (TestCoreListOnTheWire counts it).
var tabs = []Tool{
	{
		Name:        "browser_tabs",
		Title:       "Tabs",
		Description: "List, open, select or close the session's tabs, pop-ups included. Other tools act on the selected tab. Open, select and close answer with its snapshot.",
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"action":{"enum":["list","open","select","close"],"description":"Default list."},` +
			`"tab":{"type":"string","description":"Id like t2, for select and close."},` +
			`"url":{"type":"string","description":"For open."},` +
			sessionArg + `}}`),
		run: tabsTool,
	},
}

func init() { base = append(base, tabs...) }

func tabsTool(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Action, Tab, URL, Session string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	switch a.Action {
	case "", "list", "open", "select", "close":
	default:
		return nil, fmt.Errorf("action %q is not list, open, select or close", cut(a.Action, 20))
	}
	if a.Action == "" {
		a.Action = "list"
	}
	if (a.Action == "select" || a.Action == "close") && a.Tab == "" {
		return nil, fmt.Errorf("%s needs a tab: an id from the list, like t2", a.Action)
	}
	address := ""
	if a.Action == "open" && a.URL != "" {
		var err error
		if address, err = k.r.address(k.c.WorkspaceID, a.URL); err != nil {
			return nil, err
		}
		k.goesTo(address)
	}
	create := a.Action == "open"
	return k.on(ctx, a.Session, create, withTab("browser_tabs "+a.Action, a.Tab), func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		ts := p.Tabs()
		if ts == nil {
			return "", errors.New("this session has no tabs to manage")
		}
		var note string
		switch a.Action {
		case "list":
			listTabs(ctx, ts, out)
			return "", nil
		case "open":
			id, n, err := ts.Open(ctx, address)
			if err != nil {
				return "", err
			}
			note = "opened " + id
			if n != "" {
				note += " · " + n
			}
		case "select":
			if err := ts.Select(ctx, a.Tab); err != nil {
				return "", err
			}
			note = "selected " + a.Tab
		case "close":
			now, err := ts.Close(ctx, a.Tab)
			if err != nil {
				return "", err
			}
			note = "closed " + a.Tab
			if now != "" {
				note += ", back on " + now
			}
		}
		cur := ts.Selected()
		for _, n := range cur.TakeNotices() {
			out.WriteString(n + "\n")
		}
		s, err := cur.Snapshot(ctx, page.SnapshotOptions{})
		if err != nil {
			return "", err
		}
		writeSnapshot(out, s, page.SnapshotOptions{})
		return note, nil
	})
}

func listTabs(ctx context.Context, ts *page.Tabs, out *strings.Builder) {
	if sel := ts.Selected(); sel != nil {
		for _, n := range sel.TakeNotices() {
			out.WriteString(n + "\n")
		}
	}
	for _, t := range ts.List(ctx) {
		mark := "  "
		if t.Selected {
			mark = "> "
		}
		out.WriteString(mark + t.ID)
		if t.Title != "" {
			fmt.Fprintf(out, " %q", cut(t.Title, 80))
		}
		if t.URL != "" {
			out.WriteString(" " + cut(t.URL, 120))
		}
		out.WriteString("\n")
	}
}

func withTab(action, tab string) string {
	if shown["tab"].MatchString(tab) {
		return action + " " + tab
	}
	return action
}
