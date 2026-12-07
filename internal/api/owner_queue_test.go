package api

import (
	"context"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// Acts leave the queue in the order they came; moves that come at once are one, the newest, and a move after
// an act is kept in its place.
func TestInputQueueKeepsOrderAndThinsMoves(t *testing.T) {
	q := newInputQueue()
	mv := func(x float64) page.OwnerInput { return page.OwnerInput{Kind: "move", X: x} }
	q.push(page.OwnerInput{Kind: "down", X: 0.1}, "t1")
	q.push(mv(0.2), "t1")
	q.push(mv(0.3), "t1") // replaces the move before it
	q.push(page.OwnerInput{Kind: "text", Text: "a"}, "t1")
	q.push(mv(0.4), "t2") // too soon after the first move: dropped
	q.push(page.OwnerInput{Kind: "up", X: 0.5}, "t2")
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var kinds []string
	var xs []float64
	for range 4 {
		a, ok := q.pop(ctx)
		if !ok {
			t.Fatal("the queue gave up")
		}
		kinds, xs = append(kinds, a.in.Kind), append(xs, a.in.X)
	}
	if got := kinds[0] + " " + kinds[1] + " " + kinds[2] + " " + kinds[3]; got != "down move text up" || xs[1] != 0.3 {
		t.Errorf("order %s, move at %v", got, xs[1])
	}
	short, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if a, ok := q.pop(short); ok {
		t.Errorf("a fifth act: %+v", a)
	}
}

func TestInputQueueIsBounded(t *testing.T) {
	q := newInputQueue()
	for range maxQueued + 50 {
		q.push(page.OwnerInput{Kind: "key", Key: "a"}, "t1")
	}
	q.mu.Lock()
	n := len(q.items)
	q.mu.Unlock()
	if n != maxQueued {
		t.Errorf("%d acts wait, want %d", n, maxQueued)
	}
}
