package page

import (
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// A burn is one expression in the daemon's own world, with the time in it as a number: nothing the page said.
func TestBurnRunsFixedCodeOnce(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if err := p.Burn(ctx, 40*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if b.Burned != 1 {
		t.Fatalf("%d burns", b.Burned)
	}
}
