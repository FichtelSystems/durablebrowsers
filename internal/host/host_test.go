package host_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type browser struct {
	*cdptest.Browser
	asked chan closing
	hold  chan struct{}
}

type closing struct {
	err      error
	deadline bool
}

func (b *browser) Close(ctx context.Context) error {
	_, deadline := ctx.Deadline()
	select {
	case b.asked <- closing{ctx.Err(), deadline}:
	default:
	}
	if b.hold != nil {
		<-b.hold
	}
	return b.Browser.Close(ctx)
}

type bench struct {
	t     *testing.T
	h     *host.Host
	st    *store.Store
	ws    string
	clock *host.FakeClock

	mu       sync.Mutex
	browsers []*browser
	before   func(dir string) error
	// silent are the methods the browsers launched from now on never answer.
	silent []string
	fail   map[string]string
	hold   chan struct{}
}

func setup(t *testing.T, maxLive int) *bench {
	t.Helper()
	return setupWith(t, maxLive, t.TempDir(), nil)
}

func setupWith(t *testing.T, maxLive int, dir string, tune func(*host.Config)) *bench {
	t.Helper()
	b := &bench{t: t}
	b.clock = host.NewFakeClock(time.Now())
	var err error
	if b.st, err = store.Open(filepath.Join(dir, "test.db")); err != nil {
		t.Fatal(err)
	}
	ws, err := b.st.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	b.ws = ws.ID
	cfg := host.Config{Addresses: testRule{}, Store: b.st, DataDir: dir, MaxLive: maxLive, Launch: b.launch, Clock: b.clock}
	if tune != nil {
		tune(&cfg)
	}
	b.h, err = host.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		b.h.Shutdown()
		b.st.Close()
	})
	return b
}

func (b *bench) launch(dir string) (host.Browser, error) {
	b.mu.Lock()
	before, silent, fail, hold := b.before, b.silent, b.fail, b.hold
	b.mu.Unlock()
	if before != nil {
		if err := before(dir); err != nil {
			return nil, err
		}
	}
	fb := &browser{Browser: cdptest.New(), asked: make(chan closing, 1), hold: hold}
	for _, method := range silent {
		fb.Silent[method] = true
	}
	for method, msg := range fail {
		fb.Fail[method] = msg
	}
	b.mu.Lock()
	b.browsers = append(b.browsers, fb)
	b.mu.Unlock()
	return fb, nil
}

func (b *bench) setBefore(fn func(dir string) error) {
	b.mu.Lock()
	b.before = fn
	b.mu.Unlock()
}

func (b *bench) last() *browser {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.browsers[len(b.browsers)-1]
}

func (b *bench) open(client, profile string) store.Session {
	b.t.Helper()
	x, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_" + client, Client: client, Profile: profile, New: true})
	if err != nil {
		b.t.Fatalf("open: %v", err)
	}
	return x.Session
}

func (b *bench) session(id string) store.Session {
	b.t.Helper()
	x, err := b.st.Session(id)
	if err != nil {
		b.t.Fatal(err)
	}
	return x
}

