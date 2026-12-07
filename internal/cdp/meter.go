package cdp

import (
	"context"
	"sync/atomic"
	"time"
)

// A call sent with Send is not counted, so the daemon's share is never reckoned smaller than it is.
type Meter struct {
	ns    atomic.Int64
	calls atomic.Int64
}

func (m *Meter) Calls() int { return int(m.calls.Load()) }

func (m *Meter) Waited() time.Duration { return time.Duration(m.ns.Load()) }

type meterKey struct{}

func WithMeter(ctx context.Context) (context.Context, *Meter) {
	m := &Meter{}
	return context.WithValue(ctx, meterKey{}, m), m
}

func meterOf(ctx context.Context) *Meter {
	m, _ := ctx.Value(meterKey{}).(*Meter)
	return m
}
