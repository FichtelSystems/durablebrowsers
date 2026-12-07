package api

// Every event is a line of the activity log (package store), read after the client's cursor in the order of
// its id: a client that comes back with the id of the last event it got misses none and gets none twice.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	TypeSessionOpened  = "session.opened"
	TypeSessionState   = "session.state"
	TypeSessionTaken   = "session.taken"
	TypeActionDone     = "action.done"
	TypeJanitorActed   = "janitor.acted"
	TypeNeedsYouRaised = "needsyou.raised"
	TypeRequestStopped = "request.stopped"
	TypeWebhookTest    = "webhook.test"
)

var eventTypes = []string{TypeSessionOpened, TypeSessionState, TypeSessionTaken, TypeActionDone, TypeJanitorActed, TypeNeedsYouRaised, TypeRequestStopped}

var sessionStates = []string{store.StateStarting, store.StateLive, store.StateHibernated, store.StateClosed, store.StateFailed}

var lifecycleTexts = []struct{ prefix, typ, state string }{
	{"opened by ", TypeSessionOpened, ""},
	{"taken over by ", TypeSessionTaken, ""},
	{"woke after ", TypeSessionState, store.StateLive},
	{"woke in a new browser", TypeSessionState, store.StateLive},
	{"woke on a blank page", TypeSessionState, store.StateLive},
	{"recycled: ", TypeSessionState, store.StateHibernated},
	{"could not start a browser: ", TypeSessionState, ""},
	// A light profile's save that failed: the session stays as it is.
	{"its light profile was not saved: ", TypeSessionState, ""},
	{"its light profile was saved without the ", TypeSessionState, ""},
	{"storage not put back for ", TypeSessionState, ""},
}

func eventType(e store.Event) (typ, state string) {
	switch e.Kind {
	case store.EventCall:
		return TypeActionDone, ""
	case store.EventJanitor:
		return TypeJanitorActed, ""
	case store.EventStopped:
		return TypeRequestStopped, ""
	case store.EventNeedsYou:
		return TypeNeedsYouRaised, ""
	}
	written := ""
	if slices.Contains(sessionStates, e.State) {
		written = e.State
	}
	for _, t := range lifecycleTexts {
		if !strings.HasPrefix(e.Text, t.prefix) {
			continue
		}
		switch {
		case t.typ == TypeSessionTaken:
			return t.typ, ""
		case t.state != "":
			return t.typ, t.state
		}
		return t.typ, written
	}
	if word, _, ok := strings.Cut(e.Text, ": "); ok && slices.Contains(sessionStates, word) {
		return TypeSessionState, word
	}
	return TypeSessionState, written
}

// parseTypes reads a list of types, comma separated; "" is every type (nil).
func parseTypes(raw string) ([]string, bool) {
	if strings.TrimSpace(raw) == "" {
		return nil, true
	}
	var out []string
	for _, t := range strings.Split(raw, ",") {
		t = strings.TrimSpace(t)
		if !slices.Contains(eventTypes, t) {
			return nil, false
		}
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out, true
}

// takes reports whether a list of types (nil: every one) takes a type.
func takes(types []string, typ string) bool { return types == nil || slices.Contains(types, typ) }

type news struct {
	mu sync.Mutex
	ch chan struct{}
}

// wait is closed at the next fire.
func (n *news) wait() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ch == nil {
		n.ch = make(chan struct{})
	}
	return n.ch
}

func (n *news) fire() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.ch != nil {
		close(n.ch)
		n.ch = nil
	}
}

type timing struct {
	beat      time.Duration // a heartbeat this often
	life      time.Duration // a stream ends after this; the client comes back with its cursor
	poll      time.Duration // the log is looked at this often without news
	write     time.Duration // a write that takes longer ends the stream: a reader that does not read
	retryBase time.Duration // a webhook's first retry after a failure, doubling
	retryMax  time.Duration // a webhook's retries at most this far apart
	tries     int           // failures in a row that pause a webhook
}

var defaultTiming = timing{
	beat: 15 * time.Second, life: 30 * time.Minute, poll: time.Second, write: 10 * time.Second,
	retryBase: time.Second, retryMax: 5 * time.Minute, tries: 10,
}

func (s *Server) timing() timing {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.times == nil {
		return defaultTiming
	}
	return *s.times
}

const (
	// streamBatch is how many events the stream reads at once.
	streamBatch = 200
	maxStreams  = 8
	// maxStreamsAll is how many streams the daemon has open at once.
	maxStreamsAll = 64
	streamGap     = 50 * time.Millisecond
)

func (s *Server) streamer(id who) (string, error) {
	switch {
	case id.owner:
		return "owner", nil
	case id.app():
		return id.key.ID, nil
	}
	ws, err := s.Store.Workspace(id.key.WorkspaceID)
	if errors.Is(err, store.ErrNotFound) {
		return id.key.ID, nil
	}
	if err != nil {
		return "", err
	}
	if ws.ManagedBy != "" {
		return ws.ManagedBy, nil
	}
	return id.key.ID, nil
}

var errStreams = errors.New("too many streams")