func (b *bench) navigate(id, address string) {
	b.t.Helper()
	err := b.h.Do(context.Background(), host.Everywhere(), id, "browser_navigate", func(ctx context.Context, p *page.Page, _ bool) error {
		_, err := p.Navigate(ctx, address)
		return err
	})
	if err != nil {
		b.t.Fatalf("navigate: %v", err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited 5 s for %s", what)
}

func within(t *testing.T, what string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return within 5 s", what)
		return nil
	}
}

// The call that ends afterwards must not write the former holder back.
func TestTakeoverHoldsThroughARunningCall(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")

	entered, release := make(chan struct{}), make(chan struct{})
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_navigate", func(ctx context.Context, p *page.Page, _ bool) error {
			close(entered)
			<-release
			_, err := p.Navigate(ctx, "https://a.test/")
			return err
		})
	}()
	<-entered
	taken := make(chan error, 1)
	go func() {
		_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Session: x.ID})
		taken <- err
	}()
	waitFor(t, "the takeover to be written", func() bool { return b.session(x.ID).Client == "b" })
	close(release)
	if err := within(t, "the call", called); err != nil {
		t.Fatalf("the call that ran: %v", err)
	}
	if err := within(t, "the takeover", taken); err != nil {
		t.Fatalf("the takeover: %v", err)
	}

	got := b.session(x.ID)
	if got.KeyID != "k_b" || got.Client != "b" {
		t.Errorf("the call that ran wrote the former holder back: %q %q", got.KeyID, got.Client)
	}
	if got.URL != "https://a.test/" || got.State != store.StateLive || got.LastAction != "browser_navigate" {
		t.Errorf("what the call wrote is missing: %+v", got)
	}
	if cur, err := b.h.Current(b.ws, store.Actor{KeyID: "k_b", Client: "b"}); err != nil || cur.ID != x.ID {
		t.Errorf("the new holder's current session: %+v %v", cur, err)
	}
}

func TestCapCountsSessionsThatStartAtOnce(t *testing.T) {
	b := setup(t, 3)
	b.setBefore(func(string) error { time.Sleep(30 * time.Millisecond); return nil })

	const callers = 10
	start := make(chan struct{})
	errs := make(chan error, callers)
	for i := range callers {
		go func() {
			<-start
			_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k", Client: fmt.Sprint("w", i), Profile: fmt.Sprint("p", i)})
			errs <- err
		}()
	}
	close(start)
	opened := 0
	for range callers {
		switch err := within(t, "an open", errs); {
		case err == nil:
			opened++
		case !errors.Is(err, host.ErrBusy):
			t.Errorf("a refused open: %v", err)
		}
	}
	if live, _ := b.h.LiveCount(); opened != 3 || live != 3 {
		t.Errorf("%d opens were let in and %d sessions are live under a cap of 3", opened, live)
	}
	open, err := b.st.OpenSessions(b.ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range open {
		if x.State != store.StateLive {
			t.Errorf("a refused open left session %s behind as %s", x.ID, x.State)
		}
	}
	if len(open) != 3 {
		t.Errorf("%d open sessions", len(open))
	}

	b.h.Close(host.Everywhere(), open[0].ID, false, "room for one")
	b.setBefore(func(string) error { return errors.New("no answer on the pipe") })
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k", Client: "late", New: true}); err == nil || !strings.Contains(err.Error(), "could not start a browser") {
		t.Errorf("an open whose browser did not start: %v", err)
	}
	if open, _ := b.st.OpenSessions(b.ws); len(open) != 2 {
		t.Errorf("%d open sessions after a browser did not start", len(open))
	}
}

func TestCloseEndsTheRunningCall(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	own := b.last()

	entered := make(chan struct{})
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_wait", func(ctx context.Context, _ *page.Page, _ bool) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-entered
	closed := make(chan error, 1)
	go func() { closed <- b.h.Close(host.Everywhere(), x.ID, true, "put to sleep by the owner") }()
	if err := within(t, "Close", closed); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the call", called); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("the call that was ended: %v", err)
	}
	got := b.session(x.ID)
	if got.State != store.StateHibernated || got.Reason != "put to sleep by the owner" || got.URL != "https://a.test/inbox" {
		t.Errorf("after the close: %+v", got)
	}
	select {
	case c := <-own.asked:
		if c.err != nil || !c.deadline {
			t.Errorf("the browser was asked to quit on a context that is %v, with a deadline: %v", c.err, c.deadline)
		}
	default:
		t.Error("the browser was never asked to quit")
	}

	var woke bool
	var url string
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(ctx context.Context, p *page.Page, w bool) error {
		woke = w
		url, _, _ = p.Info(ctx)
		return nil
	})
	if err != nil || !woke || url != "https://a.test/inbox" {
		t.Errorf("the call after the close: woke %v at %q, %v", woke, url, err)
	}
}

