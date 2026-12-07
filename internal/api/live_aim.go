package api

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

// maxPendingAims is how many announcements wait for the socket: a socket that does not take them loses the
// oldest, and the act never waits.
const maxPendingAims = 256

type liveAim struct {
	Tab    string     `json:"tab"`
	Ref    string     `json:"ref"`
	Tool   string     `json:"tool"`
	Client string     `json:"client"`
	Box    [4]float64 `json:"box"`
	Point  [2]float64 `json:"point"`
}

type liveRefBox struct {
	Ref string     `json:"ref"`
	Box [4]float64 `json:"box"`
}

// r4 rounds a fraction to four places: a pixel of a 4K screen is finer.
func r4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

// aimOut holds what waits to be written to a socket for the cursor, in order.
type aimOut struct {
	mu      sync.Mutex
	pending [][]byte
	refs    []byte // the newest "refs" message: an older one is no use
	wake    chan struct{}

	write sync.Mutex // one flush at a time, in order

	refsOn atomic.Bool
	pages  chan *page.Page // the page whose refs are to be read; the newest wins
}

func newAimOut() *aimOut {
	return &aimOut{wake: make(chan struct{}, 1), pages: make(chan *page.Page, 1)}
}

func (o *aimOut) poke() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// aim queues an announcement.
func (o *aimOut) aim(a page.Aim) {
	msg, err := json.Marshal(struct {
		Aim liveAim `json:"aim"`
	}{liveAim{
		Tab: a.Tab, Ref: cutRunes(a.Ref, 40), Tool: cutRunes(a.Tool, 60), Client: cutRunes(a.Client, 80),
		Box:   [4]float64{r4(a.Box[0]), r4(a.Box[1]), r4(a.Box[2]), r4(a.Box[3])},
		Point: [2]float64{r4(a.At[0]), r4(a.At[1])},
	}})
	if err != nil {
		return
	}
	o.mu.Lock()
	if len(o.pending) >= maxPendingAims {
		o.pending = o.pending[1:]
	}
	o.pending = append(o.pending, msg)
	o.mu.Unlock()
	o.poke()
}

// setRefs is the page's switch.
func (o *aimOut) setRefs(on bool, selected func() *page.Page) {
	o.refsOn.Store(on)
	if on && selected != nil {
		o.snapshotted(selected())
	}
}

// snapshotted says a page was snapshotted: its refs are read when the switch is on.
func (o *aimOut) snapshotted(p *page.Page) {
	if p == nil || !o.refsOn.Load() {
		return
	}
	select {
	case <-o.pages: // the older one is no use
	default:
	}
	select {
	case o.pages <- p:
	default:
	}
}

func (o *aimOut) readRefs(ctx context.Context) {
	for {
		var p *page.Page
		select {
		case <-ctx.Done():
			return
		case p = <-o.pages:
		}
		boxes := p.RefBoxes(ctx)
		out := make([]liveRefBox, 0, len(boxes))
		for _, b := range boxes {
			out = append(out, liveRefBox{b.Ref, [4]float64{r4(b.Box[0]), r4(b.Box[1]), r4(b.Box[2]), r4(b.Box[3])}})
		}
		msg, err := json.Marshal(struct {
			Refs struct {
				Tab   string       `json:"tab"`
				Boxes []liveRefBox `json:"boxes"`
			} `json:"refs"`
		}{struct {
			Tab   string       `json:"tab"`
			Boxes []liveRefBox `json:"boxes"`
		}{p.TabID(), out}})
		if err != nil || !o.refsOn.Load() {
			continue
		}
		o.mu.Lock()
		o.refs = msg
		o.mu.Unlock()
		o.poke()
	}
}

// flush writes what waits.
func (o *aimOut) flush(ctx context.Context, conn *websocket.Conn) bool {
	o.write.Lock()
	defer o.write.Unlock()
	o.mu.Lock()
	list, refs := o.pending, o.refs
	o.pending, o.refs = nil, nil
	o.mu.Unlock()
	if refs != nil {
		list = append(list, refs)
	}
	for _, msg := range list {
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := conn.Write(wctx, websocket.MessageText, msg)
		cancel()
		if err != nil {
			return false
		}
	}
	return true
}

// run writes the announcements as they come, until ctx ends.
func (o *aimOut) run(ctx context.Context, conn *websocket.Conn) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		}
		if !o.flush(ctx, conn) {
			return
		}
	}
}

// refsRequest reads the page's switch, `{"refs": true}`.
func refsRequest(data []byte) (on, ok bool) {
	var m struct {
		Refs *bool `json:"refs"`
	}
	if json.Unmarshal(data, &m) != nil || m.Refs == nil {
		return false, false
	}
	return *m.Refs, true
}
