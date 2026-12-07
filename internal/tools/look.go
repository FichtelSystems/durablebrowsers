package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

var look = []Tool{
	{
		Name:  "browser_read",
		Title: "Read the main content",
		Description: "The page's main content as Markdown (headings, text, lists, links with addresses, tables, code), " +
			"without menus, banners or footers: to read an article or a document (browser_snapshot operates it). Paged.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"page": {"type": "integer", "description": "From 1; the answer says how many."},
			"maxChars": {"type": "integer", "description": "Characters a page. Default 8000."},
			` + sessionArg + `}}`),
		ReadOnly: true,
		run:      read,
	},
	{
		Name:  "browser_find",
		Title: "Find elements",
		Description: "Elements to click or type into, by text and/or role, without a whole snapshot: " +
			"a line each, role \"name\" [ref=eN], the snapshot's refs.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"text": {"type": "string", "description": "Part of the name or value, in any case."},
			"role": {"type": "string", "description": "link, button, textbox, checkbox, combobox…"},
			"limit": {"type": "integer", "description": "Default 10."},
			` + sessionArg + `}}`),
		ReadOnly: true,
		run:      find,
	},
}

func init() { base = append(base, look...) }

func read(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session        string
		Page, MaxChars int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_read", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		r, err := p.Read(ctx, page.ReadOptions{Page: a.Page, MaxChars: a.MaxChars})
		if err != nil {
			return "", err
		}
		if r.Text == "" {
			out.WriteString("the page has no text to read\n")
			return "", nil
		}
		out.WriteString(r.Text)
		fmt.Fprintf(out, "\n\npage %d of %d · from the %s", r.Page, r.Pages, r.Source)
		if r.Page < r.Pages {
			fmt.Fprintf(out, " · browser_read {\"page\": %d", r.Page+1)
			if a.MaxChars != 0 {
				fmt.Fprintf(out, ", \"maxChars\": %d", a.MaxChars)
			}
			out.WriteString("}")
		}
		out.WriteString("\n")
		return "", nil
	})
}

func find(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Text, Role string
		Limit               int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_find", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		f, err := p.Find(ctx, page.FindOptions{Text: a.Text, Role: a.Role, Limit: a.Limit})
		if err != nil {
			return "", err
		}
		if f.Total == 0 {
			out.WriteString("nothing found: browser_snapshot shows what the page has\n")
			return "", nil
		}
		out.WriteString(f.Text())
		return "", nil
	})
}
