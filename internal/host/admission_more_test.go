package host_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestCloseEndsAWaitAtOnce(t *testing.T) {
	b := setup(t, 2)
	b.set(sleepless)
	hold := make(chan struct{})
	defer func() {
		if hold != nil {
			close(hold)
		}
	}()
	b.mu.Lock()
	b.hold = hold
	b.mu.Unlock()
	slow := b.open("a", "pa")
	slowBrowser := b.last()
	watched := b.open("b", "pb")
	stop, _, err := b.h.Watch(host.Everywhere(), watched.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	b.later(3 * time.Minute)

	if _, err := b.openIn(b.ws, "w1", "p1", time.Hour); err != nil {
		t.Fatal(err)
	}
	select {
	case <-slowBrowser.asked:
	case <-time.After(5 * time.Second):
		t.Fatal("the idle session was not asked to quit")
	}

	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "w2", "p2", time.Hour)
		got <- err
	}()
	waiting := b.inLine(1)[0].SessionID
	start := time.Now()
	if err := b.h.Close(host.Everywhere(), waiting, false, "closed by its caller"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("the close of a waiting session took %v", d)
	}
	if err := within(t, "the wait of a closed session", got); err == nil {
		t.Error("the closed session got a browser")
	}
	if len(b.h.Line()) != 0 {
		t.Errorf("the line after the close: %+v", b.h.Line())
	}
	close(hold)
	hold = nil
	if s := b.waitState(slow.ID, store.StateHibernated); s.Reason == "" {
		t.Errorf("the slow session sleeps without a reason")
	}
}

func TestGrantedPlaceOfAnEndedCallGoesOn(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	held := b.open("h", "ph")
	stop, _, err := b.h.Watch(host.Everywhere(), held.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(host.WithWait(context.Background(), time.Hour))
	defer cancel()
	first := make(chan error, 1)
	go func() {
		_, err := b.h.Open(ctx, host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_w1", Client: "w1", Profile: "p1", New: true})
		first <- err
	}()
	w1 := b.inLine(1)[0].SessionID
	second := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "w2", "p2", time.Hour)
		second <- err
	}()
	b.inLine(2)
	defer host.SetLineGranted(func(id string) {
		if id == w1 {
			cancel()
		}
	})()

	stop()
	if err := b.h.Close(host.Everywhere(), held.ID, true, "made way"); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the first caller", first); err == nil {
		t.Error("the call that ended got a browser")
	}
	if err := within(t, "the second caller", second); err != nil {
		t.Errorf("the place did not go on to the next: %v", err)
	}
	if live, _ := b.h.LiveCount(); live != 1 {
		t.Errorf("%d live under a cap of 1", live)
	}
	if state, _ := b.state(w1); state == store.StateLive {
		t.Errorf("the ended call's session is live")
	}
}

func TestOwnCapDoesNotHoldBackTheNext(t *testing.T) {
	b := setup(t, 2)
	b.set(`{"limits": {"maxLive": 1}, "retention": {"idleHibernate": "never"}}`)
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	mine := b.open("a", "pa")
	theirs, err := b.openIn(other.ID, "o", "po", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{mine.ID, theirs.ID} {
		stop, _, err := b.h.Watch(host.Everywhere(), id, 480, func([]byte) {})
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
	}
	blocked := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "w1", "p1", time.Hour)
		blocked <- err
	}()
	b.inLine(1)
	next := make(chan error, 1)
	go func() {
		_, err := b.openIn(other.ID, "w2", "p2", time.Hour)
		next <- err
	}()
	b.inLine(2)

	if err := b.h.Close(host.Everywhere(), theirs.ID, true, "made way"); err != nil {
		t.Fatal(err)
	}
	if err := within(t, "the second in line", next); err != nil {
		t.Fatalf("the second in line: %v", err)
	}
	if line := b.h.Line(); len(line) != 1 || line[0].By.Client != "w1" {
		t.Errorf("the line: %+v", line)
	}
	b.h.Shutdown()
	if err := within(t, "the held back call", blocked); err == nil {
		t.Error("the held back call got a browser")
	}
}

func TestRaisedCapLetsTheLineIn(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"limits": {"maxLive": 1}, "retention": {"idleHibernate": "never"}}`)
	b.open("a", "pa")
	got := make(chan error, 1)
	go func() {
		_, err := b.openIn(b.ws, "w", "pw", time.Hour)
		got <- err
	}()
	b.inLine(1)
	b.set(`{"limits": {"maxLive": 2}, "retention": {"idleHibernate": "never"}}`)
	b.h.LimitsChanged()
	if err := within(t, "the call in line", got); err != nil {
		t.Fatalf("after the cap was raised: %v", err)
	}
}

func TestOneAppCannotFillTheLine(t *testing.T) {
	b := setup(t, 1)
	b.set(sleepless)
	app := store.Key{ID: "k_app", Kind: store.KeyApp, Name: "softpipe", Hash: []byte("h"), CreatedAt: store.Now(),
		Limits: `{"maxWorkspaces": 5, "maxSessions": 100, "maxLive": 4}`}
	if err := b.st.CreateKey(app); err != nil {
		t.Fatal(err)
	}
	var wss []string
	for _, name := range []string{"a", "b"} {
		ws, err := b.h.CreateWorkspace(name, app.ID)
		if err != nil {
			t.Fatal(err)
		}
		wss = append(wss, ws.ID)
	}
	held := b.open("h", "ph")
	stop, _, err := b.h.Watch(host.Everywhere(), held.ID, 480, func([]byte) {})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	errs := make(chan error, host.MaxLinePerApp+1)
	for i := range host.MaxLinePerApp {
		go func() {
			_, err := b.openIn(wss[i%2], fmt.Sprint("c", i), fmt.Sprint("p", i), time.Hour)
			errs <- err
		}()
	}
	b.inLine(host.MaxLinePerApp)
	_, err = b.openIn(wss[0], "late", "late", time.Hour)
	var busy *host.BusyError
	if !errors.As(err, &busy) || !busy.Full {
		t.Fatalf("a call of the app more than the line holds for it: %v", err)
	}
	go func() {
		_, err := b.openIn(b.ws, "owner", "po", time.Hour)
		errs <- err
	}()
	if line := b.inLine(host.MaxLinePerApp + 1); line[1].WorkspaceID != b.ws {
		t.Errorf("the owner's call is not second in line, after the app's first: %+v", line[:2])
	}
	b.h.Shutdown()
	for range host.MaxLinePerApp + 1 {
		if err := within(t, "a wait at the stop", errs); err == nil {
			t.Error("a wait got a browser from a daemon that stopped")
		}
	}
}
