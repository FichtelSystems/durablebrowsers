package host_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

var askedBy = store.Actor{KeyID: "k_a", Client: "a"}

func (b *bench) await(id, handoff string, wait time.Duration) <-chan string {
	got := make(chan string, 1)
	go func() { got <- b.h.AwaitHandoff(context.Background(), host.Everywhere(), id, handoff, wait) }()
	return got
}

func (b *bench) raise(id, ask string) host.Handoff {
	b.t.Helper()
	hd, err := b.h.RaiseHandoff(host.Everywhere(), id, ask, askedBy)
	if err != nil {
		b.t.Fatalf("raise: %v", err)
	}
	return hd
}

func answer(t *testing.T, got <-chan string) string {
	t.Helper()
	select {
	case s := <-got:
		return s
	case <-time.After(10 * time.Second):
		t.Fatal("the wait did not end")
		return ""
	}
}

// A hand-off asks the owner to act in the page, so a session on Agent opens to Both; You stays You.
func TestHandoffGivesTheOwnerHands(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	if c := b.h.Control(x.ID); c != host.ControlAgent {
		t.Fatalf("before the hand-off: %q", c)
	}
	b.raise(x.ID, "a code")
	if c := b.h.Control(x.ID); c != host.ControlBoth {
		t.Errorf("after the hand-off: %q, want both", c)
	}

	y := b.open("b", "docs")
	if err := b.h.SetControl(host.Everywhere(), y.ID, host.ControlYou); err != nil {
		t.Fatal(err)
	}
	b.raise(y.ID, "a code")
	if c := b.h.Control(y.ID); c != host.ControlYou {
		t.Errorf("a session on You after the hand-off: %q", c)
	}
}

func TestHandoffIsRaisedOnceAndCut(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	hd := b.raise(x.ID, "  sign in\n\tto GitLab "+strings.Repeat("x", 500))
	if !strings.HasPrefix(hd.Ask, "sign in to GitLab xxx") || len([]rune(hd.Ask)) != host.MaxAsk || strings.ContainsAny(hd.Ask, "\n\t") {
		t.Errorf("the ask is %q", hd.Ask)
	}
	if hd.SessionID != x.ID || hd.WorkspaceID != b.ws || hd.Client != "a" || !strings.HasPrefix(hd.ID, "h_") {
		t.Errorf("the hand-off is %+v", hd)
	}
	if again := b.raise(x.ID, "something else"); again.ID != hd.ID || again.Ask != hd.Ask {
		t.Errorf("asked again: %+v, want the same hand-off", again)
	}
	if list := b.h.Handoffs(); len(list) != 1 || list[0].ID != hd.ID {
		t.Errorf("the list: %+v", list)
	}
}

func TestHandoffStillWaitingThenDone(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	hd := b.raise(x.ID, "a code")
	got := b.await(x.ID, hd.ID, 20*time.Second)
	b.step(5*time.Second, "the end of the wait", func() bool { return len(got) == 1 })
	if s := answer(t, got); s != host.HandoffWaiting {
		t.Fatalf("after the wait: %s", s)
	}
	list := b.h.Handoffs()
	if len(list) != 1 || list[0].WaitEndsAt == 0 {
		t.Fatalf("the hand-off after its wait: %+v", list)
	}
	again := b.raise(x.ID, "a code")
	if again.ID != hd.ID {
		t.Fatalf("a later call made %s, not %s", again.ID, hd.ID)
	}
	got = b.await(x.ID, hd.ID, time.Minute)
	waitFor(t, "the call to wait", func() bool { return b.h.Handoffs()[0].WaitEndsAt > list[0].WaitEndsAt })
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone); err != nil {
		t.Fatal(err)
	}
	if s := answer(t, got); s != host.HandoffDone {
		t.Errorf("after Done: %s", s)
	}
	if len(b.h.Handoffs()) != 0 {
		t.Errorf("a hand-off that is done is listed: %+v", b.h.Handoffs())
	}
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone); !errors.Is(err, host.ErrNoHandoff) {
		t.Errorf("Done twice: %v", err)
	}
	if err := b.h.EndHandoff(host.Everywhere(), "s_nothing", host.HandoffDone); !errors.Is(err, host.ErrNoHandoff) {
		t.Errorf("Done on no session: %v", err)
	}
}

