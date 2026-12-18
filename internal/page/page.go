// Package page is what happens in one tab: navigating, reading it as a snapshot with refs, acting on a ref, pictures.
package page

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// ViewWidth and ViewHeight are the size of a page that was given no other: a desktop wide enough for a site's widest layout.
const (
	ViewWidth  = 1440
	ViewHeight = 900
)

// navigateWait is how long a call waits for a page it was sent to: for the server's answer and for the page to load, together.
var navigateWait = 30 * time.Second

// How long a call waits for a page that an action began to load.
const (
	actionWait = 15 * time.Second
	// How long after an action a navigation may still begin and be waited for.
	actionGrace = 150 * time.Millisecond
)

// Page is one attached tab.
type Page struct {
	s        *cdp.Session
	browser  *cdp.Session
	conn     *cdp.Conn
	targetID string

	mu      sync.Mutex
	frame   string          // the main frame
	loader  string          // the main frame's newest document
	loaded  map[string]bool // documents whose load event fired
	starts  int             // times the main frame began to load
	loading bool
	changed chan struct{} // closed and replaced whenever the fields above change
	// clock is when the navigation that takes frames began, showed its document and loaded (early.go).
	clock *loadClock

	refs    map[refKey]int // node to ref number, for one document
	nodes   map[int]node
	nextRef int
	last    []*item                   // this document's last snapshot, for Changes
	seen    bool                      // last was read: false before a document's first snapshot
	notices []string                  // what else happened since the last answer (see Notice)
	counted map[string]*countedNotice // the lines of notices that count, by key

	// refEpoch counts the times the refs were dropped: a navigation, a switch of tabs.
	refEpoch int

	// targets are the sessions of the frames in other processes, by frame id.
	targets  map[string]*target
	detached bool // Detach ran: a frame that attaches now is not taken
	// goneCh is closed by Detach, for GoneAfter.
	goneCh chan struct{}
	// stops counts the requests the browser's guard stopped since the last answer, by why.
	stops map[string]int
	// frames are the ids of the frames in the tab's documents, of every process, for the guard to know a request of a frame for the tab's.
	frames map[string]bool
	// pending are stops of frames not known yet (see StoppedFrame).
	pending map[string][]pendingStop

	castMu    sync.Mutex // one start or stop of the screencast at a time
	watchers  map[int]*watcher
	nextWatch int
	castWidth int
	lastFrame []byte

	view Viewport // the size the page was last given; guarded by mu

	// motion is the motion setting the page was given, empty for none, and stillScripts the script that stops motion in each new document while it is off, by the session of each target. Both guarded by mu.
	motion       string
	stillScripts map[string]string
	// drags hands over what Chrome intercepted of a drag the page began.
	drags chan json.RawMessage
	// uploads is the folder of the files given to the page (SetUploads), and kept how many bytes it holds; guarded by mu.
	uploads string
	kept    int64

	// contextID is the browser context the tab lives in, "" for a browser's default one (SetContext); guarded by mu.
	contextID string

	// docOrigin is the origin of the main frame's newest document, and localScripts the scripts PutLocalStorage left, by origin; guarded by mu.
	docOrigin    string
	localScripts map[string][]string

	// tabs are the session's tabs this page is one of, and tabID its id among them ("t1"); guarded by mu.
	tabs  *Tabs
	tabID string

	// watch is the console and network buffers, empty until a tool asks.
	watch watch

	// dlg is the dialog and the file chooser that are open (dialogs.go).
	dlg dialogState

	// evalLast is the last result browser_evaluate made, for paging; guarded by mu.
	evalLast  string
	evalThrew bool
	evalCut   bool

	// What a fill of a secret left (secret.go), guarded by mu: the fields of the document that hold one, whether pictures are held and the loader of the document they are held for.
	secretFields map[refKey]bool
	// typedFields: fields of the document a password the agent typed went into. Masked like secretFields, but they take more typing.
	typedFields  map[refKey]bool
	secretHold   bool
	secretLoader string
	// book is the session's secrets to scrub text of, shared by its tabs (the Tabs' own once the page is one of them); its own lock.
	book atomic.Pointer[secretBook]

	// renders are the renders shown in this tab (render.go), dropped by Detach; guarded by mu.
	renders []*rendering
}