func TestFailedStartKeepsThePage(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}

	b.setBefore(func(string) error { return errors.New("no answer on the pipe") })
	noop := func(context.Context, *page.Page, bool) error { return nil }
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", noop); err == nil || !strings.Contains(err.Error(), "no answer on the pipe") {
		t.Fatalf("a call whose browser did not start: %v", err)
	}
	got := b.session(x.ID)
	if got.State != store.StateHibernated || !strings.Contains(got.Reason, "could not start a browser") || got.URL != "https://a.test/inbox" {
		t.Fatalf("after the failed start: %+v", got)
	}

	b.setBefore(nil)
	var woke bool
	var url string
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(ctx context.Context, p *page.Page, w bool) error {
		woke = w
		url, _, _ = p.Info(ctx)
		return nil
	})
	if err != nil || !woke || url != "https://a.test/inbox" {
		t.Errorf("the call after the failed start: woke %v at %q, %v", woke, url, err)
	}
	if got := b.session(x.ID); got.State != store.StateLive || got.Reason != "" || got.URL != "https://a.test/inbox" {
		t.Errorf("after waking: %+v", got)
	}
}

func TestEndedBrowserIsNotHandedOut(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/inbox")
	for range 20 {
		b.last().Crash()
		var woke bool
		err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(_ context.Context, _ *page.Page, w bool) error {
			woke = w
			return nil
		})
		if err != nil || !woke {
			t.Fatalf("the call after the browser ended: woke %v, %v", woke, err)
		}
	}
	y := b.open("b", "")
	b.navigate(y.ID, "https://b.test/list")
	b.last().Crash()
	var woke bool
	var url string
	err := b.h.Do(context.Background(), host.Everywhere(), y.ID, "", func(ctx context.Context, p *page.Page, w bool) error {
		woke = w
		url, _, _ = p.Info(ctx)
		return nil
	})
	if err != nil || !woke || url != "https://b.test/list" {
		t.Errorf("a call on an ephemeral session whose browser ended: woke %v at %q, %v", woke, url, err)
	}
}

func TestShutdownEndsABrowserThatIsStarting(t *testing.T) {
	b := setup(t, 4)
	first := b.open("a", "one")

	launching, gate := make(chan struct{}), make(chan struct{})
	b.setBefore(func(string) error {
		close(launching)
		<-gate
		return nil
	})
	opened := make(chan error, 1)
	go func() {
		_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Profile: "two"})
		opened <- err
	}()
	<-launching
	down := make(chan error, 1)
	go func() {
		b.h.Shutdown()
		down <- nil
	}()
	waitFor(t, "the live session to be put to rest", func() bool { return b.session(first.ID).State == store.StateHibernated })
	select {
	case <-down:
		t.Fatal("Shutdown returned while a browser was starting")
	case <-time.After(50 * time.Millisecond):
	}
	close(gate)
	within(t, "Shutdown", down)
	if err := within(t, "the open", opened); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Errorf("an open that the stop overtook: %v", err)
	}
	select {
	case <-b.last().Exited():
	default:
		t.Error("the browser that started during the stop was left running")
	}
	if open, _ := b.st.OpenSessions(b.ws); len(open) != 1 || open[0].ID != first.ID {
		t.Errorf("open sessions after the stop: %+v", open)
	}
}

func TestShutdownEndsAStartThatWaits(t *testing.T) {
	b := setup(t, 4)
	b.mu.Lock()
	b.silent = []string{"Target.getTargets"}
	b.mu.Unlock()
	opened := make(chan error, 1)
	go func() {
		_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_a", Client: "a", Profile: "slow"})
		opened <- err
	}()
	waitFor(t, "the start to wait on the browser", func() bool {
		b.mu.Lock()
		n := len(b.browsers)
		b.mu.Unlock()
		return n == 1 && strings.Contains(strings.Join(b.last().Calls(), " "), "Target.getTargets")
	})
	down := make(chan error, 1)
	go func() {
		b.h.Shutdown()
		down <- nil
	}()
	within(t, "Shutdown", down)
	if err := within(t, "the open", opened); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Errorf("an open that the stop ended: %v", err)
	}
	select {
	case <-b.last().Exited():
	default:
		t.Error("the browser of the start that was ended was left running")
	}
}

