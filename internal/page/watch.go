package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// What a tab's page said to its console and which requests it made, for browser_console and browser_network.

// The bounds of the two buffers.
const (
	maxConsoleEntries = 200
	maxConsoleBytes   = 64 << 10
	maxConsoleText    = 1000 // characters of one message
	maxRequests       = 300
	maxRequestBytes   = 96 << 10
	maxRequestURL     = 300 // characters of an address
	maxWatchLimit     = 200
	defaultWatchLimit = 50
)

// slot is an entry of a feed with the number it was given.
type slot[T any] struct {
	seq, size int
	v         T
}

// feed is a bounded list of entries, oldest first, numbered from 1.
type feed[T any] struct {
	items    []slot[T]
	bytes    int
	last     int // the number of the newest entry
	mark     int
	maxN     int
	maxBytes int
	evict    func(T)
}

func (f *feed[T]) add(v T, size int) int {
	f.last++
	f.items = append(f.items, slot[T]{f.last, size, v})
	f.bytes += size
	for len(f.items) > 1 && (len(f.items) > f.maxN || f.bytes > f.maxBytes) {
		old := f.items[0]
		f.bytes -= old.size
		f.items[0] = slot[T]{}
		f.items = f.items[1:]
		if f.evict != nil {
			f.evict(old.v)
		}
	}
	if len(f.items) > 2*f.maxN { // let the array go
		f.items = append([]slot[T](nil), f.items...)
	}
	return f.last
}

// read lists the entries after a number that match, at most limit.
func (f *feed[T]) read(since *int, limit int, match func(T) bool) (out []slot[T], more int, next, missed int) {
	from := f.mark
	if since != nil {
		from = max(*since, 0)
	}
	first := f.last + 1
	if len(f.items) > 0 {
		first = f.items[0].seq
	}
	missed = max(0, first-from-1)
	next = f.last
	for _, it := range f.items {
		if it.seq <= from || !match(it.v) {
			continue
		}
		if len(out) == limit {
			more++
			continue
		}
		out = append(out, it)
	}
	if more > 0 {
		next = out[len(out)-1].seq
	}
	if since == nil {
		f.mark = next
	}
	return out, more, next, missed
}

// watch is the state of the console and network buffers of one page.
type watch struct {
	mu sync.Mutex

	con      *feed[*ConsoleEntry]
	conSet   bool // its handlers are registered
	conStart bool // Runtime.enable was sent

	net      *feed[*Request]
	byID     map[string]*Request
	flying   map[string]bool // requests begun and not ended, for Wait's quiet
	netAt    time.Time       // the last request begun or ended
	netSet   bool
	netStart bool
}

// ConsoleEntry is a message of the page's console or an error it did not catch.
type ConsoleEntry struct {
	Seq      int
	At       time.Time
	Level    string // debug, log, info, warn or error
	Text     string
	Source   string // the script's address, without a login
	Line     int
	Uncaught bool
}

type Request struct {
	Seq     int
	At      time.Time
	Method  string
	URL     string
	Type    string // document, script, xhr, fetch, image ... lower case
	Status  int    // 0 until an answer came
	Mime    string
	Size    int64 // bytes on the wire
	Millis  int64 // from the start to the end
	Done    bool
	Failed  string // why it failed, "" when it did not
	Blocked bool   // stopped by the address rules or the page's own policy
	id      string
	start   float64
}

var levels = []string{"debug", "log", "info", "warn", "error"}

// Level is a console level's rank, or -1.
func levelRank(s string) int {
	if s == "warning" {
		s = "warn"
	}
	for i, l := range levels {
		if l == s {
			return i
		}
	}
	return -1
}

// ConsoleQuery says which messages to read.
type ConsoleQuery struct {
	Level string // the lowest level to show
	Text  string // a part of the message, any case
	Since *int   // entries after this number; nil: after the last call
	Limit int
}

type ConsoleReport struct {
	Entries []ConsoleEntry
	More    int  // matches left after Limit
	Next    int  // the number to give as Since to go on
	Missed  int  // entries dropped before the first one shown
	Started bool // this call began recording
}

