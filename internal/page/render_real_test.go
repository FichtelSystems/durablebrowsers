package page

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestRealRender(t *testing.T) {
	ctx, p := guardedPage(t, Rule{Patterns: []string{"http://*", "https://*"}, Refused: func(context.Context, string, string) string { return "" }})
	tabs, err := NewTabs(ctx, p.conn, p, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tabs.Detach)

	pic := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for x := range 100 {
		for y := range 100 {
			pic.Set(x, y, color.RGBA{0, 0, 255, 255})
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, pic); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"index.html": []byte(`<!doctype html><title>Render check</title><link rel=stylesheet href=css/style.css>` +
			`<div class=box></div><img src=img/blue.png><script src=missing.js></script><script>console.error("broken on purpose")</script>`),
		"css/style.css": []byte(`body{margin:0;background:#fff} .box{position:absolute;left:0;top:0;width:100px;height:100px;background:#f00}` +
			` img{position:absolute;left:200px;top:0}`),
		"img/blue.png": pngData.Bytes(),
	}
	before := tabs.Count()
	res, err := tabs.Render(ctx, RenderRequest{Files: files, Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "Render check" || res.Tab != "" || res.Width != 400 || res.Height != 300 {
		t.Errorf("title %q, tab %q, picture %dx%d", res.Title, res.Tab, res.Width, res.Height)
	}
	shot, err := jpeg.Decode(bytes.NewReader(res.Picture))
	if err != nil {
		t.Fatal(err)
	}
	near := func(x, y int, want color.RGBA) {
		r, g, b, _ := shot.At(x, y).RGBA()
		got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
		for i, w := range [3]int{int(want.R), int(want.G), int(want.B)} {
			if d := got[i] - w; d > 40 || d < -40 {
				t.Errorf("pixel (%d, %d) is %v, want about %v", x, y, got, want)
				return
			}
		}
	}
	near(50, 50, color.RGBA{255, 0, 0, 255})  // the CSS applied
	near(250, 50, color.RGBA{0, 0, 255, 255}) // the picture loaded
	near(350, 250, color.RGBA{255, 255, 255, 255})
	if !strings.Contains(strings.Join(res.Errors, "\n"), "broken on purpose") {
		t.Errorf("console errors: %q", res.Errors)
	}
	if !strings.Contains(strings.Join(res.Failed, "\n"), "/missing.js: 404") {
		t.Errorf("failed requests: %q", res.Failed)
	}

	var targets struct {
		TargetInfos []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"targetInfos"`
	}
	if err := p.conn.Browser().Call(ctx, "Target.getTargets", nil, &targets); err != nil {
		t.Fatal(err)
	}
	for _, tg := range targets.TargetInfos {
		if strings.Contains(tg.URL, RenderSuffix) {
			t.Errorf("the render's tab is still open: %s %s", tg.Type, tg.URL)
		}
	}
	for end := time.Now().Add(20 * time.Second); (tabs.Count() != before || liveRenders() != 0) && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
	}
	if tabs.Count() != before || liveRenders() != 0 {
		t.Errorf("%d tabs (%d before), %d renders live", tabs.Count(), before, liveRenders())
	}
}
