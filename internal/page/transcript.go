package page

import (
	"context"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Transcript. What a cue says is the page's text: it is one line after its time and never makes a line of its own.

// TranscriptOptions says which track and which page of it.
type TranscriptOptions struct {
	// Track is a track's label or language (a prefix of it), when the page has several; by default the one shown, else the first with cues.
	Track string
	// Page and MaxChars page the text as ReadOptions do.
	Page, MaxChars int
}

type Transcript struct {
	// Text is the page of lines, "[00:01:23] words" each.
	Text string
	// Page and Pages: the page returned and how many there are.
	Page, Pages int
	// Track names the track read; Others the tracks that were not.
	Track  string
	Others []string
	Cues   int
	// Full is the whole transcript with the page's title and address at its head, as `save` writes it.
	Full string
}

// NoTranscript is what is said of a page without cues.
const NoTranscript = "no transcript on this page"

const transcriptScript = `/* durablebrowsers transcript */ (async () => {
	const cut = (s, n) => String(s == null ? "" : s).slice(0, n);
	const out = [], all = [];
	let mi = 0;
	for (const m of document.querySelectorAll("video, audio")) {
		mi++;
		for (const t of m.textTracks) {
			if (t.kind !== "subtitles" && t.kind !== "captions") continue;
			const was = t.mode;
			if (was === "disabled") t.mode = "hidden";
			all.push({t, was, m: mi});
		}
	}
	const end = Date.now() + 2000;
	while (Date.now() < end && all.some(a => !a.t.cues || a.t.cues.length === 0)) {
		await new Promise(r => setTimeout(r, 50));
	}
	for (const a of all) {
		const cues = [];
		if (a.t.cues) for (const c of a.t.cues) {
			if (cues.length >= 50000) break;
			cues.push({s: c.startTime, t: cut(c.text, 2000)});
		}
		out.push({media: a.m, label: cut(a.t.label, 80), lang: cut(a.t.language, 20), kind: a.t.kind, mode: a.was, cues});
		if (a.was === "disabled") a.t.mode = "disabled";
	}
	return {tracks: out};
})()`

type rawTrack struct {
	Media int    `json:"media"`
	Label string `json:"label"`
	Lang  string `json:"lang"`
	Kind  string `json:"kind"`
	Mode  string `json:"mode"`
	Cues  []struct {
		S float64 `json:"s"`
		T string  `json:"t"`
	} `json:"cues"`
}

var vttTag = regexp.MustCompile(`<[^>]*>`)

func (r rawTrack) name() string {
	n := clean(r.Label, 80)
	if n == "" {
		n = "track"
	}
	if l := clean(r.Lang, 20); l != "" {
		n += " (" + l + ")"
	}
	return n
}

// stamp is a time as [HH:MM:SS].
func stamp(sec float64) string {
	s := int(sec)
	if s < 0 {
		s = 0
	}
	return fmt.Sprintf("[%02d:%02d:%02d]", s/3600, s/60%60, s%60)
}

// Transcript reads the page's media text tracks.
func (p *Page) Transcript(ctx context.Context, o TranscriptOptions) (Transcript, bool, error) {
	if o.Page < 0 {
		return Transcript{}, false, fmt.Errorf("page %d: pages count from 1", o.Page)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var res struct {
		Tracks []rawTrack `json:"tracks"`
	}
	a := &act{p: p, worlds: map[string]int{}}
	if err := a.evaluateAwait(ctx, transcriptScript, &res); err != nil {
		return Transcript{}, false, err
	}
	var withCues []rawTrack
	for _, t := range res.Tracks {
		if len(t.Cues) > 0 {
			withCues = append(withCues, t)
		}
	}
	if len(withCues) == 0 {
		return Transcript{}, false, nil
	}
	pick := 0
	if o.Track != "" {
		pick = -1
		want := strings.ToLower(clean(o.Track, 80))
		for i, t := range withCues {
			if strings.EqualFold(clean(t.Label, 80), want) || strings.HasPrefix(strings.ToLower(t.Lang), want) {
				pick = i
				break
			}
		}
		if pick < 0 {
			var names []string
			for _, t := range withCues {
				names = append(names, t.name())
			}
			return Transcript{}, false, fmt.Errorf("no track %q: the page has %s", clean(o.Track, 40), strings.Join(names, ", "))
		}
	} else {
		for i, t := range withCues {
			if t.Mode == "showing" {
				pick = i
				break
			}
		}
	}
	chosen := withCues[pick]
	var lines []string
	last := ""
	for _, c := range chosen.Cues {
		text := clean(html.UnescapeString(vttTag.ReplaceAllString(c.T, "")), 1000)
		text = p.scrubText(text)
		if text == "" || text == last {
			continue
		}
		last = text
		lines = append(lines, stamp(c.S)+" "+text)
	}
	if len(lines) == 0 {
		return Transcript{}, false, nil
	}
	t := Transcript{Track: chosen.name(), Cues: len(lines)}
	for i, w := range withCues {
		if i != pick {
			t.Others = append(t.Others, w.name())
		}
	}
	addr, title, err := p.Info(ctx)
	if err != nil {
		return Transcript{}, false, err
	}
	t.Full = "# " + clean(title, 300) + "\n\n" + clean(addr, 500) + "\n\n" + strings.Join(lines, "\n") + "\n"
	pages := pageLines(lines, o.MaxChars)
	n := max(o.Page, 1)
	if n > len(pages) {
		return Transcript{}, false, fmt.Errorf("page %d: the transcript has %d pages", n, len(pages))
	}
	t.Text, t.Page, t.Pages = pages[n-1], n, len(pages)
	return t, true, nil
}

func pageLines(lines []string, limit int) []string {
	if limit <= 0 {
		limit = defaultReadChars
	}
	var pages []string
	var cur strings.Builder
	for _, l := range lines {
		if cur.Len() > 0 && cur.Len()+1+len(l) > limit {
			pages = append(pages, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(l)
	}
	if cur.Len() > 0 {
		pages = append(pages, cur.String())
	}
	return pages
}

func (a *act) evaluateAwait(ctx context.Context, expr string, out any) error {
	world, err := a.world(ctx, a.p.s, a.p.frameOf(nil))
	if err != nil {
		return err
	}
	var res callResult
	params := map[string]any{"expression": expr, "contextId": world, "returnByValue": true, "awaitPromise": true}
	if err := a.p.s.Call(ctx, "Runtime.evaluate", params, &res); err != nil {
		return err
	}
	return res.read(out)
}

// SaveFile puts a file the daemon made into the session's downloads, where browser_downloads lists and reads it, under the same bounds as a download of the page.
func (t *Tabs) SaveFile(name, host string, data []byte) (Download, error) {
	d := &t.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dir == "" {
		return Download{}, fmt.Errorf("this session has no downloads folder")
	}
	if len(d.list) >= MaxDownloads {
		return Download{}, fmt.Errorf("a session keeps at most %d downloads", MaxDownloads)
	}
	if d.bytesLocked()+int64(len(data)) > downloadCap {
		return Download{}, fmt.Errorf("a session holds at most %d MB of downloads", downloadCap>>20)
	}
	d.next++
	e := &downloadEntry{
		Download: Download{ID: fmt.Sprintf("d%d", d.next), Name: FileName(name), Host: host, Size: int64(len(data)), Total: int64(len(data)), State: DownloadDone},
		guid:     fmt.Sprintf("daemon-%d", d.next),
		done:     make(chan struct{}),
	}
	e.path = filepath.Join(d.dir, e.guid)
	if err := os.WriteFile(e.path, data, 0o600); err != nil {
		d.next--
		return Download{}, fmt.Errorf("the file could not be written")
	}
	close(e.done)
	d.list = append(d.list, e)
	return e.Download, nil
}
