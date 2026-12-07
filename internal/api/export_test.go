package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (s *Server) Patterns() []string {
	var out []string
	for _, r := range s.routes() {
		out = append(out, r.pattern)
	}
	return out
}

func SetDoorPing(ping, pong time.Duration) (undo func()) {
	p, q := doorPing, doorPong
	doorPing, doorPong = ping, pong
	return func() { doorPing, doorPong = p, q }
}

func (s *Server) StartUpdateCheck(ctx context.Context, addr string, delay, every time.Duration) {
	s.mu.Lock()
	s.update.url, s.update.delay, s.update.every = addr, delay, every
	s.update.wake = make(chan struct{}, 1)
	s.mu.Unlock()
	go s.watchUpdates(ctx)
}

func Newer(release, have string) bool { return newer(release, have) }

func (s *Server) StateReads() int64 { return s.hub.reads.Load() }

const FirstPage = firstPage

func EventType(e store.Event) (typ, state string) { return eventType(e) }

func KnownLifecycle(text string) bool {
	for _, t := range lifecycleTexts {
		if strings.HasPrefix(text, t.prefix) {
			return true
		}
	}
	return false
}

// SetBeforeArm has f run in hold between the read of a key and the setting of its socket's timer, for a test
// of their order with a change of the key.
func (s *Server) SetBeforeArm(f func()) { s.beforeArm = f }

func (s *Server) RetimeKey(id string) { s.retimeKey(id) }

func (s *Server) SetStreamTiming(beat, life, poll time.Duration) {
	t := s.timing()
	t.beat, t.life, t.poll = beat, life, poll
	s.mu.Lock()
	s.times = &t
	s.mu.Unlock()
}

func (s *Server) SetStreamWrite(write time.Duration) {
	t := s.timing()
	t.write = write
	s.mu.Lock()
	s.times = &t
	s.mu.Unlock()
}

func (s *Server) OpenStreams() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.streams {
		n += c
	}
	return n
}

func (s *Server) SetWebhookRoots(roots *x509.CertPool) {
	s.hookTLS = &tls.Config{RootCAs: roots}
}

func (s *Server) SetRetries(base time.Duration, tries int) {
	t := s.timing()
	t.retryBase, t.retryMax, t.tries = base, 10*base, tries
	s.mu.Lock()
	s.times = &t
	s.mu.Unlock()
}

func (s *Server) SigninRate(n int) { s.signin.limit.max = n }

func (s *Server) KeyProofRate(n int) { s.keyProofs.max = n }

// SigninClock sets the time nonces, bearers and the sign-in's rate limit go by.
func (s *Server) SigninClock(now func() time.Time) { s.signin.clock = now }
