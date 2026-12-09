package api

// Webhooks: a workspace's events, sent to an address of the owner's or of the app that manages it, signed
// with the webhook's secret (package keys), retried with backoff and paused when they keep failing.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type Resolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

const (
	// webhookBatch is how many events one send holds at most.
	webhookBatch  = 50
	webhookRounds = 10
	// urlMaxHook is the longest address a webhook takes.
	urlMaxHook = 2048
)

// The reasons a send failed or was refused: a closed set of the daemon's own words.
const (
	whySelf       = "refused: the address is durablebrowsers itself"
	whyPrivate    = "refused: a loopback or private address (the owner may allow them: settings.webhooks.allowPrivate)"
	whyNever      = "refused: an address no webhook sends to"
	whyMetadata   = "refused: a cloud metadata address, which no setting allows"
	whyScheme     = "refused: only http and https"
	whyNumber     = "refused: a name that is a number is an IP address written short: write it out"
	whyUnresolved = "the name did not resolve"
	whyTimeout    = "timed out"
	whyUnreached  = "unreachable"
	whyRedirect   = "redirect not followed"
	whyFailed     = "failed"
)

type hookState struct {
	mu   sync.Mutex
	busy map[string]bool
	next map[string]time.Time
	wg   sync.WaitGroup
	// slots holds one token per send in flight, at most maxSends.
	slotsOnce sync.Once
	slots     chan struct{}
}

const maxSends = 8

func (h *hookState) slot(ctx context.Context) (release func(), ok bool) {
	h.slotsOnce.Do(func() { h.slots = make(chan struct{}, maxSends) })
	select {
	case h.slots <- struct{}{}:
		return func() { <-h.slots }, true
	case <-ctx.Done():
		return nil, false
	}
}

func (h *hookState) claim(id string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busy == nil {
		h.busy, h.next = map[string]bool{}, map[string]time.Time{}
	}
	if h.busy[id] || now.Before(h.next[id]) {
		return false
	}
	h.busy[id] = true
	h.wg.Add(1)
	return true
}

func (h *hookState) free(id string) {
	h.mu.Lock()
	delete(h.busy, id)
	h.mu.Unlock()
	h.wg.Done()
}

func (h *hookState) retryAt(id string, at time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.next == nil {
		h.busy, h.next = map[string]bool{}, map[string]time.Time{}
	}
	if at.IsZero() {
		delete(h.next, id)
	} else {
		h.next[id] = at
	}
}

func (h *hookState) wait() { h.wg.Wait() }

// webhookJSON is Webhook of web/API.md: never its secret.
type webhookJSON struct {
	ID          string   `json:"id"`
	WorkspaceID string   `json:"workspaceId"`
	URL         string   `json:"url"`
	Types       []string `json:"types"`
	CreatedBy   string   `json:"createdBy"`
	CreatedAt   int64    `json:"createdAt"`
	Cursor      string   `json:"cursor"`
	Failures    int      `json:"failures"`
	LastError   string   `json:"lastError"`
	LastSentAt  int64    `json:"lastSentAt"`
	PausedAt    int64    `json:"pausedAt"`
}

func webhookOut(h store.Webhook) webhookJSON {
	types, _ := parseTypes(h.Types)
	if types == nil {
		types = []string{}
	}
	return webhookJSON{ID: h.ID, WorkspaceID: h.WorkspaceID, URL: h.URL, Types: types, CreatedBy: h.CreatedBy, CreatedAt: h.CreatedAt,
		Cursor: strconv.FormatInt(h.Cursor, 10), Failures: h.Failures, LastError: h.LastError, LastSentAt: h.LastSentAt, PausedAt: h.PausedAt}
}

// pausedJSON is a paused webhook as Needs you shows it: without its address, which may hold a token of the
// receiver's, since a workspace key sees its workspace's Needs you.
type pausedJSON struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Failures    int    `json:"failures"`
	LastError   string `json:"lastError"`
	PausedAt    int64  `json:"pausedAt"`
}

func pausedOut(h store.Webhook) pausedJSON {
	return pausedJSON{ID: h.ID, WorkspaceID: h.WorkspaceID, Failures: h.Failures, LastError: h.LastError, PausedAt: h.PausedAt}
}

// madeWebhookJSON is a new webhook, its secret shown this once.
type madeWebhookJSON struct {
	Webhook webhookJSON `json:"webhook"`
	Secret  string      `json:"secret"`
}

