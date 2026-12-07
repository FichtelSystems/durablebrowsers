package page

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestRenderPathRules(t *testing.T) {
	for _, p := range []string{"index.html", "css/site.css", "a b/c%20d.png", "deep/er/x.js", ".well-known/x", "a..b"} {
		if err := CheckRenderPath(p); err != nil {
			t.Errorf("%q refused: %v", p, err)
		}
	}
	for _, p := range []string{"", "/abs.html", `a\b.html`, "../up.html", "a/../b", "a//b", "./a", "a/.", "a/...", "C:x.html", "c:/x", "a?b", "a#b", "a\x00b", strings.Repeat("x", 513)} {
		if err := CheckRenderPath(p); err == nil {
			t.Errorf("%q taken", p)
		}
	}
}

func TestRenderLimits(t *testing.T) {
	many := map[string][]byte{}
	for i := 0; i <= MaxRenderFiles; i++ {
		many[strings.Repeat("a", i+1)+".txt"] = nil
	}
	many["index.html"] = nil
	if err := CheckRenderFiles(many, "index.html"); err == nil || !strings.Contains(err.Error(), "at most 200") {
		t.Errorf("201 files: %v", err)
	}
	big := map[string][]byte{"index.html": make([]byte, MaxRenderBytes/2+1), "b.bin": make([]byte, MaxRenderBytes/2)}
	if err := CheckRenderFiles(big, "index.html"); err == nil || !strings.Contains(err.Error(), "10 MB") {
		t.Errorf("over 10 MB: %v", err)
	}
	if err := CheckRenderFiles(map[string][]byte{"a.html": nil}, "index.html"); err == nil || !strings.Contains(err.Error(), "entry") {
		t.Errorf("no entry: %v", err)
	}
	if err := CheckRenderFiles(map[string][]byte{"index.html": nil, "../x": nil}, "index.html"); err == nil {
		t.Error("a path out of the folder was taken")
	}
}

// renderTabs is a session's tabs in a fake browser whose guard lets everything through.
func renderTabs(t *testing.T) (context.Context, *cdptest.Browser, *Tabs) {
	t.Helper()
	ctx, b, tabs := fakeTabs(t)
	rule := Rule{Patterns: []string{"http://*", "https://*"}, Refused: func(context.Context, string, string) string { return "" }}
	if err := Guard(ctx, b.CDP(), rule); err != nil {
		t.Fatal(err)
	}
	return ctx, b, tabs
}

var renderFiles = map[string][]byte{
	"index.html":    []byte(`<!doctype html><link rel=stylesheet href=style.css><div class=box></div>`),
	"style.css":     []byte(`.box{background:#f00}`),
	"img/pixel.png": {0x89, 'P', 'N', 'G'},
}

// fulfilled is what the guard answered a request with, by the request's address, from what the fake was sent.
type answer struct {
	Status  int `json:"responseCode"`
	Headers []struct {
		Name, Value string
	} `json:"responseHeaders"`
	Body string `json:"body"`
}

func (a answer) header(name string) string {
	for _, h := range a.Headers {
		if h.Name == name {
			return h.Value
		}
	}
	return ""
}

