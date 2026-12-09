// Package host owns the sessions and their runtimes.
package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const DefaultMaxLive = 20

// It is the host's time, not a caller's: a browser that is asked to close writes its cookies, one that
// is killed because its caller hung up loses the last of them.
const endWait = 10 * time.Second

// It is not taken from endWait: a slow page must not cost the browser its time to quit.
const infoWait = 5 * time.Second

var (
	ErrBusy        = errors.New("every browser is in use: close or hibernate a session, or try again")
	ErrClosed      = errors.New("the session is closed")
	ErrNotTrashed  = errors.New("the profile is not in the trash: delete it first")
	ErrPurging     = errors.New("the profile is being deleted for good")
	ErrProfileBusy = errors.New("the profile is being cloned or reset: try again in a moment")
	ErrTabMoved    = errors.New("the selected tab is not the one that was shown")
	ErrNotLive     = errors.New("the session is not live")
	ErrInterrupted = errors.New("the session was closed or put to sleep while this call ran")

	errStopping = errors.New("the daemon is stopping")
	errNoRule   = errors.New("the host has no address rule: no browser starts without one")
	errNoTurn   = errors.New("busy with another call")
)

// Browser is a running browser, as chrome.Launch starts one.
type Browser interface {
	CDP() *cdp.Conn
	Close(ctx context.Context) error
	Exited() <-chan struct{}
}

type Config struct {
	Store          *store.Store
	DataDir        string
	MaxLive        int
	MaxSessions    int
	SharedContexts int
	// Launch starts a browser on a profile folder.
	Launch func(profileDir string) (Browser, error)
	// LaunchPinned starts a browser on a profile folder with the Chrome for Testing build of a version, for
	// a profile that pins one (#72). Nil means chrome.Launch on that build in the data folder, and with a
	// Launch of the caller's, that Launch.
	LaunchPinned func(profileDir, version string) (Browser, error)
	// BuildIndex is where InstallBuild looks builds up and downloads them from: Chrome for Testing's own
	// when empty.
	BuildIndex chrome.Index
	// BuildsDir is the folder of the Chrome for Testing builds, <data>/browsers when empty.
	BuildsDir string
	OnChange  func()
	Log       *slog.Logger
	Clock     Clock
	RemoveAll func(path string) error
	// RemoveWait is how long a profile folder is retried for, DefaultRemoveWait when zero.
	RemoveWait time.Duration
	Addresses  Addresses
	// Nil means chrome.EndHolders on the data folder with a real Chrome, and nothing with a Launch of the
	// caller's.
	EndHolders func(profileDir string) (int, error)
	// Nil means, with a real Chrome, the processes that name the folder (chrome.HoldersOf on the data
	// folder) and then a file of it that another process has open (chrome.InUse), and nothing with a
	// Launch of the caller's.
	Held func(profileDir string) (string, error)
	// LaunchWait is how long a start on a profile folder that is still held is tried again,
	// DefaultLaunchWait when zero.
	LaunchWait time.Duration
	// Nil means chrome.Installed, and nothing known for "".
	Installed func(path string) chrome.Install
	// Nil means chrome.Holders on the data folder.
	Processes     func() ([]chrome.Holder, error)
	ProcessMemory func(chrome.Holder) (private uint64, ok bool)
	MemoryBudget  uint64
	// Nil means the one the workspaces' secrets use on this system (secrets.NewSealer).
	Sealer secrets.Sealer
}

const DefaultRemoveWait = 30 * time.Second

type Host struct {
	cfg Config

	mu   sync.Mutex
	live map[string]*runtime
	// lights is the settings.Light each live session's pages run with, by session; lightMu makes setting a
	// browser's patterns from them one step.
	lights       sync.Map
	lightMu      sync.Mutex
	starting     int
	placed       map[string]placement
	line         line
	turns        map[string]*turn
	control      map[string]*controlState
	controlHooks map[string]map[int]func(mode string)
	nextHook     int
	handoffs     map[string]*handoff
	approvals    map[string]*approval
	stopped      bool
	starts       sync.WaitGroup
	closes       sync.WaitGroup
	writers      writers

	openMu sync.Mutex
	// purging are the profiles whose folder is being deleted, guarded by openMu.
	purging map[string]bool
	// busy are the profiles a clone or a reset works on, guarded by openMu.
	busy map[string]bool
	// sizes and sites are what the profile reads kept between reads, guarded by readMu.
	readMu sync.Mutex
	sizes  map[string]sizeRead
	sites  map[string]sitesRead

	// sharedMu makes placing a session in a shared browser one step: no two starts launch a shared browser
	// for one place.
	sharedMu sync.Mutex
	pool     []*aging

	rec recycler

	// buildMu makes an install or a removal of a Chrome for Testing build one at a time (builds.go).
	buildMu sync.Mutex

	addresses Addresses

	crashes crashLog
	janitor janitorState
	stops   stopLog
	ctxs    ctxTable
	mem     memoryState
	budget  budgetState
	warm    warmState

	// sealMu guards making the sealer of the light files (kept.go).
	sealMu sync.Mutex
	seeds  sync.Map
	// copies are the reads of sleeping full profiles' cookies that forks share, by profile (kept.go);
	// guarded by copyMu.
	copyMu sync.Mutex
	copies map[string]*forkCopy
	// gens are the profiles' generations, odd while one is being changed (kept.go); guarded by copyMu.
	gens map[string]uint64
}

type Addresses interface {
	Patterns() []string
	// A workspace of "" has the settings' defaults, which are loose: the host never asks with one.
	Refused(workspaceID, url string) string
}

func (h *Host) SetAddresses(a Addresses) {
	h.mu.Lock()
	h.addresses = a
	h.mu.Unlock()
}

func (h *Host) rule() Addresses {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.addresses
}

// It is never decided by the settings' defaults, which are the loosest rule.
func (h *Host) guard(ctx context.Context, b Browser, of func(ctx context.Context, frameID string) owner) error {
	a := h.rule()
	if a == nil {
		return errNoRule
	}
	return page.Guard(ctx, b.CDP(), page.Rule{Patterns: a.Patterns(), Light: h.lightRule(of), Refused: func(ctx context.Context, frameID, url string) string {
		o := of(ctx, frameID)
		why := o.refused(a, url)
		if why != "" {
			if o.tell != nil {
				o.tell(why)
			}
			h.logStop(o, why, url)
		}
		return why
	}})
}

// A frame that is neither (a subframe whose Page.frameAttached still waits on its tab's dispatcher) is
// held to every workspace in the browser.
func (h *Host) sharedOf(b Browser) func(ctx context.Context, frameID string) owner {
	return func(ctx context.Context, frameID string) owner {
		h.mu.Lock()
		var rts []*runtime
		for _, rt := range h.live {
			if !rt.own && rt.browser == b {
				rts = append(rts, rt)
			}
		}
		h.mu.Unlock()
		for _, rt := range rts {
			if rt.tabs.Holds(frameID) {
				return owner{workspaces: []string{rt.workspaceID}, sessionID: rt.sessionID, tell: rt.tabs.Stopped}
			}
		}
		unplaced := owner{workspaces: h.ctxs.workspacesOf(b)}
		if frameID == "" {
			return unplaced
		}
		unplaced.tell = func(why string) {
			for _, rt := range rts {
				rt.tabs.StoppedFrame(frameID, why)
			}
		}
		var res struct {
			TargetInfos []struct {
				TargetID         string `json:"targetId"`
				BrowserContextID string `json:"browserContextId"`
			} `json:"targetInfos"`
		}
		if err := b.CDP().Browser().Call(ctx, "Target.getTargets", nil, &res); err != nil {
			return unplaced
		}
		for _, t := range res.TargetInfos {
			if t.TargetID != frameID || t.BrowserContextID == "" {
				continue
			}
			if e, ok := h.ctxs.find(b, t.BrowserContextID); ok {
				o := owner{workspaces: []string{e.workspaceID}, sessionID: e.sessionID}
				for _, rt := range rts {
					if rt.sessionID == e.sessionID {
						o.tell = rt.tabs.Stopped
					}
				}
				return o
			}
		}
		return unplaced
	}
}

