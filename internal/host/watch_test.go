package host_test

import (
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestViewerThatDoesNotKeepAwake(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	stop, gone, err := b.h.WatchAs(host.Everywhere(), x.ID, 480, false, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	b.later(10 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Fatalf("a session with only a view link's viewer, 10 min idle: %s", state)
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Error("the viewer was not told the session sleeps")
	}
}

func TestViewerThatDoesNotKeepAwakeIsNoBarToRoom(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	a := b.open("a", "pa")
	stop, _, err := b.h.WatchAs(host.Everywhere(), a.ID, 480, false, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	b.later(time.Hour)
	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "b", "pb", 10*time.Minute)
		got <- err
	}()
	b.step(5*time.Second, "the waiting open", func() bool { return len(got) == 1 })
	if err := <-got; err != nil {
		t.Fatalf("the waiting open: %v", err)
	}
	if state, reason := b.state(a.ID); state != store.StateHibernated || !strings.Contains(reason, "make room") {
		t.Errorf("the session a view link watched: %s %q", state, reason)
	}
}
