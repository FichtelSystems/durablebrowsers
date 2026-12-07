package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// Downloads.

const (
	// MaxDownloads is how many downloads a session keeps, finished or not.
	MaxDownloads = 20
	// MaxDownloadBytes is the most bytes of downloads a session holds together.
	MaxDownloadBytes = 200 << 20
)

// downloadCap is MaxDownloadBytes; a test lowers it.
var downloadCap int64 = MaxDownloadBytes

// downloadWait is how long browser_downloads waits for a download that is still coming when its file is asked for.
var downloadWait = 5 * time.Second

// The states of a download.
const (
	DownloadRunning  = "downloading"
	DownloadDone     = "done"
	DownloadCanceled = "canceled"
	DownloadTooBig   = "too big"
)

// Download is one file a page downloaded, as a list shows it.
type Download struct {
	ID string // d1, d2, ...
	// Name is what the page suggested, made safe: no path, no device name.
	Name string
	// Host is the host the file came from.
	Host string
	// Size is the bytes that came, Total those the server announced (0 when it did not say).
	Size, Total int64
	State       string
}

type downloadEntry struct {
	Download
	guid string
	path string
	done chan struct{} // closed when the download ended, one way or another
}

// downloads is a session's, guarded by mu.
type downloads struct {
	mu     sync.Mutex
	dir    string
	list   []*downloadEntry
	byGUID map[string]*downloadEntry
	next   int
	// began counts the downloads the browser announced for the session, refused ones too: a click waits for it to move (see awaitDownload).
	began int
}

// A test shortens it.
var downloadGrace = 750 * time.Millisecond

// downloadMark is the count of announced downloads, taken before an action.
func (t *Tabs) downloadMark() int {
	t.dl.mu.Lock()
	defer t.dl.mu.Unlock()
	return t.dl.began
}

// awaitDownload gives a download that the action just before it started a moment to be announced, so that its notice is in the action's own answer.
func (p *Page) awaitDownload(ctx context.Context, mark int) {
	t := p.Tabs()
	if t == nil {
		return
	}
	t.dl.mu.Lock()
	on := t.dl.dir != ""
	t.dl.mu.Unlock()
	if !on {
		return
	}
	p.until(ctx, downloadGrace, func() bool { return t.downloadMark() != mark })
}

// downloadSeen ends the handling of an announced download: the notice is in place, the waiting click may answer.
func (t *Tabs) downloadSeen() {
	t.dl.mu.Lock()
	t.dl.began++
	t.dl.mu.Unlock()
	t.mu.Lock()
	var pages []*Page
	for _, e := range t.list {
		if e.p != nil {
			pages = append(pages, e.p)
		}
	}
	t.mu.Unlock()
	for _, p := range pages {
		p.mu.Lock()
		p.signal()
		p.mu.Unlock()
	}
}

// guidForm is what a browser's download guid looks like; a path is built only from one that does.
var guidForm = regexp.MustCompile(`^[0-9A-Za-z-]{8,64}$`)

// EnableDownloads makes the session's browser (its context, in a shared one) put the downloads of its tabs into dir, which is made, and tell of them. Its handlers come before the behavior is set.
func (t *Tabs) EnableDownloads(ctx context.Context, dir string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return err
	}
	t.dl.mu.Lock()
	t.dl.dir = abs
	t.dl.byGUID = map[string]*downloadEntry{}
	t.dl.mu.Unlock()
	b := t.conn.Browser()
	offs := []func(){b.On("Browser.downloadWillBegin", t.onDownloadBegin), b.On("Browser.downloadProgress", t.onDownloadProgress)}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		for _, off := range offs {
			off()
		}
		return errors.New("page: the tabs ended")
	}
	t.offs = append(t.offs, offs...)
	t.mu.Unlock()
	params := map[string]any{"behavior": "allowAndName", "downloadPath": abs, "eventsEnabled": true}
	if t.createCtx != "" {
		params["browserContextId"] = t.createCtx
	}
	if err := b.Call(ctx, "Browser.setDownloadBehavior", params, nil); err != nil {
		return fmt.Errorf("page: downloads: %w", err)
	}
	return nil
}

// ownsDownload says whether a download of a frame is the session's: in a browser of the session's own every download is, in a shared one the frame must be in one of its tabs.
func (t *Tabs) ownsDownload(frameID string) bool {
	return t.createCtx == "" || t.Holds(frameID)
}

func (t *Tabs) cancelDownload(guid string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	params := map[string]any{"guid": guid}
	if t.createCtx != "" {
		params["browserContextId"] = t.createCtx
	}
	_ = t.conn.Browser().Call(ctx, "Browser.cancelDownload", params, nil)
}

// sourceHost is where a download came from, for a list: the host of its address, "this page" for one the page made itself.
func sourceHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "unknown"
	}
	switch u.Scheme {
	case "blob":
		if inner, err := url.Parse(strings.TrimPrefix(raw, "blob:")); err == nil && inner.Host != "" {
			return clean(inner.Hostname(), 80)
		}
		return "this page"
	case "data":
		return "this page"
	}
	if u.Hostname() == "" {
		return "unknown"
	}
	return clean(u.Hostname(), 80)
}

