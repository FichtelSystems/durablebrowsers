package cdp_test

import (
	"context"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestMeterCountsTheCallsOfItsContext(t *testing.T) {
	b := cdptest.New()
	defer b.Crash()
	root := b.CDP().Browser()
	ctx, m := cdp.WithMeter(context.Background())
	if err := root.Call(context.Background(), "Browser.getVersion", nil, nil); err != nil {
		t.Fatal(err)
	}
	if m.Calls() != 0 || m.Waited() != 0 {
		t.Errorf("a call outside the context was counted: %d, %s", m.Calls(), m.Waited())
	}
	if err := root.Call(ctx, "Browser.getVersion", nil, nil); err != nil {
		t.Fatal(err)
	}
	if m.Calls() != 1 {
		t.Fatalf("a call under the context: %d counted", m.Calls())
	}
	if err := root.Call(ctx, "No.suchMethod", nil, nil); err == nil {
		t.Fatal("a method that is not there answered")
	}
	if m.Calls() != 2 {
		t.Errorf("a refused call was not counted: %d", m.Calls())
	}
}