// The fields are guarded by Host.mu.
type turn struct {
	sem   chan struct{} // holds a token while the turn is taken
	users int
	stop  context.CancelCauseFunc
	ends  int
	// door tells that a CDP door has the turn (door.go); doorAt is closed the moment one takes it, so that
	// whoever waits in lock gives up then rather than for the door's whole life.
	door   bool
	doorAt chan struct{}
	// beside holds a token while an owner's call runs beside a door (besideDoor), one at a time;
	// besideStop ends that call.
	beside     chan struct{}
	besideStop context.CancelCauseFunc
}

type runtime struct {
	browser     Browser
	own         bool
	contextID   string
	renderer    atomic.Int64
	attempts    atomic.Int32
	attributing atomic.Bool
	uploads     string
	downloads   string
	permKey     string
	permSet     bool
	tabs        *page.Tabs
	done        chan struct{}
	workspaceID string
	sessionID   string
	age         *aging
	told        atomic.Pointer[page.Tabs]
	gone        chan struct{}
	goneOnce    sync.Once
	goneWhy     string
	unfollow    func()

	lastUse   int64
	viewers   int
	idle      Timer
	saveTimer Timer

	// lightProfile is the light profile whose file this runtime saves, "" for any other; set before the
	// runtime is live, never changed.
	lightProfile string
	unrestored   []string
	// saveErr is why its last save failed, "" when it did not; guarded by Host.mu.
	saveErr string
}

func (h *Host) now() int64 { return h.cfg.Clock.Now().UnixMilli() }

type realBrowser struct{ *chrome.Process }

func (b realBrowser) CDP() *cdp.Conn { return b.Process.Conn }

func New(cfg Config) (*Host, error) {
	// Absolute, first: the folder is compared with paths (an upload is never from it), and a browser's
	// folder and a Chrome for Testing build under it must be absolute.
	if abs, err := filepath.Abs(cfg.DataDir); err == nil {
		cfg.DataDir = abs
	}
	if cfg.MaxLive <= 0 {
		cfg.MaxLive = DefaultMaxLive
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = DefaultMaxSessions
	}
	if cfg.SharedContexts <= 0 {
		cfg.SharedContexts = DefaultSharedContexts
	}
	if cfg.Log == nil {
		cfg.Log = slog.New(slog.DiscardHandler)
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	if cfg.Clock == nil {
		cfg.Clock = SystemClock()
	}
	if cfg.EndHolders == nil {
		cfg.EndHolders = func(string) (int, error) { return 0, nil }
		if cfg.Launch == nil {
			data := cfg.DataDir
			cfg.EndHolders = func(dir string) (int, error) { return chrome.EndHolders(data, dir) }
		}
	}
	if cfg.Held == nil {
		cfg.Held = func(string) (string, error) { return "", nil }
		if cfg.Launch == nil {
			data := cfg.DataDir
			cfg.Held = func(dir string) (string, error) { return held(data, dir) }
		}
	}
	if cfg.Processes == nil {
		data := cfg.DataDir
		cfg.Processes = func() ([]chrome.Holder, error) { return chrome.Holders(data) }
	}
	if cfg.ProcessMemory == nil {
		cfg.ProcessMemory = func(p chrome.Holder) (uint64, bool) {
			_, private, ok := chrome.Memory(p)
			return private, ok
		}
	}
	if cfg.MemoryBudget == 0 {
		cfg.MemoryBudget = PhysicalMemory() / 2
	}
	if cfg.LaunchWait <= 0 {
		cfg.LaunchWait = DefaultLaunchWait
	}
	if cfg.Installed == nil {
		cfg.Installed = func(path string) chrome.Install {
			if path == "" {
				return chrome.Install{}
			}
			return chrome.Installed(path)
		}
	}
	if cfg.BuildsDir == "" {
		cfg.BuildsDir = chrome.BuildsDir(cfg.DataDir)
	}
	if cfg.LaunchPinned == nil && cfg.Launch != nil {
		launch := cfg.Launch
		cfg.LaunchPinned = func(dir, _ string) (Browser, error) { return launch(dir) }
	}
	if cfg.LaunchPinned == nil {
		cfg.LaunchPinned = func(dir, version string) (Browser, error) {
			b, err := chrome.FindBuild(cfg.BuildsDir, version)
			if err != nil {
				return nil, notInstalled(version)
			}
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir, Path: b.Path})
			if err != nil {
				return nil, err
			}
			return realBrowser{p}, nil
		}
	}
	if cfg.Launch == nil {
		cfg.Launch = func(dir string) (Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			return realBrowser{p}, nil
		}
	}
	if cfg.RemoveAll == nil {
		cfg.RemoveAll = os.RemoveAll
	}
	if cfg.RemoveWait <= 0 {
		cfg.RemoveWait = DefaultRemoveWait
	}
	h := &Host{cfg: cfg, live: map[string]*runtime{}, turns: map[string]*turn{}, control: map[string]*controlState{}, purging: map[string]bool{}, busy: map[string]bool{}, sizes: map[string]sizeRead{}, sites: map[string]sitesRead{}, addresses: cfg.Addresses}
	h.janitor.init()
	h.budget.size.Store(cfg.MemoryBudget)
	h.warm.on.Store(settings.DefaultWarmBrowser)
	for _, dir := range []string{"profiles", "pool", "sessions", "uploads"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, dir), 0o700); err != nil {
			return nil, err
		}
	}
	open, err := cfg.Store.OpenSessions("")
	if err != nil {
		return nil, err
	}
	for _, x := range open {
		if h.workspaceGone(x.WorkspaceID) {
			h.over(&x)
			continue
		}
		if x.ProfileID != "" && x.State != store.StateLive && x.State != store.StateStarting {
			continue
		}
		h.rest(&x, "the daemon restarted")
	}
	h.sweep()
	h.sweepReplays()
	chrome.SweepBuilds(cfg.BuildsDir)
	return h, nil
}

func (h *Host) rest(x *store.Session, reason string) {
	if x.ProfileID != "" {
		x.State = store.StateHibernated
	} else {
		x.State = store.StateClosed
		_ = os.RemoveAll(filepath.Join(h.cfg.DataDir, "sessions", x.ID))
	}
	x.Reason = reason
	h.setState(x)
	h.event(*x, x.State+": "+reason)
}

func (h *Host) workspaceGone(id string) bool {
	ws, err := h.cfg.Store.Workspace(id)
	return errors.Is(err, store.ErrNotFound) || (err == nil && ws.ID != id)
}

func (h *Host) profileGone(id string) bool {
	h.openMu.Lock()
	purging := h.purging[id]
	h.openMu.Unlock()
	if purging {
		return true
	}
	p, err := h.cfg.Store.Profile(id)
	return errors.Is(err, store.ErrNotFound) || (err == nil && p.TrashedAt != 0)
}

func (h *Host) over(x *store.Session) {
	x.State, x.Reason = store.StateClosed, "its workspace was deleted"
	_ = os.RemoveAll(filepath.Join(h.cfg.DataDir, "sessions", x.ID))
	h.setState(x)
	h.event(*x, x.State+": "+x.Reason)
}

func (h *Host) setState(x *store.Session) {
	if x.State == store.StateClosed {
		defer h.forgetControl(x.ID)
	}
	if err := h.cfg.Store.SetStateAt(x.ID, x.State, x.Reason, h.now()); err != nil {
		h.cfg.Log.Error("save session", "session", x.ID, "err", err)
	}
}

func (h *Host) event(x store.Session, text string) {
	_ = h.cfg.Store.AddEvent(store.Event{WorkspaceID: x.WorkspaceID, SessionID: x.ID, Kind: store.EventLifecycle, Actor: "daemon", Text: text, State: x.State})
}

