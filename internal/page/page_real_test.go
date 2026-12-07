package page

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// realPage starts a real browser on a temporary profile folder with one tab attached, and ends the browser with the test.
func realPage(t *testing.T) (context.Context, *Page) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	b, err := chrome.Launch(chrome.Options{UserDataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close(context.Background()) })
	var tg struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Conn.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &tg); err != nil {
		t.Fatal(err)
	}
	p, err := Attach(ctx, b.Conn, tg.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, p
}

// refOf is the ref on the first line of a snapshot that has text.
func refOf(t *testing.T, snap Snapshot, text string) string {
	t.Helper()
	for _, l := range strings.Split(snap.Text, "\n") {
		if strings.Contains(l, text) {
			i := strings.Index(l, "[ref=")
			if i < 0 {
				t.Fatalf("no ref on %q", l)
			}
			return l[i+5 : i+5+strings.Index(l[i+5:], "]")]
		}
	}
	t.Fatalf("no line with %q in\n%s", text, snap.Text)
	return ""
}

// TestRealPages reads every page of the fixture site as a snapshot: one test for each row of fixture.Pages.
func TestRealPages(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	for _, want := range fixture.Pages {
		t.Run("page"+want.Path, func(t *testing.T) {
			if _, err := p.Navigate(ctx, site.URL+want.Path); err != nil {
				t.Fatal(err)
			}
			if _, title, err := p.Info(ctx); err != nil || title != want.Title {
				t.Errorf("title %q, %v; want %q", title, err, want.Title)
			}
			snap, err := p.Snapshot(ctx, SnapshotOptions{})
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range want.Snapshot {
				if !strings.Contains(snap.Text, line) {
					t.Errorf("the snapshot lacks %q:\n%s", line, snap.Text)
				}
			}
			for _, line := range fixture.Absent[want.Path] {
				if strings.Contains(snap.Text, line) {
					t.Errorf("the snapshot shows what the page hides, %q:\n%s", line, snap.Text)
				}
			}
		})
	}
}

// TestRealPage reads and operates the fixture's login form on a real browser.
func TestRealPage(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/login"); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("snapshot:\n%s", snap.Text)
	ref := func(line string) string { return refOf(t, snap, line) }

	user := ref(`textbox "Username"`)
	if _, _, err := p.Type(ctx, user, "wrong", false, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Type(ctx, user, "dw", true, false); err != nil {
		t.Fatal(err)
	}
	again, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(again.Text, `[ref=`+user+`]: dw`) {
		t.Errorf("the typed text or the ref did not hold:\n%s", again.Text)
	}
	desc, navigated, err := p.Click(ctx, ref(`button "Sign in"`))
	if err != nil {
		t.Fatal(err)
	}
	if desc != `button "Sign in"` || !navigated {
		t.Errorf("click: %q, navigated %v", desc, navigated)
	}
	url, title, err := p.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if title != "Account" || !strings.HasSuffix(url, "/account") {
		t.Errorf("after the click: %q at %s", title, url)
	}
	if after, err := p.Snapshot(ctx, SnapshotOptions{}); err != nil || !strings.Contains(after.Text, `heading "Signed in as dw"`) {
		t.Errorf("the cookie did not reach the account: %v\n%s", err, after.Text)
	}
	if _, _, err := p.Click(ctx, user); err == nil || !strings.Contains(err.Error(), "new snapshot") {
		t.Errorf("a ref of the page before: %v", err)
	}
	shot, err := p.Screenshot(ctx, true)
	if err != nil || len(shot) < 500 {
		t.Errorf("screenshot: %d bytes, %v", len(shot), err)
	}

	frames := make(chan int, 16)
	stop := p.Watch(480, func(jpeg []byte) {
		select {
		case frames <- len(jpeg):
		default:
		}
	})
	var size struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "innerWidth + 'x' + innerHeight"}, &size); err != nil || size.Result.Value != fmt.Sprintf("%dx%d", ViewWidth, ViewHeight) {
		t.Errorf("the page's size: %q, %v", size.Result.Value, err)
	}
	select {
	case n := <-frames:
		if n < 500 {
			t.Errorf("a frame of %d bytes", n)
		}
	case <-time.After(10 * time.Second):
		t.Error("no frame")
	}
	stop()
}

// TestRealSPA clicks through a single-page app: the address and the title change without a page load, and the snapshot follows.
func TestRealSPA(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/spa"); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, navigated, err := p.Click(ctx, refOf(t, snap, `link "About"`)); err != nil {
		t.Fatal(err)
	} else {
		t.Logf("navigated: %v", navigated)
	}
	url, title, err := p.Info(ctx)
	if err != nil || title != "App: About" || !strings.HasSuffix(url, "/spa/about") {
		t.Errorf("after the route changed: %q at %s, %v", title, url, err)
	}
	if after, err := p.Snapshot(ctx, SnapshotOptions{}); err != nil || !strings.Contains(after.Text, `heading "About"`) {
		t.Errorf("the snapshot did not follow the route: %v\n%s", err, after.Text)
	}
	if n := len(site.Hits()); n != 1 {
		t.Errorf("the app loaded %d pages: %v", n, site.Hits())
	}
}

