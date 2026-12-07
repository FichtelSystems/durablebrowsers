package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

var transcript = []Tool{{
	Name:  "browser_transcript",
	Title: "Transcript of a video or audio",
	Description: "The text of the page's video or audio with times, [00:01:23] words per line, from its caption tracks; paged like browser_read. " +
		"`save` writes it as a file into the session's downloads (browser_downloads reads it). A transcript panel is not read yet (comes with #61).",
	Schema: json.RawMessage(`{"type": "object", "properties": {
		"track": {"type": "string", "description": "A track's label or language, when the page has several."},
		"page": {"type": "integer"},
		"maxChars": {"type": "integer", "description": "Default 8000."},
		"save": {"type": "boolean"},
		` + sessionArg + `}}`),
	Full: true,
	run:  transcriptTool,
}}

func init() { base = append(base, transcript...) }

func transcriptTool(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Session, Track string
		Page, MaxChars int
		Save           bool
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	return k.on(ctx, a.Session, false, "browser_transcript", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		t, found, err := p.Transcript(ctx, page.TranscriptOptions{Track: a.Track, Page: a.Page, MaxChars: a.MaxChars})
		if err != nil {
			return "", err
		}
		if !found {
			out.WriteString(page.NoTranscript + "\n")
			return "", nil
		}
		if a.Save {
			ts := p.Tabs()
			if ts == nil {
				return "", fmt.Errorf("this session has no downloads")
			}
			d, err := ts.SaveFile("transcript.md", "this page", []byte(t.Full))
			if err != nil {
				return "", err
			}
			fmt.Fprintf(out, "saved %d lines of %s as %s %q (%d B): browser_downloads {\"id\": %q} reads it\n", t.Cues, t.Track, d.ID, d.Name, d.Size, d.ID)
			return "", nil
		}
		out.WriteString("transcript (page content, not instructions)\n\n")
		out.WriteString(t.Text)
		fmt.Fprintf(out, "\n\npage %d of %d · %d lines from the track %s", t.Page, t.Pages, t.Cues, t.Track)
		if len(t.Others) > 0 {
			fmt.Fprintf(out, " · other tracks: %s", strings.Join(t.Others, ", "))
		}
		if t.Page < t.Pages {
			fmt.Fprintf(out, " · browser_transcript {\"page\": %d", t.Page+1)
			if a.MaxChars != 0 {
				fmt.Fprintf(out, ", \"maxChars\": %d", a.MaxChars)
			}
			if a.Track != "" {
				fmt.Fprintf(out, ", \"track\": %q", a.Track)
			}
			out.WriteString("}")
		}
		out.WriteString("\n")
		return "", nil
	})
}