type webhooksJSON struct {
	Webhooks []webhookJSON `json:"webhooks"`
}

type testedJSON struct {
	OK    bool   `json:"ok"`
	Error string `json:"error" doc:"why it failed, \"\" when it did not"`
}

type webhookIn struct {
	URL   string   `json:"url"`
	Types []string `json:"types"`
}

// createWebhook makes a webhook of a workspace and answers its secret, once.
func (s *Server) createWebhook(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in webhookIn
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	types, ok := parseTypes(strings.Join(in.Types, ","))
	if !ok {
		failField(w, "types", "a list of "+strings.Join(eventTypes, ", ")+"; none or [] is every type")
		return
	}
	set, err := settings.Effective(ws.Settings)
	if err != nil {
		failWith(w, err)
		return
	}
	u, why := s.hookURL(in.URL, set.Webhooks.AllowPrivate)
	if why != "" {
		failField(w, "url", why)
		return
	}
	id := store.NewID("w_", 8)
	secret, hash, err := keys.MintWebhook(id)
	if err != nil {
		failWith(w, err)
		return
	}
	by := ""
	if c := caller(r); c.app() {
		by = c.key.ID
	}
	h, err := s.Store.CreateWebhook(store.Webhook{ID: id, WorkspaceID: ws.ID, URL: u.String(), Hash: hash, Types: strings.Join(types, ","), CreatedBy: by, CreatedAt: store.Now()})
	if errors.Is(err, store.ErrLimit) {
		fail(w, http.StatusConflict, "limit", fmt.Sprintf("a workspace has at most %d webhooks: delete one first", store.MaxWebhooks))
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, madeWebhookJSON{Webhook: webhookOut(h), Secret: secret})
}

func (s *Server) listWebhooks(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Webhooks(ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	out := []webhookJSON{}
	for _, h := range list {
		out = append(out, webhookOut(h))
	}
	writeJSON(w, http.StatusOK, webhooksJSON{Webhooks: out})
}

func (s *Server) webhook(w http.ResponseWriter, r *http.Request) (store.Webhook, bool) {
	h, err := s.Store.Webhook(r.PathValue("id"))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		failWith(w, err)
		return store.Webhook{}, false
	}
	if err != nil || !caller(r).may(h.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such webhook")
		return store.Webhook{}, false
	}
	return h, true
}

func (s *Server) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	h, ok := s.webhook(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteWebhook(h.ID); err != nil {
		failWith(w, err)
		return
	}
	s.hooks.retryAt(h.ID, time.Time{})
	if h.PausedAt != 0 {
		s.Changed() // it leaves Needs you
	}
	w.WriteHeader(http.StatusNoContent)
}

// testWebhook sends one event of type webhook.test now, signed as every send, and says how it went.
func (s *Server) testWebhook(w http.ResponseWriter, r *http.Request) {
	h, ok := s.webhook(w, r)
	if !ok {
		return
	}
	if !s.hooks.claim(h.ID, time.Now()) {
		fail(w, http.StatusConflict, "busy", "a send of this webhook runs, or it waits for its next try: test it after that")
		return
	}
	defer s.hooks.free(h.ID)
	ev := &eventJSON{ID: "0", At: store.Now(), WorkspaceID: h.WorkspaceID, Kind: "test", Actor: caller(r).caller(h.WorkspaceID).String(), Type: TypeWebhookTest}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	why := s.post(ctx, h, []*eventJSON{ev})
	if why == "" && h.PausedAt != 0 {
		if err := s.Store.ResumeWebhook(h.ID); err != nil {
			failWith(w, err)
			return
		}
		s.hooks.retryAt(h.ID, time.Time{})
		s.Changed()
	}
	writeJSON(w, http.StatusOK, testedJSON{OK: why == "", Error: why})
}

func (s *Server) sendWebhooks(ctx context.Context) {
	list, err := s.Store.ActiveWebhooks()
	if err != nil {
		s.logError("read the webhooks", err)
		return
	}
	last, err := s.Store.LastEventID()
	if err != nil {
		s.logError("read the events", err)
		return
	}
	now := time.Now()
	for _, h := range list {
		if h.Cursor >= last || !s.hooks.claim(h.ID, now) {
			continue
		}
		go func() {
			defer s.hooks.free(h.ID)
			s.deliver(ctx, h)
		}()
	}
}