func TestCloseDuringAStartWritesNoFailure(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.silent = []string{"Target.getTargets"}
	b.mu.Unlock()
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(context.Context, *page.Page, bool) error { return nil })
	}()
	waitFor(t, "the wake to wait on the browser", func() bool {
		b.mu.Lock()
		n := len(b.browsers)
		b.mu.Unlock()
		return n == 2 && strings.Contains(strings.Join(b.last().Calls(), " "), "Target.getTargets")
	})
	if err := b.h.Close(host.Everywhere(), x.ID, true, "put to sleep by the owner"); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the call", called); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("the call whose start was ended: %v", err)
	}
	if got := b.session(x.ID); got.State != store.StateHibernated || got.Reason != "put to sleep by the owner" {
		t.Errorf("after the close: %s (%s)", got.State, got.Reason)
	}
	events, err := b.st.Events(x.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.Contains(e.Text, "could not start") {
			t.Errorf("the log says %q", e.Text)
		}
	}
}

func TestNewPutsTheStoreRight(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, _ := st.CreateWorkspace("default", "")
	p, _ := st.EnsureProfile(ws.ID, "gitlab")
	states := map[string]string{}
	for _, x := range []store.Session{
		{WorkspaceID: ws.ID, ProfileID: p.ID, Kind: store.KindBrowser, State: store.StateLive, URL: "https://a.test/"},
		{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive},
		{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateStarting},
		{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateFailed},
	} {
		made, err := st.CreateSession(x)
		if err != nil {
			t.Fatal(err)
		}
		states[made.ID] = store.StateClosed
		if x.ProfileID != "" {
			states[made.ID] = store.StateHibernated
		}
	}
	if _, err := host.New(host.Config{Addresses: testRule{}, Store: st, DataDir: dir, Launch: func(string) (host.Browser, error) { return nil, errors.New("not here") }}); err != nil {
		t.Fatal(err)
	}
	for id, want := range states {
		if x, _ := st.Session(id); x.State != want || x.Reason != "the daemon restarted" {
			t.Errorf("session %s is %s (%s), want %s", id, x.State, x.Reason, want)
		}
	}
}

func TestSessionOfADeletedWorkspaceIsOver(t *testing.T) {
	b := setup(t, 4)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	left := make([]store.Session, 2)
	for i := range left {
		x, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: other.ID, KeyID: "k", Client: fmt.Sprint("c", i), Profile: fmt.Sprint("p", i)})
		if err != nil {
			t.Fatal(err)
		}
		if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
			t.Fatal(err)
		}
		left[i] = x.Session
	}
	if err := b.st.DeleteWorkspace(other.ID); err != nil {
		t.Fatal(err)
	}
	launches := len(b.browsers)
	err = b.h.Do(context.Background(), host.Everywhere(), left[0].ID, "", func(context.Context, *page.Page, bool) error { return nil })
	if !errors.Is(err, host.ErrClosed) || len(b.browsers) != launches {
		t.Errorf("a call on a session of a deleted workspace: %v, %d browsers started", err, len(b.browsers)-launches)
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: other.ID, KeyID: "k", Client: "new"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an open in a deleted workspace: %v", err)
	}
	if _, err := host.New(host.Config{Addresses: testRule{}, Store: b.st, DataDir: t.TempDir(), Launch: b.launch}); err != nil {
		t.Fatal(err)
	}
	for _, x := range left {
		if got := b.session(x.ID); got.State != store.StateClosed || got.Reason != "its workspace was deleted" {
			t.Errorf("session %s of the deleted workspace: %s (%s)", x.ID, got.State, got.Reason)
		}
	}
}

