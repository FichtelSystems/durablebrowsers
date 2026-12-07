package page

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// waitFor waits for an event of the fake browser to reach the page's buffer.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 500; i++ {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func consoleLast(p *Page) int {
	p.watch.mu.Lock()
	defer p.watch.mu.Unlock()
	if p.watch.con == nil {
		return 0
	}
	return p.watch.con.last
}

func netLast(p *Page) int {
	p.watch.mu.Lock()
	defer p.watch.mu.Unlock()
	if p.watch.net == nil {
		return 0
	}
	return p.watch.net.last
}

func texts(r ConsoleReport) []string {
	var out []string
	for _, e := range r.Entries {
		out = append(out, e.Level+" "+e.Text)
	}
	return out
}

// A page nobody asked about has no buffer and no enabled domain.
func TestWatchStartsWithTheFirstCall(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.Console("T0", "log", "before")
	b.NetGet("T0", "r0", "https://shop.test/a", "Fetch", 200, 10)
	if slices.Contains(b.Calls(), "Runtime.enable") || slices.Contains(b.Calls(), "Network.enable") || b.Enabled("T0", "Runtime") || b.Enabled("T0", "Network") {
		t.Fatalf("a domain was enabled without a call: %v", b.Calls())
	}
	if p.watch.con != nil || p.watch.net != nil {
		t.Fatal("a buffer exists before a call")
	}
	r, err := p.Console(ctx, ConsoleQuery{})
	if err != nil || !r.Started || len(r.Entries) != 0 {
		t.Fatalf("first call: %+v, %v", r, err)
	}
	if !b.Enabled("T0", "Runtime") || b.Enabled("T0", "Network") {
		t.Errorf("the console call must enable Runtime alone")
	}
	if r, _ = p.Console(ctx, ConsoleQuery{}); r.Started {
		t.Error("the second call says it started")
	}
	if _, err := p.Network(ctx, NetworkQuery{}); err != nil || !b.Enabled("T0", "Network") {
		t.Errorf("network: %v", err)
	}
}