// deliver sends a webhook's events after its cursor, in order, a batch at a time, until there are none or a
// send fails.
func (s *Server) deliver(ctx context.Context, h store.Webhook) {
	types, _ := parseTypes(h.Types)
	for range webhookRounds {
		if ctx.Err() != nil {
			return
		}
		now, err := s.Store.Webhook(h.ID)
		if err != nil || now.PausedAt != 0 {
			return
		}
		h.URL, h.Hash = now.URL, now.Hash
		batch, err := s.Store.EventsAfter(h.Cursor, []string{h.WorkspaceID}, webhookBatch)
		if err != nil {
			s.logError("read the events", err)
			return
		}
		if len(batch) == 0 {
			return
		}
		last := batch[len(batch)-1].ID
		cache := newNames()
		var events []*eventJSON
		for _, e := range batch {
			if ev := s.eventOut(e, cache); takes(types, ev.Type) {
				events = append(events, ev)
			}
		}
		at := int64(0) // passing by events it does not take is no send
		if len(events) > 0 {
			if why := s.post(ctx, h, events); why != "" {
				if ctx.Err() == nil {
					s.failed(h, why)
				}
				return
			}
			at = store.Now()
		}
		if err := s.Store.WebhookSent(h.ID, last, at); err != nil {
			s.logError("save a webhook", err)
			return
		}
		h.Cursor = last
		if len(batch) < webhookBatch {
			return
		}
	}
}

func (s *Server) failed(h store.Webhook, why string) {
	n, err := s.Store.WebhookFailed(h.ID, why)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.logError("save a webhook", err)
		}
		return
	}
	t := s.timing()
	if n < t.tries {
		wait := t.retryBase << min(n-1, 30)
		if wait <= 0 || wait > t.retryMax {
			wait = t.retryMax
		}
		s.hooks.retryAt(h.ID, time.Now().Add(wait))
		return
	}
	// Paused, it waits for its test, which a backoff would refuse.
	s.hooks.retryAt(h.ID, time.Time{})
	paused, err := s.Store.PauseWebhook(h.ID, store.Now())
	if err != nil {
		s.logError("save a webhook", err)
		return
	}
	if paused {
		err := s.Store.AddEvent(store.Event{WorkspaceID: h.WorkspaceID, Kind: store.EventNeedsYou, Actor: "daemon", Item: h.ID,
			Text: fmt.Sprintf("webhook paused: %d sends in a row failed, the last: %s", n, why)})
		if err != nil {
			s.logError("raise a paused webhook", err)
		}
		s.Changed()
	}
}

// post sends events to a webhook, signed, and answers why it failed, "" when the receiver took it (a 2xx
// answer).
func (s *Server) post(ctx context.Context, h store.Webhook, events []*eventJSON) string {
	body, err := json.Marshal(map[string]any{"webhook": h.ID, "workspaceId": h.WorkspaceID, "events": events})
	if err != nil {
		return whyFailed
	}
	release, ok := s.hooks.slot(ctx)
	if !ok {
		return whyTimeout
	}
	defer release()
	ws, err := s.Store.Workspace(h.WorkspaceID)
	if err != nil {
		return whyFailed
	}
	set, _ := settings.Effective(ws.Settings)
	u, why := s.hookURL(h.URL, set.Webhooks.AllowPrivate)
	if why != "" {
		return why
	}
	addrs, why := s.resolveHook(ctx, u, set.Webhooks.AllowPrivate)
	if why != "" {
		return why
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			Proxy: nil, // a proxy would resolve the name again, past the rule
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				var last error
				for _, a := range addrs {
					c, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), port))
					if err == nil {
						return c, nil
					}
					last = err
				}
				return nil, last
			},
			TLSClientConfig:        s.hookTLS.Clone(),
			DisableKeepAlives:      true,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  10 * time.Second,
			MaxResponseHeaderBytes: 16 << 10,
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return whyFailed
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "durablebrowsers-webhook/"+s.Version)
	req.Header.Set("Durable-Webhook", h.ID)
	req.Header.Set(keys.SignatureHeader, keys.SignWebhook(h.Hash, store.Now(), body))
	res, err := client.Do(req)
	if err != nil {
		var ne net.Error
		if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()) {
			return whyTimeout
		}
		return whyUnreached
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return ""
	case res.StatusCode >= 300 && res.StatusCode < 400:
		return whyRedirect + ": status " + strconv.Itoa(res.StatusCode)
	}
	return "status " + strconv.Itoa(res.StatusCode)
}