func (h *Host) eventBy(x store.Session, by store.Actor, text string) {
	if by.Zero() {
		h.event(x, text)
		return
	}
	_ = h.cfg.Store.AddEvent(store.Event{WorkspaceID: x.WorkspaceID, SessionID: x.ID, Kind: store.EventLifecycle, Actor: actor(by.KeyID, by.Client), Text: text,
		KeyID: by.KeyID, Client: by.Client, ProjectID: by.ProjectID, Agent: by.Agent, State: x.State})
}

func (h *Host) hold(id string) *turn {
	t := h.turns[id]
	if t == nil {
		t = &turn{sem: make(chan struct{}, 1), doorAt: make(chan struct{}), beside: make(chan struct{}, 1)}
		h.turns[id] = t
	}
	t.users++
	return t
}

func (h *Host) drop(id string, t *turn) {
	h.mu.Lock()
	if t.users--; t.users == 0 {
		delete(h.turns, id)
	}
	h.mu.Unlock()
}

// lock takes the session's turn, or gives up when ctx ends first, or with ErrDoorOpen when a CDP door
// has the turn or takes it meanwhile: a door may keep it for hours.
func (h *Host) lock(ctx context.Context, id string) (unlock func(), err error) {
	h.mu.Lock()
	t := h.hold(id)
	door, doorAt := t.door, t.doorAt
	h.mu.Unlock()
	if door {
		h.drop(id, t)
		return nil, ErrDoorOpen
	}
	select {
	case t.sem <- struct{}{}:
		return func() { <-t.sem; h.drop(id, t) }, nil
	case <-doorAt:
		h.drop(id, t)
		return nil, ErrDoorOpen
	case <-ctx.Done():
		h.drop(id, t)
		return nil, context.Cause(ctx)
	}
}

// lockThrough takes the session's turn however long it takes, a door's turn included: for the watch of
// a browser that ended, which ends its door.
func (h *Host) lockThrough(id string) (unlock func()) {
	h.mu.Lock()
	t := h.hold(id)
	h.mu.Unlock()
	t.sem <- struct{}{}
	return func() { <-t.sem; h.drop(id, t) }
}

// lockToEnd takes the session's turn in order to end its runtime.
func (h *Host) lockToEnd(id string) (unlock func()) {
	h.mu.Lock()
	t := h.hold(id)
	t.ends++
	stop, beside := t.stop, t.besideStop
	h.mu.Unlock()
	if stop != nil {
		stop(ErrInterrupted)
	}
	if beside != nil {
		beside(ErrInterrupted)
	}
	t.sem <- struct{}{}
	h.mu.Lock()
	t.ends--
	h.mu.Unlock()
	return func() { <-t.sem; h.drop(id, t) }
}

// running says which call has the session's turn now, so that an end can stop it; nil when the call is
// over.
func (h *Host) running(id string, stop context.CancelCauseFunc) (ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t := h.turns[id]
	if t == nil {
		return true
	}
	if stop != nil && t.ends > 0 {
		return false
	}
	t.stop = stop
	return true
}

func (h *Host) LiveCount() (live, max int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.live), h.cfg.MaxLive
}

type OpenRequest struct {
	WorkspaceID string
	KeyID       string
	Client      string
	Agent       string
	ProjectID   string
	Session     string
	Name        string
	Profile     string
	New         bool
	Fork        bool
}

func (r OpenRequest) by() store.Actor {
	return store.Actor{KeyID: r.KeyID, Client: r.Client, Agent: r.Agent, ProjectID: r.ProjectID}
}

type Opened struct {
	store.Session
	New bool
	// From is who held it before the request took it over, zero when it did not.
	From     store.Actor
	Woke     bool
	Slept    time.Duration
	Unkept   int
	Recycled string
	Other    store.Actor
	Ago      time.Duration
}

type InUseError struct {
	Profile string
	Session store.Session
}

func (e *InUseError) Error() string {
	who := e.Session.Client
	if who == "" {
		who = "another client"
	}
	return fmt.Sprintf("profile %q is in use by %s in session %s, last used %s ago: pass \"session\": %q to take that session over, or \"fork\": true for a browser of your own with a copy of its logins",
		e.Profile, who, e.Session.ID, time.Since(time.UnixMilli(e.Session.LastUsedAt)).Round(time.Second), e.Session.ID)
}

func (h *Host) Open(ctx context.Context, r OpenRequest) (Opened, error) {
	if r.Profile == "" && r.Session == "" && r.KeyID != "" {
		if k, err := h.cfg.Store.Key(r.KeyID); err == nil {
			r.Profile = k.DefaultProfile
		}
	}
	if r.Fork && (r.Profile == "" || r.Session != "") {
		return Opened{}, ErrForkArgs
	}
	o, err := h.resolve(r)
	if errors.Is(err, store.ErrExists) {
		o, err = h.resolve(r)
	}
	if err != nil {
		return Opened{}, err
	}
	if o.New && o.ForkOf != "" {
		seed, err := h.forkOf(ctx, o.ForkOf)
		if err != nil {
			_ = h.CloseBy(InWorkspace(r.WorkspaceID), o.ID, false, "the profile's logins could not be copied", r.by())
			return Opened{}, err
		}
		h.seeds.Store(o.ID, seed)
	}
	if openResolved != nil {
		openResolved(o.ID)
	}
	call := func() error {
		return h.Call(ctx, InWorkspace(r.WorkspaceID), o.ID, "", r.by(), func(_ context.Context, _ *page.Page, seen Seen) error {
			o.Woke, o.Slept, o.Unkept, o.Recycled, o.Other, o.Ago = seen.Woke, seen.Slept, seen.Unkept, seen.Recycled, seen.Other, seen.Ago
			return nil
		})
	}
	err = call()
	if errors.Is(err, ErrClosed) && !o.New {
		if o, err = h.resolve(r); err == nil {
			err = call()
		}
	}
	if err != nil {
		h.seeds.Delete(o.ID)
		if o.New && !errors.Is(err, errNoTurn) {
			// A record that never had a browser is of no use to anyone.
			_ = h.CloseBy(InWorkspace(r.WorkspaceID), o.ID, false, "its browser did not start", r.by())
		}
		return Opened{}, err
	}
	if err := h.cfg.Store.SetCurrent(r.WorkspaceID, r.by(), o.ID, h.now()); err != nil {
		h.cfg.Log.Error("save client", "session", o.ID, "err", err)
	}
	if o.Session, err = h.cfg.Store.Session(o.ID); err != nil {
		return Opened{}, err
	}
	return o, nil
}

