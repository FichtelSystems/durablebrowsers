package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// RenderPrefix marks a file's content in browser_render as base64 bytes.
const RenderPrefix = "base64:"

var renderTools = []Tool{
	{
		Name:   "browser_render",
		Hidden: []string{"dir"},
		Title:  "Render files",
		Description: "Show files (HTML, CSS, pictures) in a new tab without a server and take its picture. " +
			"The tab closes after, unless keep.",
		Schema: json.RawMessage(`{"type": "object", "required": ["files"], "properties": {
			"files": {"type": "object", "additionalProperties": {"type": "string"}, "description": "Relative path to content; \"base64:…\" for bytes. At most 200 files, 10 MB."},
			"entry": {"type": "string", "description": "Default index.html."},
			"width": {"type": "integer"},
			"height": {"type": "integer"},
			"fullPage": {"type": "boolean"},
			"delay": {"type": "integer", "minimum": 0, "maximum": 10000, "description": "Milliseconds after load."},
			"keep": {"type": "boolean", "description": "Keep the tab open, selected."},
			` + sessionArg + `}}`),
		Full: true,
		run:  renderFiles,
	},
}

func init() { base = append(base, renderTools...) }

// MaxRender is the most bytes of files one browser_render takes.
const MaxRender = page.MaxRenderBytes

// LargeBody says whether a tool's arguments may carry files, up to MaxBody, beyond the small body of every
// other call.
func LargeBody(name string) bool { return name == "browser_upload" || name == "browser_render" }

func renderFiles(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Files         map[string]string
		Dir           *string
		Entry         string
		Width, Height int
		FullPage      bool
		Delay         int
		Keep          bool
		Session       string
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	// The daemon never reads its own disk on a caller's behalf.
	if a.Dir != nil {
		return nil, errors.New("dir is read by the stdio bridge (durablebrowsers mcp) on your machine; the daemon takes files")
	}
	if a.Delay < 0 || a.Delay > int(page.MaxRenderDelay/time.Millisecond) {
		return nil, fmt.Errorf("delay is 0 to %d ms", page.MaxRenderDelay.Milliseconds())
	}
	files, err := RenderFiles(a.Files)
	if err != nil {
		return nil, err
	}
	q := page.RenderRequest{Files: files, Entry: a.Entry, Width: a.Width, Height: a.Height, FullPage: a.FullPage, Delay: time.Duration(a.Delay) * time.Millisecond, Keep: a.Keep}
	if q.Entry == "" {
		q.Entry = "index.html"
	}
	if err := page.CheckRenderFiles(files, q.Entry); err != nil {
		return nil, err
	}
	var jpeg []byte
	res, err := k.on(ctx, a.Session, true, "browser_render", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		ts := p.Tabs()
		if ts == nil {
			return "", errors.New("this session has no tabs to render in")
		}
		r, err := ts.Render(ctx, q)
		if err != nil {
			return "", err
		}
		jpeg = r.Picture
		writeRender(out, r)
		if r.Tab != "" {
			return fmt.Sprintf("rendered %d files, kept as tab %s", len(files), r.Tab), nil
		}
		return fmt.Sprintf("rendered %d files, the tab is closed", len(files)), nil
	})
	if err != nil {
		return nil, err
	}
	res.Image = jpeg
	return res, nil
}

func writeRender(out *strings.Builder, r page.RenderResult) {
	fmt.Fprintf(out, "title %q", cutRunes(strings.Join(strings.Fields(r.Title), " "), maxHeadTitle))
	if r.Width > 0 {
		fmt.Fprintf(out, " · picture %dx%d", r.Width, r.Height)
	}
	if r.Note != "" {
		out.WriteString(" · " + r.Note)
	}
	out.WriteString("\n")
	if len(r.Errors) > 0 {
		out.WriteString("console errors:\n")
		for _, e := range r.Errors {
			out.WriteString("- " + e + "\n")
		}
	}
	if len(r.Failed) > 0 {
		out.WriteString("failed requests:\n")
		for _, f := range r.Failed {
			out.WriteString("- " + f + "\n")
		}
	}
	if r.Stops != "" {
		out.WriteString(r.Stops + "\n")
	}
}

// RenderFiles decodes browser_render's files: a value that starts with RenderPrefix is base64 bytes.
func RenderFiles(in map[string]string) (map[string][]byte, error) {
	if len(in) > page.MaxRenderFiles {
		return nil, fmt.Errorf("%d files: a render takes at most %d", len(in), page.MaxRenderFiles)
	}
	out := make(map[string][]byte, len(in))
	total := 0
	for p, v := range in {
		if err := page.CheckRenderPath(p); err != nil {
			return nil, err
		}
		data := []byte(v)
		if b64, ok := strings.CutPrefix(v, RenderPrefix); ok {
			var err error
			if data, err = base64.StdEncoding.DecodeString(b64); err != nil {
				return nil, fmt.Errorf("%q is not base64 after %q", cut(p, 80), RenderPrefix)
			}
		}
		if total += len(data); total > page.MaxRenderBytes {
			return nil, fmt.Errorf("the files hold more than %d MB: a render takes at most that", page.MaxRenderBytes>>20)
		}
		out[p] = data
	}
	return out, nil
}
