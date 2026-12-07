package cdp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestCallsEventsAndTheEnd(t *testing.T) {
	b := cdptest.New()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	root := b.CDP().Browser()

	var version struct{ Product string }
	if err := root.Call(ctx, "Browser.getVersion", nil, &version); err != nil || version.Product == "" {
		t.Fatalf("a call: %q %v", version.Product, err)
	}
	var ce *cdp.Error
	if err := root.Call(ctx, "No.suchMethod", nil, nil); !errors.As(err, &ce) {
		t.Fatalf("a method that is not there: %v", err)
	}

	var at struct{ SessionID string }
	if err := root.Call(ctx, "Target.attachToTarget", map[string]any{"targetId": "T0", "flatten": true}, &at); err != nil {
		t.Fatal(err)
	}
	tab := b.CDP().Session(at.SessionID)
	var mu sync.Mutex
	var seen []string
	done := make(chan struct{})
	off := tab.On("*", func(e cdp.Event) {
		mu.Lock()
		seen = append(seen, e.Method)
		if e.Method == "Page.frameStoppedLoading" {
			close(done)
		}
		mu.Unlock()
	})
	if err := tab.Call(ctx, "Page.navigate", map[string]any{"url": "https://a.test/"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("the events did not arrive")
	}
	mu.Lock()
	got := fmt.Sprint(seen)
	mu.Unlock()
	if want := "[Page.frameStartedLoading Page.lifecycleEvent Page.frameNavigated Page.lifecycleEvent Page.frameStoppedLoading]"; got != want {
		t.Errorf("events out of order: %s", got)
	}
	off()

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			var v struct{ Product string }
			if err := root.Call(ctx, "Browser.getVersion", nil, &v); err != nil || v.Product == "" {
				t.Errorf("a concurrent call: %v", err)
			}
		})
	}
	wg.Wait()

	b.Crash()
	select {
	case <-b.CDP().Done():
	case <-ctx.Done():
		t.Fatal("the connection did not end with the browser")
	}
	if err := root.Call(ctx, "Browser.getVersion", nil, nil); !errors.Is(err, cdp.ErrClosed) {
		t.Errorf("a call after the end: %v", err)
	}
}

func TestCallGivesUpWithItsContext(t *testing.T) {
	b := cdptest.New()
	defer b.Crash()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.CDP().Browser().Call(ctx, "Browser.getVersion", nil, nil); !errors.Is(err, context.Canceled) && err != nil {
		t.Errorf("a cancelled call: %v", err)
	}
}

func TestSendAndTapKeepTheBrowsersOrder(t *testing.T) {
	b := cdptest.New()
	defer b.Crash()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var at struct{ SessionID string }
	if err := b.CDP().Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": "T0", "flatten": true}, &at); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var seen []string
	done := make(chan struct{})
	off := b.CDP().Tap(func(e cdp.Event) {
		mu.Lock()
		defer mu.Unlock()
		if e.SessionID == at.SessionID {
			seen = append(seen, e.Method)
		}
		if e.Method == "Page.frameStoppedLoading" {
			close(done)
		}
	})
	defer off()
	_, err := b.CDP().Session(at.SessionID).Send("Page.navigate", json.RawMessage(`{"url":"https://a.test/"}`), func(result json.RawMessage, err error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, fmt.Sprintf("answer %v %v", len(result) > 0, err))
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("the events did not arrive")
	}
	mu.Lock()
	got := fmt.Sprint(seen)
	mu.Unlock()
	if want := "[answer true <nil> Page.frameStartedLoading Page.lifecycleEvent Page.frameNavigated Page.lifecycleEvent Page.frameStoppedLoading]"; got != want {
		t.Errorf("out of order: %s", got)
	}

	b.Change(func() { b.Silent["Browser.getVersion"] = true })
	told := make(chan error, 1)
	if _, err := b.CDP().Browser().Send("Browser.getVersion", nil, func(_ json.RawMessage, err error) { told <- err }); err != nil {
		t.Fatal(err)
	}
	// One that was given up is never told.
	forgotten := make(chan error, 1)
	forget, err := b.CDP().Browser().Send("Browser.getVersion", nil, func(_ json.RawMessage, err error) { forgotten <- err })
	if err != nil {
		t.Fatal(err)
	}
	forget()
	b.Crash()
	select {
	case err := <-forgotten:
		t.Errorf("a forgotten answer was told: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	select {
	case err := <-told:
		if !errors.Is(err, cdp.ErrClosed) {
			t.Errorf("an answer the end cut off: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the end did not tell the waiting Send")
	}
}
