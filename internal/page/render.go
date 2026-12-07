package page

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // DecodeConfig of the picture's size
	"net/url"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// A render shows files an agent gives in a tab of its session, with no server: the browser's guard answers
// the requests to the render's origin from memory.

const (
	MaxRenderFiles = 200
	MaxRenderBytes = 10 << 20
	MaxRenderDelay = 10 * time.Second
	maxRenderPath  = 512
	// RenderSuffix ends the host of every render's origin. .invalid never resolves (RFC 6761), so a request
	// the guard does not answer goes nowhere.
	RenderSuffix = ".render.invalid"
)

// renderPattern stops every request that names a render's host, whatever the rest of the patterns are.
var renderPattern = Pattern{URL: "*" + RenderSuffix + "*"}

type rendering struct {
	host  string
	files map[string][]byte
	holds func(frameID string) bool

	mu      sync.Mutex
	missing []string
}

// renders are the live renders by host. A render's tab drops its own when it is detached: closed, crashed,
// or its session ended or slept.
var renders sync.Map

// CheckRenderPath says what is wrong with a file's path in a render, or nil.
func CheckRenderPath(p string) error {
	switch {
	case p == "":
		return errors.New("a file's path is empty")
	case len(p) > maxRenderPath:
		return fmt.Errorf("a file's path is longer than %d characters", maxRenderPath)
	case strings.ContainsAny(p, `\?#`):
		return fmt.Errorf("%q: a path takes forward slashes and no ? or #", clean(p, 80))
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("%q: a path is relative", clean(p, 80))
	case len(p) >= 2 && p[1] == ':' && (p[0]|0x20) >= 'a' && (p[0]|0x20) <= 'z':
		return fmt.Errorf("%q: a path has no drive letter", clean(p, 80))
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%q: a path has no control characters", clean(p, 80))
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if strings.Trim(seg, ".") == "" {
			return fmt.Errorf("%q: a path has no empty, . or .. parts", clean(p, 80))
		}
	}
	return nil
}

// CheckRenderFiles holds a render's files to the limits and its entry to being one of them.
func CheckRenderFiles(files map[string][]byte, entry string) error {
	if len(files) == 0 {
		return errors.New("files is empty: give at least the entry page")
	}
	if len(files) > MaxRenderFiles {
		return fmt.Errorf("%d files: a render takes at most %d", len(files), MaxRenderFiles)
	}
	total := 0
	for p, data := range files {
		if err := CheckRenderPath(p); err != nil {
			return err
		}
		total += len(data)
	}
	if total > MaxRenderBytes {
		return fmt.Errorf("the files hold %d bytes: a render takes at most %d MB", total, MaxRenderBytes>>20)
	}
	if _, ok := files[entry]; !ok {
		return fmt.Errorf("the entry %q is not one of the files", clean(entry, 80))
	}
	return nil
}

func newRender(files map[string][]byte, holds func(string) bool) (*rendering, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	r := &rendering{host: "r-" + hex.EncodeToString(b) + RenderSuffix, files: files, holds: holds}
	renders.Store(r.host, r)
	return r, nil
}

func (r *rendering) drop() { renders.Delete(r.host) }

func (r *rendering) address(entry string) string {
	return (&url.URL{Scheme: "https", Host: r.host, Path: "/" + entry}).String()
}

func (r *rendering) missed(p string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.missing) < 20 {
		r.missing = append(r.missing, p)
	}
}

// renderOf says whether an address is at a render's host, and which live render it is (nil for none).
func renderOf(raw string) (*rendering, bool) {
	if !strings.Contains(strings.ToLower(raw), RenderSuffix) {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !strings.HasSuffix(host, RenderSuffix) {
		return nil, false
	}
	v, ok := renders.Load(host)
	if !ok || u.Scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return nil, true
	}
	return v.(*rendering), true
}

// renderReply is the answer to a request at a render's origin: 0 fails it.
func renderReply(r *rendering, frameID, method, raw string) (status int, ctype string, body []byte) {
	if r == nil || frameID == "" || !r.holds(frameID) {
		return 0, "", nil
	}
	if method != "" && method != "GET" && method != "HEAD" {
		return 405, "text/plain; charset=utf-8", []byte("a render answers GET only")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return 0, "", nil
	}
	p := strings.TrimPrefix(u.Path, "/")
	if p == "" || strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	data, ok := r.files[p]
	if !ok {
		r.missed("/" + p)
		return 404, "text/plain; charset=utf-8", []byte("not among the render's files")
	}
	if method == "HEAD" {
		data = nil
	}
	return 200, renderType(p), data
}

// serveRender answers a stopped request at a render's origin.
func serveRender(ctx context.Context, root *cdp.Session, r *rendering, requestID, frameID, method, raw string) {
	status, ctype, body := renderReply(r, frameID, method, raw)
	if status == 0 {
		_ = root.Call(ctx, "Fetch.failRequest", map[string]any{"requestId": requestID, "errorReason": "BlockedByClient"}, nil)
		return
	}
	_ = root.Call(ctx, "Fetch.fulfillRequest", map[string]any{
		"requestId": requestID, "responseCode": status,
		"responseHeaders": []map[string]string{
			{"name": "Content-Type", "value": ctype},
			{"name": "Cache-Control", "value": "no-store"},
		},
		"body": base64.StdEncoding.EncodeToString(body),
	}, nil)
}

