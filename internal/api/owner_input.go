package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const maxInputMessage = 16 << 10

const inputWait = 5 * time.Second

type shownTab struct {
	mu  sync.Mutex
	tab string
}

func (s *shownTab) set(tab string) {
	s.mu.Lock()
	s.tab = tab
	s.mu.Unlock()
}

func (s *shownTab) get() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tab
}

// The owner's login may send input (one JSON message per act, see page.OwnerInput): a click, a key, a text, a
// wheel turn, taken in order, each as an act on the tab the owner was shown that does not wake or record the
// session (host.Hands).
func (s *Server) readLive(conn *websocket.Conn, r *http.Request, id who, sessionID string, ended <-chan struct{}, shown *shownTab, aims *aimOut) context.Context {
	if !id.owner || id.view.ID != "" {
		return conn.CloseRead(r.Context())
	}
	ctx, cancel := context.WithCancel(r.Context())
	conn.SetReadLimit(maxInputMessage)
	over := func() bool {
		select {
		case <-ended:
			return true
		default:
			return false
		}
	}
	// Reading and acting are two loops so that a slow act (the page is busy, an agent's call holds the turn)
	// never stops the socket from being read: the acts wait in a queue, in the order they arrived, where moves
	// are thinned.
	q := newInputQueue()
	go func() {
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText || over() {
				continue
			}
			if on, ok := refsRequest(data); ok && aims != nil {
				aims.setRefs(on, func() *page.Page {
					p, _ := s.Host.SelectedPage(host.Everywhere(), sessionID)
					return p
				})
				continue
			}
			var in page.OwnerInput
			if json.Unmarshal(data, &in) != nil || in.Check() != nil {
				continue
			}
			q.push(in, shown.get())
		}
	}()
	go func() {
		for {
			a, ok := q.pop(ctx)
			if !ok {
				return
			}
			if !over() {
				s.ownerInput(ctx, sessionID, a.tab, a.in)
			}
		}
	}()
	return ctx
}

const (
	maxQueued = 512
	moveGap   = 15 * time.Millisecond
)

type queued struct {
	in  page.OwnerInput
	tab string // the tab shown when the act arrived
}

// Everything is kept in the order it arrived; a move that comes while another move is the newest in the queue
// replaces it, and moves that come faster than moveGap are dropped: where the pointer is now is all a hover
// or a drag needs, and the "down" and "up" of a drag carry their own place.
type inputQueue struct {
	mu       sync.Mutex
	items    []queued
	lastMove time.Time
	ready    chan struct{} // holds one token while items is not empty
}

func newInputQueue() *inputQueue { return &inputQueue{ready: make(chan struct{}, 1)} }

func (q *inputQueue) push(in page.OwnerInput, tab string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if in.Kind == "move" {
		if n := len(q.items); n > 0 && q.items[n-1].in.Kind == "move" {
			q.items[n-1] = queued{in, tab}
			return
		}
		if now := time.Now(); now.Sub(q.lastMove) < moveGap {
			return
		}
		q.lastMove = time.Now()
	}
	if len(q.items) >= maxQueued {
		return
	}
	q.items = append(q.items, queued{in, tab})
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *inputQueue) pop(ctx context.Context) (queued, bool) {
	for {
		q.mu.Lock()
		if len(q.items) > 0 {
			a := q.items[0]
			q.items = q.items[1:]
			if len(q.items) > 0 {
				select {
				case q.ready <- struct{}{}:
				default:
				}
			}
			q.mu.Unlock()
			return a, true
		}
		q.mu.Unlock()
		select {
		case <-q.ready:
		case <-ctx.Done():
			return queued{}, false
		}
	}
}

func (s *Server) ownerInput(ctx context.Context, sessionID, tab string, in page.OwnerInput) {
	if tab == "" || s.Host.Control(sessionID) == host.ControlAgent {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, inputWait)
	defer cancel()
	err := s.Host.Hands(cctx, host.Everywhere(), sessionID, tab, func(ctx context.Context, p *page.Page) error {
		return p.Owner(ctx, in)
	})
	if err != nil && !errors.Is(err, host.ErrNotLive) && !errors.Is(err, host.ErrTabMoved) {
		s.Log.Debug("an act of the owner was dropped", "session", sessionID, "err", err)
	}
}
