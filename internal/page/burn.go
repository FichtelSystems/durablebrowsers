package page

import (
	"context"
	"fmt"
	"time"
)

// Burn spends d of CPU on the page's main thread, in the daemon's isolated world: the page's scripts neither see it nor can slow it, and what runs is this text with a number in it, never anything the page said.
func (p *Page) Burn(ctx context.Context, d time.Duration) error {
	var w struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	if err := p.s.Call(ctx, "Page.createIsolatedWorld", map[string]any{"frameId": p.frameOf(nil), "worldName": worldName}, &w); err != nil {
		return err
	}
	// "durablebrowsers burn" is what the fake browser knows it by.
	expr := fmt.Sprintf("/* durablebrowsers burn */ { const t = performance.now(); while (performance.now() - t < %d); }", d.Milliseconds())
	return p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "contextId": w.ExecutionContextID}, nil)
}
