package page

import (
	"context"
	"fmt"
	"strings"
)

// FindOptions says which elements to look for.
type FindOptions struct {
	// Text is a part of the name or the value, in any case.
	Text string
	// Role is the role as a snapshot writes it: link, button, textbox.
	Role string
	// Limit is how many to answer with, 10 when zero.
	Limit int
}

// Found is the elements that fit, in the order of the page.
type Found struct {
	// Lines is one line per element, as a snapshot writes it, with the ref.
	Lines []string
	// Total is how many fit: more than Lines when a limit cut them.
	Total int
}

// Text is the answer as a caller reads it: a line for each element, and how many more there are when a limit cut them.
func (f Found) Text() string {
	var b strings.Builder
	for _, l := range f.Lines {
		b.WriteString(l + "\n")
	}
	if f.Total > len(f.Lines) {
		fmt.Fprintf(&b, "… %d more: narrow it\n", f.Total-len(f.Lines))
	}
	return b.String()
}

const defaultFindLimit = 10

// maxContext bounds the context a line says of where its element is.
const maxContext = 40

// Find looks for the elements of the page that can be operated and fit the text and the role.
func (p *Page) Find(ctx context.Context, o FindOptions) (Found, error) {
	if o.Text == "" && o.Role == "" {
		return Found{}, fmt.Errorf("give text or role to look for")
	}
	if o.Limit < 0 {
		return Found{}, fmt.Errorf("limit %d: it counts from 1", o.Limit)
	}
	limit := o.Limit
	if limit == 0 {
		limit = defaultFindLimit
	}
	t, err := p.fetch(ctx)
	if err != nil {
		return Found{}, err
	}
	p.mu.Lock()
	items := p.items(t)
	p.mu.Unlock()

	type hit struct {
		it  *item
		ctx string
	}
	var hits []hit
	names := map[string]int{} // role and name of every element with a ref
	var heading string
	text := strings.ToLower(o.Text)
	role := strings.ToLower(strings.TrimSpace(o.Role))
	var walk func(items []*item, label string)
	walk = func(items []*item, label string) {
		for _, it := range items {
			if it.text {
				continue
			}
			if it.role == "heading" && it.name != "" {
				heading = it.name
			}
			inner := label
			switch it.role {
			case "listitem", "row", "article", "dialog", "form", "region":
				// What the element holds says which one it is.
				if l := own(it); l != "" {
					inner = l
				}
			}
			if it.ref != 0 {
				names[it.role+"\x00"+it.name]++
				fits := (role == "" || it.role == role) &&
					(text == "" || strings.Contains(strings.ToLower(it.name), text) || strings.Contains(strings.ToLower(it.value), text))
				if fits {
					c := inner
					if c == "" && heading != "" {
						c = "under heading " + quoted(heading)
					} else if c != "" {
						c = "in " + quoted(c)
					}
					hits = append(hits, hit{it, c})
				}
			}
			walk(it.kids, inner)
		}
	}
	walk(items, "")

	f := Found{Total: len(hits)}
	for i, h := range hits {
		if i == limit {
			break
		}
		var b strings.Builder
		b.WriteString(h.it.role)
		if h.it.name != "" {
			b.WriteString(" " + quoted(h.it.name))
		}
		fmt.Fprintf(&b, " [ref=%se%d]", h.it.pre, h.it.ref)
		if h.ctx != "" && names[h.it.role+"\x00"+h.it.name] > 1 {
			b.WriteString(" (" + h.ctx + ")")
		}
		f.Lines = append(f.Lines, b.String())
	}
	return f, nil
}

// quoted is a name between quotes that the name cannot close: a page that puts `" [ref=e9]` into a label must not make a line the daemon did not write.
func quoted(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// own is the text a container says of itself: its own runs of text and the names of what it holds that is not operated, in a few words.
func own(it *item) string {
	var parts []string
	var gather func(it *item)
	gather = func(it *item) {
		for _, k := range it.kids {
			switch {
			case k.text:
				parts = append(parts, k.name)
			case k.ref == 0 && (k.role == "heading" || k.role == "paragraph" || k.role == "text" || k.role == "cell" || k.role == "rowheader" || k.role == "columnheader"):
				if k.name != "" {
					parts = append(parts, k.name)
				}
				gather(k)
			case k.ref != 0:
			default:
				gather(k)
			}
		}
	}
	gather(it)
	s := strings.Join(parts, " ")
	if it.name != "" && s == "" {
		s = it.name
	}
	return clean(s, maxContext)
}