// hookURL reads a webhook's address and checks what can be checked without resolving a name: http or https, a
// host, no user or password (it would be shown in every list), no fragment, and an IP address or a name of
// this machine by the address rule.
func (s *Server) hookURL(raw string, allowPrivate bool) (*url.URL, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > urlMaxHook {
		return nil, fmt.Sprintf("an http or https address of at most %d bytes", urlMaxHook)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, "an http or https address, such as https://hooks.example/durablebrowsers"
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" || u.Opaque != "" {
		return nil, whyScheme
	}
	if u.User != nil {
		return nil, "an address without a user or password: put a token in the path or the query"
	}
	if u.Hostname() == "" {
		return nil, "an address with a host"
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return nil, "a port from 1 to 65535"
		}
	}
	u.Fragment, u.RawFragment = "", ""
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if a, err := netip.ParseAddr(host); err == nil {
		if why := s.addrRefused(a, hookPort(u), allowPrivate); why != "" {
			return nil, why
		}
		return u, ""
	}
	labels := strings.Split(host, ".")
	if lastLabel := labels[len(labels)-1]; lastLabel != "" && strings.Trim(strings.ToLower(lastLabel), "0123456789abcdefx") == "" && (lastLabel[0] >= '0' && lastLabel[0] <= '9') {
		return nil, whyNumber
	}
	if localName(host) {
		if why := s.addrRefused(netip.MustParseAddr("127.0.0.1"), hookPort(u), allowPrivate); why != "" {
			return nil, why
		}
	}
	return u, ""
}

func localName(host string) bool {
	return host == "localhost" || strings.HasSuffix(host, ".localhost")
}

// hookPort is an address's port, its scheme's own when it names none.
func hookPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// resolveHook resolves a webhook's host now and checks every address it resolves to: one address refused
// refuses the send, so that a name cannot hide this machine among public addresses.
func (s *Server) resolveHook(ctx context.Context, u *url.URL, allowPrivate bool) ([]netip.Addr, string) {
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	port := hookPort(u)
	var addrs []netip.Addr
	switch a, err := netip.ParseAddr(host); {
	case err == nil:
		addrs = []netip.Addr{a}
	case localName(host):
		addrs = []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()}
	default:
		var r Resolver = net.DefaultResolver
		if s.Resolver != nil {
			r = s.Resolver
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		found, err := r.LookupIPAddr(rctx, host)
		cancel()
		if err != nil || len(found) == 0 {
			return nil, whyUnresolved
		}
		for _, f := range found {
			if a, ok := netip.AddrFromSlice(f.IP); ok {
				addrs = append(addrs, a)
			}
		}
	}
	if len(addrs) == 0 {
		return nil, whyUnresolved
	}
	for _, a := range addrs {
		if why := s.addrRefused(a, port, allowPrivate); why != "" {
			return nil, why
		}
	}
	return addrs, ""
}

// addrRefused is the address rule for one address on a port: why a webhook may not send there, "" when it
// may.
func (s *Server) addrRefused(a netip.Addr, port string, allowPrivate bool) string {
	// An IPv4 address inside IPv6 is held to the rule of the IPv4 one.
	a = address.Unembed(a)
	kind := address.Classify(a)
	if kind == address.Metadata {
		return whyMetadata
	}
	if ((a.IsLoopback() || a.IsUnspecified()) && s.selfPort(port)) || s.selfAddr(a, port) {
		return whySelf
	}
	if a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return whyNever
	}
	if kind == address.Private && !allowPrivate {
		return whyPrivate
	}
	return ""
}

// selfAddr reports whether an address on a port is one the daemon serves on by its IP address: the address beyond
// loopback (serve --listen), in any form of it.
func (s *Server) selfAddr(a netip.Addr, port string) bool {
	if s.Tools == nil {
		return false
	}
	for _, self := range s.Tools.Self {
		host, p, err := net.SplitHostPort(self)
		if err != nil || p != port {
			continue
		}
		if b, err := netip.ParseAddr(host); err == nil && address.Unembed(b) == a {
			return true
		}
	}
	return false
}

// selfPort reports whether a port is one the daemon serves on.
func (s *Server) selfPort(port string) bool {
	if s.Tools == nil {
		return false
	}
	for _, self := range s.Tools.Self {
		if _, p, err := net.SplitHostPort(self); err == nil && p == port {
			return true
		}
	}
	return false
}