// TestRealMenu opens a menu whose items fade in.
func TestRealMenu(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/menu"); err != nil {
		t.Fatal(err)
	}
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(snap.Text, "Profile") {
		t.Errorf("the closed menu is in the snapshot:\n%s", snap.Text)
	}
	if _, _, err := p.Click(ctx, refOf(t, snap, `button "Options"`)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond) // the transition
	open, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Profile", "Billing"} {
		if !strings.Contains(open.Text, want) {
			t.Errorf("the open menu lacks %q:\n%s", want, open.Text)
		}
	}
	if _, navigated, err := p.Click(ctx, refOf(t, open, "Billing")); err != nil || !navigated {
		t.Errorf("click on an item: navigated %v, %v", navigated, err)
	}
	if _, title, _ := p.Info(ctx); title != "Billing" {
		t.Errorf("the item led to %q", title)
	}
}

// TestRealList reads a list longer than one snapshot, page by page.
func TestRealList(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/list"); err != nil {
		t.Fatal(err)
	}
	first, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.More == 0 || !strings.Contains(first.Text, `link "Item 1"`) || strings.Contains(first.Text, fmt.Sprintf(`link "Item %d"`, fixture.ListLength)) {
		t.Fatalf("the first part: %d more lines, %d characters", first.More, len(first.Text))
	}
	last := first
	for last.More > 0 {
		if last, err = p.Snapshot(ctx, SnapshotOptions{Offset: last.Next}); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(last.Text, fmt.Sprintf(`link "Item %d"`, fixture.ListLength)) {
		t.Errorf("the last part lacks the last item:\n%.300s", last.Text)
	}
}

// TestRealSlowPage is a server that never answers. It must not hold a call, and the page's address stays the one it shows: a session that is put to sleep meanwhile must not come back to a page that never arrived.
func TestRealSlowPage(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>Here</title><h1>Here</h1>`)
	}))
	defer srv.Close()
	defer close(release)

	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	here := func(when string) {
		t.Helper()
		url, title, err := p.Info(ctx)
		if err != nil || url != srv.URL+"/" || title != "Here" {
			t.Errorf("%s the page is %q at %s, %v", when, title, url, err)
		}
	}
	here("after it loaded")

	// While a server is silent Chrome answers no call that reads the page. Whoever gives up, the page from before must be readable at once.
	readable := func(when string) {
		t.Helper()
		here(when)
		soon, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		snap, err := p.Snapshot(soon, SnapshotOptions{})
		if err != nil || !strings.Contains(snap.Text, `heading "Here"`) {
			t.Errorf("%s the page from before cannot be read: %v: %q", when, err, snap.Text)
		}
	}

	// A caller that gives up.
	short, giveUp := context.WithTimeout(ctx, 500*time.Millisecond)
	_, err := p.Navigate(short, srv.URL+"/slow")
	giveUp()
	if err == nil {
		t.Error("a navigation whose caller gave up returned no error")
	}
	readable("after the caller gave up")

	// A caller that waits: the page's own wait ends the call.
	defer func(d time.Duration) { navigateWait = d }(navigateWait)
	navigateWait = time.Second
	began := time.Now()
	_, err = p.Navigate(ctx, srv.URL+"/slow")
	if err == nil || !strings.Contains(err.Error(), "no answer from the server") || time.Since(began) > 10*time.Second {
		t.Errorf("a navigation to a silent server: %v, after %v", err, time.Since(began).Round(time.Millisecond))
	}
	readable("after the wait ended")

	// And the page goes on to a server that answers.
	navigateWait = 30 * time.Second
	if _, err := p.Navigate(ctx, srv.URL+"/again"); err != nil {
		t.Errorf("a navigation after the silent one: %v", err)
	}
	if url, _, _ := p.Info(ctx); url != srv.URL+"/again" {
		t.Errorf("after the silent one the page is at %s", url)
	}
}

// TestRealViewport gives a real page a phone's size, takes it at three sizes in one picture, and checks that the size comes back.
func TestRealViewport(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><meta name="viewport" content="width=device-width"><title>Sized</title><h1>Sized</h1>`)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	b, err := chrome.Launch(chrome.Options{UserDataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close(ctx)
	var tg struct {
		TargetID string `json:"targetId"`
	}
	if err := b.Conn.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &tg); err != nil {
		t.Fatal(err)
	}
	p, err := Attach(ctx, b.Conn, tg.TargetID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Navigate(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	size := func(want Viewport) {
		t.Helper()
		w, h, err := p.Size(ctx)
		if err != nil || w != want.Width || h != want.Height {
			t.Errorf("the page reports %dx%d, %v; want %dx%d", w, h, err, want.Width, want.Height)
		}
	}
	size(DefaultViewport)
	phone := Viewport{Width: 393, Height: 852, Scale: 3, Touch: true, Mobile: true,
		UserAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15"}
	if err := p.SetViewport(ctx, phone); err != nil {
		t.Fatal(err)
	}
	size(phone)
	sheet, err := p.Looks(ctx, []Look{
		{Label: "Desktop 1440x900", View: DefaultViewport},
		{Label: "Laptop 1536x864", View: Viewport{Width: 1536, Height: 864, Scale: 1.25}},
		{Label: "iPhone 15 393x852", View: phone},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet) < 1000 {
		t.Errorf("the sheet is %d bytes", len(sheet))
	}
	size(phone) // put back
	if got := p.Viewport(); got != phone {
		t.Errorf("the page's size after the sheet is %+v", got)
	}
}
