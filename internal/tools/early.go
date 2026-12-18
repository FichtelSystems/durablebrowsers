package tools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// navigateFrames is browser_navigate with frames: pictures at times after the navigation began, each kept with
// an id, and one contact sheet of them in the answer.
func (k *call) navigateFrames(ctx context.Context, session, address string, ms []int) (*Result, error) {
	at := make([]time.Duration, len(ms))
	for i, m := range ms {
		at[i] = time.Duration(m) * time.Millisecond
	}
	at, err := page.CheckFrames(at)
	if err != nil {
		return nil, err
	}
	k.goesTo(address)
	var frames []page.EarlyFrame
	var width int
	res, err := k.on(ctx, session, true, "browser_navigate", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		note, fr, tl, err := p.NavigateFrames(ctx, address, at)
		if err != nil {
			return "", err
		}
		frames, width = fr, p.Viewport().Width
		s, err := p.Snapshot(ctx, page.SnapshotOptions{})
		if err != nil {
			return "", err
		}
		writeSnapshot(out, s, page.SnapshotOptions{})
		var when []string
		if tl.Committed >= 0 {
			when = append(when, "shown at "+ms3(tl.Committed))
		}
		if tl.Loaded >= 0 {
			when = append(when, "loaded at "+ms3(tl.Loaded))
		}
		if len(when) > 0 {
			note = strings.TrimPrefix(note+"; "+strings.Join(when, ", "), "; ")
		}
		return note, nil
	})
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("frames, from the start of the navigation:\n")
	var sheet []page.Frame
	for _, f := range frames {
		fmt.Fprintf(&b, "- %s", ms3(f.At))
		if f.Err != nil {
			fmt.Fprintf(&b, ": not taken: %v\n", f.Err)
			continue
		}
		if f.Taken-f.At >= 20*time.Millisecond {
			fmt.Fprintf(&b, " (taken at %s)", ms3(f.Taken))
		}
		if id := strings.TrimSpace(k.keepShot(f.JPEG)); id != "" {
			b.WriteString(": " + id)
		}
		b.WriteString("\n")
		sheet = append(sheet, page.Frame{Label: ms3(f.At), Width: width, JPEG: f.JPEG})
	}
	if len(sheet) > 0 {
		if pic, err := page.Grid(sheet, min(len(sheet), 4)); err == nil {
			res.Image = pic
			if id := k.keepShot(pic); id != "" {
				b.WriteString("the sheet: " + id)
			}
		}
	}
	res.Text += strings.TrimSuffix(b.String(), "\n") + "\n"
	return res, nil
}

func ms3(d time.Duration) string { return fmt.Sprintf("%d ms", d.Milliseconds()) }
