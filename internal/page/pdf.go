package page

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/pdftext"
)

// A PDF is read by Chrome and by the daemon together: Chrome has the file's bytes (Page.getResourceContent of
// the document its viewer shows) and draws its pages; pdftext reads their text. Chrome's viewer gives no text
// of its own over the protocol: its plugin is an embed without an accessibility tree.

const (
	MaxPDFPictures = 4
	pdfPictureW    = 900
	pdfDrawWait    = 3 * time.Second
)

// PDFRequest names a PDF: the one the selected tab shows, an address opened in a tab of its own, or a download.
type PDFRequest struct {
	URL, Download string
	// Pictures chooses the pages to picture, from 1, once the count of pages is known (0 for a file whose
	// text could not be read); nil for none.
	Pictures func(pages int) ([]int, error)
}

type PDFResult struct {
	Pages []pdftext.Page
	// Pictures are the pages in PictureOf, in their order.
	Pictures  [][]byte
	PictureOf []int
	Size      int
}

// PDF reads a PDF's pages, and draws the ones asked for. A file whose text cannot be read because it is
// encrypted is still drawn, and the error says so.
func (t *Tabs) PDF(ctx context.Context, q PDFRequest) (res PDFResult, err error) {
	var data []byte
	switch {
	case q.Download != "":
		var d Download
		if d, data, err = t.ReadDownload(ctx, q.Download, 0, pdftext.MaxBytes+1); err != nil {
			return res, err
		}
		if d.Size > pdftext.MaxBytes {
			return res, pdftext.ErrTooLarge
		}
	case q.URL != "":
		if data, err = t.fetchPDF(ctx, q.URL); err != nil {
			return res, err
		}
	default:
		p := t.Selected()
		if p == nil {
			return res, errors.New("the session has no tab")
		}
		if data, err = p.shownPDF(ctx); err != nil {
			return res, err
		}
	}
	res.Size = len(data)
	if res.Pages, err = pdftext.Pages(data); err != nil && !errors.Is(err, pdftext.ErrEncrypted) {
		return res, err
	}
	encrypted := err != nil
	if q.Pictures != nil {
		want, err := q.Pictures(len(res.Pages))
		if err != nil {
			return res, err
		}
		if len(want) > MaxPDFPictures {
			return res, fmt.Errorf("at most %d pictures a call", MaxPDFPictures)
		}
		if res.Pictures, err = t.drawPDF(ctx, data, want, res.Pages); err != nil {
			return res, err
		}
		res.PictureOf = want
	}
	if encrypted {
		return res, pdftext.ErrEncrypted
	}
	return res, nil
}

