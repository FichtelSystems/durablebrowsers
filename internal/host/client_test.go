package host_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (b *bench) later(d time.Duration) { b.clock.Advance(d) }

func (b *bench) use(by store.Actor) (host.Opened, host.Seen) {
	b.t.Helper()
	o, err := b.h.Use(context.Background(), host.UseRequest{WorkspaceID: b.ws, By: by, Create: true})
	if err != nil {
		b.t.Fatalf("use: %v", err)
	}
	var seen host.Seen
	if err := b.h.Call(context.Background(), host.Everywhere(), o.ID, "browser_snapshot", by, func(_ context.Context, _ *page.Page, s host.Seen) error {
		seen = s
		return nil
	}); err != nil {
		b.t.Fatalf("call: %v", err)
	}
	return o, seen
}

func TestCurrentSessionLastsCurrentFor(t *testing.T) {
	b := setup(t, 4)
	a := store.Actor{KeyID: "k_a", Client: "a"}
	opened, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: a.KeyID, Client: a.Client, Profile: "gitlab"})
	if err != nil || !opened.New {
		t.Fatalf("open: %+v %v", opened, err)
	}

	b.later(29 * time.Minute)
	if o, _ := b.use(a); o.ID != opened.ID || o.New {
		t.Fatalf("a call within currentFor: %s new=%v, want %s", o.ID, o.New, opened.ID)
	}
	if err := b.h.Close(host.Everywhere(), opened.ID, true, "idle"); err != nil {
		t.Fatal(err)
	}
	b.later(29 * time.Minute)
	o, seen := b.use(a)
	if o.ID != opened.ID || !seen.Woke {
		t.Fatalf("a call within currentFor of the last one, asleep: %s woke=%v", o.ID, seen.Woke)
	}
	if err := b.h.Close(host.Everywhere(), opened.ID, true, "idle"); err != nil {
		t.Fatal(err)
	}
	launches := len(b.browsers)

	b.later(31 * time.Minute)
	o, seen = b.use(a)
	if o.ID == opened.ID || !o.New || o.ProfileID != "" || seen.Woke {
		t.Fatalf("a call after currentFor: %+v woke=%v, want a new ephemeral session", o.Session, seen.Woke)
	}
	if x := b.session(opened.ID); x.State != store.StateHibernated {
		t.Errorf("the profile's session after currentFor: %s", x.State)
	}
	if len(b.browsers) != launches+1 {
		t.Errorf("%d browsers started for one new tab", len(b.browsers)-launches)
	}

	if cur, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); err != nil || cur.ID != o.ID {
		t.Errorf("the current session: %+v %v", cur, err)
	}
	b.h.Release(b.ws, a, o.ID)
	if _, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after the release: %v", err)
	}
	if _, err := b.h.Use(context.Background(), host.UseRequest{WorkspaceID: b.ws, By: a}); !errors.Is(err, host.ErrNoBrowser) {
		t.Errorf("a call that may not open one, with none: %v", err)
	}
}

func TestStaleCurrentSessionStaysGone(t *testing.T) {
	b := setup(t, 4)
	a := store.Actor{KeyID: "k_a", Client: "a"}
	mine := b.open("a", "gitlab")
	other := b.open("b", "docs")
	b.later(31 * time.Minute)
	if err := b.h.Call(context.Background(), host.Everywhere(), other.ID, "browser_snapshot", a, func(context.Context, *page.Page, host.Seen) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a stale current session came back after a call on another: %v", err)
	}
	if o, _ := b.use(a); o.ID == mine.ID || o.ID == other.ID {
		t.Errorf("the call went to %s", o.ID)
	}
}

func TestAlsoUsedBy(t *testing.T) {
	b := setup(t, 4)
	one := store.Actor{KeyID: "k", Client: "w", Agent: "claude-code"}
	two := store.Actor{KeyID: "k", Client: "w", Agent: "codex"}
	x, seen := b.use(one)
	if !seen.Other.Zero() {
		t.Errorf("the first call: %+v", seen)
	}
	if _, seen = b.use(one); !seen.Other.Zero() {
		t.Errorf("the same caller again: %+v", seen)
	}
	b.later(12 * time.Second)
	y, seen := b.use(two)
	if y.ID != x.ID {
		t.Fatalf("one key and one label have two sessions: %s %s", x.ID, y.ID)
	}
	if seen.Other != one || seen.Ago != 12*time.Second {
		t.Errorf("the second program: %+v", seen)
	}
	if _, seen = b.use(one); seen.Other != two {
		t.Errorf("the first program after the second: %+v", seen)
	}
}