func TestHandoffAnswerWaitsForTheNextCall(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	hd := b.raise(x.ID, "a code")
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffCancelled); err != nil {
		t.Fatal(err)
	}
	if len(b.h.Handoffs()) != 0 {
		t.Errorf("a cancelled hand-off is listed")
	}
	again := b.raise(x.ID, "a code")
	if again.ID != hd.ID {
		t.Fatalf("the answer was not kept: %s, not %s", again.ID, hd.ID)
	}
	if s := answer(t, b.await(x.ID, again.ID, time.Minute)); s != host.HandoffCancelled {
		t.Errorf("the next call got %s", s)
	}
	if next := b.raise(x.ID, "another"); next.ID == hd.ID || len(b.h.Handoffs()) != 1 {
		t.Errorf("after it was taken: %+v", next)
	}
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone); err != nil {
		t.Fatal(err)
	}
	b.later(time.Hour)
	if stale := b.raise(x.ID, "a third"); stale.Ask != "a third" {
		t.Errorf("an old answer came back: %+v", stale)
	}
}

func TestHandoffEndsWithTheSession(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	hd := b.raise(x.ID, "a captcha")
	got := b.await(x.ID, hd.ID, time.Minute)
	waitFor(t, "the call to wait", func() bool { return b.h.Handoffs()[0].WaitEndsAt != 0 })
	if err := b.h.Close(host.Everywhere(), x.ID, false, "closed by the test"); err != nil {
		t.Fatal(err)
	}
	if s := answer(t, got); s != host.HandoffClosed {
		t.Errorf("after the close: %s", s)
	}
	if len(b.h.Handoffs()) != 0 {
		t.Errorf("a closed session's hand-off is listed")
	}
	if _, err := b.h.RaiseHandoff(host.Everywhere(), x.ID, "again", askedBy); !errors.Is(err, host.ErrClosed) {
		t.Errorf("a hand-off on a closed session: %v", err)
	}
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone); !errors.Is(err, host.ErrNoHandoff) {
		t.Errorf("Done after the close: %v", err)
	}

	y := b.open("b", "docs")
	b.raise(y.ID, "a code")
	if err := b.h.Close(host.Everywhere(), y.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	if len(b.h.Handoffs()) != 0 {
		t.Errorf("a sleeping session's hand-off is listed")
	}
}

func TestHandoffHoldsNoTurn(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	hd := b.raise(x.ID, "a code")
	got := b.await(x.ID, hd.ID, time.Minute)
	waitFor(t, "the call to wait", func() bool { return b.h.Handoffs()[0].WaitEndsAt != 0 })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.h.Hands(ctx, host.Everywhere(), x.ID, "", func(context.Context, *page.Page) error { return nil }); err != nil {
		t.Fatalf("the owner's hands while a hand-off waits: %v", err)
	}
	b.call(x.ID)
	_ = b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone)
	answer(t, got)
}

func TestHandoffKeepsTheSessionFromIdleSleep(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.raise(x.ID, "a code")
	b.later(3 * time.Hour)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("after 3 h with a hand-off open: %s", state)
	}
	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffCancelled); err != nil {
		t.Fatal(err)
	}
	b.later(9 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("9 min after the hand-off ended: %s", state)
	}
	b.later(time.Minute * 2)
	waitFor(t, "the idle sleep", func() bool { s, _ := b.state(x.ID); return s == store.StateHibernated })
}

// A session with an open hand-off is never put to sleep to make room, where the same session without
// one is.
func TestHandoffKeepsTheSessionFromEviction(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	x := b.open("a", "gitlab")
	b.raise(x.ID, "a code")
	b.later(time.Hour)

	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "c", "docs", time.Minute)
		got <- err
	}()
	b.inLine(1)
	b.step(10*time.Second, "the end of the wait", func() bool { return len(got) == 1 })
	if err := <-got; !errors.Is(err, host.ErrBusy) {
		t.Fatalf("a call for room: %v", err)
	}
	if state, reason := b.state(x.ID); state != store.StateLive {
		t.Fatalf("put to sleep for room with a hand-off open: %s %q", state, reason)
	}

	if err := b.h.EndHandoff(host.Everywhere(), x.ID, host.HandoffDone); err != nil {
		t.Fatal(err)
	}
	b.later(time.Hour)
	if _, err := b.openIn(b.ws, "c", "docs", time.Minute); err != nil {
		t.Fatalf("after the hand-off ended: %v", err)
	}
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("the session after its hand-off: %s", state)
	}
}
