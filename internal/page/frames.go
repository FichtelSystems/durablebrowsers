package page

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// A page's frames are read into its snapshot.

// The bounds of reading frames, for one snapshot.
var (
	maxFrames     = 30
	maxFrameDepth = 4
	// frameBudget is the time all frames of one snapshot have together, and frameEach the time one frame has within it, the wait for the session of a frame in another process that is not attached yet included.
	frameBudget = 3 * time.Second
	frameEach   = time.Second
)

// What a frame that was left out says, after "not read: ".
const notAnswered = "it did not answer"

// How often a click in a frame of another process reads where the frame is, until two reads agree: a scroll across processes does not wait.
var (
	offsetReads = 10
	offsetPause = 30 * time.Millisecond
)

// autoAttach attaches the frames in other processes and nothing else: no workers.
var autoAttach = map[string]any{
	"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true,
	"filter": []map[string]any{{"type": "iframe"}},
}

// frameCtx is where a node lives: the session that reaches it and the element that holds its frame in the parent.
type frameCtx struct {
	s *cdp.Session
	// key tells apart the nodes of different processes: a backend node id is unique only within one renderer process.
	key    string
	parent *frameCtx
	owner  int64 // the frame's element in the parent, 0 for the main frame
	remote bool  // a target of its own: its coordinates start at its owner
	// frameID is the frame's id, empty for the tab's main frame (which changes with each navigation: Page.frame has it).
	frameID string
}

// axTree is one frame's accessibility tree as read, with the trees of the frames in it.
type axTree struct {
	Nodes []*axNode `json:"nodes"`
	// Frames are the trees of the frames in this one, by the backend node id of the element that holds each.
	Frames map[string]*axTree `json:"frames,omitempty"`
	// Unread says why a frame was left out, by the same key.
	Unread map[string]string `json:"unread,omitempty"`
	// Remote marks a frame in another process.
	Remote bool `json:"remote,omitempty"`

	fr *frameCtx
}

func (t *axTree) unread(owner int64, why string) {
	if t.Unread == nil {
		t.Unread = map[string]string{}
	}
	t.Unread[strconv.FormatInt(owner, 10)] = why
}

// target is the session of a frame in another process.
type target struct {
	s *cdp.Session
	// parent is the session it was attached on: when that goes, it goes, since its own detach would come on the session that was forgotten.
	parent string
}

func isFrame(role string) bool { return role == "Iframe" || role == "IframePresentational" }

// follow attaches the frames of a session's target that run in other processes. The handlers come first: an event without one is dropped.
func (p *Page) follow(s *cdp.Session) {
	parent := s.ID()
	s.On("Target.attachedToTarget", func(e cdp.Event) { p.onAttached(parent, e) })
	s.On("Target.detachedFromTarget", p.onDetached)
}

// onAttached takes a frame's session.
func (p *Page) onAttached(parent string, e cdp.Event) {
	var ev struct {
		SessionID  string `json:"sessionId"`
		TargetInfo struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(e.Params, &ev) != nil || ev.SessionID == "" || ev.TargetInfo.Type != "iframe" {
		return
	}
	p.mu.Lock()
	detached := p.detached
	p.mu.Unlock()
	if detached {
		return
	}
	child := p.conn.Session(ev.SessionID)
	p.follow(child)
	p.followFrames(child)
	// A document that replaces the frame's own takes the refs into it along: the new one has node ids of its own, some equal to the old ones.
	id := ev.TargetInfo.TargetID
	child.On("Page.frameNavigated", func(e cdp.Event) {
		var nav struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		}
		if json.Unmarshal(e.Params, &nav) == nil && nav.Frame.ID == id {
			p.mu.Lock()
			p.dropFrame(child.ID())
			p.signal()
			p.mu.Unlock()
		}
	})
	p.mu.Lock()
	if p.detached {
		p.mu.Unlock()
		p.conn.Forget(child.ID())
		return
	}
	p.targets[id] = &target{s: child, parent: parent}
	p.signal()
	p.mu.Unlock()
	// Its loads, and frames in it that run in yet other processes.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = child.Call(ctx, "Page.enable", nil, nil)
		_ = child.Call(ctx, "Target.setAutoAttach", autoAttach, nil)
		p.motionInFrame(child)
	}()
}

