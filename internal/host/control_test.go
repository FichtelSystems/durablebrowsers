package host_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

var agentBy = store.Actor{KeyID: "k_a", Client: "a"}

func (b *bench) callWith(id string, wait time.Duration) <-chan callEnd {
	got := make(chan callEnd, 1)
	go func() {
		var seen host.Seen
		err := b.h.Call(host.WithWait(context.Background(), wait), host.Everywhere(), id, "browser_snapshot", agentBy, func(_ context.Context, _ *page.Page, s host.Seen) error {
			seen = s
			return nil
		})
		got <- callEnd{seen, err}
	}()
	return got
}

type callEnd struct {
	seen host.Seen
	err  error
}

func ended(t *testing.T, got <-chan callEnd) callEnd {
	t.Helper()
	select {
	case e := <-got:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("the call did not end")
		return callEnd{}
	}
}

func TestControlYouHoldsAgentCallsUntilItIsGivenBack(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	if c := b.h.Control(x.ID); c != host.ControlBoth {
		t.Fatalf("the default control is %q", c)
	}
	if err := b.h.SetControl(host.Everywhere(), x.ID, host.ControlYou); err != nil {
		t.Fatal(err)
	}
	got := b.callWith(x.ID, 20*time.Second)
	time.Sleep(100 * time.Millisecond)
	if len(got) != 0 {
		t.Fatal("the call ran while the owner had control")
	}
	if err := b.h.Hands(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page) error { return nil }); err != nil {
		t.Fatalf("the owner's hands while an agent's call waits: %v", err)
	}
	if err := b.h.SetControl(host.Everywhere(), x.ID, host.ControlBoth); err != nil {
		t.Fatal(err)
	}
	e := ended(t, got)
	if e.err != nil || e.seen.WaitedForControl < 80*time.Millisecond {
		t.Fatalf("the call: %v, waited %v", e.err, e.seen.WaitedForControl)
	}
}

func TestControlYouRefusesACallThatWaitedItsTime(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	_ = b.h.SetControl(host.Everywhere(), x.ID, host.ControlYou)
	for name, wait := range map[string]time.Duration{"a short wait": 80 * time.Millisecond, "no wait": 0} {
		start := time.Now()
		e := ended(t, b.callWith(x.ID, wait))
		var ce *host.ControlError
		if !errors.Is(e.err, host.ErrOwnerControl) || !errors.As(e.err, &ce) || !strings.HasPrefix(e.err.Error(), "the owner has control of this session") {
			t.Fatalf("%s: %v", name, e.err)
		}
		if name == "no wait" && time.Since(start) > time.Second {
			t.Errorf("a call without a wait took %v", time.Since(start))
		}
		if name == "a short wait" && (ce.Waited < 80*time.Millisecond || !strings.Contains(e.err.Error(), "waited")) {
			t.Errorf("waited %v: %v", ce.Waited, e.err)
		}
	}
	b.navigate(x.ID, "http://example.test/")
}

func TestControlSurvivesSleepAndIsForgottenOnClose(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	if err := b.h.SetControl(host.Everywhere(), x.ID, host.ControlAgent); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused by the owner"); err != nil {
		t.Fatal(err)
	}
	if c := b.h.Control(x.ID); c != host.ControlAgent {
		t.Errorf("after the sleep the control is %q", c)
	}
	b.call(x.ID)
	if c := b.h.Control(x.ID); c != host.ControlAgent {
		t.Errorf("after the wake the control is %q", c)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, false, "closed"); err != nil {
		t.Fatal(err)
	}
	if c := b.h.Control(x.ID); c != host.ControlBoth {
		t.Errorf("after the close the control is %q", c)
	}
	if err := b.h.SetControl(host.Everywhere(), x.ID, host.ControlYou); !errors.Is(err, host.ErrClosed) {
		t.Errorf("control of a closed session: %v", err)
	}
	if err := b.h.SetControl(host.Everywhere(), x.ID, "nobody"); err == nil {
		t.Error("an unknown control was taken")
	}
}

func TestCloseFreesACallWaitingForControl(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	_ = b.h.SetControl(host.Everywhere(), x.ID, host.ControlYou)
	got := b.callWith(x.ID, 20*time.Second)
	time.Sleep(50 * time.Millisecond)
	if err := b.h.Close(host.Everywhere(), x.ID, false, "closed"); err != nil {
		t.Fatal(err)
	}
	if e := ended(t, got); e.err == nil || errors.Is(e.err, host.ErrOwnerControl) {
		t.Errorf("the call after a close: %v", e.err)
	}
}

func TestOwnerHandsAndAgentCallsRunInArrivalOrder(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	var mu sync.Mutex
	var order []string
	note := func(s string) {
		mu.Lock()
		order = append(order, s)
		mu.Unlock()
	}
	release := make(chan struct{})
	running := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		_ = b.h.Call(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", agentBy, func(context.Context, *page.Page, host.Seen) error {
			close(running)
			<-release
			note("first call")
			return nil
		})
	})
	<-running
	queue := []struct {
		name  string
		owner bool
	}{{"owner 1", true}, {"call 2", false}, {"owner 3", true}, {"call 4", false}, {"owner 5", true}}
	for _, q := range queue {
		wg.Go(func() {
			if q.owner {
				_ = b.h.Hands(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page) error { note(q.name); return nil })
				return
			}
			_ = b.h.Call(context.Background(), host.Everywhere(), x.ID, "browser_snapshot", agentBy, func(context.Context, *page.Page, host.Seen) error { note(q.name); return nil })
		})
		time.Sleep(40 * time.Millisecond)
	}
	close(release)
	wg.Wait()
	want := []string{"first call", "owner 1", "call 2", "owner 3", "call 4", "owner 5"}
	if !slices.Equal(order, want) {
		t.Errorf("order %v, want %v", order, want)
	}
}
