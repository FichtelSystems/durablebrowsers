// Package webtest drives the built page in a real, headless Chrome for the page's own tests: the walk and
// the speed test. It starts Chrome through internal/chrome on a temporary profile and ends it through its
// Process. Only tests import it, and only with DURABLEBROWSERS_REAL_CHROME=1.
package webtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
)

// Built is the folder of a build of the page under the repository's web/ ("dist" or "dist-mock").
// A test fails, not skips, when it is missing: check.sh builds it before it runs them.
func Built(t testing.TB, folder string) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "web", folder)
	if _, err := os.Stat(filepath.Join(dir, "index.html")); err != nil {
		t.Fatalf("the page is not built in web/%s: run `npm run build` and `npm run build:mock` in web/ (%v)", folder, err)
	}
	return dir
}

// Real skips the test unless real browsers are allowed.
func Real(t testing.TB) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") != "1" {
		t.Skip("starts a real Chrome: set DURABLEBROWSERS_REAL_CHROME=1")
	}
}

type Browser struct {
	t    testing.TB
	p    *chrome.Process
	page *cdp.Session
	// Allowed are alerts a fixture shows on purpose, by a part of their text.
	Allowed []string

	mu     sync.Mutex
	errs   []string
	frames map[string][]int // a socket's address: the sizes of the frames it received, in order
	urls   map[string]string
}

// Start starts a headless Chrome of width × height on a temporary profile with one page, and ends it with
// the test.
func Start(t testing.TB, width, height int) *Browser {
	t.Helper()
	Real(t)
	p, err := chrome.Launch(chrome.Options{UserDataDir: t.TempDir(), Width: width, Height: height})
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{t: t, p: p, frames: map[string][]int{}, urls: map[string]string{}}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.Close(ctx); err != nil {
			t.Log(err)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var targets struct {
		TargetInfos []struct{ TargetID, Type string } `json:"targetInfos"`
	}
	if err := p.Conn.Browser().Call(ctx, "Target.getTargets", nil, &targets); err != nil {
		t.Fatal(err)
	}
	target := ""
	for _, ti := range targets.TargetInfos {
		if ti.Type == "page" {
			target = ti.TargetID
		}
	}
	if target == "" {
		t.Fatal("chrome has no page")
	}
	var att struct{ SessionID string }
	if err := p.Conn.Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, &att); err != nil {
		t.Fatal(err)
	}
	b.page = p.Conn.Session(att.SessionID)
	b.listen()
	for _, m := range []string{"Runtime.enable", "Log.enable", "Page.enable", "Network.enable", "Performance.enable"} {
		if err := b.page.Call(ctx, m, nil, nil); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	if err := b.page.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": height, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
		t.Fatal(err)
	}
	return b
}

// listen keeps what the page reports as wrong: console errors, uncaught exceptions, error log entries (a
// refused policy, a failed load), and the sizes of the socket frames it receives.
func (b *Browser) listen() {
	add := func(s string) {
		b.mu.Lock()
		b.errs = append(b.errs, s)
		b.mu.Unlock()
	}
	b.page.On("Runtime.consoleAPICalled", func(e cdp.Event) {
		var v struct {
			Type string
			Args []struct {
				Value       any
				Description string
			}
		}
		_ = json.Unmarshal(e.Params, &v)
		if v.Type != "error" && v.Type != "assert" {
			return
		}
		var parts []string
		for _, a := range v.Args {
			if a.Description != "" {
				parts = append(parts, a.Description)
			} else {
				parts = append(parts, fmt.Sprint(a.Value))
			}
		}
		add("console." + v.Type + ": " + strings.Join(parts, " "))
	})
	b.page.On("Runtime.exceptionThrown", func(e cdp.Event) {
		var v struct {
			ExceptionDetails struct {
				Text      string
				Exception struct{ Description string }
			}
		}
		_ = json.Unmarshal(e.Params, &v)
		add("exception: " + v.ExceptionDetails.Text + " " + v.ExceptionDetails.Exception.Description)
	})
	b.page.On("Log.entryAdded", func(e cdp.Event) {
		var v struct {
			Entry struct{ Level, Source, Text, URL string }
		}
		_ = json.Unmarshal(e.Params, &v)
		if v.Entry.Level == "error" {
			add("log " + v.Entry.Source + ": " + v.Entry.Text + " " + v.Entry.URL)
		}
	})
	b.page.On("Network.webSocketCreated", func(e cdp.Event) {
		var v struct{ RequestID, URL string }
		_ = json.Unmarshal(e.Params, &v)
		b.mu.Lock()
		b.urls[v.RequestID] = v.URL
		b.mu.Unlock()
	})
	b.page.On("Network.webSocketFrameReceived", func(e cdp.Event) {
		var v struct {
			RequestID string
			Response  struct {
				Opcode      int
				PayloadData string
			}
		}
		_ = json.Unmarshal(e.Params, &v)
		b.mu.Lock()
		u := b.urls[v.RequestID]
		b.frames[u] = append(b.frames[u], len(v.Response.PayloadData))
		b.mu.Unlock()
	})
}