func (h *Host) resolve(r OpenRequest) (Opened, error) {
	st := h.cfg.Store
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if h.workspaceGone(r.WorkspaceID) {
		return Opened{}, fmt.Errorf("workspace %s: %w", r.WorkspaceID, store.ErrNotFound)
	}

	take := func(x store.Session) (Opened, error) {
		if x.Holder().SameClient(r.by()) {
			return Opened{Session: x}, nil
		}
		if err := st.SetHolder(x.ID, r.by()); err != nil {
			return Opened{}, err
		}
		from := x.Holder()
		x.KeyID, x.Client, x.Agent, x.ProjectID = r.KeyID, r.Client, r.Agent, r.ProjectID
		by, was := actor(r.KeyID, r.Client), actor(from.KeyID, from.Client)
		if by == was {
			by, was = by+h.inProject(r.ProjectID), was+h.inProject(from.ProjectID)
		}
		h.eventBy(x, r.by(), "taken over by "+by+" from "+was)
		return Opened{Session: x, From: from}, nil
	}

	if r.Session != "" {
		x, err := st.Session(r.Session)
		if err != nil || x.WorkspaceID != r.WorkspaceID {
			return Opened{}, fmt.Errorf("no session %s in this workspace", r.Session)
		}
		if x.State == store.StateClosed {
			return Opened{}, fmt.Errorf("session %s: %w", x.ID, ErrClosed)
		}
		return take(x)
	}
	if r.Name != "" {
		if x, err := st.SessionByName(r.WorkspaceID, r.Name); err == nil {
			return take(x)
		} else if !errors.Is(err, store.ErrNotFound) {
			return Opened{}, err
		}
	}
	x := store.Session{WorkspaceID: r.WorkspaceID, Name: r.Name, KeyID: r.KeyID, Client: r.Client, Agent: r.Agent, ProjectID: r.ProjectID,
		Kind: store.KindTab, State: store.StateStarting}
	if r.Fork {
		p, err := st.ProfileByName(r.WorkspaceID, r.Profile)
		if errors.Is(err, store.ErrNotFound) {
			return Opened{}, fmt.Errorf("profile %q: %w", r.Profile, ErrNoProfileToFork)
		} else if err != nil {
			return Opened{}, err
		}
		if h.purging[p.ID] {
			return Opened{}, ErrPurging
		}
		if !r.New {
			if cur, err := h.Current(r.WorkspaceID, r.by()); err == nil && cur.ForkOf == p.ID {
				return Opened{Session: cur}, nil
			}
		}
		if err := h.admitSession(r.WorkspaceID); err != nil {
			return Opened{}, err
		}
		x.ForkOf = p.ID
		x, err := st.CreateSession(x)
		if err != nil {
			return Opened{}, err
		}
		h.eventBy(x, r.by(), "opened by "+actor(r.KeyID, r.Client)+" as a fork of profile "+p.Name)
		return Opened{Session: x, New: true}, nil
	}
	if r.Profile != "" {
		p, err := st.ProfileByName(r.WorkspaceID, r.Profile)
		if err == nil {
			if h.busy[p.ID] {
				return Opened{}, ErrProfileBusy
			}
			if held, err := st.SessionOnProfile(p.ID); err == nil {
				if held.Holder().SameClient(r.by()) {
					return Opened{Session: held}, nil
				}
				return Opened{}, &InUseError{Profile: r.Profile, Session: held}
			} else if !errors.Is(err, store.ErrNotFound) {
				return Opened{}, err
			}
		} else if !errors.Is(err, store.ErrNotFound) {
			return Opened{}, err
		} else if qerr := h.QuotaReached(r.WorkspaceID); qerr != nil {
			return Opened{}, qerr
		}
		if err := h.admitSession(r.WorkspaceID); err != nil {
			return Opened{}, err
		}
		if p, err = st.EnsureProfile(r.WorkspaceID, r.Profile); err != nil {
			return Opened{}, err
		}
		x.ProfileID, x.Kind = p.ID, store.KindBrowser
	} else if r.Name == "" && !r.New {
		if cur, err := h.Current(r.WorkspaceID, r.by()); err == nil {
			return Opened{Session: cur}, nil
		} else if !errors.Is(err, store.ErrNotFound) {
			return Opened{}, err
		}
	}
	if r.Profile == "" {
		if err := h.admitSession(r.WorkspaceID); err != nil {
			return Opened{}, err
		}
	}
	x, err := st.CreateSession(x)
	if err != nil {
		return Opened{}, err
	}
	h.eventBy(x, r.by(), "opened by "+actor(r.KeyID, r.Client))
	if r.Profile == "" && r.Name == "" {
		// The new browser is the client's current one before its browser starts, under the lock: a second
		// first call of the same client looks for it here and finds this one.
		if err := st.SetCurrent(r.WorkspaceID, r.by(), x.ID, h.now()); err != nil {
			h.cfg.Log.Error("save client", "session", x.ID, "err", err)
		}
	}
	return Opened{Session: x, New: true}, nil
}

func actor(keyID, client string) string {
	switch {
	case keyID == "":
		return "the owner"
	case client == "":
		return keyID
	}
	return keyID + " " + client
}

func (h *Host) inProject(projectID string) string {
	if projectID == "" {
		return " in no project"
	}
	if p, err := h.cfg.Store.Project(projectID); err == nil {
		return " in " + p.Name
	}
	return " in " + projectID
}

func (h *Host) Current(workspaceID string, by store.Actor) (store.Session, error) {
	st := h.cfg.Store
	c, err := st.Client(workspaceID, by)
	if err != nil {
		return store.Session{}, err
	}
	if c.SessionID == "" || c.LastCallAt < h.staleBefore(workspaceID) {
		return store.Session{}, store.ErrNotFound
	}
	x, err := st.Session(c.SessionID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (x.State == store.StateClosed || x.WorkspaceID != workspaceID || !x.Holder().SameClient(by))) {
		return store.Session{}, store.ErrNotFound
	}
	return x, err
}

// Zero when that is "never": a current session then lasts until it is closed or released.
func (h *Host) staleBefore(workspaceID string) int64 {
	d := settings.Default().Limits.CurrentFor
	if ws, err := h.cfg.Store.Workspace(workspaceID); err == nil {
		if w, err := settings.Effective(ws.Settings); err == nil {
			d = w.Limits.CurrentFor
		}
	}
	if d.Never() {
		return 0
	}
	return h.now() - time.Duration(d).Milliseconds()
}

// A close releases first, so that no call of the client wakes what the close puts to sleep.
func (h *Host) Release(workspaceID string, by store.Actor, sessionID string) {
	if err := h.cfg.Store.ClearCurrent(workspaceID, by, sessionID); err != nil {
		h.cfg.Log.Error("save client", "session", sessionID, "err", err)
	}
}

type UseRequest struct {
	WorkspaceID string
	By          store.Actor
	Session     string
	Create      bool
}

var ErrNoBrowser = errors.New("no browser is open: call browser_open or browser_navigate first")

// It never wakes a session that is neither: to come back to a profile, name it.
func (h *Host) Use(ctx context.Context, r UseRequest) (Opened, error) {
	st := h.cfg.Store
	if r.Session != "" {
		x, err := st.Session(r.Session)
		if err != nil || x.WorkspaceID != r.WorkspaceID {
			return Opened{}, fmt.Errorf("no session %s in this workspace", r.Session)
		}
		if x.State == store.StateClosed {
			return Opened{}, fmt.Errorf("session %s is closed: call browser_open for a new one", r.Session)
		}
		return Opened{Session: x}, nil
	}
	x, err := h.Current(r.WorkspaceID, r.By)
	if err == nil {
		return Opened{Session: x}, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return Opened{}, err
	}
	if !r.Create {
		return Opened{}, ErrNoBrowser
	}
	// Not New: resolve looks for the current session again under its lock, so that two first calls at once
	// of one client open one browser.
	return h.Open(ctx, OpenRequest{WorkspaceID: r.WorkspaceID, KeyID: r.By.KeyID, Client: r.By.Client, Agent: r.By.Agent, ProjectID: r.By.ProjectID})
}

type Seen struct {
	Woke     bool
	Slept    time.Duration
	Unkept   int
	Recycled string
	Other    store.Actor
	Ago      time.Duration
	// WaitedForControl is how long the call waited because the owner had control of the session; zero when
	// it did not.
	WaitedForControl time.Duration
}

func (h *Host) Do(ctx context.Context, scope Scope, sessionID, action string, fn func(ctx context.Context, p *page.Page, woke bool) error) error {
	return h.Call(ctx, scope, sessionID, action, store.Actor{}, func(ctx context.Context, p *page.Page, seen Seen) error {
		return fn(ctx, p, seen.Woke)
	})
}

func (h *Host) Call(ctx context.Context, scope Scope, sessionID, action string, by store.Actor, fn func(ctx context.Context, p *page.Page, seen Seen) error) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	return h.call(ctx, sessionID, action, by, false, func(ctx context.Context, _ *runtime, p *page.Page, seen Seen) error {
		return fn(ctx, p, seen)
	})
}

