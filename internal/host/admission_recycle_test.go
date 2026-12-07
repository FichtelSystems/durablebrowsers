package host_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestRecycleUnderAFullCapWithALine(t *testing.T) {
	b := setup(t, 1)
	b.set(noIdle) // recycleAfter 1h, never idle
	x := b.open("a", "pa")
	watch := func() func() {
		stop, _, err := b.h.Watch(host.Everywhere(), x.ID, 480, func([]byte) {})
		if err != nil {
			t.Fatal(err)
		}
		return stop
	}
	stop := watch() // watched: never put to sleep for room
	defer func() { stop() }()

	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "w", "pw", 10*time.Hour)
		got <- err
	}()
	b.inLine(1)

	b.later(2 * time.Hour)
	if seen := b.call(x.ID); !seen.Woke || b.count() != 2 {
		t.Fatalf("not recycled: %+v, %d browsers", seen, b.count())
	}
	if live, _ := b.h.LiveCount(); live != 1 {
		t.Errorf("%d live under a cap of 1 after the recycle", live)
	}
	if len(b.h.Line()) != 1 || len(got) != 0 {
		t.Fatalf("the call in line took the recycled session's place: %+v", b.h.Line())
	}
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("the recycled session is %s", state)
	}

	stop()
	stop = watch()
	b.later(2 * time.Hour)
	var failed atomic.Bool
	b.setBefore(func(string) error {
		if failed.CompareAndSwap(false, true) {
			return errors.New("no answer on the pipe")
		}
		return nil
	})
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page, bool) error { return nil }); err == nil {
		t.Fatal("a call whose new browser did not start succeeded")
	}
	if err := within(t, "the call in line", got); err != nil {
		t.Fatalf("the place of the recycle that did not start did not go to the line: %v", err)
	}
	if live, _ := b.h.LiveCount(); live != 1 {
		t.Errorf("%d live under a cap of 1", live)
	}
}