// The types are the daemon's own: mime.TypeByExtension reads the Windows registry, where .js may be text/plain.
var renderTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".mjs": "text/javascript; charset=utf-8",
	".json": "application/json", ".map": "application/json", ".txt": "text/plain; charset=utf-8",
	".md": "text/markdown; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".xml": "application/xml",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".webp": "image/webp", ".avif": "image/avif", ".ico": "image/x-icon", ".bmp": "image/bmp",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".otf": "font/otf",
	".wasm": "application/wasm", ".pdf": "application/pdf",
	".mp4": "video/mp4", ".webm": "video/webm", ".mp3": "audio/mpeg", ".wav": "audio/wav", ".ogg": "audio/ogg",
}

func renderType(p string) string {
	if t, ok := renderTypes[strings.ToLower(path.Ext(p))]; ok {
		return t
	}
	return "application/octet-stream"
}

// RenderRequest is what Tabs.Render shows.
type RenderRequest struct {
	Files map[string][]byte
	Entry string
	// Width and Height are the new tab's size; 0 keeps the session's.
	Width, Height int
	FullPage      bool
	Delay         time.Duration
	Keep          bool
}

type RenderResult struct {
	Picture []byte
	Title   string
	// Width and Height are the picture's, 0 when it could not be read.
	Width, Height int
	Note          string
	Errors        []string
	Failed        []string
	Stops         string
	// Tab is the id of the kept tab, "" when it was closed.
	Tab string
}

const (
	renderErrors = 3
	renderFailed = 5
)

// Render opens a tab in the session, shows the files in it, takes its picture and closes it unless Keep.
func (t *Tabs) Render(ctx context.Context, q RenderRequest) (res RenderResult, err error) {
	if q.Entry == "" {
		q.Entry = "index.html"
	}
	if err := CheckRenderFiles(q.Files, q.Entry); err != nil {
		return res, err
	}
	if q.Delay < 0 || q.Delay > MaxRenderDelay {
		return res, fmt.Errorf("delay is 0 to %d ms", MaxRenderDelay.Milliseconds())
	}
	from := t.Selected()
	if from == nil {
		return res, errors.New("the session has no tab")
	}
	orig := from.Viewport()
	view := orig
	if q.Width != 0 {
		view.Width = q.Width
	}
	if q.Height != 0 {
		view.Height = q.Height
	}
	if view.Scale == 0 {
		view.Scale = 1
	}
	if q.Width != 0 || q.Height != 0 {
		if err := view.Check(); err != nil {
			return res, err
		}
	}
	e, err := t.create(ctx, "")
	if err != nil {
		return res, err
	}
	t.mu.Lock()
	id, p := e.id, e.p
	t.mu.Unlock()
	r, err := newRender(q.Files, t.Holds)
	if err != nil {
		_, _ = t.Close(ctx, id)
		return res, err
	}
	p.mu.Lock()
	p.renders = append(p.renders, r)
	p.mu.Unlock()
	keep := false
	defer func() {
		if keep {
			res.Tab = id
			return
		}
		// The session's tabs keep their size: the one that is selected after the close takes the closed one's.
		p.mu.Lock()
		p.view = orig
		p.mu.Unlock()
		if _, cerr := t.Close(ctx, id); cerr != nil && err == nil {
			res.Tab = id
		}
	}()
	if err := t.Select(ctx, id); err != nil {
		return res, err
	}
	if view != p.Viewport() {
		if err := p.SetViewport(ctx, view); err != nil {
			return res, err
		}
	}
	if _, err := p.startConsole(ctx); err != nil {
		return res, err
	}
	if _, err := p.startNetwork(ctx); err != nil {
		return res, err
	}
	if res.Note, err = p.Navigate(ctx, r.address(q.Entry)); err != nil {
		return res, err
	}
	if q.Delay > 0 {
		select {
		case <-time.After(q.Delay):
		case <-ctx.Done():
			return res, ctx.Err()
		}
	}
	if _, res.Title, err = p.Info(ctx); err != nil {
		return res, err
	}
	if res.Picture, err = p.Screenshot(ctx, q.FullPage); err != nil {
		return res, err
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(res.Picture)); err == nil {
		res.Width, res.Height = c.Width, c.Height
	}
	res.Errors, res.Failed = p.renderTrouble(r)
	res.Stops = p.TakeStops()
	keep = q.Keep
	return res, nil
}

// renderTrouble is the first console errors of the render's tab and its requests that failed: an address at
// the render's origin is shown by its path.
func (p *Page) renderTrouble(r *rendering) (errs, failed []string) {
	w := &p.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.con != nil {
		for _, it := range w.con.items {
			if e := it.v; levelRank(e.Level) >= levelRank("error") && len(errs) < renderErrors {
				errs = append(errs, clipChars(firstLine(e.Text), 200))
			}
		}
	}
	// Chrome asks for a favicon on its own: the agent did not.
	shown := map[string]bool{"/favicon.ico: 404": true}
	if w.net != nil {
		for _, it := range w.net.items {
			q := it.v
			if q.Failed == "" && q.Status < 400 || len(failed) == renderFailed {
				continue
			}
			where := q.URL
			if u, err := url.Parse(q.URL); err == nil && strings.EqualFold(u.Host, r.host) {
				where = u.Path
			}
			line := clipChars(where, 160)
			if q.Failed != "" {
				line += ": " + q.Failed
			} else {
				line += fmt.Sprintf(": %d", q.Status)
			}
			if !shown[line] {
				shown[line] = true
				failed = append(failed, line)
			}
		}
	}
	// A path not given that the network domain did not see (a request the tab made before it was followed).
	r.mu.Lock()
	missing := append([]string(nil), r.missing...)
	r.mu.Unlock()
	sort.Strings(missing)
	for _, m := range missing {
		line := m + ": 404"
		if !shown[line] && len(failed) < renderFailed {
			shown[line] = true
			failed = append(failed, line)
		}
	}
	return errs, failed
}