func waitAnswer(t *testing.T, b *cdptest.Browser, n int) answer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var got []answer
		for _, s := range b.Sent() {
			if params, ok := strings.CutPrefix(s, "Fetch.fulfillRequest "); ok {
				var a answer
				if err := json.Unmarshal([]byte(params), &a); err != nil {
					t.Fatal(err)
				}
				got = append(got, a)
			}
		}
		if len(got) >= n {
			return got[n-1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("fewer than %d requests fulfilled", n)
	return answer{}
}

func TestRenderServesItsFilesToItsSessionOnly(t *testing.T) {
	ctx, b, tabs := renderTabs(t)
	res, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Keep: true, Width: 400, Height: 300})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tab != "t2" || tabs.Selected().TabID() != "t2" || len(res.Picture) == 0 {
		t.Fatalf("kept tab %q, selected %q, %d bytes of picture", res.Tab, tabs.Selected().TabID(), len(res.Picture))
	}
	if v := tabs.Selected().Viewport(); v.Width != 400 || v.Height != 300 {
		t.Errorf("the tab's size is %dx%d", v.Width, v.Height)
	}
	if len(b.Fulfilled) != 1 || !strings.HasSuffix(b.Fulfilled[0], RenderSuffix+"/index.html") {
		t.Fatalf("the entry was not answered by the guard: %q", b.Fulfilled)
	}
	origin := strings.TrimSuffix(b.Fulfilled[0], "index.html")
	if !strings.HasPrefix(origin, "https://r-") {
		t.Fatalf("origin %q", origin)
	}
	if a := waitAnswer(t, b, 1); a.Status != 200 || a.header("Content-Type") != "text/html; charset=utf-8" || a.header("Cache-Control") != "no-store" {
		t.Errorf("the entry: %+v", a)
	}
	target := tabs.Selected().TargetID()

	b.RequestOfType(target, origin+"style.css", "Stylesheet")
	if a := waitAnswer(t, b, 2); a.Status != 200 || a.header("Content-Type") != "text/css; charset=utf-8" || a.Body != "LmJveHtiYWNrZ3JvdW5kOiNmMDB9" {
		t.Errorf("style.css: %+v", a)
	}
	b.RequestOfType(target, origin+"img/pixel.png", "Image")
	if a := waitAnswer(t, b, 3); a.Status != 200 || a.header("Content-Type") != "image/png" {
		t.Errorf("the picture: %+v", a)
	}
	b.RequestOfType(target, origin+"favicon.ico", "Other")
	waitAnswer(t, b, 4)
	b.RequestOfType(target, origin+"nope.png", "Image")
	if a := waitAnswer(t, b, 5); a.Status != 404 {
		t.Errorf("a path not given: %+v", a)
	}
	// The session's other tab is the session's too.
	b.RequestOfType("T0", origin+"style.css", "Stylesheet")
	waitAnswer(t, b, 6)

	// A frame no tab of the session holds (another session's) is refused, as is a host no render has.
	b.RequestInFrame(target, "ELSEWHERE", origin+"style.css")
	b.RequestOfType(target, "https://r-0000000000000000"+RenderSuffix+"/index.html", "Document")
	b.RequestOfType(target, "http://"+strings.TrimPrefix(origin, "https://")+"style.css", "Stylesheet")
	waitFailed(t, b, 3)

	_, failed := tabs.Selected().renderTrouble(rendersOf(t, tabs.Selected()))
	if all := strings.Join(failed, "\n"); !strings.Contains(all, "/nope.png: 404") || strings.Contains(all, "favicon") {
		t.Errorf("the path not given is not told: %q", failed)
	}

	// Closing the tab drops the files.
	if _, err := tabs.Close(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	b.RequestOfType("T0", origin+"style.css", "Stylesheet")
	waitFailed(t, b, 4)
}

func rendersOf(t *testing.T, p *Page) *rendering {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.renders) != 1 {
		t.Fatalf("the tab holds %d renders", len(p.renders))
	}
	return p.renders[0]
}

func liveRenders() int {
	n := 0
	renders.Range(func(any, any) bool { n++; return true })
	return n
}

func TestRenderClosesItsTab(t *testing.T) {
	ctx, b, tabs := renderTabs(t)
	before := tabs.Selected().Viewport()
	live := liveRenders()
	res, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Width: 500, Height: 500, FullPage: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tab != "" || len(res.Picture) == 0 || !strings.Contains(res.Title, RenderSuffix) {
		t.Errorf("tab %q, %d bytes, title %q", res.Tab, len(res.Picture), res.Title)
	}
	if n := len(b.Tabs()); n != 1 || tabs.Count() != 1 || tabs.Selected().TabID() != "t1" {
		t.Errorf("%d tabs in the browser, %d in the session, on %s", n, tabs.Count(), tabs.Selected().TabID())
	}
	if v := tabs.Selected().Viewport(); v != before {
		t.Errorf("the session's tab took the render's size: %+v, was %+v", v, before)
	}
	if n := liveRenders(); n != live {
		t.Errorf("%d renders live, %d before", n, live)
	}
	// Another entry and a delay; and calls that are refused before a tab opens.
	if _, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Entry: "style.css", Delay: 20 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if _, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Entry: "missing.html"}); err == nil {
		t.Error("an entry not given was taken")
	}
	if _, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Width: 50}); err == nil {
		t.Error("a width of 50 was taken")
	}
	if n := len(b.Tabs()); n != 1 {
		t.Errorf("%d tabs left", n)
	}
}

// A session that ends (its tabs detached) drops a kept render's files.
func TestRenderEndsWithItsSession(t *testing.T) {
	ctx, _, tabs := renderTabs(t)
	live := liveRenders()
	if _, err := tabs.Render(ctx, RenderRequest{Files: renderFiles, Keep: true}); err != nil {
		t.Fatal(err)
	}
	if liveRenders() != live+1 {
		t.Fatal("the kept render is not live")
	}
	tabs.Detach()
	if liveRenders() != live {
		t.Error("the render outlived its session")
	}
}