// A door does not wait for control: it opens while the owner has it, and refuses what would act on the
// page until the owner gives it back (door.go).
func (h *Host) call(ctx context.Context, sessionID, action string, by store.Actor, door bool, fn func(ctx context.Context, rt *runtime, p *page.Page, seen Seen) error) error {
	owner := !by.Zero() && by.KeyID == "" && !door
	if h.doorOpen(sessionID) {
		if owner {
			return h.besideDoor(ctx, sessionID, action, by, fn)
		}
		return fmt.Errorf("session %s: %w", sessionID, ErrDoorOpen)
	}
	var waited time.Duration
	if !door {
		// An agent waits here, before the turn, so that the owner's input gets it.
		var err error
		if waited, err = h.awaitControl(ctx, sessionID, by); err != nil {
			return err
		}
	}
	unlock, err := h.lock(ctx, sessionID)
	if errors.Is(err, ErrDoorOpen) {
		if owner {
			return h.besideDoor(ctx, sessionID, action, by, fn)
		}
		return fmt.Errorf("session %s: %w", sessionID, ErrDoorOpen)
	}
	if err != nil {
		return fmt.Errorf("session %s is %w: %w", sessionID, errNoTurn, err)
	}
	defer unlock()
	if door {
		h.markDoor(sessionID, true)
		defer h.markDoor(sessionID, false)
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	if !h.running(sessionID, stop) {
		return ErrInterrupted
	}
	defer h.running(sessionID, nil)

	x, err := h.cfg.Store.Session(sessionID)
	if err != nil {
		return err
	}
	if x.State == store.StateClosed {
		return fmt.Errorf("session %s: %w", x.ID, ErrClosed)
	}
	interrupted := func(err error) error {
		if err != nil && ended(ctx) {
			return context.Cause(ctx)
		}
		return err
	}
	recycled := h.recycle(&x)
	if recycled != "" && ended(ctx) {
		h.afterRecycle(x.ID, context.Cause(ctx))
		return context.Cause(ctx)
	}
	rt, seen, err := h.ensure(ctx, &x, by)
	seen.WaitedForControl = waited
	if recycled != "" {
		h.afterRecycle(x.ID, err)
	}
	if err != nil {
		return interrupted(err)
	}
	if recycled != "" {
		seen.Slept = 0
		seen.Recycled = recycled
	}
	cur := rt.tabs.Selected()
	h.moved(ctx, &x, cur)
	h.permitted(ctx, &x, rt)
	h.lit(ctx, &x, rt)
	if !by.Zero() && !x.By.Zero() && x.By != by {
		seen.Other, seen.Ago = x.By, time.Duration(h.now()-x.ByAt)*time.Millisecond
	}
	before := cur.Viewport()
	err = interrupted(fn(ctx, rt, cur, seen))
	if v := cur.Viewport(); v != before && !ended(ctx) {
		h.keepView(&x, v)
	}

	ictx, cancel := context.WithTimeout(context.WithoutCancel(ctx), infoWait)
	defer cancel()
	st := h.cfg.Store
	sel := rt.tabs.Selected()
	if url, title, ierr := sel.Info(ictx); ierr == nil {
		// The record holds no value a fill of a secret typed, whatever the page did with it.
		url, title = address.Bare(sel.Scrub(url)), sel.Scrub(title)
		if cur, cerr := st.Session(x.ID); cerr != nil || cur.URL != url || cur.Title != title {
			if serr := st.SetPage(x.ID, url, title); serr != nil {
				h.cfg.Log.Error("save session", "session", x.ID, "err", serr)
			}
		}
	}
	now := h.now()
	h.mu.Lock()
	rt.lastUse = now
	h.mayFreeLocked(rt)
	h.mu.Unlock()
	st.CallDone(x, by, now, h.staleBefore(x.WorkspaceID), action)
	h.cfg.OnChange()
	return err
}

func (h *Host) ensure(ctx context.Context, x *store.Session, by store.Actor) (*runtime, Seen, error) {
	h.mu.Lock()
	rt := h.live[x.ID]
	h.mu.Unlock()
	if rt != nil {
		select {
		case <-rt.browser.Exited():
		case <-rt.gone:
		default:
			return rt, Seen{}, nil
		}
		h.lost(x.ID, rt)
		fresh, err := h.cfg.Store.Session(x.ID)
		if err != nil {
			return nil, Seen{}, err
		}
		if *x = fresh; x.State == store.StateClosed {
			return nil, Seen{}, fmt.Errorf("session %s: its browser ended on its own: %w", x.ID, ErrClosed)
		}
	}

	if h.workspaceGone(x.WorkspaceID) {
		h.over(x)
		h.cfg.OnChange()
		return nil, Seen{}, fmt.Errorf("session %s: %w", x.ID, ErrClosed)
	}
	if x.ProfileID != "" && h.profileGone(x.ProfileID) {
		x.State, x.Reason = store.StateClosed, "its profile was deleted"
		h.setState(x)
		h.event(*x, x.State+": "+x.Reason)
		h.cfg.OnChange()
		return nil, Seen{}, fmt.Errorf("session %s: %w", x.ID, ErrClosed)
	}
	if h.closeResting(x.ID) {
		return nil, Seen{}, fmt.Errorf("session %s: nobody used it for its idle time: %w", x.ID, ErrClosed)
	}

	if err := h.admit(ctx, x, by); err != nil {
		return nil, Seen{}, err
	}
	defer h.starts.Done()

	saved, hasSaved := h.savedTab(x)
	rt, restored, err := h.start(ctx, x, saved)

	h.mu.Lock()
	h.starting--
	stopped := h.stopped
	cut := ended(ctx)
	if err == nil && !stopped && !cut {
		h.live[x.ID] = rt
	} else {
		h.unplace(x.ID)
	}
	h.mu.Unlock()
	if err == nil && (stopped || cut) {
		rt.lightProfile = ""
		h.end(rt, false)
		err = errStopping
		if cut {
			err = context.Cause(ctx)
		}
	}
	if err != nil && (errors.Is(err, errStopping) || ended(ctx)) {
		return nil, Seen{}, err
	}
	if err != nil {
		x.State = store.StateFailed
		if x.ProfileID != "" {
			x.State = store.StateHibernated
		}
		x.Reason = "could not start a browser: " + err.Error()
		h.setState(x)
		h.eventBy(*x, by, x.Reason)
		h.cfg.OnChange()
		return nil, Seen{}, fmt.Errorf("could not start a browser: %w", err)
	}
	h.follow(rt)
	go h.watch(x.ID, rt)
	now := h.now()
	var seen Seen
	if seen.Woke = x.State == store.StateHibernated || x.State == store.StateFailed; seen.Woke && hasSaved {
		seen.Slept, seen.Unkept = max(time.Duration(now-saved.at)*time.Millisecond, 0), saved.tab.Unkept
	}
	if hasSaved && restored {
		if err := h.cfg.Store.ForgetTab(x.ID); err != nil {
			h.cfg.Log.Error("save session", "session", x.ID, "err", err)
		}
	}
	recycled := recycledWake(x)
	x.State, x.Reason = store.StateLive, ""
	h.setState(x)
	switch {
	case seen.Woke && recycled:
		h.eventBy(*x, by, "woke in a new browser")
	case seen.Woke:
		h.eventBy(*x, by, "woke after "+seen.Slept.Round(time.Second).String()+" asleep")
	}
	h.mu.Lock()
	rt.workspaceID, rt.lastUse = x.WorkspaceID, now
	h.mu.Unlock()
	h.armIdle(x.ID, rt, h.idleFor(x.WorkspaceID))
	h.armLightSave(x.ID, rt, 0)
	return rt, seen, nil
}

func ended(ctx context.Context) bool {
	cause := context.Cause(ctx)
	return errors.Is(cause, ErrInterrupted) || errors.Is(cause, errStopping)
}

// start gives the session a runtime. restored tells that the session is done with its saved tab: the
// page loaded, or it may never be opened again.
func (h *Host) start(ctx context.Context, x *store.Session, saved savedTab) (rt *runtime, restored bool, err error) {
	if h.rule() == nil {
		return nil, false, errNoRule
	}
	v := h.startView(x)
	h.forgetCopy(x.ProfileID)
	h.followMode(x)
	if x.Kind == store.KindBrowser {
		return h.startBrowser(ctx, x, v, saved.tab)
	}
	rt, err = h.startTab(ctx, x, v)
	restored = true
	if err == nil && (x.URL != "" || saved.tab.URL != "") && (x.State == store.StateHibernated || x.State == store.StateFailed) {
		restored = h.reopen(ctx, x, rt, saved.tab)
	}
	return rt, restored, err
}

type savedTab struct {
	tab page.Tab
	at  int64
}

func (h *Host) savedTab(x *store.Session) (savedTab, bool) {
	t, err := h.cfg.Store.SavedTab(x.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			h.cfg.Log.Error("read saved tab", "session", x.ID, "err", err)
		}
		return savedTab{}, false
	}
	var s savedTab
	if err := json.Unmarshal([]byte(t.Tab), &s.tab); err != nil {
		h.cfg.Log.Error("read saved tab", "session", x.ID, "err", err)
		return savedTab{}, false
	}
	s.at = t.SavedAt
	return s, true
}

