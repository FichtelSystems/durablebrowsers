// Package cdp is a thin client for the Chrome DevTools Protocol.
package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type Transport interface {
	Read() ([]byte, error)
	// Conn never calls it from two goroutines at once.
	Write(msg []byte) error
	Close() error
}

var ErrClosed = errors.New("cdp: connection closed")

type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
}

func (e *Error) Error() string {
	if e.Data != "" {
		return fmt.Sprintf("cdp: %s (%s)", e.Message, e.Data)
	}
	return "cdp: " + e.Message
}

type Event struct {
	Method    string
	Params    json.RawMessage
	SessionID string
}

type message struct {
	ID        int64           `json:"id,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// All its methods are safe for concurrent use.
type Conn struct {
	t      Transport
	wmu    sync.Mutex
	nextID atomic.Int64

	mu       sync.Mutex
	pending  map[int64]waiter
	sessions map[string]*Session
	taps     map[int]func(Event)
	nextTap  int
	err      error
	done     chan struct{}
}

type waiter struct {
	ch chan message
	fn func(result json.RawMessage, err error)
}

func NewConn(t Transport) *Conn {
	c := &Conn{
		t:        t,
		pending:  map[int64]waiter{},
		sessions: map[string]*Session{},
		done:     make(chan struct{}),
	}
	go c.read()
	return c
}

func (c *Conn) Done() <-chan struct{} { return c.done }

func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *Conn) Close() error {
	c.fail(ErrClosed)
	return c.t.Close()
}

func (c *Conn) Browser() *Session { return c.Session("") }

func (c *Conn) Session(id string) *Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sessions[id]; ok {
		return s
	}
	s := &Session{conn: c, id: id, handlers: map[string]map[int]func(Event){}, gone: make(chan struct{})}
	s.queue.wake = make(chan struct{}, 1)
	c.sessions[id] = s
	go s.dispatch()
	return s
}

func (c *Conn) Forget(id string) {
	c.mu.Lock()
	s, ok := c.sessions[id]
	delete(c.sessions, id)
	c.mu.Unlock()
	if ok {
		s.once.Do(func() { close(s.gone) })
	}
}

func (c *Conn) fail(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	pending := c.pending
	c.pending = nil
	close(c.done)
	c.mu.Unlock()
	for _, w := range pending {
		if w.fn != nil {
			w.fn(nil, err)
		}
	}
}

// Tap gives fn every event the browser sends, of every session, on the reader's goroutine, before the session's handlers get it.
func (c *Conn) Tap(fn func(Event)) (off func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.taps == nil {
		c.taps = map[int]func(Event){}
	}
	c.nextTap++
	h := c.nextTap
	c.taps[h] = fn
	return func() {
		c.mu.Lock()
		delete(c.taps, h)
		c.mu.Unlock()
	}
}

func (c *Conn) read() {
	for {
		data, err := c.t.Read()
		if err != nil {
			c.fail(fmt.Errorf("%w: %v", ErrClosed, err))
			return
		}
		var m message
		if err := json.Unmarshal(data, &m); err != nil {
			continue // not ours to judge: a browser that sends garbage keeps the rest
		}
		if m.ID != 0 {
			c.mu.Lock()
			w, ok := c.pending[m.ID]
			delete(c.pending, m.ID)
			c.mu.Unlock()
			switch {
			case !ok:
			case w.fn != nil && m.Error != nil:
				w.fn(nil, m.Error)
			case w.fn != nil:
				w.fn(m.Result, nil)
			default:
				w.ch <- m
			}
			continue
		}
		if m.Method == "" {
			continue
		}
		e := Event{Method: m.Method, Params: m.Params, SessionID: m.SessionID}
		c.mu.Lock()
		s := c.sessions[m.SessionID]
		var taps []func(Event)
		for _, fn := range c.taps {
			taps = append(taps, fn)
		}
		c.mu.Unlock()
		for _, fn := range taps {
			fn(e)
		}
		if s != nil {
			s.queue.push(e)
		}
	}
}

func (c *Conn) call(ctx context.Context, sessionID, method string, params, result any) error {
	if m := meterOf(ctx); m != nil {
		began := time.Now()
		defer func() {
			m.ns.Add(int64(time.Since(began)))
			m.calls.Add(1)
		}()
	}
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("cdp: %s: params: %w", method, err)
		}
		raw = b
	}
	id := c.nextID.Add(1)
	data, err := json.Marshal(message{ID: id, SessionID: sessionID, Method: method, Params: raw})
	if err != nil {
		return err
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.pending[id] = waiter{ch: ch}
	c.mu.Unlock()

	c.wmu.Lock()
	err = c.t.Write(data)
	c.wmu.Unlock()
	if err != nil {
		c.forget(id)
		return fmt.Errorf("%w: %v", ErrClosed, err)
	}

	select {
	case m := <-ch:
		if m.Error != nil {
			return m.Error
		}
		if result != nil && len(m.Result) > 0 {
			if err := json.Unmarshal(m.Result, result); err != nil {
				return fmt.Errorf("cdp: %s: result: %w", method, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	case <-c.done:
		return c.Err()
	}
}

func (c *Conn) Send(sessionID, method string, params json.RawMessage, fn func(json.RawMessage, error)) (forget func(), err error) {
	id := c.nextID.Add(1)
	data, err := json.Marshal(message{ID: id, SessionID: sessionID, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return nil, err
	}
	c.pending[id] = waiter{fn: fn}
	c.mu.Unlock()
	c.wmu.Lock()
	err = c.t.Write(data)
	c.wmu.Unlock()
	if err != nil {
		c.forget(id)
		return nil, fmt.Errorf("%w: %v", ErrClosed, err)
	}
	return func() { c.forget(id) }, nil
}

func (c *Conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Its events are delivered in the order they arrived, one at a time, on a goroutine of its own.
type Session struct {
	conn *Conn
	id   string

	mu       sync.Mutex
	handlers map[string]map[int]func(Event)
	nextH    int

	queue queue
	gone  chan struct{}
	once  sync.Once
}

func (s *Session) ID() string { return s.id }

func (s *Session) Call(ctx context.Context, method string, params, result any) error {
	return s.conn.call(ctx, s.id, method, params, result)
}

func (s *Session) Send(method string, params json.RawMessage, fn func(result json.RawMessage, err error)) (forget func(), err error) {
	return s.conn.Send(s.id, method, params, fn)
}

func (s *Session) On(method string, fn func(Event)) (off func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextH++
	h := s.nextH
	if s.handlers[method] == nil {
		s.handlers[method] = map[int]func(Event){}
	}
	s.handlers[method][h] = fn
	return func() {
		s.mu.Lock()
		delete(s.handlers[method], h)
		s.mu.Unlock()
	}
}

func (s *Session) dispatch() {
	for {
		for _, e := range s.queue.take() {
			s.mu.Lock()
			fns := make([]func(Event), 0, len(s.handlers[e.Method])+len(s.handlers["*"]))
			for _, fn := range s.handlers[e.Method] {
				fns = append(fns, fn)
			}
			for _, fn := range s.handlers["*"] {
				fns = append(fns, fn)
			}
			s.mu.Unlock()
			for _, fn := range fns {
				fn(e)
			}
		}
		select {
		case <-s.queue.wake:
		case <-s.gone:
			return
		case <-s.conn.done:
			return
		}
	}
}

type queue struct {
	mu    sync.Mutex
	items []Event
	wake  chan struct{}
}

func (q *queue) push(e Event) {
	q.mu.Lock()
	q.items = append(q.items, e)
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *queue) take() []Event {
	q.mu.Lock()
	items := q.items
	q.items = nil
	q.mu.Unlock()
	return items
}
