package store

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
)

type batchItem struct {
	fn      func(tx *sql.Tx) error // nil: a barrier, which only waits
	name    string                 // what it is, for an error nobody waits for; "" for a waited write
	done    chan struct{}          // nil for a write nobody waits for
	err     error                  // read after done is closed
	retried bool                   // run again after the transaction it was in ended
}

type batcher struct {
	mu      sync.Mutex
	pending []*batchItem
	running bool
	onError func(error) // under mu
}

func (b *batcher) setOnError(fn func(error)) {
	b.mu.Lock()
	b.onError = fn
	b.mu.Unlock()
}

func (b *batcher) later(db *sql.DB, name string, fn func(tx *sql.Tx) error) {
	b.mu.Lock()
	b.pending = append(b.pending, &batchItem{fn: fn, name: name})
	b.start(db)
	b.mu.Unlock()
}

func (b *batcher) barrier(db *sql.DB) {
	b.mu.Lock()
	if !b.running && len(b.pending) == 0 {
		b.mu.Unlock()
		return
	}
	it := &batchItem{done: make(chan struct{})}
	b.pending = append(b.pending, it)
	b.start(db)
	b.mu.Unlock()
	<-it.done
}

func (b *batcher) now(db *sql.DB, fn func(tx *sql.Tx) error) error {
	it := &batchItem{fn: fn, done: make(chan struct{})}
	b.mu.Lock()
	if !b.running && len(b.pending) == 0 {
		// What queued meanwhile is handed to the goroutine that drains.
		b.running = true
		tell := b.onError
		b.mu.Unlock()
		b.run(db, []*batchItem{it}, tell)
		b.mu.Lock()
		if len(b.pending) > 0 {
			go b.drain(db)
		} else {
			b.running = false
		}
		b.mu.Unlock()
		<-it.done
		return it.err
	}
	b.pending = append(b.pending, it)
	b.start(db)
	b.mu.Unlock()
	<-it.done
	return it.err
}

func (b *batcher) start(db *sql.DB) {
	if !b.running {
		b.running = true
		go b.drain(db)
	}
}

func (b *batcher) drain(db *sql.DB) {
	for {
		b.mu.Lock()
		items := b.pending
		b.pending = nil
		tell := b.onError
		if len(items) == 0 {
			b.running = false
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		b.run(db, items, tell)
	}
}

func (b *batcher) run(db *sql.DB, items []*batchItem, tell func(error)) {
	failed, requeue := commit(db, items)
	if len(requeue) > 0 {
		b.mu.Lock()
		b.pending = append(requeue, b.pending...)
		b.mu.Unlock()
	}
	// What is told is told on a goroutine of its own, one for each batch, in the order of its failures.
	if tell != nil && len(failed) > 0 {
		go func() {
			for _, err := range failed {
				tell(err)
			}
		}()
	}
	again := make(map[*batchItem]bool, len(requeue))
	for _, it := range requeue {
		again[it] = true
	}
	for _, it := range items {
		if it.done != nil && !again[it] {
			close(it.done)
		}
	}
}

var batchFault func() error

// SQLite may end the transaction itself (a full disk, an I/O error, no memory, a busy database), or a savepoint may fail.
func commit(db *sql.DB, items []*batchItem) (failed []error, requeue []*batchItem) {
	fail := func(it *batchItem, err error) {
		if it.name != "" {
			err = fmt.Errorf("%s: %w", it.name, err)
		}
		it.err = err
		if it.done == nil {
			failed = append(failed, err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		for _, it := range items {
			if it.fn != nil {
				fail(it, err)
			}
		}
		return failed, nil
	}
	for i, it := range items {
		if it.fn == nil {
			continue
		}
		var serr error
		if batchFault != nil {
			serr = batchFault()
		}
		if serr == nil {
			_, serr = tx.Exec(`SAVEPOINT batch_item`)
		}
		var ierr error
		ran := false
		if serr == nil {
			ran = true
			ierr = it.fn(tx)
			if ierr != nil {
				_, serr = tx.Exec(`ROLLBACK TO batch_item`)
			}
			if serr == nil {
				_, serr = tx.Exec(`RELEASE batch_item`)
			}
		}
		if serr != nil {
			_ = tx.Rollback()
			for j, o := range items {
				switch {
				case o.fn == nil || o.err != nil:
				case j == i && ran:
					if ierr != nil {
						fail(o, ierr)
					} else {
						fail(o, serr)
					}
				case o.retried:
					fail(o, serr)
				default:
					o.retried = true
					requeue = append(requeue, o)
				}
			}
			return failed, requeue
		}
		if ierr != nil {
			fail(it, ierr)
		}
	}
	if err := tx.Commit(); err != nil {
		for _, it := range items {
			if it.fn != nil && it.err == nil {
				fail(it, err)
			}
		}
	}
	return failed, requeue
}

type gatedDB struct {
	raw *sql.DB
	b   *batcher
}

func (g *gatedDB) Exec(query string, args ...any) (sql.Result, error) {
	g.b.barrier(g.raw)
	return g.raw.Exec(query, args...)
}

func (g *gatedDB) Query(query string, args ...any) (*sql.Rows, error) {
	g.b.barrier(g.raw)
	return g.raw.Query(query, args...)
}

func (g *gatedDB) QueryRow(query string, args ...any) *sql.Row {
	g.b.barrier(g.raw)
	return g.raw.QueryRow(query, args...)
}

func (g *gatedDB) Begin() (*sql.Tx, error) {
	g.b.barrier(g.raw)
	return g.raw.Begin()
}

func (g *gatedDB) Conn(ctx context.Context) (*sql.Conn, error) {
	g.b.barrier(g.raw)
	return g.raw.Conn(ctx)
}

func (g *gatedDB) Close() error {
	g.b.barrier(g.raw)
	return g.raw.Close()
}
