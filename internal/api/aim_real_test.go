package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// socketLog reads a live socket for as long as the test runs and keeps what arrived, in the order it arrived.
type socketLog struct {
	mu     sync.Mutex
	events []socketEvent
}

type socketEvent struct {
	text  string // a text message
	frame []byte // a picture
}

func readInto(ctx context.Context, ws *websocket.Conn) *socketLog {
	l := &socketLog{}
	go func() {
		for {
			kind, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			l.mu.Lock()
			if kind == websocket.MessageText {
				l.events = append(l.events, socketEvent{text: string(data)})
			} else {
				l.events = append(l.events, socketEvent{frame: data})
			}
			l.mu.Unlock()
		}
	}()
	return l
}

func (l *socketLog) snapshot() []socketEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]socketEvent(nil), l.events...)
}

func (l *socketLog) quiet(t *testing.T) []byte {
	t.Helper()
	for range 60 {
		n := len(l.snapshot())
		time.Sleep(time.Second)
		ev := l.snapshot()
		if len(ev) == n {
			for i := len(ev) - 1; i >= 0; i-- {
				if ev[i].frame != nil {
					return ev[i].frame
				}
			}
			t.Fatal("no picture before the click")
		}
	}
	t.Fatal("the picture never came to rest")
	return nil
}

func TestRealAimComesBeforeThePictureChanges(t *testing.T) {
	d, site, cs := startReal(t, "claude-code")
	opened := tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/keys", "motion": "off"})
	s := sessionOf(t, opened)
	button := refIn(t, opened, `button "Click me"`)

	_, ticket := d.socketTicket(d.login().Value, s)
	ws, code, err := d.socket("/api/v1/sessions/"+s+"/live?width=640&aim=1", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	log := readInto(ctx, ws)
	before := log.quiet(t)
	start := len(log.snapshot())

	tool(t, cs, false, "browser_click", map[string]any{"ref": button})

	var events []socketEvent
	aimAt, changedAt := -1, -1
	for range 100 {
		time.Sleep(100 * time.Millisecond)
		events = log.snapshot()
		for i := start; i < len(events); i++ {
			if aimAt < 0 && strings.HasPrefix(events[i].text, `{"aim"`) {
				aimAt = i
			}
			if changedAt < 0 && events[i].frame != nil && !bytes.Equal(events[i].frame, before) {
				changedAt = i
			}
		}
		if aimAt >= 0 && changedAt >= 0 {
			break
		}
	}
	if aimAt < 0 || changedAt < 0 {
		t.Fatalf("aim at %d, first changed picture at %d of %d events after the click began", aimAt, changedAt, len(events)-start)
	}
	if aimAt > changedAt {
		t.Errorf("the aim (event %d) came after the first picture that differs (event %d)", aimAt, changedAt)
	}
	var m struct{ Aim aimMsg }
	if err := json.Unmarshal([]byte(events[aimAt].text), &m); err != nil {
		t.Fatal(err)
	}
	t.Logf("aim %s; first changed picture %d events later", events[aimAt].text, changedAt-aimAt)
	if m.Aim.Ref != button || m.Aim.Tool != "browser_click" || m.Aim.Client != "claude-code" || m.Aim.Box[2] <= 0 {
		t.Errorf("the aim: %+v", m.Aim)
	}
	if strings.Contains(events[aimAt].text, d.secret) {
		t.Error("the key is in the aim")
	}
}

// A fingerprint of the page's own document: its size, how many elements it has, a hash of its markup and how
// many mutations an observer saw.
const pageFingerprint = `(() => { const h = document.documentElement.outerHTML; let x = 0; for (let i = 0; i < h.length; i++) x = (x * 31 + h.charCodeAt(i)) | 0;
	return JSON.stringify([h.length, document.querySelectorAll('*').length, x, window.__added]) })()`

func TestRealRefsAddNothingToThePage(t *testing.T) {
	d, site, cs := startReal(t, "claude-code")
	opened := tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/keys", "motion": "off"})
	s := sessionOf(t, opened)
	field := refIn(t, opened, `textbox "Type here"`)
	body := func(answer string) string {
		_, rest, _ := strings.Cut(answer, "\n")
		return rest
	}
	snapshot := func() string {
		return body(tool(t, cs, false, "browser_snapshot", map[string]any{"mode": "full"}))
	}
	baseline := snapshot()
	// Every mutation of the page from here on is counted.
	tool(t, cs, false, "browser_evaluate", map[string]any{"expression": `(() => { window.__added = 0; new MutationObserver(r => { window.__added += r.length }).observe(document, {subtree: true, childList: true, attributes: true, characterData: true}); return 1 })()`})
	fingerprint := func() string {
		return strings.TrimSpace(body(tool(t, cs, false, "browser_evaluate", map[string]any{"expression": pageFingerprint})))
	}
	before := fingerprint()

	_, ticket := d.socketTicket(d.login().Value, s)
	ws, code, err := d.socket("/api/v1/sessions/"+s+"/live?width=640&aim=1&refs=1", "ticket="+ticket)
	if err != nil {
		t.Fatalf("live: %d %v", code, err)
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	log := readInto(ctx, ws)
	refsSeen := func() (n int, last string) {
		for _, e := range log.snapshot() {
			if strings.HasPrefix(e.text, `{"refs"`) {
				n, last = n+1, e.text
			}
		}
		return n, last
	}

	// A snapshot with the switch on, and one taken while a step runs.
	withSwitch := snapshot()
	during := make(chan string, 1)
	go func() { during <- snapshot() }()
	tool(t, cs, false, "browser_hover", map[string]any{"ref": field})
	duringStep := <-during

	for range 100 {
		if n, _ := refsSeen(); n >= 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	n, last := refsSeen()
	if n < 2 || !strings.Contains(last, `"ref":"`+field+`"`) {
		t.Fatalf("the refs request sent %d messages, the last %.200s", n, last)
	}
	t.Logf("%d refs messages; the last: %.160s", n, last)
	for name, got := range map[string]string{"with the switch on": withSwitch, "during a step": duringStep} {
		if got != baseline {
			t.Errorf("the snapshot %s differs from the one before:\n%s\n--- before:\n%s", name, got, baseline)
		}
	}
	after := fingerprint()
	var was, now []int64
	var rawBefore, rawAfter string
	if json.Unmarshal([]byte(before), &rawBefore) != nil || json.Unmarshal([]byte(after), &rawAfter) != nil ||
		json.Unmarshal([]byte(rawBefore), &was) != nil || json.Unmarshal([]byte(rawAfter), &now) != nil || len(now) != 4 {
		t.Fatalf("fingerprints %q %q", before, after)
	}
	// The same size, element count and markup; no mutation seen.
	if after != before || now[3] != 0 {
		t.Errorf("the page's document changed while the refs were shown: %s, before %s", after, before)
	}
}
