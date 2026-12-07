package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// MaxTabs is how many tabs a session has at most.
const MaxTabs = 10

// How long a list waits for a tab that is still being attached, and for each tab's address and title.
const (
	tabAttachWait = 10 * time.Second
	tabInfoWait   = 2 * time.Second
)

// Tabs are the tabs of one session: the page it was opened with and every page target that page opens afterwards (window.open, target=_blank, a pop-up), all in the session's browser context.
type Tabs struct {
	conn *cdp.Conn
	// ctxID is the browser context whose page targets are the session's, createCtx the one a tab it makes goes into: "" for a browser's default context, where Chrome needs none named.
	ctxID, createCtx string
	// openMu holds back the browser's report of a target until Open has recorded the one it made.
	openMu sync.Mutex

	// mu guards everything below, and the p and id of every entry.
	mu      sync.Mutex
	list    []*tabEntry
	sel     *tabEntry
	recent  []*tabEntry // the tabs that were selected before, the latest last
	next    int
	closed  bool
	offs    []func()
	watched map[int]*tabWatch
	nextW   int
	// aims and refers are who watches the agent's aims and snapshots (aim.go).
	aims   map[int]func(Aim)
	refers map[int]func(*Page)
	// toClose are targets past the limit that wait to be closed, one at a time, by one goroutine: a pop-up storm is a queue, not a goroutine each.
	toClose []string
	closing bool

	watchMu sync.Mutex // a change of the selected tab or of the viewers, one at a time

	// dl is the session's downloads (downloads.go).
	dl downloads

	// book is the session's secrets to scrub text of (secret.go): its tabs share it, so a closed pop-up drops none; a sleep ends it.
	book *secretBook
}

// ReleaseDialogs dismisses the dialogs that are open in the tabs, for the daemon's own close or sleep: nothing it does next may wait for a page that is stopped in a dialog (a beforeunload one included).
func (t *Tabs) ReleaseDialogs() {
	for _, p := range t.pages() {
		p.ReleaseDialog()
	}
}

type tabEntry struct {
	id     string        // guarded by Tabs.mu: a wake gives the first tab its old one
	target string        // never changes
	url    string        // never changes: what the target was sent to
	p      *Page         // nil until attached; guarded by Tabs.mu
	ready  chan struct{} // closed when the page is attached or could not be
}

type tabWatch struct {
	width int
	fn    func(tab string, jpeg []byte, taken func())
	stop  func()
}

// on is the callback a tab's own watch gets: it says which tab the picture is of.
func (w *tabWatch) on(p *Page) func([]byte, func()) {
	tab := p.TabID()
	return func(jpeg []byte, taken func()) { w.fn(tab, jpeg, taken) }
}

type TabInfo struct {
	ID       string
	URL      string
	Title    string
	Selected bool
}

// NewTabs makes the tabs of a session of the page it has. contextID is the session's context in a shared browser, "" for a browser of its own.
func NewTabs(ctx context.Context, conn *cdp.Conn, first *Page, contextID string) (*Tabs, error) {
	t := &Tabs{conn: conn, createCtx: contextID, ctxID: contextID, next: 2, watched: map[int]*tabWatch{}, book: first.book.Load()}
	if t.ctxID == "" {
		var res struct {
			TargetInfo struct {
				BrowserContextID string `json:"browserContextId"`
			} `json:"targetInfo"`
		}
		if err := conn.Browser().Call(ctx, "Target.getTargetInfo", map[string]any{"targetId": first.targetID}, &res); err != nil {
			return nil, fmt.Errorf("page: the tab's context: %w", err)
		}
		t.ctxID = res.TargetInfo.BrowserContextID
	}
	e := &tabEntry{id: "t1", target: first.targetID, p: first, ready: make(chan struct{})}
	close(e.ready)
	t.list, t.sel = []*tabEntry{e}, e
	first.setTab(t, e.id)
	t.offs = append(t.offs, conn.Browser().On("Target.targetCreated", t.onCreated))
	if err := conn.Browser().Call(ctx, "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		t.Detach()
		return nil, fmt.Errorf("page: follow the tab's targets: %w", err)
	}
	return t, nil
}

