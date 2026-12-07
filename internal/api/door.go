package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const doorReadLimit = 32 << 20

const doorWriteWait = 30 * time.Second

const (
	closeDoorBusy = websocket.StatusCode(4409)
)

var (
	errDoorKeyEnded = errors.New("the key or the login it opened with ended")
	errDoorNoCDP    = errors.New("the key lost the cdp capability")
	errDoorDead     = errors.New("the client did not answer a ping")
)

func doorHolder(keyID string) string { return "door:" + keyID }

type sockPeer struct {
	c    *websocket.Conn
	in   chan sockMsg
	done chan struct{} // closed when the door is over: the reader stops
}

type sockMsg struct {
	data []byte
	err  error
}

const doorReadAhead = 64

func (p *sockPeer) start(c *websocket.Conn) {
	p.c, p.in = c, make(chan sockMsg, doorReadAhead)
	go func() {
		defer close(p.in)
		for {
			typ, data, err := c.Read(context.Background())
			if typ != websocket.MessageText && err == nil {
				continue // the protocol is text; a binary message is no call
			}
			select {
			case p.in <- sockMsg{data: data, err: err}:
			case <-p.done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
}

func (p *sockPeer) Read(ctx context.Context) ([]byte, error) {
	select {
	case m, ok := <-p.in:
		if !ok {
			return nil, errors.New("the client's socket closed")
		}
		return m.data, m.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *sockPeer) Write(ctx context.Context, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, doorWriteWait)
	defer cancel()
	return p.c.Write(ctx, websocket.MessageText, msg)
}

func keepAlive(ctx context.Context, c *websocket.Conn, cancel context.CancelCauseFunc) {
	tick := time.NewTicker(doorPing)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		pctx, pcancel := context.WithTimeout(ctx, doorPong)
		err := c.Ping(pctx)
		pcancel()
		if err != nil && ctx.Err() == nil {
			cancel(errDoorDead)
			return
		}
	}
}

var (
	doorPing = 30 * time.Second
	doorPong = 60 * time.Second
)

func (s *Server) cdpDoor(w http.ResponseWriter, r *http.Request) {
	// A request that is no WebSocket's takes no turn and wakes nothing.
	if !upgrade(r) || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		fail(w, http.StatusUpgradeRequired, "upgrade_required", "the CDP door is a WebSocket: connect with a DevTools client")
		return
	}
	id := caller(r)
	if !id.owner && !id.key.CDP {
		fail(w, http.StatusForbidden, "no_cdp", "this key may not open the CDP door: the owner grants it (\"cdp\": true on the key)")
		return
	}
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	if x.State == store.StateClosed {
		fail(w, http.StatusGone, "closed", "the session is closed")
		return
	}
	c := id.caller(x.WorkspaceID)
	by, err := s.Tools.Actor(c)
	if err != nil {
		failWith(w, err)
		return
	}
	ended, release, err := s.hold(id)
	if err != nil {
		failHold(w, err)
		return
	}
	defer release()
	var lost chan struct{}
	if !id.owner {
		h := &held{ended: make(chan struct{})}
		defer s.count(doorHolder(id.key.ID), h)()
		lost = h.ended
		k, err := s.Store.Key(id.key.ID)
		if err != nil || !k.CDP {
			fail(w, http.StatusForbidden, "no_cdp", "this key may not open the CDP door: the owner grants it (\"cdp\": true on the key)")
			return
		}
	}

	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	go func() {
		select {
		case <-ended:
			cancel(errDoorKeyEnded)
		case <-lost:
			cancel(errDoorNoCDP)
		case <-ctx.Done():
		}
	}()

	var conn *websocket.Conn
	peer := &sockPeer{done: make(chan struct{})}
	defer close(peer.done)
	answered := false // Accept has written its answer, whatever it was
	began := time.Now()
	st, err := s.Host.Door(ctx, caller(r).scope(), x.ID, by, peer, func() error {
		answered = true
		cn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return err
		}
		cn.SetReadLimit(doorReadLimit)
		conn = cn
		peer.start(cn)
		go keepAlive(ctx, cn, cancel)
		s.doorEvent(x, c.String(), by, "opened", 0, "")
		return nil
	})
	if conn == nil {
		switch {
		case err == nil || answered:
		case errors.Is(err, host.ErrDoorSecret):
			fail(w, http.StatusConflict, "secret_filled", host.ErrDoorSecret.Error())
		case errors.Is(err, host.ErrDoorOpen):
			fail(w, http.StatusConflict, "busy", "session "+x.ID+": "+host.ErrDoorOpen.Error())
		default:
			failWith(w, err)
		}
		return
	}
	defer conn.CloseNow()
	s.doorEvent(x, c.String(), by, "closed: "+st.Why, time.Since(began).Milliseconds(), fmt.Sprintf("calls=%d refused=%d", st.Calls, st.Refused))
	code := websocket.StatusNormalClosure
	switch st.Why {
	case host.DoorSessionEnded:
		code = closeGone
	case host.DoorBrowserEnded:
		code = closeNotLive
	case errDoorKeyEnded.Error(), errDoorNoCDP.Error():
		code = closeSignedOut
	case host.DoorSlowClient, errDoorDead.Error():
		code = websocket.StatusPolicyViolation
	case host.DoorStopping:
		code = websocket.StatusGoingAway
	}
	conn.Close(code, st.Why)
}

// doorEvent is a line of the log about a door: its structure only (when it opened and closed, why, how long,
// how many messages), never a message.
func (s *Server) doorEvent(x store.Session, actor string, by store.Actor, text string, millis int64, args string) {
	err := s.Store.AddEvent(store.Event{WorkspaceID: x.WorkspaceID, SessionID: x.ID, Kind: store.EventCall, Actor: actor,
		KeyID: by.KeyID, Client: by.Client, ProjectID: by.ProjectID, Agent: by.Agent,
		Tool: "cdp_door", Text: text, Args: args, Millis: millis})
	if err != nil {
		s.logError("log the CDP door", err)
	}
	s.Changed()
}

// endDoors closes the doors a key opened: it lost the capability.
func (s *Server) endDoors(keyID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for h := range s.sockets[doorHolder(keyID)] {
		h.end()
	}
}