// refKey is one element: its backend node id in the process of its frame.
type refKey struct {
	frame   string
	backend int64
}

type node struct {
	ref     int
	backend int64
	desc    string    // `button "Sign in"`, for answers and errors
	fr      *frameCtx // the frame it is in
}

// Attach connects to a tab and starts following its loads.
func Attach(ctx context.Context, conn *cdp.Conn, targetID string) (*Page, error) {
	return attach(ctx, conn, targetID, &secretBook{})
}

// attach is Attach with the book of secrets the page scrubs its text by: a tab of a session gets the session's from the start, so that its first request (a form sent to a new tab) is scrubbed too.
func attach(ctx context.Context, conn *cdp.Conn, targetID string, book *secretBook) (*Page, error) {
	var at struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.Browser().Call(ctx, "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, &at); err != nil {
		return nil, fmt.Errorf("page: attach: %w", err)
	}
	p := &Page{
		s:            conn.Session(at.SessionID),
		browser:      conn.Browser(),
		conn:         conn,
		targetID:     targetID,
		loaded:       map[string]bool{},
		changed:      make(chan struct{}),
		refs:         map[refKey]int{},
		nodes:        map[int]node{},
		targets:      map[string]*target{},
		frames:       map[string]bool{},
		watchers:     map[int]*watcher{},
		drags:        make(chan json.RawMessage, 1),
		stillScripts: map[string]string{},
		goneCh:       make(chan struct{}),
	}
	p.book.Store(book)
	// A tab that could not be set up is forgotten again, with the goroutine that would deliver its events.
	attached := false
	defer func() {
		if !attached {
			p.Detach()
		}
	}()
	// Handlers first: an event without one is dropped.
	p.s.On("Page.lifecycleEvent", p.onLifecycle)
	p.s.On("Page.frameStartedLoading", p.onStarted)
	p.s.On("Page.frameStoppedLoading", p.onStopped)
	p.s.On("Page.frameNavigated", p.onNavigated)
	p.s.On("Page.screencastFrame", p.onFrame)
	p.s.On("Input.dragIntercepted", p.onDrag)
	p.s.On("Page.javascriptDialogOpening", p.onDialogOpening)
	p.s.On("Page.javascriptDialogClosed", p.onDialogClosed)
	p.s.On("Page.fileChooserOpened", p.onChooser)
	p.follow(p.s)
	p.followFrames(p.s)

	var tree struct {
		FrameTree struct {
			Frame struct {
				ID       string `json:"id"`
				LoaderID string `json:"loaderId"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if err := p.s.Call(ctx, "Page.getFrameTree", nil, &tree); err != nil {
		return nil, fmt.Errorf("page: frame tree: %w", err)
	}
	p.mu.Lock()
	p.frame = tree.FrameTree.Frame.ID
	p.loader = tree.FrameTree.Frame.LoaderID
	p.loaded[p.loader] = true
	p.mu.Unlock()
	if err := p.s.Call(ctx, "Page.enable", nil, nil); err != nil {
		return nil, fmt.Errorf("page: enable: %w", err)
	}
	if err := p.s.Call(ctx, "Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}, nil); err != nil {
		return nil, fmt.Errorf("page: lifecycle events: %w", err)
	}
	// A file chooser is caught, not shown: browser_upload answers it.
	if err := p.s.Call(ctx, "Page.setInterceptFileChooserDialog", map[string]any{"enabled": true}, nil); err != nil {
		return nil, fmt.Errorf("page: file choosers: %w", err)
	}
	if err := p.s.Call(ctx, "Target.setAutoAttach", autoAttach, nil); err != nil {
		return nil, fmt.Errorf("page: frames: %w", err)
	}
	// The page's size is this, whatever a window's frame takes: a caller and a viewer see the same page.
	if err := p.SetViewport(ctx, DefaultViewport); err != nil {
		return nil, err
	}
	attached = true
	return p, nil
}

func (p *Page) setTab(t *Tabs, id string) {
	p.mu.Lock()
	p.tabs, p.tabID = t, id
	p.mu.Unlock()
	p.book.Store(t.book)
}

// Tabs are the tabs of the session this page is one of; nil for a page that is on its own.
func (p *Page) Tabs() *Tabs {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tabs
}

// TabID is the page's id among its session's tabs, "" for a page on its own.
func (p *Page) TabID() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.tabID
}

// ForgetRefs drops the refs of the page's last snapshot, as a navigation does: a ref asks for a new snapshot, and the next snapshot is read whole.
func (p *Page) ForgetRefs() {
	p.mu.Lock()
	p.refEpoch++
	p.refs = map[refKey]int{}
	p.nodes = map[int]node{}
	p.nextRef = 0
	p.last, p.seen = nil, false
	p.mu.Unlock()
}

// RefEpoch counts the times the page's refs were dropped (a new document, a switch of tabs): a caller that runs several steps compares it between them to know that refs it was given earlier no longer act.
func (p *Page) RefEpoch() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refEpoch
}

// TargetID names the tab in its browser.
func (p *Page) TargetID() string { return p.targetID }

// SessionID names the tab's DevTools session, for whoever watches whether the tab crashed or went away.
func (p *Page) SessionID() string { return p.s.ID() }

// Detach forgets the tab without closing it.
func (p *Page) Detach() {
	p.mu.Lock()
	if !p.detached {
		p.detached = true
		if p.goneCh != nil {
			close(p.goneCh)
		}
	}
	frames := p.targets
	p.targets = map[string]*target{}
	p.closeDialogLocked(0)
	for _, r := range p.renders {
		r.drop()
	}
	p.renders = nil
	p.mu.Unlock()
	for _, t := range frames {
		p.conn.Forget(t.s.ID())
	}
	p.conn.Forget(p.s.ID())
}

// signal wakes everyone who waits for a load.
func (p *Page) signal() {
	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *Page) onLifecycle(e cdp.Event) {
	var ev struct {
		FrameID  string `json:"frameId"`
		LoaderID string `json:"loaderId"`
		Name     string `json:"name"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if ev.FrameID != p.frame {
		return
	}
	switch ev.Name {
	case "init":
		if ev.LoaderID != p.loader {
			p.loader = ev.LoaderID
			p.loaded = map[string]bool{}
		}
	case "load":
		p.loaded[ev.LoaderID] = true
		p.releaseSecretLocked(ev.LoaderID)
		p.clock.mark(markLoaded)
	default:
		return
	}
	p.signal()
}

func (p *Page) onStarted(e cdp.Event) {
	if p.isMain(e) {
		p.mu.Lock()
		p.starts++
		p.loading = true
		p.clock.mark(markStarted)
		p.signal()
		p.mu.Unlock()
	}
}

func (p *Page) onStopped(e cdp.Event) {
	if p.isMain(e) {
		p.mu.Lock()
		p.loading = false
		p.signal()
		p.mu.Unlock()
		p.takenLocal()
	}
}

func (p *Page) isMain(e cdp.Event) bool {
	var ev struct {
		FrameID string `json:"frameId"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return ev.FrameID == p.frame
}

// onNavigated drops the refs of the document that is gone.
func (p *Page) onNavigated(e cdp.Event) {
	var ev struct {
		Frame struct {
			ID       string `json:"id"`
			ParentID string `json:"parentId"`
			URL      string `json:"url"`
		} `json:"frame"`
	}
	if json.Unmarshal(e.Params, &ev) != nil || ev.Frame.ParentID != "" {
		return
	}
	p.mu.Lock()
	p.clock.mark(markCommitted)
	p.frame = ev.Frame.ID
	p.docOrigin = originOf(ev.Frame.URL)
	p.refEpoch++
	p.dlg.chooser = nil // a chooser of the document that is gone has no input
	p.refs = map[refKey]int{}
	p.nodes = map[int]node{}
	p.nextRef = 0
	p.last, p.seen = nil, false
	p.secretFields = nil // the fields of the document that is gone
	p.typedFields = nil
	p.mu.Unlock()
}

// until waits for done to hold, at most d.
func (p *Page) until(ctx context.Context, d time.Duration, done func() bool) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		p.mu.Lock()
		ok := done()
		ch := p.changed
		p.mu.Unlock()
		if ok {
			return true
		}
		select {
		case <-ch:
		case <-timer.C:
			return false
		case <-ctx.Done():
			return false
		}
	}
}

// Info is the tab's address and title, as the browser has them, with the session's secrets taken out.
func (p *Page) Info(ctx context.Context) (url, title string, err error) {
	url, title, err = p.info(ctx)
	// Scrubbed here, at the source: every place that stores or shows them (the head line, the session's record, a saved tab, the live tabs) reads them from here, before any cut.
	return p.scrubText(url), p.scrubText(title), err
}

// SiteAddress is the tab's address (its login cut) as the browser has it, without the scrub: for the site rule of a secret only, which a value that is also a part of a host would otherwise turn into another host.
func (p *Page) SiteAddress(ctx context.Context) (string, error) {
	url, _, err := p.info(ctx)
	return url, err
}

func (p *Page) info(ctx context.Context) (url, title string, err error) {
	// The history's current entry is the document that is shown. What the target calls its address is the one it was sent to, also while that server has not answered: a session must not come back to such a page.
	var res struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"entries"`
	}
	if err := p.s.Call(ctx, "Page.getNavigationHistory", nil, &res); err != nil {
		return "", "", err
	}
	if res.CurrentIndex < 0 || res.CurrentIndex >= len(res.Entries) {
		return "", "", errors.New("page: the history has no current entry")
	}
	e := res.Entries[res.CurrentIndex]
	return address.Bare(e.URL), e.Title, nil
}

// Navigate goes to an address and waits for the page to load.
func (p *Page) Navigate(ctx context.Context, url string) (note string, err error) {
	p.mu.Lock()
	before := p.loader
	p.mu.Unlock()
	// An error names the address without its login: it is logged and shown.
	shown := address.Bare(url)
	// One wait for all of it. Chrome answers Page.navigate when the server has answered: a server that never does must not hold the call.
	wctx, cancel := context.WithTimeout(ctx, navigateWait)
	defer cancel()
	// A dialog that opens (a beforeunload one of the page that is left, an alert of the one that loads) holds the navigation: the wait ends at once.
	wctx, dcancel := p.dialogCancel(wctx)
	defer dcancel()
	var res struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := p.s.Call(wctx, "Page.navigate", map[string]any{"url": url}, &res); err != nil {
		if wctx.Err() == nil {
			return "", fmt.Errorf("could not open %s: %w", shown, err)
		}
		if _, open := p.Dialog(); open {
			return "", fmt.Errorf("could not open %s: a dialog is open: %w", shown, errDialogOpen)
		}
		// The server has not answered, and until it does Chrome holds back every other call to this page: no snapshot, no script.
		p.stopLoading()
		if cause := context.Cause(ctx); cause != nil {
			return "", fmt.Errorf("could not open %s: %w", shown, cause)
		}
		return "", fmt.Errorf("could not open %s: no answer from the server after %v; the page from before is still open", shown, navigateWait)
	}
	if res.ErrorText == blocked {
		// The address, or one it was sent on to, is refused by the browser's guard: the error says why, and the next answer need not.
		why := p.TakeStops()
		if why == "" {
			why = "the browser stopped it: an address rule refuses it"
		}
		return "", fmt.Errorf("could not open %s: %s", shown, why)
	}
	if res.ErrorText != "" && res.ErrorText != "net::ERR_ABORTED" {
		return "", fmt.Errorf("could not open %s: %s", shown, res.ErrorText)
	}
	if res.LoaderID == "" {
		return "", nil // the same document: nothing loads
	}
	ok := p.until(wctx, navigateWait, func() bool {
		// Ours loaded, or it was replaced by another document that loaded.
		return p.loaded[res.LoaderID] || (p.loader != before && p.loader != res.LoaderID && p.loaded[p.loader])
	})
	if !ok {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if _, open := p.Dialog(); open {
			return "a dialog opened while the page loaded", nil
		}
		return fmt.Sprintf("still loading after %v", navigateWait), nil
	}
	return "", nil
}

// stopLoading gives up the navigation that is under way.
func (p *Page) stopLoading() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = p.s.Call(ctx, "Page.stopLoading", nil, nil)
}

// settle waits for a load that the action just before it began, if it began one. starts is the count from before the action.
func (p *Page) settle(ctx context.Context, starts int) (navigated bool) {
	if !p.until(ctx, actionGrace, func() bool { return p.starts != starts }) {
		return false
	}
	p.until(ctx, actionWait, func() bool { return !p.loading })
	return true
}

// refPrefixLocked is the tab part of the refs this page gives out: none in the first tab (t1) and in a page on its own, the tab's id in every other, so that a ref of one tab of a session is never a ref of another (t2e5, not e5).
func (p *Page) refPrefixLocked() string {
	if p.tabID == "" || p.tabID == "t1" {
		return ""
	}
	return p.tabID
}

func (p *Page) refPrefix() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refPrefixLocked()
}

// refForm is the shape of a ref: an optional tab id, then e and a number.
var refForm = regexp.MustCompile(`^(t[0-9]{1,4})?e([0-9]{1,9})$`)

func (p *Page) node(ref string) (node, error) {
	m := refForm.FindStringSubmatch(ref)
	if m == nil {
		return node{}, fmt.Errorf("%q is not a ref: a ref looks like e12 (t2e12 in another tab) and comes from a snapshot", clean(ref, 40))
	}
	n, _ := strconv.Atoi(m[2])
	p.mu.Lock()
	defer p.mu.Unlock()
	own := p.refPrefixLocked()
	if m[1] != own {
		from := m[1]
		if from == "" {
			from = "t1"
		}
		return node{}, fmt.Errorf("ref %s is from tab %s: select it with browser_tabs or take a new snapshot", ref, from)
	}
	nd, ok := p.nodes[n]
	if !ok {
		return node{}, fmt.Errorf("ref %s is not on this page: take a new snapshot", ref)
	}
	return nd, nil
}

// session is the one that reaches the node: its frame's.
func (n node) session(p *Page) *cdp.Session {
	if n.fr == nil || n.fr.s == nil {
		return p.s
	}
	return n.fr.s
}

func gone(ref string, n node, err error) error {
	var ce *cdp.Error
	if errors.As(err, &ce) {
		return fmt.Errorf("%s (%s) is gone from the page: take a new snapshot", ref, n.desc)
	}
	return err
}

// center is the middle of the first quad with an area.
func center(quads [][]float64) (x, y float64, ok bool) {
	q := areaQuad(quads)
	if q == nil {
		return 0, 0, false
	}
	return (q[0] + q[2] + q[4] + q[6]) / 4, (q[1] + q[3] + q[5] + q[7]) / 4, true
}

// areaQuad is the first quad with an area of a pixel at least, nil for none.
func areaQuad(quads [][]float64) []float64 {
	for _, q := range quads {
		if len(q) != 8 {
			continue
		}
		var area float64
		for i := 0; i < 4; i++ {
			j := (i + 1) % 4
			area += q[2*i]*q[2*j+1] - q[2*j]*q[2*i+1]
		}
		if area < 0 {
			area = -area
		}
		if area/2 < 1 {
			continue
		}
		return q
	}
	return nil
}

// selectAll selects what an element holds, so that typed text replaces it.
const selectAll = `function() {
	if (typeof this.select === 'function') { this.select(); return }
	const s = this.ownerDocument.getSelection(); s.removeAllRanges()
	const r = this.ownerDocument.createRange(); r.selectNodeContents(this); s.addRange(r)
}`

// Type focuses an element and types text into it as a keyboard would insert it, once the element is visible and enabled. clear replaces what the element holds; submit presses Enter afterwards.
func (p *Page) Type(ctx context.Context, ref, text string, clear, submit bool) (desc string, navigated bool, err error) {
	desc, navigated, _, err = p.TypeMasking(ctx, ref, text, clear, submit)
	return desc, navigated, err
}

// TypeMasking is Type that also says whether the field took a password, whose text is masked from now on (see holdTyped).
func (p *Page) TypeMasking(ctx context.Context, ref, text string, clear, submit bool) (desc string, navigated, masked bool, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	n, err := p.node(ref)
	if err != nil {
		return "", false, false, err
	}
	if err := p.maskedRef(ref, n); err != nil {
		return "", false, false, err
	}
	r, err := a.ready(actx, ref, n, field)
	if err != nil {
		return "", false, false, err
	}
	if masked, err = p.typeInto(actx, ref, n, r.obj, text, clear); err != nil {
		return "", false, masked, err
	}
	if !submit {
		return n.desc, false, masked, nil
	}
	starts := p.startCount()
	if err := p.press(actx, chord{key: keys["enter"]}); err != nil {
		return "", false, masked, err
	}
	return n.desc, p.settle(ctx, starts), masked, nil
}

// typeInto focuses a ready element and types text into it, replacing what it holds when clear is set. It says whether the element is a password field, whose text joined the session's scrub book before it was typed.
func (p *Page) typeInto(ctx context.Context, ref string, n node, obj, text string, clear bool) (bool, error) {
	// The element is focused in its frame; the keys go to the tab, which hands them to the frame that has the focus.
	s := n.session(p)
	// What the field is is read in the daemon's isolated world right before the typing and again right after it: a page that swaps its type in between is caught by the second read.
	pass := false
	if text != "" {
		if err := callOn(ctx, s, obj, passwordProbe, &pass); err != nil {
			return false, gone(ref, n, err)
		}
		if pass {
			p.holdTyped(n, text)
		}
	}
	if err := s.Call(ctx, "DOM.focus", map[string]any{"backendNodeId": n.backend}, nil); err != nil {
		if notFocusable(err) {
			return pass, fmt.Errorf("%s (%s) cannot take text", ref, n.desc)
		}
		return pass, gone(ref, n, err)
	}
	if clear {
		if err := callOn(ctx, s, obj, selectAll, nil); err != nil {
			return pass, err
		}
		if text == "" {
			if err := p.press(ctx, chord{key: keys["backspace"]}); err != nil {
				return pass, err
			}
		}
	}
	if text != "" {
		if err := p.s.Call(ctx, "Input.insertText", map[string]any{"text": text}, nil); err != nil {
			return pass, err
		}
		if !pass {
			if err := callOn(ctx, s, obj, passwordProbe, &pass); err == nil && pass {
				p.holdTyped(n, text)
			}
		}
	}
	return pass, nil
}

// maxShotHeight bounds a full-page picture: a page can be endless.
const maxShotHeight = 16000

// Screenshot is a JPEG of what the tab shows, or of the whole page.
func (p *Page) Screenshot(ctx context.Context, full bool) ([]byte, error) {
	return p.shot(ctx, full, p.Viewport().Scale)
}

// shot takes a picture of the page at a pixel ratio. A whole page is cut where its device pixels would pass Chrome's limit.
func (p *Page) shot(ctx context.Context, full bool, scale float64) ([]byte, error) {
	if p.SecretShown() {
		return nil, ErrSecretShown
	}
	if scale <= 0 {
		scale = 1
	}
	params := map[string]any{"format": "jpeg", "quality": 80, "optimizeForSpeed": true}
	if full {
		var m struct {
			CSSContentSize struct {
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"cssContentSize"`
		}
		if err := p.s.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
			return nil, err
		}
		h := m.CSSContentSize.Height
		if h > maxShotHeight/scale {
			h = maxShotHeight / scale
		}
		params["captureBeyondViewport"] = true
		params["clip"] = map[string]any{"x": 0, "y": 0, "width": m.CSSContentSize.Width, "height": h, "scale": 1}
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := p.s.Call(ctx, "Page.captureScreenshot", params, &res); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(res.Data)
}