func (t *Tabs) onDownloadBegin(e cdp.Event) {
	var ev struct {
		FrameID   string `json:"frameId"`
		GUID      string `json:"guid"`
		URL       string `json:"url"`
		Suggested string `json:"suggestedFilename"`
	}
	if json.Unmarshal(e.Params, &ev) != nil || !t.ownsDownload(ev.FrameID) {
		return
	}
	defer t.downloadSeen() // after the notice
	ev.URL, ev.Suggested = t.book.scrub(ev.URL), t.book.scrub(ev.Suggested)
	if !guidForm.MatchString(ev.GUID) {
		go t.cancelDownload(ev.GUID)
		return
	}
	d := &t.dl
	d.mu.Lock()
	if d.dir == "" || len(d.list) >= MaxDownloads {
		d.mu.Unlock()
		go t.cancelDownload(ev.GUID)
		t.noticeCount("download-refused", func(n int) string {
			return fmt.Sprintf("%d downloads were refused: a session keeps at most %d", n, MaxDownloads)
		})
		return
	}
	d.next++
	entry := &downloadEntry{
		Download: Download{ID: fmt.Sprintf("d%d", d.next), Name: FileName(ev.Suggested), Host: sourceHost(ev.URL), State: DownloadRunning},
		guid:     ev.GUID,
		path:     filepath.Join(d.dir, ev.GUID),
		done:     make(chan struct{}),
	}
	d.list = append(d.list, entry)
	d.byGUID[ev.GUID] = entry
	line := fmt.Sprintf("a download started: %q from %s (browser_downloads lists it)", entry.Name, entry.Host)
	d.mu.Unlock()
	t.notice(line)
}

func (t *Tabs) onDownloadProgress(e cdp.Event) {
	var ev struct {
		GUID     string `json:"guid"`
		Total    int64  `json:"totalBytes"`
		Received int64  `json:"receivedBytes"`
		State    string `json:"state"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	d := &t.dl
	d.mu.Lock()
	entry := d.byGUID[ev.GUID]
	if entry == nil || entry.State != DownloadRunning && entry.State != DownloadTooBig {
		d.mu.Unlock()
		return
	}
	if entry.State == DownloadRunning {
		entry.Size, entry.Total = ev.Received, ev.Total
	}
	cancel, remove := false, ""
	switch {
	case entry.State == DownloadRunning && ev.State != "canceled" && d.bytesLocked() > downloadCap:
		entry.State = DownloadTooBig
		if ev.State == "completed" {
			// Too late to cancel: the file is removed.
			entry.Size = 0
			remove = entry.path
			close(entry.done)
		} else {
			cancel = true
		}
	case ev.State == "completed" && entry.State == DownloadRunning:
		entry.State = DownloadDone
		close(entry.done)
	case ev.State == "canceled":
		if entry.State == DownloadRunning {
			entry.State = DownloadCanceled
		}
		entry.Size = 0
		remove = entry.path
		close(entry.done)
	}
	d.mu.Unlock()
	if cancel {
		go t.cancelDownload(ev.GUID)
	}
	if remove != "" {
		_ = os.Remove(remove)
	}
}

// bytesLocked is what the session's downloads hold.
func (d *downloads) bytesLocked() int64 {
	var n int64
	for _, e := range d.list {
		n += e.Size
	}
	return n
}

// Downloads lists the session's downloads, oldest first.
func (t *Tabs) Downloads() []Download {
	d := &t.dl
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Download, 0, len(d.list))
	for _, e := range d.list {
		out = append(out, e.Download)
	}
	return out
}

// ReadDownload reads up to n bytes of a finished download from offset, and says how large the file is.
func (t *Tabs) ReadDownload(ctx context.Context, id string, offset, n int64) (Download, []byte, error) {
	d := &t.dl
	d.mu.Lock()
	var entry *downloadEntry
	for _, e := range d.list {
		if e.ID == id {
			entry = e
		}
	}
	d.mu.Unlock()
	if entry == nil {
		return Download{}, nil, fmt.Errorf("no download %s: browser_downloads lists them", clean(id, 20))
	}
	if entry.snapshot(d).State == DownloadRunning {
		timer := time.NewTimer(downloadWait)
		defer timer.Stop()
		select {
		case <-entry.done:
		case <-timer.C:
		case <-ctx.Done():
			return Download{}, nil, ctx.Err()
		}
	}
	info := entry.snapshot(d)
	switch info.State {
	case DownloadRunning:
		return info, nil, fmt.Errorf("download %s is still coming (%d of %d bytes): ask again", id, info.Size, info.Total)
	case DownloadCanceled:
		return info, nil, fmt.Errorf("download %s was canceled", id)
	case DownloadTooBig:
		return info, nil, fmt.Errorf("download %s was canceled: a session holds at most %d MB of downloads", id, downloadCap>>20)
	}
	f, err := os.Open(entry.path)
	if err != nil {
		return info, nil, fmt.Errorf("download %s is gone from the disk", id)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return info, nil, fmt.Errorf("download %s is gone from the disk", id)
	}
	info.Size = st.Size()
	if offset < 0 || offset > info.Size {
		return info, nil, fmt.Errorf("offset %d is past the end of download %s (%d bytes)", offset, id, info.Size)
	}
	buf := make([]byte, min(n, info.Size-offset))
	if _, err := f.ReadAt(buf, offset); err != nil && !errors.Is(err, io.EOF) {
		return info, nil, fmt.Errorf("download %s could not be read", id)
	}
	if longest := int64(t.book.longest()); longest > 0 {
		// A value of the session's secrets is masked byte for byte in a window of the chunk and the longest form on each side: every value that reaches into the chunk lies whole in it, so no offset or length cuts one into parts that pass the mask.
		from := max(offset-longest, 0)
		to := min(offset+int64(len(buf))+longest, info.Size)
		win := make([]byte, to-from)
		if _, err := f.ReadAt(win, from); err != nil && !errors.Is(err, io.EOF) {
			return info, nil, fmt.Errorf("download %s could not be read", id)
		}
		t.book.maskBytes(win)
		copy(buf, win[offset-from:])
	}
	return info, buf, nil
}

func (e *downloadEntry) snapshot(d *downloads) Download {
	d.mu.Lock()
	defer d.mu.Unlock()
	return e.Download
}