func (h *Host) saveTab(id string, t page.Tab) {
	if err := h.cfg.Store.SetPage(id, t.URL, t.Title); err != nil {
		h.cfg.Log.Error("save session", "session", id, "err", err)
	}
	data, err := json.Marshal(t)
	if err == nil {
		err = h.cfg.Store.SaveTab(id, store.SavedTab{Tab: string(data), SavedAt: h.now()})
	}
	if err != nil {
		h.cfg.Log.Error("save tab", "session", id, "err", err)
	}
}

func ViewOf(d devices.Device) page.Viewport {
	v := page.Viewport{Width: d.Width, Height: d.Height, Scale: d.Scale, Touch: d.Touch, Mobile: d.Mobile, UserAgent: d.UserAgent}
	if v.Scale == 0 {
		v.Scale = 1
	}
	return v
}

func (h *Host) startView(x *store.Session) page.Viewport {
	if x.Viewport != "" {
		var v page.Viewport
		if json.Unmarshal([]byte(x.Viewport), &v) == nil && v.Check() == nil {
			return v
		}
	}
	ws, err := h.cfg.Store.Workspace(x.WorkspaceID)
	if err != nil {
		return page.DefaultViewport
	}
	set, _ := settings.Effective(ws.Settings)
	if x.ProfileID != "" {
		if p, err := h.cfg.Store.Profile(x.ProfileID); err == nil {
			if d, ok := settings.EffectiveProfile(p.Settings, set).StartDevice(set); ok {
				return ViewOf(d)
			}
		}
	}
	return ViewOf(set.StartDevice())
}

// sized gives a page that was just made the size it starts at, before it loads anything: a phone's
// page must be asked for as a phone.
func (h *Host) sized(ctx context.Context, x *store.Session, p *page.Page, v page.Viewport) {
	if v == p.Viewport() {
		return
	}
	if err := p.SetViewport(ctx, v); err != nil {
		h.cfg.Log.Error("give the page its size", "session", x.ID, "err", err)
	}
}

// keepView writes the size a call gave a session's page to its record, so that it wakes at that size,
// also after the daemon restarted.
func (h *Host) keepView(x *store.Session, v page.Viewport) {
	data, _ := json.Marshal(v)
	enc := string(data)
	if enc == x.Viewport {
		return
	}
	if err := h.cfg.Store.SetViewport(x.ID, enc); err != nil {
		h.cfg.Log.Error("save session", "session", x.ID, "err", err)
		return
	}
	x.Viewport = enc
}

func (h *Host) motionOf(x *store.Session) string {
	set := settings.Default()
	if ws, err := h.cfg.Store.Workspace(x.WorkspaceID); err == nil {
		set, _ = settings.Effective(ws.Settings)
	}
	var prof settings.Profile
	if x.ProfileID != "" {
		if p, err := h.cfg.Store.Profile(x.ProfileID); err == nil {
			prof = settings.EffectiveProfile(p.Settings, set)
		}
	}
	return settings.MotionOf(x.Motion, prof, set)
}

func (h *Host) moved(ctx context.Context, x *store.Session, p *page.Page) {
	m := h.motionOf(x)
	if m == p.Motion() {
		return
	}
	if err := p.SetMotion(ctx, m); err != nil && !ended(ctx) {
		h.cfg.Log.Error("give the page its motion", "session", x.ID, "err", err)
	}
}

func (h *Host) SetMotion(scope Scope, sessionID, motion string) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	if motion != "" {
		if err := page.CheckMotion(motion); err != nil {
			return err
		}
	}
	return h.cfg.Store.SetMotion(sessionID, motion)
}

func (h *Host) uploadsOf(x *store.Session, rt *runtime) {
	rt.uploads = filepath.Join(h.cfg.DataDir, "uploads", x.ID, store.NewID("", 8))
	rt.tabs.SetUploads(rt.uploads)
}

// dropUploads removes a runtime's uploaded files once its browser has ended, with the retry a folder a
// browser just held needs.
func (h *Host) dropUploads(rt *runtime) {
	h.dropDownloads(rt)
	if rt.uploads == "" {
		return
	}
	go func() {
		deadline := time.Now().Add(h.cfg.RemoveWait)
		for os.RemoveAll(rt.uploads) != nil && time.Now().Before(deadline) {
			time.Sleep(removeEvery)
		}
		_ = os.Remove(filepath.Dir(rt.uploads))
	}()
}

// DataDir is the daemon's data folder: its database, its token and the profiles' folders.
func (h *Host) DataDir() string { return h.cfg.DataDir }

// startBrowser runs a browser of the session's own on its profile folder and brings back the page the
// session was on. restored tells that that page loaded.
func (h *Host) startBrowser(ctx context.Context, x *store.Session, v page.Viewport, saved page.Tab) (*runtime, bool, error) {
	pin := h.pinOf(x.ProfileID)
	b, err := h.launchProfile(ctx, filepath.Join(h.cfg.DataDir, "profiles", x.ProfileID), pin)
	if err != nil {
		return nil, false, err
	}
	rt := &runtime{browser: b, own: true, done: make(chan struct{}), workspaceID: x.WorkspaceID, sessionID: x.ID, age: h.newAging(b)}
	rt.age.profile, rt.age.pinned = x.ProfileID, pin
	giveUp := func(err error) (*runtime, bool, error) {
		ectx, cancel := context.WithTimeout(context.Background(), endWait)
		defer cancel()
		_ = b.Close(ectx)
		return nil, false, err
	}
	if err := h.guard(ctx, b, func(context.Context, string) owner {
		if p := rt.told.Load(); p != nil {
			return owner{[]string{rt.workspaceID}, rt.sessionID, p.Stopped}
		}
		return owner{workspaces: []string{rt.workspaceID}, sessionID: rt.sessionID}
	}); err != nil {
		return giveUp(err)
	}
	var res struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := b.CDP().Browser().Call(ctx, "Target.getTargets", nil, &res); err != nil {
		return giveUp(err)
	}
	target := ""
	for _, t := range res.TargetInfos {
		if t.Type == "page" {
			target = t.TargetID
			break
		}
	}
	if target == "" {
		return giveUp(errors.New("the browser started without a tab"))
	}
	first, err := page.Attach(ctx, b.CDP(), target)
	if err != nil {
		return giveUp(err)
	}
	if rt.tabs, err = page.NewTabs(ctx, b.CDP(), first, ""); err != nil {
		first.Detach()
		return giveUp(err)
	}
	rt.told.Store(rt.tabs)
	h.sized(ctx, x, first, v)
	h.moved(ctx, x, first)
	h.uploadsOf(x, rt)
	h.downloadsOf(ctx, x, rt)
	h.permitted(ctx, x, rt)
	h.lit(ctx, x, rt)
	return rt, h.reopen(ctx, x, rt, saved), nil
}