// Console reads the tab's console messages and uncaught errors since the last call, or since a number.
func (p *Page) Console(ctx context.Context, q ConsoleQuery) (ConsoleReport, error) {
	lowest := 0
	if q.Level != "" {
		if lowest = levelRank(q.Level); lowest < 0 {
			return ConsoleReport{}, fmt.Errorf("level is one of %s", strings.Join(levels, ", "))
		}
	}
	limit, err := watchLimit(q.Limit)
	if err != nil {
		return ConsoleReport{}, err
	}
	started, err := p.startConsole(ctx)
	if err != nil {
		return ConsoleReport{}, err
	}
	text := strings.ToLower(q.Text)
	w := &p.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	out, more, next, missed := w.con.read(q.Since, limit, func(e *ConsoleEntry) bool {
		return levelRank(e.Level) >= lowest && (text == "" || strings.Contains(strings.ToLower(e.Text), text))
	})
	r := ConsoleReport{More: more, Next: next, Missed: missed, Started: started}
	for _, it := range out {
		e := *it.v
		e.Seq = it.seq
		r.Entries = append(r.Entries, e)
	}
	return r, nil
}

func watchLimit(n int) (int, error) {
	switch {
	case n < 0:
		return 0, errors.New("limit is not negative")
	case n == 0:
		return defaultWatchLimit, nil
	}
	return min(n, maxWatchLimit), nil
}

// startConsole registers the console's handlers, once, and then enables the domain: an event that comes before a handler is dropped.
func (p *Page) startConsole(ctx context.Context) (started bool, err error) {
	w := &p.watch
	w.mu.Lock()
	if w.conStart {
		w.mu.Unlock()
		return false, nil
	}
	if !w.conSet {
		w.con = &feed[*ConsoleEntry]{maxN: maxConsoleEntries, maxBytes: maxConsoleBytes}
		w.conSet = true
		p.s.On("Runtime.consoleAPICalled", p.onConsole)
		p.s.On("Runtime.exceptionThrown", p.onException)
	}
	w.mu.Unlock()
	if err := p.s.Call(ctx, "Runtime.enable", nil, nil); err != nil {
		return false, fmt.Errorf("page: console: %w", err)
	}
	w.mu.Lock()
	w.conStart = true
	w.mu.Unlock()
	return true, nil
}

