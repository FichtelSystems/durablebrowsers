package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func openBatch(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "batch.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// countEvents is safe to call from a goroutine of a test.
func countEvents(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil {
		t.Error(err)
		return -1
	}
	return n
}

func eventTexts(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query(`SELECT text FROM events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			t.Fatal(err)
		}
		out = append(out, x)
	}
	return out
}

func evt(text string) Event {
	return Event{Kind: EventJanitor, Actor: "janitor", Text: text}
}

func TestQueuedWritesAreSeenByTheNextRead(t *testing.T) {
	s := openBatch(t)
	const n = 200
	for range n {
		s.AddEventLater(evt("x"))
	}
	if got := countEvents(t, s); got != n {
		t.Fatalf("events after %d queued writes: %d", n, got)
	}
}

func TestEveryUseOfTheConnectionWaits(t *testing.T) {
	s := openBatch(t)
	s.AddEventLater(evt("a"))
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM events`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a transaction begun after a queued write sees %d (%v)", n, err)
	}
	tx.Rollback()

	s.AddEventLater(evt("b"))
	rows, err := s.db.Query(`SELECT text FROM events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var x string
		rows.Scan(&x)
		got = append(got, x)
	}
	rows.Close()
	if strings.Join(got, "") != "ab" {
		t.Fatalf("a query after a queued write sees %v", got)
	}

	s.AddEventLater(evt("c"))
	if _, err := s.db.Exec(`UPDATE events SET text = text || '!' WHERE text = 'c'`); err != nil {
		t.Fatal(err)
	}
	if got := eventTexts(t, s); strings.Join(got, "") != "abc!" {
		t.Fatalf("an exec after a queued write: %v", got)
	}
}

// Writers from many goroutines are all committed, and each read after its own write sees it.
func TestQueuedWritesFromManyCallers(t *testing.T) {
	s := openBatch(t)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 25 {
				s.AddEventLater(evt("x"))
			}
			if countEvents(t, s) < 25 {
				t.Error("a caller does not see its own writes")
			}
		})
	}
	wg.Wait()
	if got := countEvents(t, s); got != 500 {
		t.Fatalf("events: %d, want 500", got)
	}
}

func TestCloseWritesWhatIsQueued(t *testing.T) {
	path := filepath.Join(t.TempDir(), "close.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		s.AddEventLater(evt("x"))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := countEvents(t, again); got != 50 {
		t.Fatalf("events after close and open: %d, want 50", got)
	}
}

// A queue written while the store closes neither hangs nor panics, and what was queued before Close was called is written.
func TestCloseRacingQueuedWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.OnLateError(func(error) {})
	for range 20 {
		s.AddEventLater(evt("before"))
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					s.AddEventLater(evt("during"))
					time.Sleep(200 * time.Microsecond) // calls are paced by a browser
				}
			}
		})
	}
	time.Sleep(20 * time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- s.Close() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not return")
	}
	close(stop)
	wg.Wait()
	again, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := countEvents(t, again); got < 20 {
		t.Fatalf("events after close: %d, want at least the 20 queued before", got)
	}
}

func TestQueuedWriteFailure(t *testing.T) {
	s := openBatch(t)
	told := make(chan error, 4)
	s.OnLateError(func(err error) {
		var n int
		if qerr := s.db.QueryRow(`SELECT count(*) FROM events`).Scan(&n); qerr != nil {
			t.Error(qerr)
		}
		if aerr := s.AddEvent(evt("by the handler")); aerr != nil {
			t.Error(aerr)
		}
		told <- err
	})
	s.batch.later(s.db.raw, "a bad write", func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO no_such_table VALUES (1)`)
		return err
	})
	s.AddEventLater(evt("kept"))
	want := errors.New("mine")
	err := s.write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text) VALUES (1, '', '', 'janitor', 'janitor', 'half')`); err != nil {
			return err
		}
		return want
	})
	if !errors.Is(err, want) {
		t.Fatalf("a waited write's error: %v", err)
	}
	select {
	case got := <-told:
		if !strings.HasPrefix(got.Error(), "a bad write: ") {
			t.Errorf("the error does not start with the write's name: %v", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nobody was told")
	}
	got := eventTexts(t, s)
	if strings.Join(got, ",") != "kept,by the handler" {
		t.Fatalf("events: %v", got)
	}
}

func told(t *testing.T, ch chan error, n int) []string {
	t.Helper()
	var out []string
	for range n {
		select {
		case err := <-ch:
			out = append(out, err.Error())
		case <-time.After(10 * time.Second):
			t.Fatalf("told of %d errors, want %d: %q", len(out), n, out)
		}
	}
	return out
}

func TestLateErrorsNameTheWrite(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 4)
	s.OnLateError(func(err error) { got <- err })
	for _, table := range []string{"events", "clients"} {
		if _, err := s.db.Exec(`DROP TABLE ` + table); err != nil {
			t.Fatal(err)
		}
	}
	s.AddEventLater(Event{Kind: EventJanitor, Actor: "janitor", Tool: "browser_click"})
	s.CallDone(x, Actor{KeyID: "k_a", Client: "a"}, 5, 0, "browser_click")
	msgs := told(t, got, 2)
	all := strings.Join(msgs, "\n")
	if !strings.Contains(all, "the log line of browser_click: ") || !strings.Contains(all, "the end of a call on "+x.ID+": ") {
		t.Fatalf("late errors: %q", msgs)
	}
}

func TestCommitFailureNamesTheWrites(t *testing.T) {
	s := openBatch(t)
	for _, q := range []string{
		`CREATE TABLE zz_parent (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE zz_child (p INTEGER REFERENCES zz_parent (id) DEFERRABLE INITIALLY DEFERRED)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	got := make(chan error, 8)
	s.OnLateError(func(err error) { got <- err })
	release := make(chan struct{})
	started := make(chan struct{})
	s.batch.later(s.db.raw, "held", func(tx *sql.Tx) error { close(started); <-release; return nil })
	<-started
	s.batch.later(s.db.raw, "orphan", func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO zz_child VALUES (7)`) // refused at commit
		return err
	})
	s.AddEventLater(evt("beside"))
	waitQueued(t, s, 2)
	close(release)
	msgs := told(t, got, 2)
	all := strings.Join(msgs, "\n")
	for _, name := range []string{"orphan: ", "the log line of : "} {
		if !strings.Contains(all, name) {
			t.Errorf("no error starts with %q: %q", name, msgs)
		}
	}
	if n := countEvents(t, s); n != 0 {
		t.Errorf("events after a failed commit: %d", n)
	}
}

func waitQueued(t *testing.T, s *Store, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s.batch.mu.Lock()
		got := len(s.batch.pending)
		s.batch.mu.Unlock()
		if got >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d writes queued, want %d", got, n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestWaitedWriteHandedBackOnTheFastPath(t *testing.T) {
	s := openBatch(t)
	var calls int
	batchFault = func() error {
		calls++
		if calls == 1 {
			return errors.New("injected savepoint failure")
		}
		return nil
	}
	defer func() { batchFault = nil }()
	ran := 0
	err := s.write(func(tx *sql.Tx) error {
		ran++
		_, err := tx.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text) VALUES (1, '', '', 'janitor', 'janitor', 'again')`)
		return err
	})
	if err != nil {
		t.Fatalf("a write handed back and run again: %v", err)
	}
	if ran != 1 {
		t.Fatalf("the write ran %d times", ran)
	}
	if got := eventTexts(t, s); strings.Join(got, ",") != "again" {
		t.Fatalf("events: %v", got)
	}

	batchFault = func() error { return errors.New("always") }
	err = s.write(func(tx *sql.Tx) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "always") {
		t.Fatalf("a write whose savepoint always fails: %v", err)
	}
}