func (h *Host) startTab(ctx context.Context, x *store.Session, v page.Viewport) (_ *runtime, err error) {
	b, age, err := h.sharedBrowser(x.WorkspaceID)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			h.leave(age)
		}
	}()
	root := b.CDP().Browser()
	var c struct {
		ID string `json:"browserContextId"`
	}
	if err := root.Call(ctx, "Target.createBrowserContext", map[string]any{"disposeOnDetach": false}, &c); err != nil {
		return nil, err
	}
	h.ctxs.add(c.ID, b, x.WorkspaceID, x.ID)
	rt := &runtime{browser: b, contextID: c.ID, done: make(chan struct{}), workspaceID: x.WorkspaceID, sessionID: x.ID, age: age}
	// A recycled session's cookies go into its new context before any page of it loads.
	h.putCookies(ctx, x, b, c.ID)
	giveUp := func(err error) (*runtime, error) {
		ectx, cancel := context.WithTimeout(context.Background(), endWait)
		defer cancel()
		_ = root.Call(ectx, "Target.disposeBrowserContext", map[string]any{"browserContextId": c.ID}, nil)
		h.ctxs.drop(b, c.ID)
		return nil, err
	}
	seed, light, err := h.seedOf(x)
	if err != nil {
		return giveUp(err)
	}
	if light {
		rt.lightProfile = x.ProfileID
	}
	if skipped, err := putSeed(ctx, b, c.ID, seed); err != nil {
		return giveUp(err)
	} else if skipped > 0 {
		h.cfg.Log.Warn("cookies the browser refused were left out", "session", x.ID, "cookies", skipped)
	}
	if rt.unrestored, err = page.RestoreSites(ctx, b.CDP(), c.ID, seed.siteData()); err != nil {
		return giveUp(err)
	}
	if n := len(rt.unrestored); n > 0 {
		h.event(*x, restoreMissed+strconv.Itoa(n)+" sites: they are kept as saved, and not saved again until the next wake")
	}
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := root.Call(ctx, "Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": c.ID}, &t); err != nil {
		return giveUp(err)
	}
	first, err := page.Attach(ctx, b.CDP(), t.TargetID)
	if err != nil {
		return giveUp(err)
	}
	first.SetContext(c.ID)
	if rt.tabs, err = page.NewTabs(ctx, b.CDP(), first, c.ID); err != nil {
		first.Detach()
		return giveUp(err)
	}
	h.sized(ctx, x, first, v)
	h.moved(ctx, x, first)
	h.uploadsOf(x, rt)
	h.downloadsOf(ctx, x, rt)
	h.permitted(ctx, x, rt)
	h.lit(ctx, x, rt)
	h.attribute(rt, first)
	return rt, nil
}

// A call that runs on a tab that crashed is ended, not waited for: it might wait on the tab for ever.
func (h *Host) watch(id string, rt *runtime) {
	select {
	case <-rt.browser.Exited():
		// A runtime that was ended on purpose ends its browser too, and both cases are ready then: its watcher
		// must not take the session's turn, which an idle or resting close may want at that moment.
		select {
		case <-rt.done:
			return
		default:
		}
		defer h.lockThrough(id)()
	case <-rt.gone:
		select {
		case <-rt.done:
			return
		default:
		}
		if goneSeen != nil {
			goneSeen()
		}
		defer h.lockToEndOf(id, rt)()
	case <-rt.done:
		return
	}
	h.lost(id, rt)
}

// lost puts a session to rest whose runtime ended without being asked, unless someone else has seen to
// it already.
func (h *Host) lost(id string, rt *runtime) {
	if h.take(id, rt) == nil {
		return
	}
	why, tail := h.endLost(rt)
	if x, err := h.cfg.Store.Session(id); err == nil && x.State != store.StateClosed {
		h.forgetCopy(x.ProfileID)
		h.crashed(&x, why, tail)
		h.cfg.OnChange()
	}
}

func (h *Host) take(id string, only *runtime) *runtime {
	h.mu.Lock()
	defer h.mu.Unlock()
	rt := h.live[id]
	if rt == nil || (only != nil && rt != only) {
		return nil
	}
	h.forget(id, rt)
	return rt
}

func (h *Host) takeIdle(id string) *runtime {
	h.mu.Lock()
	defer h.mu.Unlock()
	rt := h.live[id]
	if rt == nil || rt.viewers > 0 {
		return nil
	}
	h.forget(id, rt)
	return rt
}

func (h *Host) forget(id string, rt *runtime) {
	delete(h.live, id)
	h.lights.Delete(id)
	h.unplace(id)
	if rt.idle != nil {
		rt.idle.Stop()
		rt.idle = nil
	}
	rt.stopLightSave()
}

func (h *Host) end(rt *runtime, save bool) (tab page.Tab, ok bool) {
	rt.tabs.ReleaseDialogs()
	ictx, icancel := context.WithTimeout(context.Background(), infoWait)
	var err error
	if save {
		tab, err = rt.tabs.Save(ictx)
	} else {
		tab.URL, tab.Title, err = rt.tabs.Selected().Info(ictx)
	}
	icancel()
	if save {
		h.shoot(rt.sessionID, rt.tabs.Selected(), false)
	}
	h.saveLightTold(rt)
	close(rt.done)
	rt.stopFollowing()
	rt.tabs.Detach()
	defer h.dropUploads(rt)
	ctx, cancel := context.WithTimeout(context.Background(), endWait)
	defer cancel()
	if rt.own {
		if cerr := rt.browser.Close(ctx); cerr != nil {
			h.cfg.Log.Warn("close browser", "err", cerr)
		}
	} else {
		_ = rt.browser.CDP().Browser().Call(ctx, "Target.disposeBrowserContext", map[string]any{"browserContextId": rt.contextID}, nil)
		h.ctxs.drop(rt.browser, rt.contextID)
		h.leave(rt.age)
	}
	return tab, err == nil
}

// A call that runs on the session is ended, not waited for.
func (h *Host) Close(scope Scope, sessionID string, keep bool, reason string) error {
	return h.CloseBy(scope, sessionID, keep, reason, store.Actor{})
}

func (h *Host) CloseBy(scope Scope, sessionID string, keep bool, reason string, by store.Actor) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	defer h.lockToEnd(sessionID)()
	return h.closeTurn(sessionID, keep, reason, by, false)
}

// An idle close takes the runtime only when nobody watches it at that moment, and otherwise changes
// nothing and returns errNotIdle.
func (h *Host) closeTurn(sessionID string, keep bool, reason string, by store.Actor, idle bool) error {
	return h.closeAs(sessionID, keep, reason, by, idle, false)
}

func (h *Host) joinClose() (done func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped {
		return nil, false
	}
	h.closes.Add(1)
	return h.closes.Done, true
}

func (h *Host) hasSavedTab(id string) bool {
	_, err := h.cfg.Store.SavedTab(id)
	return err == nil
}

var errNotIdle = errors.New("the session is watched")