// onCreated takes a page target of the session's context that nobody asked for: the page opened it.
func (t *Tabs) onCreated(e cdp.Event) {
	var ev struct {
		TargetInfo struct {
			TargetID         string `json:"targetId"`
			Type             string `json:"type"`
			Subtype          string `json:"subtype"`
			URL              string `json:"url"`
			BrowserContextID string `json:"browserContextId"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	in := ev.TargetInfo
	if in.Type != "page" || in.Subtype != "" || in.TargetID == "" || in.BrowserContextID != t.ctxID {
		return
	}
	// Open records the target it made before this goes on.
	t.openMu.Lock()
	t.mu.Lock()
	if t.closed || t.entryOf(in.TargetID, "") != nil {
		t.mu.Unlock()
		t.openMu.Unlock()
		return
	}
	if len(t.list) >= MaxTabs {
		t.toClose = append(t.toClose, in.TargetID)
		start := !t.closing
		t.closing = true
		t.mu.Unlock()
		t.openMu.Unlock()
		if start {
			go t.drainClose()
		}
		t.noticeCount("closed", func(n int) string {
			word := "tabs"
			if n == 1 {
				word = "tab"
			}
			return fmt.Sprintf("closed %d new %s: a session has at most %d tabs", n, word, MaxTabs)
		})
		return
	}
	en := &tabEntry{id: t.newIDLocked(), target: in.TargetID, url: address.Bare(in.URL), ready: make(chan struct{})}
	t.list = append(t.list, en)
	id := en.id
	t.mu.Unlock()
	t.openMu.Unlock()
	line := "a new tab opened: " + id
	if en.url != "" && en.url != "about:blank" {
		line += " " + clean(en.url, 80)
	}
	t.notice(line)
	go func() {
		actx, cancel := context.WithTimeout(context.Background(), tabAttachWait)
		defer cancel()
		if err := t.attach(actx, en); err != nil {
			t.drop(en)
			t.closeTarget(en.target)
			t.notice(fmt.Sprintf("tab %s could not be followed and was closed", id))
		}
	}()
}

// drainClose closes the targets past the limit, one after the other.
func (t *Tabs) drainClose() {
	for {
		t.mu.Lock()
		if len(t.toClose) == 0 {
			t.closing = false
			t.mu.Unlock()
			return
		}
		target := t.toClose[0]
		t.toClose = t.toClose[1:]
		t.mu.Unlock()
		t.closeTarget(target)
	}
}

// attach attaches the page of a tab that was recorded and makes it like the session's others.
func (t *Tabs) attach(ctx context.Context, e *tabEntry) error {
	defer close(e.ready)
	p, err := attach(ctx, t.conn, e.target, t.book)
	if err != nil {
		return err
	}
	t.mu.Lock()
	sp, id := t.sel.p, e.id
	t.mu.Unlock()
	p.SetContext(t.createCtx)
	sp.mu.Lock()
	uploads := sp.uploads
	sp.mu.Unlock()
	if uploads != "" {
		p.SetUploads(uploads)
	}
	if v := sp.Viewport(); v != p.Viewport() {
		_ = p.SetViewport(ctx, v)
	}
	if m := sp.Motion(); m != p.Motion() {
		_ = p.SetMotion(ctx, m)
	}
	p.setTab(t, id)
	t.mu.Lock()
	e.p = p
	gone := t.closed || t.entryOf(e.target, "") != e
	t.mu.Unlock()
	if gone {
		p.Detach() // it was dropped or the tabs ended while it attached
	}
	return nil
}

// newIDLocked makes the next id.
func (t *Tabs) newIDLocked() string {
	id := "t" + strconv.Itoa(t.next)
	t.next++
	return id
}

// entryOf finds a tab by its target or its page's session.
func (t *Tabs) entryOf(target, session string) *tabEntry {
	for _, e := range t.list {
		if (target != "" && e.target == target) || (session != "" && e.p != nil && e.p.SessionID() == session) {
			return e
		}
	}
	return nil
}

func (t *Tabs) closeTarget(target string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = t.conn.Browser().Call(ctx, "Target.closeTarget", map[string]any{"targetId": target}, nil)
}

// notice puts a line into the next answer, on the selected tab.
func (t *Tabs) notice(line string) {
	if p := t.Selected(); p != nil {
		p.Notice(line)
	}
}

// noticeCount puts a line that counts into the next answer: until an answer says it, a further count takes the place of the line.
func (t *Tabs) noticeCount(key string, format func(n int) string) {
	if p := t.Selected(); p != nil {
		p.countNotice(key, format)
	}
}

// Selected is the tab's page that calls act on. It is never nil for tabs that NewTabs made (see Tabs).
func (t *Tabs) Selected() *Page {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sel.p
}

// gonePattern is what the browser answers to a call on a tab that is gone.
var gonePattern = regexp.MustCompile(`(?i)given id not found|target closed|no target with given id|session closed`)

// GoneAfter says whether a call's error is the page's tab going away under it: the tab was one of several, the browser says it is gone, and the tabs hear of it within a second.
func (p *Page) GoneAfter(err error) bool {
	var ce *cdp.Error
	if err == nil || !errors.As(err, &ce) || !gonePattern.MatchString(ce.Message) {
		return false
	}
	ts := p.Tabs()
	if ts == nil {
		return false
	}
	select {
	case <-p.goneCh:
	case <-time.After(time.Second):
		return false
	}
	return ts.Selected() != p
}

// Count is how many tabs the session has.
func (t *Tabs) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.list)
}

// List says which tabs the session has, in the order they were opened, with the page each shows.
func (t *Tabs) List(ctx context.Context) []TabInfo {
	type row struct {
		e  *tabEntry
		id string
	}
	t.mu.Lock()
	var rows []row
	for _, e := range t.list {
		rows = append(rows, row{e, e.id})
	}
	sel := t.sel
	t.mu.Unlock()
	out := make([]TabInfo, 0, len(rows))
	for _, r := range rows {
		e := r.e
		info := TabInfo{ID: r.id, URL: t.book.scrub(e.url), Selected: e == sel}
		select {
		case <-e.ready:
		case <-ctx.Done():
		case <-time.After(tabAttachWait):
		}
		t.mu.Lock()
		p := e.p
		t.mu.Unlock()
		if p != nil {
			ictx, cancel := context.WithTimeout(ctx, tabInfoWait)
			if url, title, err := p.Info(ictx); err == nil {
				info.URL, info.Title = url, title
			}
			cancel()
		}
		out = append(out, info)
	}
	return out
}

// Open makes a new tab in the session's context, loads url in it unless that is empty, and selects it.
func (t *Tabs) Open(ctx context.Context, url string) (id, note string, err error) {
	e, err := t.create(ctx, "")
	if err != nil {
		return "", "", err
	}
	t.mu.Lock()
	id, p := e.id, e.p
	t.mu.Unlock()
	if err := t.Select(ctx, id); err != nil {
		return "", "", err
	}
	if url == "" {
		return id, "", nil
	}
	note, err = p.Navigate(ctx, url)
	return id, note, err
}

// create makes a target in the session's context and attaches it, without selecting it. id is the tab's id, "" for the next one.
func (t *Tabs) create(ctx context.Context, id string) (*tabEntry, error) {
	t.openMu.Lock()
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		t.openMu.Unlock()
		return nil, errors.New("the session's browser is gone")
	}
	if len(t.list) >= MaxTabs {
		t.mu.Unlock()
		t.openMu.Unlock()
		return nil, fmt.Errorf("a session has at most %d tabs: close one first", MaxTabs)
	}
	t.mu.Unlock()
	params := map[string]any{"url": "about:blank"}
	if t.createCtx != "" {
		params["browserContextId"] = t.createCtx
	}
	var res struct {
		TargetID string `json:"targetId"`
	}
	if err := t.conn.Browser().Call(ctx, "Target.createTarget", params, &res); err != nil {
		t.openMu.Unlock()
		return nil, fmt.Errorf("could not open a tab: %w", err)
	}
	t.mu.Lock()
	if id == "" {
		id = t.newIDLocked()
	}
	e := &tabEntry{id: id, target: res.TargetID, ready: make(chan struct{})}
	t.list = append(t.list, e)
	t.mu.Unlock()
	t.openMu.Unlock()
	if err := t.attach(ctx, e); err != nil {
		t.drop(e)
		t.closeTarget(e.target)
		return nil, fmt.Errorf("could not open a tab: %w", err)
	}
	return e, nil
}

// drop forgets a tab that is not usable.
func (t *Tabs) drop(e *tabEntry) {
	t.mu.Lock()
	t.removeLocked(e)
	t.mu.Unlock()
}

// removeLocked takes a tab out of the list. A tab that is still attaching is never chosen.
func (t *Tabs) removeLocked(e *tabEntry) (now *tabEntry) {
	for i, x := range t.list {
		if x == e {
			t.list = append(t.list[:i:i], t.list[i+1:]...)
			break
		}
	}
	kept := t.recent[:0:0]
	for _, x := range t.recent {
		if x != e {
			kept = append(kept, x)
		}
	}
	t.recent = kept
	if t.sel != e {
		return nil
	}
	var pick *tabEntry
	for i := len(t.recent) - 1; i >= 0; i-- {
		if t.recent[i].p != nil {
			pick = t.recent[i]
			t.recent = t.recent[:i]
			break
		}
	}
	if pick == nil {
		for _, x := range t.list {
			if x.p != nil {
				pick = x
				break
			}
		}
	}
	if pick == nil {
		return nil
	}
	t.sel = pick
	return pick
}

// othersAttachedLocked counts the attached tabs but e.
func (t *Tabs) othersAttachedLocked(e *tabEntry) int {
	n := 0
	for _, x := range t.list {
		if x != e && x.p != nil {
			n++
		}
	}
	return n
}

// Select makes a tab the one calls act on. The refs of the tab left and of the tab taken are dropped (see Tabs): the caller takes a snapshot of it.
func (t *Tabs) Select(ctx context.Context, id string) error {
	e, err := t.find(id)
	if err != nil {
		return err
	}
	select {
	case <-e.ready:
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(tabAttachWait):
	}
	t.mu.Lock()
	if e.p == nil || t.entryOf(e.target, "") != e {
		t.mu.Unlock()
		return fmt.Errorf("tab %s is gone", id)
	}
	old := t.sel
	if old == e {
		t.mu.Unlock()
		return nil
	}
	t.sel = e
	t.recent = append(t.recent, old)
	if len(t.recent) > 2*MaxTabs {
		t.recent = t.recent[1:]
	}
	t.mu.Unlock()
	t.switched(ctx, old, e)
	return nil
}

// switched puts a change of the selected tab into effect: the refs go, the tab takes the session's size, the viewers see it and the browser shows it. from is the tab that was selected, even one that is gone.
func (t *Tabs) switched(ctx context.Context, from, to *tabEntry) {
	t.mu.Lock()
	var fp *Page
	if from != nil {
		fp = from.p
	}
	tp, target := to.p, to.target
	t.mu.Unlock()
	if fp != nil {
		fp.ForgetRefs()
		// What happened to the session's tabs and no answer said yet goes on to the tab that answers now.
		for _, n := range fp.TakeNotices() {
			tp.Notice(n)
		}
		if v := fp.Viewport(); v != tp.Viewport() {
			_ = tp.SetViewport(ctx, v)
		}
	}
	tp.ForgetRefs()
	t.moveWatchers()
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tabInfoWait)
	defer cancel()
	_ = t.conn.Browser().Call(actx, "Target.activateTarget", map[string]any{"targetId": target}, nil)
}

func (t *Tabs) find(id string) (*tabEntry, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, e := range t.list {
		if e.id == id {
			return e, nil
		}
	}
	return nil, fmt.Errorf("no tab %q: browser_tabs lists them", clean(id, 20))
}

func (t *Tabs) Close(ctx context.Context, id string) (selected string, err error) {
	e, err := t.find(id)
	if err != nil {
		return "", err
	}
	t.mu.Lock()
	if e.p != nil && t.othersAttachedLocked(e) == 0 {
		t.mu.Unlock()
		return "", fmt.Errorf("tab %s is the session's only tab: browser_close ends the session", id)
	}
	// Out of the list first: the events of the closing are not a loss.
	was := t.sel == e
	now := t.removeLocked(e)
	p := e.p
	t.mu.Unlock()
	if p != nil {
		p.ReleaseDialog()
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := t.conn.Browser().Call(cctx, "Target.closeTarget", map[string]any{"targetId": e.target}, nil); err != nil {
		// Chrome keeps it: it is not ours any more, and nothing else would close it.
		t.closeTarget(e.target)
	}
	if p != nil {
		p.Detach()
	}
	if was && now != nil {
		t.switched(ctx, e, now)
		t.mu.Lock()
		selected = now.id
		t.mu.Unlock()
	}
	return selected, nil
}

// Lost tells the tabs that a target or a page's session crashed or went away on its own (what is "crashed" or "closed").
func (t *Tabs) Lost(target, session, what string) (last bool) {
	t.mu.Lock()
	e := t.entryOf(target, session)
	if e == nil {
		t.mu.Unlock()
		return false
	}
	if e.p != nil && t.othersAttachedLocked(e) == 0 {
		t.mu.Unlock()
		return true
	}
	was := t.sel == e
	now := t.removeLocked(e)
	p, id := e.p, e.id
	t.mu.Unlock()
	if p != nil {
		p.Detach()
	}
	if what == "crashed" {
		// The browser keeps a crashed tab's target until somebody closes it.
		go t.closeTarget(e.target)
	}
	if was && now != nil {
		t.switched(context.Background(), e, now)
		t.mu.Lock()
		nid := now.id
		t.mu.Unlock()
		t.notice(fmt.Sprintf("tab %s %s: back on %s", id, what, nid))
	} else {
		t.notice(fmt.Sprintf("tab %s %s", id, what))
	}
	return false
}

// Detach forgets every tab without closing it, and stops following targets.
func (t *Tabs) Detach() {
	t.mu.Lock()
	t.closed = true
	offs := t.offs
	t.offs = nil
	var pages []*Page
	for _, e := range t.list {
		if e.p != nil {
			pages = append(pages, e.p)
		}
	}
	t.mu.Unlock()
	for _, off := range offs {
		off()
	}
	for _, p := range pages {
		p.Detach()
	}
}

// Holds reports whether a frame is in one of the tabs, or is the main frame of a tab that is still being attached.
func (t *Tabs) Holds(frameID string) bool {
	t.mu.Lock()
	var pages []*Page
	for _, e := range t.list {
		if e.target == frameID {
			t.mu.Unlock()
			return true
		}
		if e.p != nil {
			pages = append(pages, e.p)
		}
	}
	t.mu.Unlock()
	for _, p := range pages {
		if p.Holds(frameID) {
			return true
		}
	}
	return false
}

// Stopped tells the tabs that the browser stopped a request of theirs and why: the next answer says so, whichever tab it is on.
func (t *Tabs) Stopped(why string) {
	if p := t.Selected(); p != nil {
		p.Stopped(why)
	}
}

// StoppedFrame tells of a stopped request of a frame: when one of the tabs holds the frame it is told on the selected tab (a stop in a tab in the background is the session's to hear of), else every tab keeps it for a while (see Page.StoppedFrame).
func (t *Tabs) StoppedFrame(frameID, why string) {
	pages := t.pages()
	for _, p := range pages {
		if p.Holds(frameID) {
			t.Stopped(why)
			return
		}
	}
	for _, p := range pages {
		p.StoppedFrame(frameID, why)
	}
}

// SetUploads gives every tab the folder of the files given to its inputs, and the tabs opened later (see Page.SetUploads).
func (t *Tabs) SetUploads(dir string) {
	for _, p := range t.pages() {
		p.SetUploads(dir)
	}
}

func (t *Tabs) pages() []*Page {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []*Page
	for _, e := range t.list {
		if e.p != nil {
			out = append(out, e.p)
		}
	}
	return out
}

// Watch sends the selected tab's picture to fn, and the next one's after a change of the tab, until stop is called (see Page.Watch).
func (t *Tabs) Watch(width int, fn func(jpeg []byte)) (stop func()) {
	return t.WatchTabs(width, func(_ string, jpeg []byte) { fn(jpeg) })
}

// WatchTabs is Watch, and each picture comes with the id of the tab it shows: the owner who acts on a picture says which tab that was.
func (t *Tabs) WatchTabs(width int, fn func(tab string, jpeg []byte)) (stop func()) {
	return t.WatchTabFrames(width, func(tab string, jpeg []byte, taken func()) {
		fn(tab, jpeg)
		taken()
	})
}

// WatchTabFrames is WatchTabs for a viewer that sets the pace (see Page.WatchFrames).
func (t *Tabs) WatchTabFrames(width int, fn func(tab string, jpeg []byte, taken func())) (stop func()) {
	t.watchMu.Lock()
	defer t.watchMu.Unlock()
	w := &tabWatch{width: width, fn: fn}
	t.mu.Lock()
	t.nextW++
	id := t.nextW
	t.watched[id] = w
	p := t.sel.p
	t.mu.Unlock()
	w.stop = p.WatchFrames(width, w.on(p))
	return func() {
		t.watchMu.Lock()
		defer t.watchMu.Unlock()
		t.mu.Lock()
		delete(t.watched, id)
		t.mu.Unlock()
		w.stop()
	}
}

// moveWatchers puts every viewer on the tab that is selected now, read under the viewers' lock, so that a change that raced another ends with the viewers on the tab the session is on.
func (t *Tabs) moveWatchers() {
	t.watchMu.Lock()
	defer t.watchMu.Unlock()
	t.mu.Lock()
	cur := t.sel.p
	ws := make([]*tabWatch, 0, len(t.watched))
	for _, w := range t.watched {
		ws = append(ws, w)
	}
	t.mu.Unlock()
	for _, w := range ws {
		w.stop()
		w.stop = cur.WatchFrames(w.width, w.on(cur))
	}
}

// Save reads what the tabs are to come back to: the selected tab as Tab does, the others in Others, in their order, with Position saying how many of them stood before the selected one, and every tab's id.
func (t *Tabs) Save(ctx context.Context) (Tab, error) {
	// A tab stopped in a dialog would not answer the read of its storage.
	t.ReleaseDialogs()
	type row struct {
		id  string
		p   *Page
		sel bool
	}
	t.mu.Lock()
	var rows []row
	var selRow row
	for _, e := range t.list {
		if e.p == nil {
			continue
		}
		r := row{e.id, e.p, e == t.sel}
		rows = append(rows, r)
		if r.sel {
			selRow = r
		}
	}
	if selRow.p == nil { // the selected tab went and the session is being lost
		selRow = row{t.sel.id, t.sel.p, true}
	}
	t.mu.Unlock()
	top, err := selRow.p.Save(ctx)
	if err != nil {
		return Tab{}, err
	}
	top.ID = selRow.id
	var others []Tab
	position, unkept := 0, 0
	for _, r := range rows {
		if r.sel {
			position = len(others)
			continue
		}
		if ctx.Err() != nil {
			break
		}
		sctx, cancel := context.WithTimeout(ctx, tabInfoWait)
		saved, err := r.p.Save(sctx)
		cancel()
		if err != nil || saved.URL == "" || saved.URL == "about:blank" {
			continue
		}
		saved.ID = r.id
		unkept += saved.Unkept
		others = append(others, saved)
	}
	top.Others, top.Position = others, position
	top.Unkept += unkept
	return top, nil
}

var tabID = regexp.MustCompile(`^t[1-9][0-9]{0,3}$`)

// idNumber is the number of a tab id, 0 for anything that is none.
func idNumber(id string) int {
	if !tabID.MatchString(id) {
		return 0
	}
	n, _ := strconv.Atoi(id[1:])
	return n
}

// Restore loads a saved tab (see Save) into the tabs of a session that was just started: the saved selected tab into its one tab, the others each into a tab of its own, in the order they were saved, every one with the id it had (a row saved before ids were kept gets them by place).
func (t *Tabs) Restore(ctx context.Context, saved Tab) (note string, err error) {
	others := saved.Others
	if len(others) > MaxTabs-1 {
		others = others[:MaxTabs-1]
	}
	pos := min(max(saved.Position, 0), len(others))
	// The ids are settled before anything loads, so that a pop-up the page opens gets one beyond them.
	t.mu.Lock()
	sel := t.sel
	used := map[string]bool{}
	for _, e := range t.list {
		if e != sel {
			used[e.id] = true
		}
	}
	maxN := t.next - 1
	take := func(id string) string {
		if n := idNumber(id); n > 0 && !used[id] {
			used[id] = true
			maxN = max(maxN, n)
			return id
		}
		return ""
	}
	selID := take(saved.ID)
	if selID == "" {
		selID = take(fmt.Sprintf("t%d", pos+1))
	}
	ids := make([]string, len(others))
	for i, o := range others {
		slot := i + 1
		if i >= pos {
			slot++
		}
		if ids[i] = take(o.ID); ids[i] == "" && o.ID == "" {
			ids[i] = take(fmt.Sprintf("t%d", slot))
		}
	}
	t.next = max(t.next, maxN+1)
	if selID == "" {
		selID = t.newIDLocked()
	}
	for i := range ids {
		if ids[i] == "" {
			ids[i] = t.newIDLocked()
		}
	}
	sel.id = selID
	p := sel.p
	t.mu.Unlock()
	p.setTab(t, selID)

	note, err = p.Restore(ctx, saved)
	if err != nil || len(others) == 0 {
		return note, err
	}
	// The others get what time is left of one load's: a wake must not take a minute for each tab.
	rctx, cancel := context.WithTimeout(ctx, navigateWait)
	defer cancel()
	for i, o := range others {
		e, cerr := t.create(rctx, ids[i])
		if cerr == nil {
			t.mu.Lock()
			ep := e.p
			t.mu.Unlock()
			_, cerr = ep.Restore(rctx, o)
			if cerr != nil {
				t.drop(e)
				t.closeTarget(e.target)
				ep.Detach()
			}
		}
		if cerr != nil {
			p.Notice(fmt.Sprintf("a saved tab could not be opened again: %s", clean(address.Bare(o.URL), 80)))
			continue
		}
		// In its place among the tabs.
		t.mu.Lock()
		t.place(e, i < pos)
		t.mu.Unlock()
	}
	return note, nil
}

// place moves a tab that was just added at the end to before the selected one, or leaves it.
func (t *Tabs) place(e *tabEntry, before bool) {
	if !before {
		return
	}
	var rest []*tabEntry
	for _, x := range t.list {
		if x != e {
			rest = append(rest, x)
		}
	}
	for i, x := range rest {
		if x == t.sel {
			t.list = append(append(append([]*tabEntry(nil), rest[:i]...), e), rest[i:]...)
			return
		}
	}
}