func (s *Store) barrierForTest() { s.batch.barrier(s.db.raw) }

// SQLite may end a transaction itself.
func TestTransactionEndedBySQLite(t *testing.T) {
	s := openBatch(t)
	got := make(chan error, 4)
	s.OnLateError(func(err error) { got <- err })
	release := make(chan struct{})
	started := make(chan struct{})
	s.batch.later(s.db.raw, "held", func(tx *sql.Tx) error { close(started); <-release; return nil })
	<-started
	s.AddEventLater(evt("one"))
	s.batch.later(s.db.raw, "ended", func(tx *sql.Tx) error {
		_, err := tx.Exec(`ROLLBACK`) // what SQLite does on a full disk
		return err
	})
	s.AddEventLater(evt("three"))
	s.AddEventLater(evt("four"))
	waited := make(chan error, 1)
	go func() {
		waited <- s.write(func(tx *sql.Tx) error {
			_, err := tx.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text) VALUES (1, '', '', 'janitor', 'janitor', 'five')`)
			return err
		})
	}()
	waitQueued(t, s, 5) // one, ended, three, four and the waited write
	close(release)
	if err := <-waited; err != nil {
		t.Fatalf("the waited write after the ended transaction: %v", err)
	}
	if got := eventTexts(t, s); strings.Join(got, ",") != "one,three,four,five" {
		t.Fatalf("events: %v", got)
	}
	msgs := told(t, got, 1)
	if !strings.HasPrefix(msgs[0], "ended: ") {
		t.Fatalf("told: %q", msgs)
	}
}

func TestCallDoneIsNotReadStaleBetweenQueueAndForget(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	s.sx.del(x.ID) // nothing cached: the read in the hook misses
	by := Actor{KeyID: "k_a", Client: "a", Agent: "codex"}
	s.afterQueue = func() {
		got, err := s.Session(x.ID)
		if err != nil {
			t.Error(err)
			return
		}
		if got.LastUsedAt != 777 {
			t.Errorf("the read between queue and forget has used at %d", got.LastUsedAt)
		}
	}
	s.CallDone(x, by, 777, 0, "browser_click e1")
	s.afterQueue = nil
	got, err := s.Session(x.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.LastUsedAt != 777 || got.LastAction != "browser_click e1" || got.By != by {
		t.Fatalf("after: used at %d, action %q, by %v", got.LastUsedAt, got.LastAction, got.By)
	}
}

func TestCallDoneIsSeenByTheSessionRead(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(x.ID); err != nil { // fills the cache
		t.Fatal(err)
	}
	by := Actor{KeyID: "k_a", Client: "a", Agent: "codex"}
	for i := int64(1); i <= 50; i++ {
		s.CallDone(x, by, 1000+i, 0, "browser_click e1")
		got, err := s.Session(x.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.LastUsedAt != 1000+i || got.LastAction != "browser_click e1" || got.By != by {
			t.Fatalf("call %d: the read after it has used at %d, action %q, by %v", i, got.LastUsedAt, got.LastAction, got.By)
		}
	}
}

func TestTouchAfterQueuedCallDoneWins(t *testing.T) {
	s, ws := fresh(t)
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, KeyID: "k_a", Client: "a", Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 30 {
		s.CallDone(x, Actor{}, int64(100+i), 0, "queued")
		if err := s.Touch(x.ID, int64(200+i), "synchronous", Actor{}); err != nil {
			t.Fatal(err)
		}
		got, _ := s.Session(x.ID)
		if got.LastUsedAt != int64(200+i) || got.LastAction != "synchronous" {
			t.Fatalf("round %d: used at %d, action %q", i, got.LastUsedAt, got.LastAction)
		}
	}
}

func TestEventsFollowTheQueueOrder(t *testing.T) {
	s := openBatch(t)
	var want []string
	for i := range 60 {
		text := fmt.Sprint(i)
		want = append(want, text)
		if i%3 == 0 {
			if err := s.AddEvent(evt(text)); err != nil {
				t.Fatal(err)
			}
		} else {
			s.AddEventLater(evt(text))
		}
	}
	got := eventTexts(t, s)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("events in id order: %v", got)
	}
}
