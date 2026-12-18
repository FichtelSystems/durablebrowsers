package page

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const invoiceHTML = `<!doctype html><meta charset=utf-8><title>Invoice</title><style>body{margin:0;font:16px serif}</style>` +
	`<h1>Invoice 4711</h1><p>Total: 123,45 EUR — Grüße</p><div id=card style="margin:40px;width:300px;height:120px;background:#c00"></div>` +
	`<div style="page-break-before:always">Second page text</div>`

func TestRealElementShot(t *testing.T) {
	ctx, p := realPage(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><body style="margin:0"><div style="height:2000px"></div>` +
			`<button style="display:block;width:200px;height:50px;background:#00c;border:0">Far down</button>`))
	}))
	defer srv.Close()
	if _, err := p.Navigate(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pic, desc, err := p.ElementShot(ctx, refOf(t, snap, "Far down"))
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(pic))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 200 || b.Dy() != 50 || !strings.Contains(desc, "Far down") {
		t.Errorf("the element's picture is %v, %s", b, desc)
	}
	if r, g, bl, _ := img.At(10, 10).RGBA(); bl>>8 < 150 || r>>8 > 80 || g>>8 > 80 {
		t.Errorf("the middle is not the button's blue: %d %d %d", r>>8, g>>8, bl>>8)
	}
	clip, err := p.ClipShot(ctx, Clip{X: 0, Y: 2000, Width: 100, Height: 50}, true)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := jpeg.Decode(bytes.NewReader(clip)); err != nil || img.Bounds().Dx() != 100 {
		t.Errorf("the clip: %v", err)
	}
}

// pdfServer serves the invoice as a page and as the PDF Chrome prints of it.
func pdfServer(t *testing.T, ctx context.Context, p *Page) *httptest.Server {
	t.Helper()
	var pdf []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/invoice.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(invoiceHTML))
		case "/invoice.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write(pdf)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	if _, err := p.Navigate(ctx, srv.URL+"/invoice.html"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.printToPDF", map[string]any{}, &res); err != nil {
		t.Fatal(err)
	}
	pdf, _ = base64.StdEncoding.DecodeString(res.Data)
	return srv
}

func TestRealPDF(t *testing.T) {
	ctx, p := guardedPage(t, Rule{Patterns: []string{"http://*", "https://*"}, Refused: func(context.Context, string, string) string { return "" }})
	tabs, err := NewTabs(ctx, p.conn, p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tabs.Detach)
	srv := pdfServer(t, ctx, p)

	// By its address, in a tab of its own that closes again.
	before := tabs.Count()
	res, err := tabs.PDF(ctx, PDFRequest{URL: srv.URL + "/invoice.pdf", Pictures: func(int) ([]int, error) { return []int{2}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Pages) != 2 || !strings.Contains(res.Pages[0].Text, "Total: 123,45 EUR — Grüße") || res.Pages[1].Text != "Second page text" {
		t.Errorf("the pages: %+v", res.Pages)
	}
	if tabs.Count() != before {
		t.Errorf("%d tabs after the read: %+v", tabs.Count(), tabs.List(ctx))
	}
	if len(res.Pictures) != 1 {
		t.Fatalf("%d pictures", len(res.Pictures))
	}
	img, err := jpeg.Decode(bytes.NewReader(res.Pictures[0]))
	if err != nil {
		t.Fatal(err)
	}
	// The page alone, white, in the page's proportions.
	b := img.Bounds()
	if ratio := float64(b.Dy()) / float64(b.Dx()); ratio < 1.25 || ratio > 1.5 {
		t.Errorf("the page's picture is %v", b)
	}
	if r, _, _, _ := img.At(5, 5).RGBA(); r>>8 < 200 {
		t.Errorf("the corner of the picture is not the page's white: %d", r>>8)
	}

	// The one the tab shows, from Chrome's own copy.
	if _, err := p.Navigate(ctx, srv.URL+"/invoice.pdf"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	res, err = tabs.PDF(ctx, PDFRequest{})
	if err != nil || len(res.Pages) != 2 {
		t.Fatalf("the shown PDF: %v %+v", err, res.Pages)
	}
	if _, err := p.Navigate(ctx, srv.URL+"/invoice.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := tabs.PDF(ctx, PDFRequest{}); err == nil || !strings.Contains(err.Error(), "shows no PDF") {
		t.Errorf("a page that is no PDF: %v", err)
	}
}

func TestRealEarlyFrames(t *testing.T) {
	ctx, p := realPage(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// A skeleton first, the page after a script waited.
		_, _ = w.Write([]byte(`<!doctype html><body style="margin:0;background:#888"><script>` +
			`setTimeout(() => document.body.style.background = "#0c0", 600)</script>`))
	}))
	defer srv.Close()
	_, frames, tl, err := p.NavigateFrames(ctx, srv.URL, []time.Duration{0, 200 * time.Millisecond, 1200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 3 || tl.Committed < 0 || tl.Loaded < tl.Committed {
		t.Fatalf("%d frames, %+v", len(frames), tl)
	}
	// The first may find nothing drawn yet: Chrome holds a picture back until the first paint.
	for _, f := range frames[1:] {
		if f.Err != nil || f.Taken < f.At {
			t.Errorf("frame at %v: taken at %v, %v", f.At, f.Taken, f.Err)
		}
	}
	green := func(f EarlyFrame) bool {
		img, err := jpeg.Decode(bytes.NewReader(f.JPEG))
		if err != nil {
			return false
		}
		r, g, _, _ := img.At(50, 50).RGBA()
		return g>>8 > 150 && r>>8 < 80
	}
	// The script turns the page green 600 ms after it ran, which is after the document was shown.
	if early := frames[1]; early.Taken < tl.Committed+500*time.Millisecond && green(early) {
		t.Errorf("the frame at %v (taken at %v, shown at %v) is green already", early.At, early.Taken, tl.Committed)
	}
	if !green(frames[2]) {
		t.Error("the last frame does not show the page after its script")
	}
}
