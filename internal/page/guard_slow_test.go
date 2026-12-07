package page

import (
	"context"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A rule that does not answer within guardWait does not leave the request paused, which would hang the page: the request is failed, never let through unasked.
func TestSlowRuleFailsTheRequest(t *testing.T) {
	old := guardWait
	guardWait = 150 * time.Millisecond
	t.Cleanup(func() { guardWait = old })
	ctx, b, _ := fakePage(t, cdptest.NoFrame)
	rule := Rule{Patterns: []string{"*://slow.test*"}, Refused: func(ctx context.Context, _, _ string) string {
		<-ctx.Done() // a store that does not answer
		return ""    // and then says the request may go: too late
	}}
	if err := Guard(ctx, b.CDP(), rule); err != nil {
		t.Fatal(err)
	}
	b.Request("T0", "http://slow.test/x")
	waitFailed(t, b, 1)
	if n := b.Waiting(); n != 0 {
		t.Errorf("%d requests are still paused", n)
	}
}