func TestConsoleLevelsFilterAndCursor(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Console(ctx, ConsoleQuery{}); err != nil {
		t.Fatal(err)
	}
	b.Console("T0", "log", "hello", 3)
	b.Console("T0", "debug", "noise")
	b.Console("T0", "warning", "careful")
	b.Console("T0", "error", "broken", cdptest.Object{Description: "Object", Props: []map[string]any{{"name": "a", "type": "number", "value": "1"}, {"name": "b", "type": "string", "value": "x"}}})
	b.Console("T0", "assert", "nope")
	b.Console("T0", "clear")
	b.Exception("T0", "TypeError: x is undefined\n    at app.js:7", "https://dw:hunter2@shop.test/app.js?v=1", 7)
	waitFor(t, "seven events", func() bool { return consoleLast(p) == 6 })

	// Since the last call: all, once.
	r, err := p.Console(ctx, ConsoleQuery{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"log hello 3", "debug noise", "warn careful", `error broken Object {a: 1, b: "x"}`, "error Assertion failed: nope", "error Uncaught TypeError: x is undefined"}
	if got := texts(r); !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	last := r.Entries[len(r.Entries)-1]
	if !last.Uncaught || last.Line != 7 || last.Source != "https://shop.test/app.js?v=1" || strings.Contains(last.Source, "hunter2") {
		t.Errorf("the uncaught error: %+v", last)
	}
	if r.Entries[0].Source != "https://shop.test/app.js" || r.Entries[0].Line != 7 {
		t.Errorf("a message's place: %+v", r.Entries[0])
	}
	if r, _ = p.Console(ctx, ConsoleQuery{}); len(r.Entries) != 0 {
		t.Errorf("read twice: %v", texts(r))
	}

	// An explicit number reads again and leaves the mark.
	zero := 0
	r, _ = p.Console(ctx, ConsoleQuery{Since: &zero, Level: "warn"})
	if got := texts(r); len(got) != 4 || got[0] != "warn careful" {
		t.Errorf("warn and up: %q", got)
	}
	r, _ = p.Console(ctx, ConsoleQuery{Since: &zero, Text: "HELLO"})
	if got := texts(r); len(got) != 1 {
		t.Errorf("text filter: %q", got)
	}
	// A limit cuts and says where to go on.
	r, _ = p.Console(ctx, ConsoleQuery{Since: &zero, Limit: 2})
	if len(r.Entries) != 2 || r.More != 4 || r.Next != 2 {
		t.Errorf("limit: %+v", r)
	}
	if _, err := p.Console(ctx, ConsoleQuery{Level: "loud"}); err == nil {
		t.Error("an unknown level")
	}

	// A filtered default call consumes what it skipped.
	b.Console("T0", "log", "a")
	b.Console("T0", "error", "b")
	waitFor(t, "two more", func() bool { return consoleLast(p) == 8 })
	r, _ = p.Console(ctx, ConsoleQuery{Level: "error"})
	if got := texts(r); !slices.Equal(got, []string{"error b"}) {
		t.Errorf("errors: %q", got)
	}
	if r, _ = p.Console(ctx, ConsoleQuery{}); len(r.Entries) != 0 {
		t.Errorf("the skipped one came back: %v", texts(r))
	}
}

// The buffer is bounded in count and in bytes, a long message is cut, and a reader who was too slow is told how many it missed.
func TestConsoleIsBounded(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Console(ctx, ConsoleQuery{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxConsoleEntries+50; i++ {
		b.Console("T0", "log", fmt.Sprint("m", i))
	}
	waitFor(t, "all", func() bool { return consoleLast(p) == maxConsoleEntries+50 })
	r, _ := p.Console(ctx, ConsoleQuery{Limit: maxWatchLimit})
	if len(r.Entries) != maxConsoleEntries || r.Missed != 50 || r.Entries[0].Text != "m50" {
		t.Fatalf("%d entries, missed %d, first %q", len(r.Entries), r.Missed, r.Entries[0].Text)
	}

	b.Console("T0", "log", strings.Repeat("é", 5000))
	waitFor(t, "one more", func() bool { return consoleLast(p) == maxConsoleEntries+51 })
	r, _ = p.Console(ctx, ConsoleQuery{})
	if n := len([]rune(r.Entries[0].Text)); n != maxConsoleText+1 { // and the ellipsis
		t.Errorf("a long message has %d characters", n)
	}
	// Bytes: 100 messages of a thousand characters (2 KB each) do not fit.
	for i := 0; i < 100; i++ {
		b.Console("T0", "log", strings.Repeat("é", 1000))
	}
	waitFor(t, "a hundred", func() bool { return consoleLast(p) == maxConsoleEntries+151 })
	p.watch.mu.Lock()
	n, size := len(p.watch.con.items), p.watch.con.bytes
	p.watch.mu.Unlock()
	if size > maxConsoleBytes || n >= 100 {
		t.Errorf("%d entries, %d bytes", n, size)
	}
}

func TestNetworkRequests(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Network(ctx, NetworkQuery{}); err != nil {
		t.Fatal(err)
	}
	b.NetGet("T0", "1", "https://shop.test/", "Document", 200, 5120)
	b.NetGet("T0", "2", "https://dw:hunter2@shop.test/api/cart?x=1", "XHR", 404, 12)
	b.NetStart("T0", "3", "POST", "https://shop.test/api/order", "Fetch")
	b.NetStart("T0", "4", "GET", "https://ads.test/pixel.gif", "Image")
	b.NetFailed("T0", "4", "net::ERR_BLOCKED_BY_CLIENT", "")
	b.NetStart("T0", "5", "GET", "http://127.0.0.1:1/x", "Fetch")
	b.NetFailed("T0", "5", "net::ERR_CONNECTION_REFUSED", "")
	b.NetStart("T0", "6", "GET", "https://shop.test/old", "Document")
	b.NetRedirect("T0", "6", "GET", "https://shop.test/old", 301, "https://shop.test/new")
	b.NetResponse("T0", "6", 200, "text/html")
	b.NetFinished("T0", "6", 700)
	b.NetStart("T0", "7", "GET", "https://shop.test/csp", "Script")
	b.NetFailed("T0", "7", "net::ERR_BLOCKED_BY_CSP", "csp")
	// The last event is request 7's failure, not its start: wait until it is no longer in flight, so the report reads it failed.
	waitFor(t, "ten requests", func() bool {
		p.watch.mu.Lock()
		defer p.watch.mu.Unlock()
		return p.watch.net != nil && p.watch.net.last == 8 && !p.watch.flying["7"]
	})

	r, err := p.Network(ctx, NetworkQuery{})
	if err != nil || len(r.Requests) != 8 {
		t.Fatalf("%+v, %v", r, err)
	}
	by := map[string]Request{}
	for _, q := range r.Requests {
		by[q.URL] = q
	}
	doc := by["https://shop.test/"]
	if doc.Status != 200 || doc.Size != 5120 || doc.Type != "document" || doc.Method != "GET" || !doc.Done || doc.Millis != 100 {
		t.Errorf("the page: %+v", doc)
	}
	if q := by["https://shop.test/api/cart?x=1"]; q.Status != 404 || q.Type != "xhr" {
		t.Errorf("a 404 (and no login in the address): %+v", q)
	}
	if q := by["https://shop.test/api/order"]; q.Done || q.Method != "POST" {
		t.Errorf("pending: %+v", q)
	}
	if q := by["https://ads.test/pixel.gif"]; !q.Blocked || q.Failed == "" {
		t.Errorf("the address rules: %+v", q)
	}
	if q := by["http://127.0.0.1:1/x"]; q.Blocked || q.Failed != "CONNECTION_REFUSED" {
		t.Errorf("refused: %+v", q)
	}
	if q := by["https://shop.test/old"]; q.Status != 301 || !q.Done {
		t.Errorf("redirect: %+v", q)
	}
	if q := by["https://shop.test/new"]; q.Status != 200 {
		t.Errorf("redirect target: %+v", q)
	}
	if q := by["https://shop.test/csp"]; !q.Blocked || !strings.Contains(q.Failed, "csp") {
		t.Errorf("policy: %+v", q)
	}
	for _, q := range r.Requests {
		if strings.Contains(q.URL, "hunter2") {
			t.Errorf("a login in %q", q.URL)
		}
	}

	zero := 0
	count := func(q NetworkQuery) int {
		q.Since = &zero
		r, err := p.Network(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return len(r.Requests)
	}
	for q, want := range map[NetworkQuery]int{
		{Status: "failed"}:  3,
		{Status: "blocked"}: 2,
		{Status: "pending"}: 1,
		{Status: "4xx"}:     1,
		{Status: "404"}:     1,
		{Status: "2xx"}:     2,
		{Type: "XHR"}:       1,
		{Method: "post"}:    1,
		{URL: "SHOP.TEST/"}: 6,
	} {
		if got := count(q); got != want {
			t.Errorf("%+v: %d, want %d", q, got, want)
		}
	}
	if _, err := p.Network(ctx, NetworkQuery{Status: "oops"}); err == nil {
		t.Error("a bad status")
	}

	// The pending one is answered later and shows with its answer when asked for again.
	b.NetResponse("T0", "3", 201, "application/json")
	b.NetFinished("T0", "3", 40)
	waitFor(t, "the end", func() bool {
		p.watch.mu.Lock()
		defer p.watch.mu.Unlock()
		return p.watch.byID["3"].Done
	})
	r, _ = p.Network(ctx, NetworkQuery{Since: &zero, URL: "order"})
	if len(r.Requests) != 1 || r.Requests[0].Status != 201 {
		t.Errorf("%+v", r)
	}
}

func TestNetworkIsBounded(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Network(ctx, NetworkQuery{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < maxRequests+20; i++ {
		b.NetStart("T0", fmt.Sprint("r", i), "GET", fmt.Sprintf("https://shop.test/%d", i), "Fetch")
	}
	waitFor(t, "all", func() bool { return netLast(p) == maxRequests+20 })
	r, _ := p.Network(ctx, NetworkQuery{Limit: maxWatchLimit})
	if len(r.Requests) != maxWatchLimit || r.More != maxRequests-maxWatchLimit || r.Missed != 20 || r.Next != 20+maxWatchLimit {
		t.Fatalf("%d requests, more %d, missed %d, next %d", len(r.Requests), r.More, r.Missed, r.Next)
	}
	// The evicted ones are forgotten by id, so a late answer finds nothing.
	p.watch.mu.Lock()
	n := len(p.watch.byID)
	p.watch.mu.Unlock()
	if n != maxRequests {
		t.Errorf("%d ids kept", n)
	}
	b.NetFinished("T0", "r0", 1)
	// Long addresses are cut, and the bytes are bounded.
	for i := 0; i < 400; i++ {
		b.NetStart("T0", fmt.Sprint("L", i), "GET", "https://shop.test/"+strings.Repeat("a", 2000), "Fetch")
	}
	waitFor(t, "long", func() bool { return netLast(p) == maxRequests+420 })
	p.watch.mu.Lock()
	size := p.watch.net.bytes
	p.watch.mu.Unlock()
	if size > maxRequestBytes {
		t.Errorf("%d bytes", size)
	}
	r, _ = p.Network(ctx, NetworkQuery{URL: "aaa", Limit: 1})
	if len(r.Requests) != 1 || len([]rune(r.Requests[0].URL)) > maxRequestURL+1 {
		t.Errorf("address length: %+v", r.Requests)
	}
}

// What the buffers hold is gone with the page, and a new one starts at zero.
func TestWatchBelongsToThePage(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	p.Console(ctx, ConsoleQuery{})
	b.Console("T0", "log", "old")
	waitFor(t, "one", func() bool { return consoleLast(p) == 1 })
	p.Detach()
	q, err := Attach(ctx, b.CDP(), "T0")
	if err != nil {
		t.Fatal(err)
	}
	r, err := q.Console(ctx, ConsoleQuery{})
	if err != nil || !r.Started || len(r.Entries) != 0 {
		t.Errorf("%+v, %v", r, err)
	}
}
