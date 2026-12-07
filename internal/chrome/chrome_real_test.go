package chrome

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

const EnvReal = "DURABLEBROWSERS_REAL_CHROME"

func TestRealLaunch(t *testing.T) {
	if os.Getenv(EnvReal) == "" {
		t.Skip("set " + EnvReal + "=1 to start a real browser")
	}
	// Chrome itself quits on it, so Launch must not pass it on as it is.
	t.Chdir(t.TempDir())
	p, err := Launch(Options{UserDataDir: "profile"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	defer p.Close(ctx)

	var version struct {
		Product string `json:"product"`
	}
	if err := p.Conn.Browser().Call(ctx, "Browser.getVersion", nil, &version); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(version.Product, "Chrome") {
		t.Fatalf("product = %q", version.Product)
	}

	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := p.Conn.Browser().Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		t.Fatal(err)
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := p.Conn.Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		t.Fatal(err)
	}
	page := p.Conn.Session(attached.SessionID)

	loaded := make(chan struct{}, 1)
	page.On("Page.loadEventFired", func(cdp.Event) {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	if err := page.Call(ctx, "Page.enable", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := page.Call(ctx, "Page.navigate", map[string]any{"url": "data:text/html,<title>durable</title><h1>hello</h1>"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-loaded:
	case <-ctx.Done():
		t.Fatal("no load event")
	}
	var eval struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := page.Call(ctx, "Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true}, &eval); err != nil {
		t.Fatal(err)
	}
	if eval.Result.Value != "durable" {
		t.Fatalf("title = %q", eval.Result.Value)
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := page.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 50}, &shot); err != nil {
		t.Fatal(err)
	}
	if len(shot.Data) < 100 {
		t.Fatalf("screenshot of %d bytes", len(shot.Data))
	}

	if err := p.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Exited():
	default:
		t.Fatal("still running after Close")
	}
}