// shownPDF is the bytes of the PDF the tab shows, as Chrome has them: nothing is asked of the server again.
func (p *Page) shownPDF(ctx context.Context) ([]byte, error) {
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID       string `json:"id"`
				URL      string `json:"url"`
				MimeType string `json:"mimeType"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := p.s.Call(ctx, "Page.getFrameTree", nil, &tree); err != nil {
		return nil, err
	}
	f := tree.FrameTree.Frame
	var rc struct {
		Content       string `json:"content"`
		Base64Encoded bool   `json:"base64Encoded"`
	}
	if err := p.s.Call(ctx, "Page.getResourceContent", map[string]any{"frameId": f.ID, "url": f.URL}, &rc); err != nil {
		return nil, errors.New("the tab shows no PDF: give its url, or a download's id")
	}
	data := []byte(rc.Content)
	if rc.Base64Encoded {
		var err error
		if data, err = base64.StdEncoding.DecodeString(rc.Content); err != nil {
			return nil, err
		}
	}
	if !bytes.HasPrefix(bytes.TrimLeft(data[:min(len(data), 1024)], " \r\n\t"), []byte("%PDF-")) {
		return nil, errors.New("the tab shows no PDF: give its url, or a download's id")
	}
	return data, nil
}

// scratch opens a tab of the session for a step of its own and gives it back closed, with the tab selected
// before selected again.
func (t *Tabs) scratch(ctx context.Context, fn func(p *Page) error) error {
	e, err := t.create(ctx, "")
	if err != nil {
		return err
	}
	t.mu.Lock()
	id, p := e.id, e.p
	t.mu.Unlock()
	from := t.Selected()
	var orig Viewport
	if from != nil {
		orig = from.Viewport()
	}
	defer func() {
		p.mu.Lock()
		p.view = orig
		p.mu.Unlock()
		_, _ = t.Close(context.WithoutCancel(ctx), id)
	}()
	if err := t.Select(ctx, id); err != nil {
		return err
	}
	return fn(p)
}

func (t *Tabs) fetchPDF(ctx context.Context, url string) (data []byte, err error) {
	err = t.scratch(ctx, func(p *Page) error {
		if _, err := p.Navigate(ctx, url); err != nil {
			return err
		}
		var serr error
		data, serr = p.shownPDF(ctx)
		if serr != nil {
			return errors.New("the address shows no PDF in a tab (one sent as a download is in browser_downloads: give its id as download)")
		}
		return nil
	})
	return data, err
}

// drawPDF shows the file in a tab of its own, from memory, and takes each page as Chrome's viewer draws it, cut
// to the page.
func (t *Tabs) drawPDF(ctx context.Context, data []byte, pages []int, sizes []pdftext.Page) (pics [][]byte, err error) {
	r, err := newRender(map[string][]byte{"doc.pdf": data}, t.Holds)
	if err != nil {
		return nil, err
	}
	defer r.drop()
	err = t.scratch(ctx, func(p *Page) error {
		for _, n := range pages {
			ratio := 842.0 / 595
			if n-1 < len(sizes) && sizes[n-1].Width > 0 {
				ratio = sizes[n-1].Height / sizes[n-1].Width
			}
			v := Viewport{Width: pdfPictureW, Height: int(math.Min(4000, pdfPictureW*ratio+260)), Scale: 1}
			if err := p.SetViewport(ctx, v); err != nil {
				return err
			}
			// The viewer reads its page from the address when it loads, not when the fragment changes.
			if _, err := p.Navigate(ctx, "about:blank"); err != nil {
				return err
			}
			if _, err := p.Navigate(ctx, r.address("doc.pdf")+fmt.Sprintf("#page=%d&toolbar=0&navpanes=0", n)); err != nil {
				return err
			}
			pic, err := p.drawnPage(ctx)
			if err != nil {
				return err
			}
			pics = append(pics, pic)
		}
		return nil
	})
	return pics, err
}

// drawnPage waits until two pictures of the viewer are alike, then takes the page's own box.
func (p *Page) drawnPage(ctx context.Context) ([]byte, error) {
	deadline := time.Now().Add(pdfDrawWait)
	var last []byte
	for {
		select {
		case <-time.After(250 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		pic, err := p.Screenshot(ctx, false)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(pic, last) || time.Now().After(deadline) {
			if box, ok := pageBox(pic); ok {
				if cut, err := p.clipShot(ctx, box, false); err == nil {
					return cut, nil
				}
			}
			return pic, nil
		}
		last = pic
	}
}

// pageBox finds the light page on the viewer's dark ground: the widest light run across the middle, then the
// tallest light run down its left margin.
func pageBox(pic []byte) (Clip, bool) {
	img, err := jpeg.Decode(bytes.NewReader(pic))
	if err != nil {
		return Clip{}, false
	}
	b := img.Bounds()
	light := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		return (r+g+bl)/3>>8 > 90
	}
	run := func(n int, at func(i int) bool) (int, int) {
		best, bestLen, start := 0, 0, -1
		for i := 0; i <= n; i++ {
			if i < n && at(i) {
				if start < 0 {
					start = i
				}
				continue
			}
			if start >= 0 && i-start > bestLen {
				best, bestLen = start, i-start
			}
			start = -1
		}
		return best, bestLen
	}
	midY := b.Min.Y + b.Dy()/2
	x0, w := run(b.Dx(), func(i int) bool { return light(b.Min.X+i, midY) })
	if w < b.Dx()/3 {
		return Clip{}, false
	}
	colX := b.Min.X + x0 + 2
	y0, h := run(b.Dy(), func(i int) bool { return light(colX, b.Min.Y+i) })
	if h < b.Dy()/3 {
		return Clip{}, false
	}
	return Clip{X: float64(x0), Y: float64(y0), Width: float64(w), Height: float64(h)}, true
}
