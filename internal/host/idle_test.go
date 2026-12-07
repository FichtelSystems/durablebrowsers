package host_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (b *bench) set(settings string) {
	b.t.Helper()
	if _, err := b.st.UpdateWorkspace(b.ws, "", func(string) (string, error) { return settings, nil }); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) call(id string) host.Seen {
	b.t.Helper()
	var seen host.Seen
	err := b.h.Call(context.Background(), host.Everywhere(), id, "browser_snapshot", store.Actor{KeyID: "k_a", Client: "a"}, func(_ context.Context, _ *page.Page, s host.Seen) error {
		seen = s
		return nil
	})
	if err != nil {
		b.t.Fatalf("call: %v", err)
	}
	return seen
}

func (b *bench) state(id string) (state, reason string) {
	x := b.session(id)
	return x.State, x.Reason
}

func TestIdleSessionHibernatesAndWakes(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	first := b.last()
	storage := [][2]string{{"token", "t-123"}}
	first.Edit("T0", func(tab *cdptest.Tab) { tab.ScrollY, tab.Storage = 2400, storage })

	b.later(9 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("after 9 min without a call: %s", state)
	}
	b.later(time.Minute)
	state, reason := b.state(x.ID)
	if state != store.StateHibernated || reason != "nobody used it for 10m" {
		t.Fatalf("after 10 min without a call: %s (%s)", state, reason)
	}
	select {
	case c := <-first.asked:
		if c.err != nil || !c.deadline {
			t.Errorf("the browser was asked to quit on a context that is %v, with a deadline: %v", c.err, c.deadline)
		}
	default:
		t.Error("the browser was never asked to quit")
	}
	if live, _ := b.h.LiveCount(); live != 0 {
		t.Errorf("%d live after the idle sleep", live)
	}

	b.later(2 * time.Hour)
	seen := b.call(x.ID)
	if !seen.Woke || seen.Slept != 2*time.Hour || seen.Unkept != 0 {
		t.Errorf("the call after the sleep saw %+v, want woke after 2 h", seen)
	}
	tab, ok := b.last().TabAt("https://a.test/inbox")
	if b.last() == first || !ok || tab.ScrollY != 2400 || !slices.Equal(tab.Storage, storage) {
		t.Errorf("woke at %+v (found %v)", tab, ok)
	}
	if _, err := b.st.SavedTab(x.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the saved tab is still kept after the wake: %v", err)
	}
	if again := b.call(x.ID); again.Woke {
		t.Error("the second call after the wake woke it again")
	}
	events, _ := b.st.Events(x.ID, 10)
	var texts []string
	for _, e := range events {
		texts = append(texts, e.Text)
	}
	if all := strings.Join(texts, "\n"); !strings.Contains(all, "hibernated: nobody used it for 10m") || !strings.Contains(all, "woke after 2h0m0s asleep") {
		t.Errorf("the events:\n%s", all)
	}
}

func TestCallKeepsSessionAwake(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	for range 3 {
		b.later(9 * time.Minute)
		b.call(x.ID)
	}
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("a session called every 9 min: %s", state)
	}
	b.later(10 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("10 min after the last call: %s", state)
	}
}

func TestWatchedSessionStaysAwake(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	stop, _, err := b.h.Watch(host.Everywhere(), x.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	b.later(45 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("a watched session after 45 min: %s", state)
	}
	stop()
	stop()
	b.later(9 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("9 min after the viewer left: %s", state)
	}
	b.later(time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("10 min after the viewer left: %s", state)
	}
}

func TestIdleEphemeralSessionCloses(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	b.later(10 * time.Minute)
	state, reason := b.state(x.ID)
	if state != store.StateClosed || reason != "nobody used it for 10m" {
		t.Errorf("an idle ephemeral session: %s (%s)", state, reason)
	}
	if _, err := b.st.SavedTab(x.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an ephemeral session kept a tab: %v", err)
	}
}

// The workspace's idleHibernate is read when it falls due: a longer one, or never, keeps the session
// awake.
func TestIdleFollowsTheSetting(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"idleHibernate": "30m"}}`)
	x := b.open("a", "gitlab")
	b.later(20 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("20 min idle of 30: %s", state)
	}
	b.later(10 * time.Minute)
	if state, reason := b.state(x.ID); state != store.StateHibernated || reason != "nobody used it for 30m" {
		t.Errorf("30 min idle of 30: %s (%s)", state, reason)
	}
}

func TestIdleWaitsForTheCall(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_wait", func(ctx context.Context, _ *page.Page, _ bool) error {
		b.later(15 * time.Minute)
		return ctx.Err()
	})
	if err != nil {
		t.Fatalf("the long call: %v", err)
	}
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Fatalf("right after a long call: %s", state)
	}
	b.later(10 * time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Errorf("10 min after the long call: %s", state)
	}
}