// onDetached forgets a frame's session, the sessions of the frames in it, and the refs that reached into them.
func (p *Page) onDetached(e cdp.Event) {
	var ev struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(e.Params, &ev) != nil || ev.SessionID == "" {
		return
	}
	p.mu.Lock()
	gone := p.forgetTarget(ev.SessionID)
	p.signal()
	p.mu.Unlock()
	for _, id := range gone {
		p.conn.Forget(id)
	}
}

// forgetTarget drops a frame's session and those attached under it, with their refs, and returns their ids.
func (p *Page) forgetTarget(session string) []string {
	gone := map[string]bool{session: true}
	for more := true; more; {
		more = false
		for id, t := range p.targets {
			if gone[t.s.ID()] || gone[t.parent] {
				gone[t.s.ID()] = true
				delete(p.targets, id)
				more = true
			}
		}
	}
	var ids []string
	for id := range gone {
		p.dropFrame(id)
		ids = append(ids, id)
	}
	return ids
}

// dropFrame forgets the refs into one session's frames.
func (p *Page) dropFrame(key string) {
	for k := range p.refs {
		if k.frame == key {
			delete(p.refs, k)
		}
	}
	for ref, n := range p.nodes {
		if n.fr != nil && n.fr.key == key {
			delete(p.nodes, ref)
		}
	}
}

func (p *Page) target(frameID string) *cdp.Session {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := p.targets[frameID]; t != nil {
		return t.s
	}
	return nil
}

// fetch reads the tab's accessibility tree and those of its frames.
func (p *Page) fetch(ctx context.Context) (*axTree, error) {
	t, err := p.readTree(ctx, &frameCtx{s: p.s}, "")
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	fctx, cancel := context.WithTimeout(ctx, frameBudget)
	defer cancel()
	r := &frameReader{p: p, left: maxFrames}
	r.frames(fctx, t, 0)
	// The session's secrets go out of the text where it is read, before a snapshot, browser_read, browser_find or a wait cuts or cleans it.
	p.book.Load().scrubTree(t)
	return t, nil
}

func (p *Page) readTree(ctx context.Context, fc *frameCtx, frameID string) (*axTree, error) {
	var params any
	if frameID != "" {
		params = map[string]any{"frameId": frameID}
	}
	var res struct {
		Nodes []*axNode `json:"nodes"`
	}
	if err := fc.s.Call(ctx, "Accessibility.getFullAXTree", params, &res); err != nil {
		return nil, err
	}
	return &axTree{Nodes: res.Nodes, Remote: fc.remote && frameID == "", fr: fc}, nil
}

type frameReader struct {
	p    *Page
	left int
}

// frames reads the frames of a tree into it.
func (r *frameReader) frames(ctx context.Context, t *axTree, depth int) {
	ids := make(map[string]bool, len(t.Nodes))
	for _, n := range t.Nodes {
		ids[n.NodeID] = true
	}
	for _, n := range t.Nodes {
		if !isFrame(n.Role.text()) || n.Ignored || n.Backend == 0 || holds(n, ids) {
			continue // a frame whose document the tree already holds needs no read
		}
		switch {
		case depth >= maxFrameDepth:
			t.unread(n.Backend, fmt.Sprintf("nested more than %d deep", maxFrameDepth))
			continue
		case r.left == 0:
			t.unread(n.Backend, fmt.Sprintf("the page has more than %d frames", maxFrames))
			continue
		}
		r.left--
		sub, why := r.frame(ctx, t.fr, n.Backend)
		if sub == nil {
			t.unread(n.Backend, why)
			continue
		}
		if t.Frames == nil {
			t.Frames = map[string]*axTree{}
		}
		t.Frames[strconv.FormatInt(n.Backend, 10)] = sub
		r.frames(ctx, sub, depth+1)
	}
}