// TakeErrors answers what the page reported as wrong since the last call.
func (b *Browser) TakeErrors() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.errs
	b.errs = nil
	return out
}

// Frames answers the sizes of the text frames of every socket whose address contains part, in order.
func (b *Browser) Frames(part string) []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []int
	for u, f := range b.frames {
		if strings.Contains(u, part) {
			out = append(out, f...)
		}
	}
	return out
}

func (b *Browser) ctx(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

// Goto loads an address and waits for its load event.
func (b *Browser) Goto(address string) {
	b.t.Helper()
	ctx, cancel := b.ctx(30 * time.Second)
	defer cancel()
	loaded := make(chan struct{}, 1)
	off := b.page.On("Page.loadEventFired", func(cdp.Event) {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	defer off()
	var nav struct{ ErrorText string }
	if err := b.page.Call(ctx, "Page.navigate", map[string]any{"url": address}, &nav); err != nil {
		b.t.Fatal(err)
	}
	if nav.ErrorText != "" {
		b.t.Fatalf("%s: %s", address, nav.ErrorText)
	}
	select {
	case <-loaded:
	case <-ctx.Done():
		b.t.Fatalf("%s did not load", address)
	}
}

// Eval runs an expression in the page, awaits it when it is a promise, and decodes its value into out.
func (b *Browser) Eval(expr string, out any) error {
	ctx, cancel := b.ctx(20 * time.Second)
	defer cancel()
	var res struct {
		Result struct {
			Value json.RawMessage
		}
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	err := b.page.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true, "userGesture": true}, &res)
	if err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return errors.New(res.ExceptionDetails.Text + " " + res.ExceptionDetails.Exception.Description)
	}
	if out != nil && len(res.Result.Value) > 0 {
		return json.Unmarshal(res.Result.Value, out)
	}
	return nil
}

// Must is Eval that fails the test.
func (b *Browser) Must(expr string, out any) {
	b.t.Helper()
	if err := b.Eval(expr, out); err != nil {
		b.t.Fatalf("%s: %v", expr, err)
	}
}

// Wait polls a boolean expression until it holds; it fails the test with what after d.
func (b *Browser) Wait(expr string, d time.Duration, what string) {
	b.t.Helper()
	end := time.Now().Add(d)
	for {
		var ok bool
		err := b.Eval("!!("+expr+")", &ok)
		if err == nil && ok {
			return
		}
		if time.Now().After(end) {
			b.t.Fatalf("%s: not within %v (%v)", what, d, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Settle waits until the text of the page has not changed for a quarter second, at most d.
func (b *Browser) Settle(d time.Duration) {
	end := time.Now().Add(d)
	last, same := "", 0
	for time.Now().Before(end) {
		var text string
		_ = b.Eval("document.body.innerText", &text)
		if text == last {
			if same++; same >= 5 {
				return
			}
		} else {
			last, same = text, 0
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TaskTime answers the time the page's main thread was busy so far (Performance.getMetrics' TaskDuration).
func (b *Browser) TaskTime() time.Duration {
	b.t.Helper()
	ctx, cancel := b.ctx(10 * time.Second)
	defer cancel()
	var m struct {
		Metrics []struct {
			Name  string
			Value float64
		}
	}
	if err := b.page.Call(ctx, "Performance.getMetrics", nil, &m); err != nil {
		b.t.Fatal(err)
	}
	for _, x := range m.Metrics {
		if x.Name == "TaskDuration" {
			return time.Duration(x.Value * float64(time.Second))
		}
	}
	b.t.Fatal("no TaskDuration in the page's metrics")
	return 0
}

// CPU answers the share of one core the page's main thread used over the window.
func (b *Browser) CPU(window time.Duration) float64 {
	b.t.Helper()
	start, at := b.TaskTime(), time.Now()
	time.Sleep(window)
	return float64(b.TaskTime()-start) / float64(time.Since(at))
}