// remoteObject is an argument of a console call, as far as a line needs it.
type remoteObject struct {
	Type        string          `json:"type"`
	Subtype     string          `json:"subtype"`
	Description string          `json:"description"`
	Value       json.RawMessage `json:"value"`
	Unserial    string          `json:"unserializableValue"`
	Preview     *struct {
		Properties []struct {
			Name  string `json:"name"`
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"properties"`
		Overflow bool `json:"overflow"`
	} `json:"preview"`
}

// text is how a line shows one argument: strings as they are, other values as JSON, an object by its preview.
func (o remoteObject) text() string {
	switch {
	case len(o.Value) > 0 && o.Type == "string":
		var s string
		if json.Unmarshal(o.Value, &s) == nil {
			return s
		}
	case len(o.Value) > 0:
		return string(o.Value)
	case o.Unserial != "":
		return o.Unserial
	case o.Type == "undefined":
		return "undefined"
	case o.Subtype == "error":
		return firstLine(o.Description)
	case o.Preview != nil && len(o.Preview.Properties) > 0:
		var parts []string
		for i, pr := range o.Preview.Properties {
			if i == 8 {
				break
			}
			v := pr.Value
			if pr.Type == "string" {
				v = strconv.Quote(clipChars(v, 40))
			}
			if o.Subtype == "array" {
				parts = append(parts, v)
			} else {
				parts = append(parts, pr.Name+": "+v)
			}
		}
		if o.Preview.Overflow || len(o.Preview.Properties) > 8 {
			parts = append(parts, "…")
		}
		if o.Subtype == "array" {
			return o.Description + " [" + strings.Join(parts, ", ") + "]"
		}
		return o.Description + " {" + strings.Join(parts, ", ") + "}"
	case o.Description != "":
		return o.Description
	}
	return o.Type
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// clipChars cuts s at n characters, never inside one.
func clipChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func levelOf(typ string) string {
	switch typ {
	case "debug":
		return "debug"
	case "info":
		return "info"
	case "warning":
		return "warn"
	case "error", "assert":
		return "error"
	}
	return "log"
}

func (p *Page) onConsole(e cdp.Event) {
	var ev struct {
		Type       string         `json:"type"`
		Args       []remoteObject `json:"args"`
		StackTrace *struct {
			CallFrames []struct {
				URL  string `json:"url"`
				Line int    `json:"lineNumber"`
			} `json:"callFrames"`
		} `json:"stackTrace"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	switch ev.Type {
	case "clear", "endGroup", "endGroupCollapsed", "profile", "profileEnd":
		return
	}
	parts := make([]string, 0, len(ev.Args))
	// Parsed first, then the secrets out of every string, before a cut.
	book := p.book.Load()
	for _, a := range ev.Args {
		book.scrubRemote(&a)
		parts = append(parts, a.text())
	}
	text := book.scrub(strings.Join(parts, " "))
	if ev.Type == "assert" {
		text = strings.TrimSpace("Assertion failed: " + text)
	}
	en := &ConsoleEntry{At: time.Now(), Level: levelOf(ev.Type), Text: clipChars(text, maxConsoleText)}
	if ev.StackTrace != nil && len(ev.StackTrace.CallFrames) > 0 {
		f := ev.StackTrace.CallFrames[0]
		en.Source, en.Line = clipChars(book.scrub(address.Bare(f.URL)), maxRequestURL), f.Line+1
	}
	p.addConsole(en)
}

func (p *Page) onException(e cdp.Event) {
	var ev struct {
		Details struct {
			Text      string `json:"text"`
			URL       string `json:"url"`
			Line      int    `json:"lineNumber"`
			Exception *struct {
				Description string          `json:"description"`
				Value       json.RawMessage `json:"value"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	d := ev.Details
	text := d.Text
	if d.Exception != nil {
		switch {
		case d.Exception.Description != "":
			text += " " + firstLine(d.Exception.Description)
		case len(d.Exception.Value) > 0:
			text += " " + remoteObject{Type: "string", Value: d.Exception.Value}.text()
		}
	}
	en := &ConsoleEntry{
		At: time.Now(), Level: "error", Uncaught: true, Text: clipChars(p.scrubText(strings.TrimSpace(text)), maxConsoleText),
		Source: clipChars(p.scrubText(address.Bare(d.URL)), maxRequestURL), Line: d.Line + 1,
	}
	p.addConsole(en)
}

func (p *Page) addConsole(en *ConsoleEntry) {
	w := &p.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.con != nil {
		w.con.add(en, len(en.Text)+len(en.Source)+48)
	}
}

// NetworkQuery says which requests to read.
type NetworkQuery struct {
	URL    string // a part of the address, any case
	Status string // 404, 4xx, failed, blocked or pending
	Type   string // document, script, xhr, fetch, image ...
	Method string
	Since  *int
	Limit  int
}

// NetworkReport is what a read of the requests found.
type NetworkReport struct {
	Requests []Request
	More     int
	Next     int
	Missed   int
	Started  bool
}

// statusMatch makes a filter on the status of a request, or says what is wrong with it.
func statusMatch(s string) (func(*Request) bool, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "":
		return func(*Request) bool { return true }, nil
	case s == "failed":
		return func(r *Request) bool { return r.Failed != "" }, nil
	case s == "blocked":
		return func(r *Request) bool { return r.Blocked }, nil
	case s == "pending":
		return func(r *Request) bool { return !r.Done }, nil
	case len(s) == 3 && s[1:] == "xx" && s[0] >= '1' && s[0] <= '5':
		c := int(s[0] - '0')
		return func(r *Request) bool { return r.Status/100 == c }, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 100 && n <= 599 {
		return func(r *Request) bool { return r.Status == n }, nil
	}
	return nil, errors.New("status is a code (404), a class (4xx), failed, blocked or pending")
}

// Network reads the tab's requests since the last call, or since a number.
func (p *Page) Network(ctx context.Context, q NetworkQuery) (NetworkReport, error) {
	status, err := statusMatch(q.Status)
	if err != nil {
		return NetworkReport{}, err
	}
	limit, err := watchLimit(q.Limit)
	if err != nil {
		return NetworkReport{}, err
	}
	started, err := p.startNetwork(ctx)
	if err != nil {
		return NetworkReport{}, err
	}
	sub, typ, method := strings.ToLower(q.URL), strings.ToLower(q.Type), strings.ToUpper(q.Method)
	w := &p.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	out, more, next, missed := w.net.read(q.Since, limit, func(r *Request) bool {
		return status(r) && (typ == "" || r.Type == typ) && (method == "" || r.Method == method) &&
			(sub == "" || strings.Contains(strings.ToLower(r.URL), sub))
	})
	r := NetworkReport{More: more, Next: next, Missed: missed, Started: started}
	for _, it := range out {
		q := *it.v
		q.Seq = it.seq
		r.Requests = append(r.Requests, q)
	}
	return r, nil
}

func (p *Page) startNetwork(ctx context.Context) (started bool, err error) {
	w := &p.watch
	w.mu.Lock()
	if w.netStart {
		w.mu.Unlock()
		return false, nil
	}
	if !w.netSet {
		w.byID = map[string]*Request{}
		w.flying = map[string]bool{}
		w.net = &feed[*Request]{maxN: maxRequests, maxBytes: maxRequestBytes, evict: func(r *Request) {
			if w.byID[r.id] == r {
				delete(w.byID, r.id)
			}
		}}
		w.netSet = true
		p.s.On("Network.requestWillBeSent", p.onRequest)
		p.s.On("Network.responseReceived", p.onResponse)
		p.s.On("Network.loadingFinished", p.onFinished)
		p.s.On("Network.loadingFailed", p.onFailed)
	}
	w.mu.Unlock()
	// No body is read, so Chrome need not keep them: a small buffer only.
	params := map[string]any{"maxTotalBufferSize": 1 << 20, "maxResourceBufferSize": 256 << 10}
	if err := p.s.Call(ctx, "Network.enable", params, nil); err != nil {
		return false, fmt.Errorf("page: network: %w", err)
	}
	w.mu.Lock()
	w.netStart = true
	w.mu.Unlock()
	return true, nil
}

func (p *Page) onRequest(e cdp.Event) {
	var ev struct {
		ID        string  `json:"requestId"`
		Type      string  `json:"type"`
		Timestamp float64 `json:"timestamp"`
		Request   struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
		Redirect *struct {
			Status int `json:"status"`
		} `json:"redirectResponse"`
	}
	if json.Unmarshal(e.Params, &ev) != nil || ev.ID == "" {
		return
	}
	w := &p.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.net == nil {
		return
	}
	if old := w.byID[ev.ID]; old != nil && ev.Redirect != nil {
		old.Status, old.Done = ev.Redirect.Status, true
		old.Millis = millis(old.start, ev.Timestamp)
	}
	r := &Request{
		At: time.Now(), id: ev.ID, start: ev.Timestamp, Method: ev.Request.Method,
		URL:  clipChars(p.scrubText(address.Bare(ev.Request.URL)), maxRequestURL),
		Type: strings.ToLower(ev.Type),
	}
	w.byID[ev.ID] = r
	w.flying[ev.ID], w.netAt = true, time.Now()
	w.net.add(r, len(r.URL)+96)
}

func millis(from, to float64) int64 {
	if to < from {
		return 0
	}
	return int64((to-from)*1000 + 0.5)
}

// ended notes that a request is over, with the buffer's lock held.
func (p *Page) ended(id string) {
	delete(p.watch.flying, id)
	p.watch.netAt = time.Now()
}

// request is the live request of an event, with the buffer's lock held.
func (p *Page) request(id string) *Request { return p.watch.byID[id] }

func (p *Page) onResponse(e cdp.Event) {
	var ev struct {
		ID       string `json:"requestId"`
		Response struct {
			Status int    `json:"status"`
			Mime   string `json:"mimeType"`
		} `json:"response"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	p.watch.mu.Lock()
	defer p.watch.mu.Unlock()
	if r := p.request(ev.ID); r != nil {
		r.Status, r.Mime = ev.Response.Status, clipChars(ev.Response.Mime, 60)
	}
}

func (p *Page) onFinished(e cdp.Event) {
	var ev struct {
		ID        string  `json:"requestId"`
		Timestamp float64 `json:"timestamp"`
		Size      float64 `json:"encodedDataLength"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	p.watch.mu.Lock()
	defer p.watch.mu.Unlock()
	p.ended(ev.ID)
	if r := p.request(ev.ID); r != nil {
		r.Done, r.Size, r.Millis = true, int64(ev.Size), millis(r.start, ev.Timestamp)
	}
}

func (p *Page) onFailed(e cdp.Event) {
	var ev struct {
		ID        string  `json:"requestId"`
		Timestamp float64 `json:"timestamp"`
		ErrorText string  `json:"errorText"`
		Canceled  bool    `json:"canceled"`
		Blocked   string  `json:"blockedReason"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	p.watch.mu.Lock()
	defer p.watch.mu.Unlock()
	p.ended(ev.ID)
	r := p.request(ev.ID)
	if r == nil {
		return
	}
	r.Done, r.Millis = true, millis(r.start, ev.Timestamp)
	switch {
	case ev.ErrorText == blocked:
		r.Blocked, r.Failed = true, "blocked by the address rules"
	case ev.Blocked != "":
		r.Blocked, r.Failed = true, "blocked ("+clipChars(ev.Blocked, 30)+")"
	case ev.Canceled:
		r.Failed = "canceled"
	default:
		r.Failed = clipChars(strings.TrimPrefix(ev.ErrorText, "net::ERR_"), 60)
	}
}