func (h *Host) closeAs(sessionID string, keep bool, reason string, by store.Actor, idle, quiet bool) error {
	if done, ok := h.joinClose(); ok {
		defer done()
	}
	st := h.cfg.Store
	x, err := st.Session(sessionID)
	if err != nil {
		return err
	}
	if x.State == store.StateClosed {
		return nil
	}
	sleep := keep && x.ProfileID != ""
	defer h.forgetCopy(x.ProfileID)
	var rt *runtime
	if idle {
		if rt = h.takeIdle(x.ID); rt == nil {
			return errNotIdle
		}
	} else {
		rt = h.take(x.ID, nil)
	}
	if rt != nil {
		// The runtime is gone whatever these writes do: the state below must say so.
		tab, ok := h.end(rt, sleep)
		switch {
		case !ok:
		case sleep && tab.Origin == "" && h.hasSavedTab(x.ID):
			// A page without an origin (about:blank, an error page: a wake whose page did not load) never replaces
			// the tab the session still has to come back to.
		case sleep:
			h.saveTab(x.ID, tab)
		default:
			if err := st.SetPage(x.ID, tab.URL, tab.Title); err != nil {
				h.cfg.Log.Error("save session", "session", x.ID, "err", err)
			}
		}
	}
	if sleep {
		x.State = store.StateHibernated
	} else {
		x.State = store.StateClosed
		_ = os.RemoveAll(filepath.Join(h.cfg.DataDir, "sessions", x.ID))
	}
	x.Reason = reason
	if err := st.SetStateAt(x.ID, x.State, x.Reason, h.now()); err != nil {
		return err
	}
	h.dropHandoff(x.ID)
	h.dropApproval(x.ID)
	if x.State == store.StateClosed {
		h.forgetControl(x.ID)
	}
	if sleep && !by.Zero() && !x.Keep {
		if err := st.SetKeep(x.ID, true); err != nil {
			h.cfg.Log.Error("save session", "session", x.ID, "err", err)
		}
	}
	if !quiet {
		h.eventBy(x, by, x.State+": "+reason)
	}
	h.waitWrites(x.ID)
	h.cfg.OnChange()
	return nil
}

// The profile goes first, under the open lock: no session opens on it meanwhile, and its name is free.
func (h *Host) TrashProfile(id, reason string) error {
	defer h.changing(id)()
	h.openMu.Lock()
	err := h.cfg.Store.TrashProfile(id, h.now())
	h.openMu.Unlock()
	if err != nil {
		return err
	}
	h.closeForks(id, reason)
	x, err := h.cfg.Store.SessionOnProfile(id)
	if errors.Is(err, store.ErrNotFound) {
		h.cfg.OnChange()
		return nil
	}
	if err != nil {
		return err
	}
	return h.Close(Everywhere(), x.ID, false, reason)
}

func (h *Host) RestoreProfile(id string) (store.Profile, error) {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	if h.purging[id] {
		return store.Profile{}, ErrPurging
	}
	p, err := h.cfg.Store.RestoreProfile(id)
	if err == nil {
		h.cfg.OnChange()
	}
	return p, err
}

// A browser that just ended holds the folder for seconds, so it is deleted with a retry; when it stays
// held the profile stays in the trash and the error says so.
func (h *Host) PurgeProfile(ctx context.Context, id string) error {
	h.openMu.Lock()
	p, err := h.cfg.Store.Profile(id)
	switch {
	case err != nil:
	case p.TrashedAt == 0:
		err = ErrNotTrashed
	case h.purging[id]:
		err = ErrPurging
	default:
		if x, serr := h.cfg.Store.SessionOnProfile(id); serr == nil {
			err = fmt.Errorf("profile %s is held by session %s: close it first: %w", id, x.ID, store.ErrOpenSession)
		} else if !errors.Is(serr, store.ErrNotFound) {
			err = serr
		} else {
			h.purging[id] = true
		}
	}
	h.openMu.Unlock()
	if err != nil {
		return err
	}
	defer func() {
		h.openMu.Lock()
		delete(h.purging, id)
		h.openMu.Unlock()
	}()
	dir := filepath.Join(h.cfg.DataDir, "profiles", id)
	deadline := time.Now().Add(h.cfg.RemoveWait)
	for {
		err = h.cfg.RemoveAll(dir)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the folder of profile %s is still held: %w", id, err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the folder of profile %s is still held: %w", id, err)
		case <-time.After(removeEvery):
		}
	}
	if err := h.cfg.Store.PurgeProfile(id); err != nil {
		return err
	}
	h.cfg.OnChange()
	return nil
}

func (h *Host) removeHeld(dir string) {
	deadline := time.Now().Add(h.cfg.RemoveWait)
	for h.cfg.RemoveAll(dir) != nil && time.Now().Before(deadline) {
		time.Sleep(removeEvery)
	}
}

// removeEvery is the pause between two tries to delete a held folder.
const removeEvery = 250 * time.Millisecond

func (h *Host) DeleteWorkspace(workspaceID, reason string) error {
	h.openMu.Lock()
	err := h.cfg.Store.DeleteWorkspace(workspaceID)
	h.openMu.Unlock()
	if err != nil {
		return err
	}
	h.forgetTurns(workspaceID)
	// Its exported states hold login cookies: they go with it.
	if err := os.RemoveAll(h.StatesDir(workspaceID)); err != nil {
		h.cfg.Log.Warn("delete the exported states of a workspace", "workspace", workspaceID, "err", err)
	}
	open, err := h.cfg.Store.OpenSessions(workspaceID)
	if err != nil {
		return err
	}
	errs := make([]error, len(open))
	var wg sync.WaitGroup
	for i, x := range open {
		wg.Go(func() { errs[i] = h.Close(Everywhere(), x.ID, false, reason) })
	}
	wg.Wait()
	h.cfg.OnChange()
	return errors.Join(errs...)
}

// It never starts a runtime.
func (h *Host) Watch(scope Scope, sessionID string, width int, fn func(jpeg []byte)) (stop func(), gone <-chan struct{}, err error) {
	return h.WatchAs(scope, sessionID, width, true, fn)
}

func (h *Host) WatchAs(scope Scope, sessionID string, width int, awake bool, fn func(jpeg []byte)) (stop func(), gone <-chan struct{}, err error) {
	return h.WatchTabs(scope, sessionID, width, awake, func(_ string, jpeg []byte) { fn(jpeg) })
}

func (h *Host) WatchTabs(scope Scope, sessionID string, width int, awake bool, fn func(tab string, jpeg []byte)) (stop func(), gone <-chan struct{}, err error) {
	return h.WatchTabFrames(scope, sessionID, width, awake, func(tab string, jpeg []byte, taken func()) {
		fn(tab, jpeg)
		taken()
	})
}

func (h *Host) ListTabs(ctx context.Context, scope Scope, sessionID string) ([]page.TabInfo, error) {
	if err := h.reach(scope, sessionID); err != nil {
		return nil, err
	}
	h.mu.Lock()
	rt := h.live[sessionID]
	h.mu.Unlock()
	if rt == nil {
		return nil, ErrNotLive
	}
	return rt.tabs.List(ctx), nil
}

func (h *Host) WatchTabFrames(scope Scope, sessionID string, width int, awake bool, fn func(tab string, jpeg []byte, taken func())) (stop func(), gone <-chan struct{}, err error) {
	if err := h.reach(scope, sessionID); err != nil {
		return nil, nil, err
	}
	h.mu.Lock()
	rt := h.live[sessionID]
	if rt != nil && awake {
		rt.viewers++
	}
	h.mu.Unlock()
	if rt == nil {
		return nil, nil, ErrNotLive
	}
	unwatch := rt.tabs.WatchTabFrames(width, fn)
	var once sync.Once
	return func() {
		once.Do(func() {
			unwatch()
			if !awake {
				return
			}
			h.mu.Lock()
			rt.viewers--
			rt.lastUse = max(rt.lastUse, h.now())
			h.mayFreeLocked(rt)
			h.mu.Unlock()
		})
	}, rt.done, nil
}

func (h *Host) Shutdown() {
	h.mu.Lock()
	h.stopped = true
	h.stopJanitor()
	h.stopMemory()
	h.pokeLineLocked()
	ids := make([]string, 0, len(h.live))
	for id := range h.live {
		ids = append(ids, id)
	}
	var stops []context.CancelCauseFunc
	for _, t := range h.turns {
		if t.stop != nil {
			stops = append(stops, t.stop)
		}
	}
	h.mu.Unlock()
	for _, stop := range stops {
		stop(errStopping)
	}
	h.stopWarm()
	h.janitor.run.Lock()
	h.janitor.run.Unlock()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { _ = h.Close(Everywhere(), id, true, "the daemon stopped") })
	}
	wg.Wait()
	h.closes.Wait()
	h.starts.Wait()
	h.waitWrites("")
	h.endDraining()
	h.endPool()
}