func TestSizeOutlivesSleepAndRestart(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	b.navigate(x.ID, "https://a.test/shop")
	phone := host.ViewOf(*devices.Find("iphone 15").Device)
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_viewport", func(ctx context.Context, p *page.Page, _ bool) error {
		return p.SetViewport(ctx, phone)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := b.session(x.ID); got.Viewport == "" {
		t.Fatal("the size is not in the session's record")
	}
	size := func(h *host.Host) page.Viewport {
		t.Helper()
		var v page.Viewport
		if err := h.Do(context.Background(), host.Everywhere(), x.ID, "", func(_ context.Context, p *page.Page, _ bool) error { v = p.Viewport(); return nil }); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	if v := size(b.h); v != phone {
		t.Errorf("after a wake the page is %+v, want %+v", v, phone)
	}
	calls := b.last().Calls()
	lastSize, firstLoad := -1, -1
	for i, c := range calls {
		if c == "Emulation.setDeviceMetricsOverride" {
			lastSize = i
		}
		if c == "Page.navigate" && firstLoad < 0 {
			firstLoad = i
		}
	}
	if lastSize < 0 || firstLoad < 0 || lastSize > firstLoad {
		t.Errorf("the size was given at call %d and the page loaded at %d: %v", lastSize, firstLoad, calls)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "the daemon stopped"); err != nil {
		t.Fatal(err)
	}
	again, err := host.New(host.Config{Addresses: testRule{}, Store: b.st, DataDir: t.TempDir(), Launch: b.launch})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Shutdown()
	if v := size(again); v != phone {
		t.Errorf("after a restart the page is %+v, want %+v", v, phone)
	}
}

func TestChosenSizeWinsOverTheWorkspaceDevice(t *testing.T) {
	b := setup(t, 4)
	if _, err := b.st.UpdateWorkspace(b.ws, "", func(string) (string, error) { return `{"device": "iphone 15"}`, nil }); err != nil {
		t.Fatal(err)
	}
	x := b.open("a", "gitlab")
	err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_viewport", func(ctx context.Context, p *page.Page, _ bool) error {
		return p.SetViewport(ctx, page.DefaultViewport)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "asleep"); err != nil {
		t.Fatal(err)
	}
	var v page.Viewport
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(_ context.Context, p *page.Page, _ bool) error { v = p.Viewport(); return nil }); err != nil {
		t.Fatal(err)
	}
	if v != page.DefaultViewport {
		t.Errorf("a session that chose the desktop woke at %+v", v)
	}

	entered := make(chan struct{})
	called := make(chan error, 1)
	go func() {
		called <- b.h.Do(context.Background(), host.Everywhere(), x.ID, "browser_screenshot", func(ctx context.Context, p *page.Page, _ bool) error {
			_ = p.SetViewport(ctx, host.ViewOf(*devices.Find("ipad").Device))
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		})
	}()
	<-entered
	stored := b.session(x.ID).Viewport
	if err := b.h.Close(host.Everywhere(), x.ID, true, "put to sleep"); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the call", called); !errors.Is(err, host.ErrInterrupted) {
		t.Errorf("the ended call: %v", err)
	}
	if got := b.session(x.ID).Viewport; got != stored {
		t.Errorf("an ended call stored the size %s over %s", got, stored)
	}
}

func TestSessionStartsAtTheWorkspaceDevice(t *testing.T) {
	b := setup(t, 4)
	if _, err := b.st.UpdateWorkspace(b.ws, "", func(string) (string, error) { return `{"device": "ipad"}`, nil }); err != nil {
		t.Fatal(err)
	}
	want := host.ViewOf(*devices.Find("ipad").Device)
	x := b.open("a", "")
	var v page.Viewport
	if err := b.h.Do(context.Background(), host.Everywhere(), x.ID, "", func(_ context.Context, p *page.Page, _ bool) error { v = p.Viewport(); return nil }); err != nil {
		t.Fatal(err)
	}
	if v != want {
		t.Errorf("a new session's page is %+v, want the workspace's device %+v", v, want)
	}
}