func (s *Server) openStream(id who) (release func(), err error) {
	k, err := s.streamer(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streams == nil {
		s.streams = map[string]int{}
	}
	total := 0
	for _, n := range s.streams {
		total += n
	}
	if s.streams[k] >= maxStreams || total >= maxStreamsAll {
		return nil, errStreams
	}
	s.streams[k]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.streams[k]--; s.streams[k] <= 0 {
			delete(s.streams, k)
		}
	}, nil
}

func (s *Server) visibleWorkspaces(id who) ([]string, error) {
	switch {
	case id.owner:
		return nil, nil
	case id.app():
		all, err := s.Store.ManagedWorkspaces(id.key.ID)
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(all))
		for _, ws := range all {
			out = append(out, ws.ID)
		}
		return out, nil
	default:
		return []string{id.key.WorkspaceID}, nil
	}
}

func (s *Server) streamCursor(r *http.Request) (int64, error) {
	raw := r.Header.Get("Last-Event-ID")
	if raw == "" {
		raw = r.URL.Query().Get("cursor")
	}
	if raw == "" {
		return s.Store.LastEventID()
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, errBadCursor
	}
	return n, nil
}

var errBadCursor = errors.New("cursor is a whole number of 0 or more: the id of the last event a client got")

func (s *Server) eventStream(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	cursor, err := s.streamCursor(r)
	if errors.Is(err, errBadCursor) {
		fail(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	types, ok := parseTypes(r.URL.Query().Get("types"))
	if !ok {
		fail(w, http.StatusBadRequest, "bad_request", "types is a list of "+strings.Join(eventTypes, ", ")+", comma separated")
		return
	}
	release, err := s.openStream(id)
	if errors.Is(err, errStreams) {
		fail(w, http.StatusServiceUnavailable, "busy", fmt.Sprintf("a caller has at most %d streams open (an app with its workspaces' keys), the daemon %d: close one", maxStreams, maxStreamsAll))
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	defer release()
	ended, unhold, err := s.hold(id)
	if err != nil {
		failHold(w, err)
		return
	}
	defer unhold()

	t := s.timing()
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(text string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(t.write))
		if _, err := w.Write([]byte(text)); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 2000\nid: " + strconv.FormatInt(cursor, 10) + "\n\n") {
		return
	}
	life := time.NewTimer(t.life)
	defer life.Stop()
	beat := time.NewTicker(t.beat)
	defer beat.Stop()
	poll := time.NewTicker(t.poll)
	defer poll.Stop()
	stopped := s.stopping()
	for {
		wake := s.news.wait()
		for {
			scope, err := s.visibleWorkspaces(id)
			if err != nil {
				s.logError("read the events", err)
				return
			}
			batch, err := s.Store.EventsAfter(cursor, scope, streamBatch)
			if err != nil {
				s.logError("read the events", err)
				return
			}
			var out strings.Builder
			cache := newNames()
			for _, e := range batch {
				cursor = e.ID
				ev := s.eventOut(e, cache)
				if !takes(types, ev.Type) {
					continue
				}
				data, _ := jsonLine(ev)
				out.WriteString("id: " + ev.ID + "\ndata: " + data + "\n\n")
			}
			if out.Len() > 0 && !send(out.String()) {
				return
			}
			if len(batch) < streamBatch {
				break
			}
			select {
			case <-r.Context().Done():
				return
			case <-ended:
				return
			case <-stopped:
				return
			case <-life.C:
				return
			default:
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-ended:
			return
		case <-stopped:
			return
		case <-life.C:
			return
		case <-beat.C:
			if !send(": ping\n\n") {
				return
			}
		case <-wake:
			time.Sleep(streamGap)
		case <-poll.C:
		}
	}
}

func (s *Server) stopping() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stopped
}

func (s *Server) Start(ctx context.Context) (done <-chan struct{}) {
	s.mu.Lock()
	s.stopped = ctx.Done()
	s.mu.Unlock()
	ran := make(chan struct{})
	// The check for a newer release reads the store, so done waits for it.
	s.mu.Lock()
	s.update.wake = make(chan struct{}, 1)
	s.mu.Unlock()
	watching := make(chan struct{})
	go func() {
		defer close(watching)
		s.watchUpdates(ctx)
	}()
	go func() {
		defer close(ran)
		s.run(ctx)
		<-watching
	}()
	return ran
}

func (s *Server) run(ctx context.Context) {
	t := s.timing()
	poll := time.NewTicker(t.poll)
	defer poll.Stop()
	for {
		wake := s.news.wait()
		s.watchQuotas()
		s.sendWebhooks(ctx)
		select {
		case <-ctx.Done():
			s.hooks.wait()
			return
		case <-wake:
			time.Sleep(streamGap)
		case <-poll.C:
		}
	}
}

func (s *Server) watchQuotas() {
	if s.Host == nil {
		return
	}
	now := map[string]bool{}
	for _, q := range s.quotas() {
		if s.raised[q.ID] {
			now[q.ID] = true
			continue
		}
		err := s.Store.AddEvent(store.Event{WorkspaceID: q.WorkspaceID, Kind: store.EventNeedsYou, Actor: "daemon", Item: q.ID,
			Text: q.Setting + " reached: " + q.Used + " of " + q.Limit})
		if err != nil {
			s.logError("raise a quota", err) // and again at the next look
			continue
		}
		now[q.ID] = true
		s.Changed()
	}
	s.raised = now
}

func jsonLine(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}