func TestCurrentSessionIsPerProject(t *testing.T) {
	b := setup(t, 4)
	one := store.Actor{KeyID: "k", Client: "claude-code", Agent: "claude-code", ProjectID: "pj_one"}
	two := store.Actor{KeyID: "k", Client: "claude-code", Agent: "claude-code", ProjectID: "pj_two"}
	none := store.Actor{KeyID: "k", Client: "claude-code"}
	x, _ := b.use(one)
	y, seen := b.use(two)
	if !x.New || !y.New || x.ID == y.ID {
		t.Fatalf("two projects: %s new=%v, %s new=%v, want two new sessions", x.ID, x.New, y.ID, y.New)
	}
	if !seen.Other.Zero() {
		t.Errorf("the second project was told of the first: %+v", seen.Other)
	}
	if got := b.session(y.ID); got.ProjectID != "pj_two" {
		t.Errorf("the second session's project: %q", got.ProjectID)
	}
	b.later(time.Minute)
	if again, seen := b.use(one); again.ID != x.ID || again.New || !seen.Other.Zero() {
		t.Errorf("the first project again: %s new=%v other=%+v, want %s", again.ID, again.New, seen.Other, x.ID)
	}
	if again, _ := b.use(two); again.ID != y.ID {
		t.Errorf("the second project again: %s, want %s", again.ID, y.ID)
	}
	z, _ := b.use(none)
	if !z.New || z.ID == x.ID || z.ID == y.ID {
		t.Fatalf("no project: %s new=%v", z.ID, z.New)
	}
	if again, _ := b.use(none); again.ID != z.ID {
		t.Errorf("no project again: %s, want %s", again.ID, z.ID)
	}

	b.h.Release(b.ws, two, y.ID)
	if _, err := b.h.Current(b.ws, two); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the second project after it let go: %v", err)
	}
	if cur, err := b.h.Current(b.ws, one); err != nil || cur.ID != x.ID {
		t.Errorf("the first project after the second let go: %+v %v", cur, err)
	}

	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: two.KeyID, Client: two.Client, Agent: two.Agent, ProjectID: two.ProjectID, Session: x.ID})
	if err != nil || o.From.ProjectID != "pj_one" {
		t.Fatalf("the takeover: %+v %v", o, err)
	}
	if _, err := b.h.Current(b.ws, one); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the first project after the takeover: %v", err)
	}
	if cur, err := b.h.Current(b.ws, two); err != nil || cur.ID != x.ID {
		t.Errorf("the second project after the takeover: %+v %v", cur, err)
	}
	events, _ := b.st.Events(x.ID, 20)
	found := false
	for _, e := range events {
		found = found || e.Text == "taken over by k claude-code in pj_two from k claude-code in pj_one"
	}
	if !found {
		t.Errorf("no event of the takeover naming the projects in %+v", events)
	}
}

func TestTakeoverMovesTheCurrentSession(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Agent: "codex", Session: x.ID})
	if err != nil || o.From.Client != "a" || o.New {
		t.Fatalf("the takeover: %+v %v", o, err)
	}
	if got := b.session(x.ID); got.Agent != "codex" {
		t.Errorf("the holder's agent: %q", got.Agent)
	}
	if _, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the former holder's current session: %v", err)
	}
	events, _ := b.st.Events(x.ID, 20)
	found := false
	for _, e := range events {
		found = found || e.Text == "taken over by k_b b from k_a a"
	}
	if !found {
		t.Errorf("no event of the takeover in %+v", events)
	}
}

func TestFirstCallsAtOnceOpenOneSession(t *testing.T) {
	b := setup(t, 4)
	b.setBefore(func(string) error { time.Sleep(100 * time.Millisecond); return nil })
	a := store.Actor{KeyID: "k_a", Client: "a"}
	ids := make([]string, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			o, err := b.h.Use(context.Background(), host.UseRequest{WorkspaceID: b.ws, By: a, Create: true})
			if err == nil {
				err = b.h.Call(context.Background(), host.Everywhere(), o.ID, "browser_snapshot", a, func(context.Context, *page.Page, host.Seen) error { return nil })
			}
			ids[i], errs[i] = o.ID, err
		})
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("the calls: %v, %v", errs[0], errs[1])
	}
	if ids[0] != ids[1] {
		t.Errorf("one client has two sessions: %s %s", ids[0], ids[1])
	}
	if open, _ := b.st.OpenSessions(b.ws); len(open) != 1 {
		t.Errorf("%d open sessions", len(open))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.browsers) != 1 {
		t.Errorf("%d browsers started", len(b.browsers))
	}
}

func TestFailedFirstCallLeavesNoCurrentSession(t *testing.T) {
	b := setup(t, 4)
	b.setBefore(func(string) error { return errors.New("no answer on the pipe") })
	a := store.Actor{KeyID: "k_a", Client: "a"}
	if _, err := b.h.Use(context.Background(), host.UseRequest{WorkspaceID: b.ws, By: a, Create: true}); err == nil {
		t.Fatal("a launch that failed opened a session")
	}
	if _, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after the failed start: %v", err)
	}
	b.setBefore(nil)
	if o, _ := b.use(a); !o.New {
		t.Errorf("the next call did not open a new browser: %+v", o.Session)
	}
}

func TestLongCallKeepsItsSession(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"idleHibernate": "1h"}}`)
	a := store.Actor{KeyID: "k_a", Client: "a"}
	first, _ := b.use(a)
	b.later(29 * time.Minute)
	o, err := b.h.Use(context.Background(), host.UseRequest{WorkspaceID: b.ws, By: a, Create: true})
	if err != nil || o.ID != first.ID {
		t.Fatalf("within currentFor: %+v %v", o.Session, err)
	}
	err = b.h.Call(context.Background(), host.Everywhere(), o.ID, "browser_wait", a, func(context.Context, *page.Page, host.Seen) error {
		b.later(2 * time.Minute)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if cur, err := b.h.Current(b.ws, store.Actor{KeyID: "k_a", Client: "a"}); err != nil || cur.ID != first.ID {
		t.Errorf("the client lost the session its call ran on: %+v %v", cur, err)
	}
}