// holds tells whether a node has children in its tree.
func holds(n *axNode, ids map[string]bool) bool {
	for _, id := range n.ChildIDs {
		if ids[id] {
			return true
		}
	}
	return false
}

// frame reads the frame that an element holds, in the frame's own time.
func (r *frameReader) frame(ctx context.Context, parent *frameCtx, owner int64) (*axTree, string) {
	p := r.p
	ctx, cancel := context.WithTimeout(ctx, frameEach)
	defer cancel()
	failed := func() string {
		if ctx.Err() != nil {
			return notAnswered
		}
		return "it could not be read"
	}
	var d struct {
		Node struct {
			FrameID string `json:"frameId"`
		} `json:"node"`
	}
	if err := parent.s.Call(ctx, "DOM.describeNode", map[string]any{"backendNodeId": owner}, &d); err != nil {
		return nil, failed()
	}
	id := d.Node.FrameID
	if id == "" {
		return nil, "it has no document"
	}
	remote := func(s *cdp.Session) (*axTree, string) {
		t, err := p.readTree(ctx, &frameCtx{s: s, key: s.ID(), parent: parent, owner: owner, remote: true, frameID: id}, "")
		if err != nil {
			return nil, failed()
		}
		return t, ""
	}
	if s := p.target(id); s != nil {
		return remote(s)
	}
	if t, err := p.readTree(ctx, &frameCtx{s: parent.s, key: parent.key, parent: parent, owner: owner, frameID: id}, id); err == nil {
		return t, ""
	}
	if ctx.Err() != nil {
		return nil, notAnswered
	}
	// Another process, whose session may still be on its way.
	p.until(ctx, frameEach, func() bool { return p.targets[id] != nil })
	if s := p.target(id); s != nil {
		return remote(s)
	}
	return nil, notAnswered
}

// reveal scrolls the elements that hold a node's frames into view, the outermost first: a frame in another process scrolls only itself.
func (p *Page) reveal(ctx context.Context, fc *frameCtx) error {
	var hops []*frameCtx
	for f := fc; f != nil && f.parent != nil; f = f.parent {
		if f.remote {
			hops = append([]*frameCtx{f}, hops...)
		}
	}
	for _, f := range hops {
		if err := f.parent.s.Call(ctx, "DOM.scrollIntoViewIfNeeded", map[string]any{"backendNodeId": f.owner}, nil); err != nil {
			return err
		}
	}
	return nil
}

// settledOffset is offset once the frames stopped moving: a scroll that reveal began in another process is not done when its call answers.
func (p *Page) settledOffset(ctx context.Context, fc *frameCtx) (x, y float64, err error) {
	remote := false
	for f := fc; f != nil; f = f.parent {
		remote = remote || f.remote
	}
	if !remote {
		return 0, 0, nil
	}
	if x, y, err = p.offset(ctx, fc); err != nil {
		return 0, 0, err
	}
	for i := 1; i < offsetReads; i++ {
		select {
		case <-time.After(offsetPause):
		case <-ctx.Done():
			return 0, 0, ctx.Err()
		}
		nx, ny, err := p.offset(ctx, fc)
		if err != nil {
			return 0, 0, err
		}
		if nx == x && ny == y {
			break
		}
		x, y = nx, ny
	}
	return x, y, nil
}

// offset is where a node's coordinates start in the tab's: the sum of the content corners of the elements that hold its frames in other processes.
func (p *Page) offset(ctx context.Context, fc *frameCtx) (x, y float64, err error) {
	for f := fc; f != nil && f.parent != nil; f = f.parent {
		if !f.remote {
			continue
		}
		var m struct {
			Model struct {
				Content []float64 `json:"content"`
			} `json:"model"`
		}
		if err := f.parent.s.Call(ctx, "DOM.getBoxModel", map[string]any{"backendNodeId": f.owner}, &m); err != nil {
			return 0, 0, err
		}
		if len(m.Model.Content) < 2 {
			return 0, 0, fmt.Errorf("the frame has no box")
		}
		x += m.Model.Content[0]
		y += m.Model.Content[1]
	}
	return x, y, nil
}
