package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The file is read when the session starts (its cookies go into the new context before any page of it
// loads, its sites' storage into the first document of each origin before the page's own scripts) and
// written when it sleeps, when it closes and every lightSaveEvery while it is live, always under the
// session's turn, by the one session the profile has. A fork is an ephemeral session that starts with
// a copy of a profile's logins: the file of a light profile (its cookies read fresh from its context
// when it is live), the cookies of a full one (read from its browser when it is live, else from a
// browser started for the moment on its folder, with the profile's session held asleep).

const (
	lightFile      = "light.state"
	lightVersion   = 1
	lightSaveEvery = 5 * time.Minute
	lightSaveRetry = time.Minute
	lightSaveWait  = 10 * time.Second
	maxLightSites  = page.MaxStateOrigins
)

// lightState is a light profile's file, unsealed: the context's cookies as the browser gives them, and
// the storage of the sites the session had open at its saves.
type lightState struct {
	Version int   `json:"version"`
	SavedAt int64 `json:"savedAt"`
	// Cookies is Storage.getCookies' list as the browser gave it: what Storage.setCookies takes back.
	Cookies json.RawMessage `json:"cookies"`
	Sites   []lightSite     `json:"sites"`
}

type lightSite struct {
	page.SiteData
	SavedAt int64 `json:"savedAt"`
}

func (s lightState) siteData() []page.SiteData {
	out := make([]page.SiteData, 0, len(s.Sites))
	for _, x := range s.Sites {
		out = append(out, x.SiteData)
	}
	return out
}

// hasCookies says whether the state holds a cookie.
func (s lightState) hasCookies() bool {
	c := strings.TrimSpace(string(s.Cookies))
	return c != "" && c != "null" && c != "[]"
}

// sealer is what seals the light files: the configured one, else the one the workspaces' secrets use
// on this system.
func (h *Host) sealer() (secrets.Sealer, error) {
	h.sealMu.Lock()
	defer h.sealMu.Unlock()
	if h.cfg.Sealer != nil {
		return h.cfg.Sealer, nil
	}
	s, err := secrets.NewSealer(h.cfg.DataDir)
	if err != nil {
		return nil, err
	}
	h.cfg.Sealer = s
	return s, nil
}

func (h *Host) lightPath(profileID string) string {
	return filepath.Join(h.profileDir(profileID), lightFile)
}

const lightPrev = lightFile + ".prev"

const lightTemp = lightFile + ".tmp"

// maxLightPlain is the most a file may hold unpacked: a save leaves out the sites read longest ago
// until it fits; the cookies always stay.
var maxLightPlain = secrets.MaxStatePlain

// renameWait is how long a rename of a light file is tried again: Windows refuses to rename over a
// file another handle still holds (a fork reading it, a scanner).
const renameWait = 2 * time.Second

func (h *Host) readLight(profileID string) (st lightState, ok bool, err error) {
	path := h.lightPath(profileID)
	st, ok, err = h.readLightFile(path)
	if (err == nil && !ok) || errors.Is(err, secrets.ErrStateDamaged) {
		if prev, pok, perr := h.readLightFile(filepath.Join(h.profileDir(profileID), lightPrev)); perr == nil && pok {
			if err != nil {
				h.cfg.Log.Warn("a light profile's file is damaged: the one before it is read", "profile", profileID)
			}
			return prev, true, nil
		}
	}
	return st, ok, err
}

func (h *Host) readLightFile(path string) (st lightState, ok bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return lightState{Version: lightVersion}, false, nil
	}
	if err != nil {
		return lightState{}, false, fmt.Errorf("the profile's saved logins could not be read: %w", err)
	}
	s, err := h.sealer()
	if err != nil {
		return lightState{}, false, err
	}
	plain, err := secrets.OpenState(s, data)
	if err != nil {
		return lightState{}, false, err
	}
	if err := json.Unmarshal(plain, &st); err != nil || st.Version < 1 {
		return lightState{}, false, secrets.ErrStateDamaged
	}
	if st.Version > lightVersion {
		return lightState{}, false, fmt.Errorf("the profile's saved logins are of a newer version (%d): update the daemon: %w", st.Version, secrets.ErrStateNewer)
	}
	return st, true, nil
}

// The cookies always stay: a file of cookies alone that does not fit is an error.
func (st lightState) fit() (plain []byte, dropped int, err error) {
	st.Version = lightVersion
	if len(st.Cookies) == 0 {
		st.Cookies = json.RawMessage("[]")
	}
	sites := st.Sites
	st.Sites = []lightSite{}
	base, err := json.Marshal(st)
	if err != nil {
		return nil, 0, err
	}
	sizes := make([]int, len(sites))
	total := len(base)
	for i, s := range sites {
		b, err := json.Marshal(s)
		if err != nil {
			return nil, 0, err
		}
		sizes[i] = len(b) + 1
		total += sizes[i]
	}
	n := len(sites)
	for n > 0 && total > maxLightPlain {
		n--
		total -= sizes[n]
	}
	if total > maxLightPlain {
		return nil, 0, fmt.Errorf("its cookies alone are over the file's %d MB", maxLightPlain>>20)
	}
	st.Sites = sites[:n]
	plain, err = json.Marshal(st)
	return plain, len(sites) - n, err
}

// writeLight seals and writes a light profile's file whole: a reader (a fork) finds the old file or
// the new one, never half of one, and the one before stays beside it.
func (h *Host) writeLight(profileID string, st lightState) (dropped int, err error) {
	plain, dropped, err := st.fit()
	if err != nil {
		return 0, err
	}
	s, err := h.sealer()
	if err != nil {
		return 0, err
	}
	data, err := secrets.SealState(s, plain)
	if err != nil {
		return 0, err
	}
	dir := h.profileDir(profileID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}
	f, err := os.CreateTemp(dir, lightTemp+"*")
	if err != nil {
		return 0, err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	path, prev := h.lightPath(profileID), filepath.Join(dir, lightPrev)
	if werr == nil {
		if _, serr := os.Stat(path); serr == nil {
			werr = renameRetry(path, prev)
		}
	}
	if werr == nil {
		if werr = renameRetry(tmp, path); werr != nil {
			_ = renameRetry(prev, path)
		}
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return 0, fmt.Errorf("the profile's logins could not be written: %w", werr)
	}
	h.forgetReads(profileID)
	return dropped, nil
}

func renameRetry(from, to string) error {
	deadline := time.Now().Add(renameWait)
	for {
		err := os.Rename(from, to)
		if err == nil || errors.Is(err, fs.ErrNotExist) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// merge is the file after a save: the cookies read now, the sites read now, and of the sites read
// before those that were not open, the newest first, at most maxLightSites in all (writeLight leaves
// out more of the oldest when the file would be too large).
func (s lightState) merge(cookies json.RawMessage, sites []page.SiteData, at int64) lightState {
	out := lightState{Version: lightVersion, SavedAt: at, Cookies: cookies}
	now := map[string]bool{}
	for _, d := range sites {
		out.Sites = append(out.Sites, lightSite{SiteData: d, SavedAt: at})
		now[d.Origin] = true
	}
	for _, old := range s.Sites {
		if !now[old.Origin] {
			out.Sites = append(out.Sites, old)
		}
	}
	sort.SliceStable(out.Sites, func(i, j int) bool { return out.Sites[i].SavedAt > out.Sites[j].SavedAt })
	if len(out.Sites) > maxLightSites {
		out.Sites = out.Sites[:maxLightSites]
	}
	return out
}

func (h *Host) modeOf(x *store.Session) string {
	if x.ProfileID == "" {
		return ""
	}
	p, err := h.cfg.Store.Profile(x.ProfileID)
	if err != nil || p.Mode == "" {
		return store.ModeFull
	}
	return p.Mode
}

func (h *Host) kindOf(x *store.Session) string {
	if h.modeOf(x) == store.ModeFull {
		return store.KindBrowser
	}
	return store.KindTab
}

func (h *Host) followMode(x *store.Session) {
	kind := h.kindOf(x)
	if x.Kind == kind {
		return
	}
	if err := h.cfg.Store.SetKind(x.ID, kind); err != nil {
		h.cfg.Log.Error("save session", "session", x.ID, "err", err)
	}
	x.Kind = kind
}

func (h *Host) seedOf(x *store.Session) (st lightState, light bool, err error) {
	if v, ok := h.seeds.LoadAndDelete(x.ID); ok {
		return v.(lightState), false, nil
	}
	if h.modeOf(x) != store.ModeLight {
		return lightState{}, false, nil
	}
	st, _, err = h.readLight(x.ProfileID)
	return st, true, err
}

// putSeed writes a seed's cookies into a context before any page of it loads, one by one and as
// page.SetCookies writes them: a cookie the browser refuses is left out and counted, and the others
// still go in.
func putSeed(ctx context.Context, b Browser, contextID string, st lightState) (skipped int, err error) {
	if !st.hasCookies() {
		return 0, nil
	}
	var list []page.Cookie
	if err := json.Unmarshal(st.Cookies, &list); err != nil {
		return 0, secrets.ErrStateDamaged
	}
	for i, c := range list {
		if page.CheckCookie(i+1, c) != nil {
			skipped++
			continue
		}
		params := map[string]any{"cookies": []map[string]any{page.CookieParam(c)}}
		if contextID != "" {
			params["browserContextId"] = contextID
		}
		if err := b.CDP().Browser().Call(ctx, "Storage.setCookies", params, nil); err != nil {
			if ctx.Err() != nil {
				return skipped, errors.New("the profile's cookies could not be put into the browser in time")
			}
			skipped++
		}
	}
	return skipped, nil
}

// contextCookies reads the cookies of a context, "" for a browser's default.
func contextCookies(ctx context.Context, b Browser, contextID string) (json.RawMessage, error) {
	params := map[string]any{}
	if contextID != "" {
		params["browserContextId"] = contextID
	}
	var res struct {
		Cookies json.RawMessage `json:"cookies"`
	}
	if err := b.CDP().Browser().Call(ctx, "Storage.getCookies", params, &res); err != nil {
		return nil, errors.New("the browser did not give its cookies")
	}
	if len(res.Cookies) == 0 {
		res.Cookies = json.RawMessage("[]")
	}
	return res.Cookies, nil
}

// saveLight writes a light session's file from its context: every cookie and the storage of the sites
// its tabs show.
func (h *Host) saveLight(rt *runtime) (note string, err error) {
	if rt.lightProfile == "" || rt.own {
		return "", nil
	}
	old, _, err := h.readLight(rt.lightProfile)
	if err != nil {
		return "", fmt.Errorf("its file could not be read, so it was not written over: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), lightSaveWait)
	defer cancel()
	cookies, err := contextCookies(ctx, rt.browser, rt.contextID)
	if err != nil {
		return "", err
	}
	var sites []page.SiteData
	unkept := 0
	for _, d := range rt.tabs.SiteData(ctx) {
		if !slices.Contains(rt.unrestored, d.Origin) {
			sites = append(sites, d)
			unkept += d.Unkept
		}
	}
	dropped, err := h.writeLight(rt.lightProfile, old.merge(cookies, sites, h.now()))
	if err != nil {
		return "", err
	}
	if unkept > 0 {
		h.cfg.Log.Info("a light profile was saved without some of its sites' databases", "session", rt.sessionID, "databasesLeftOut", unkept)
	}
	if dropped > 0 {
		return lightPartly + strconv.Itoa(dropped) + " sites used longest ago: the file is full", nil
	}
	return "", nil
}

const (
	lightNotSaved = "its light profile was not saved: "
	lightPartly   = "its light profile was saved without the "
	restoreMissed = "storage not put back for "
)

// saveLightTold saves a light session and says in the session's log when the save failed or left sites
// out: once for each new reason, so that a save every few minutes that keeps failing does not fill it.
func (h *Host) saveLightTold(rt *runtime) {
	note, err := h.saveLight(rt)
	line := note
	if err != nil {
		line = lightNotSaved + err.Error()
		h.cfg.Log.Warn("save a light session", "session", rt.sessionID, "err", err)
	}
	h.mu.Lock()
	same := rt.saveErr == line
	rt.saveErr = line
	h.mu.Unlock()
	if line == "" || same {
		return
	}
	x, serr := h.cfg.Store.Session(rt.sessionID)
	if serr != nil {
		return
	}
	if err != nil {
		h.event(x, lightNotSaved+err.Error())
	} else {
		h.event(x, lightPartly+strings.TrimPrefix(note, lightPartly))
	}
	h.cfg.OnChange()
}

func (h *Host) armLightSave(id string, rt *runtime, wait time.Duration) {
	if rt.lightProfile == "" {
		return
	}
	if wait <= 0 {
		wait = lightSaveEvery
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.live[id] != rt || h.stopped {
		return
	}
	if rt.saveTimer != nil {
		rt.saveTimer.Stop()
	}
	rt.saveTimer = h.cfg.Clock.AfterFunc(wait, func() { h.lightTick(id, rt) })
}

// lightTick saves a live light session between two calls: a call that runs is never waited for, the
// save comes a little later.
func (h *Host) lightTick(id string, rt *runtime) {
	unlock, ok := h.tryLock(id)
	if !ok {
		h.armLightSave(id, rt, lightSaveRetry)
		return
	}
	defer unlock()
	h.mu.Lock()
	live := h.live[id] == rt && !h.stopped
	h.mu.Unlock()
	if !live {
		return
	}
	h.saveLightTold(rt)
	if lightSaved != nil {
		lightSaved(id)
	}
	h.armLightSave(id, rt, 0)
}

var lightSaved func(sessionID string)

func (rt *runtime) stopLightSave() {
	if rt.saveTimer != nil {
		rt.saveTimer.Stop()
		rt.saveTimer = nil
	}
}

func (h *Host) forkOf(ctx context.Context, profileID string) (lightState, error) {
	gen := h.profileGen(profileID)
	if gen%2 == 1 {
		return lightState{}, fmt.Errorf("%w: %w", ErrProfileChanged, ErrProfileBusy)
	}
	p, err := h.cfg.Store.Profile(profileID)
	if err != nil {
		return lightState{}, err
	}
	if p.TrashedAt != 0 {
		return lightState{}, store.ErrTrashed
	}
	st, err := h.forkSeed(ctx, p)
	if err != nil {
		return lightState{}, err
	}
	if forkCopied != nil {
		forkCopied(profileID)
	}
	if h.profileGen(profileID) != gen {
		return lightState{}, fmt.Errorf("%w: %w", ErrProfileChanged, ErrProfileBusy)
	}
	if p, err := h.cfg.Store.Profile(profileID); err != nil || p.TrashedAt != 0 {
		return lightState{}, fmt.Errorf("%w: %w", ErrProfileChanged, ErrProfileBusy)
	}
	return st, nil
}

var forkCopied func(profileID string)

func (h *Host) forkSeed(ctx context.Context, p store.Profile) (lightState, error) {
	var held *store.Session
	var rt *runtime
	if x, err := h.cfg.Store.SessionOnProfile(p.ID); err == nil {
		held = &x
		h.mu.Lock()
		rt = h.live[x.ID]
		h.mu.Unlock()
	}
	if rt != nil {
		select {
		case <-rt.browser.Exited():
			rt = nil
		case <-rt.done:
			rt = nil
		default:
		}
	}
	rctx, cancel := context.WithTimeout(ctx, lightSaveWait)
	defer cancel()
	if p.Mode == store.ModeLight {
		st, _, err := h.readLight(p.ID)
		if err != nil {
			return lightState{}, err
		}
		if rt != nil && !rt.own {
			// The cookies as they are now; the sites' storage too when the session is between two calls (its turn
			// is free), else as it was saved last.
			if c, err := contextCookies(rctx, rt.browser, rt.contextID); err == nil {
				st.Cookies = c
			}
			if unlock, ok := h.tryLock(held.ID); ok {
				h.mu.Lock()
				still := h.live[held.ID] == rt
				h.mu.Unlock()
				if still {
					var fresh []page.SiteData
					for _, d := range rt.tabs.SiteData(rctx) {
						if !slices.Contains(rt.unrestored, d.Origin) {
							fresh = append(fresh, d)
						}
					}
					st = st.merge(st.Cookies, fresh, h.now())
				}
				unlock()
			}
		}
		return st, nil
	}
	if rt != nil && rt.own {
		c, err := contextCookies(rctx, rt.browser, "")
		if err != nil {
			return lightState{}, fmt.Errorf("the logins of profile %q could not be copied: %w", p.Name, err)
		}
		return lightState{Version: lightVersion, Cookies: c}, nil
	}
	return h.folderCopy(ctx, p)
}

func (h *Host) closeForks(profileID, reason string) {
	p, err := h.cfg.Store.Profile(profileID)
	if err != nil {
		return
	}
	open, err := h.cfg.Store.OpenSessions(p.WorkspaceID)
	if err != nil {
		h.cfg.Log.Error("list the forks of a profile", "profile", profileID, "err", err)
		return
	}
	for _, x := range open {
		if x.ForkOf == profileID {
			if err := h.Close(Everywhere(), x.ID, false, reason); err != nil {
				h.cfg.Log.Error("close a fork", "session", x.ID, "err", err)
			}
		}
	}
}

// forkCopy is one read of a sleeping full profile's cookies, shared by the forks that ask for it at
// once and for forkCopyKeep after.
type forkCopy struct {
	gen  uint64
	done chan struct{}
	st   lightState
	err  error
	at   time.Time
}

const forkCopyKeep = 10 * time.Second

// The read starts a browser on the folder for the moment, with the profile held so that no wake starts
// another on it meanwhile. The read has a context of its own: a first fork whose caller hangs up does
// not fail the forks that wait on its read.
func (h *Host) folderCopy(ctx context.Context, p store.Profile) (lightState, error) {
	h.copyMu.Lock()
	if h.copies == nil {
		h.copies = map[string]*forkCopy{}
	}
	gen := h.gens[p.ID]
	for id, old := range h.copies {
		// Stale reads go, of every profile: no profile's cookies stay in memory longer than forkCopyKeep after
		// their read.
		select {
		case <-old.done:
			if old.err != nil || time.Since(old.at) > forkCopyKeep {
				delete(h.copies, id)
			}
		default:
		}
	}
	c := h.copies[p.ID]
	if c != nil && c.gen != gen {
		c = nil
	}
	if c != nil {
		h.copyMu.Unlock()
		select {
		case <-c.done:
			return c.st, c.err
		case <-ctx.Done():
			return lightState{}, context.Cause(ctx)
		}
	}
	c = &forkCopy{done: make(chan struct{}), gen: gen}
	h.copies[p.ID] = c
	h.copyMu.Unlock()
	go func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), folderReadWait)
		defer cancel()
		c.st, c.err = h.readFolderOnce(rctx, p)
		c.at = time.Now()
		close(c.done)
	}()
	select {
	case <-c.done:
		return c.st, c.err
	case <-ctx.Done():
		return lightState{}, context.Cause(ctx)
	}
}

// folderReadWait is how long a fork's read of a sleeping folder may take: a start on a folder that is
// still held waits up to a minute (LaunchWait).
const folderReadWait = 2 * time.Minute

func (h *Host) forgetCopy(profileID string) {
	if profileID == "" {
		return
	}
	h.copyMu.Lock()
	delete(h.copies, profileID)
	h.copyMu.Unlock()
}

func (h *Host) changing(profileID string) (done func()) {
	bump := func() {
		h.copyMu.Lock()
		if h.gens == nil {
			h.gens = map[string]uint64{}
		}
		h.gens[profileID]++
		delete(h.copies, profileID)
		h.copyMu.Unlock()
	}
	bump()
	return bump
}

func (h *Host) profileGen(profileID string) uint64 {
	h.copyMu.Lock()
	defer h.copyMu.Unlock()
	return h.gens[profileID]
}

var ErrProfileChanged = errors.New("the profile was reset, deleted or changed its mode while its logins were copied: ask again")

func (h *Host) readFolderOnce(ctx context.Context, p store.Profile) (lightState, error) {
	_, x, err := h.startAct(p.ID, "fork")
	if err != nil {
		if errors.Is(err, store.ErrOpenSession) {
			return lightState{}, fmt.Errorf("profile %q is starting or ending: %w", p.Name, ErrProfileBusy)
		}
		return lightState{}, err
	}
	defer h.endAct(p.ID)
	unlock, err := h.restingTurn(ctx, x, "fork")
	if err != nil {
		if errors.Is(err, store.ErrOpenSession) {
			return lightState{}, fmt.Errorf("profile %q is starting or ending: %w", p.Name, ErrProfileBusy)
		}
		return lightState{}, err
	}
	defer unlock()
	cookies, err := h.folderCookies(ctx, p)
	if err != nil {
		return lightState{}, fmt.Errorf("the logins of profile %q could not be copied: %w", p.Name, err)
	}
	return lightState{Version: lightVersion, Cookies: cookies}, nil
}

// hasFolder says whether a profile's folder holds a Chrome profile.
func (h *Host) hasFolder(id string) bool {
	fi, err := os.Stat(filepath.Join(h.profileDir(id), "Default"))
	return err == nil && fi.IsDir()
}

// onFolder runs fn on a browser started for the moment on a profile's folder and asks it to quit
// after, so that it writes its cookies.
func (h *Host) onFolder(ctx context.Context, p store.Profile, writes bool, fn func(ctx context.Context, b Browser) error) (err error) {
	if h.rule() == nil {
		return errNoRule
	}
	// The folder is opened only by the browser its sessions run on: a build the profile pins is older than
	// the installed Chrome as often as not.
	b, err := h.launchProfile(ctx, h.profileDir(p.ID), h.pinOf(p.ID))
	if err != nil {
		return err
	}
	defer func() {
		ectx, cancel := context.WithTimeout(context.Background(), endWait)
		defer cancel()
		if cerr := b.Close(ectx); cerr != nil && writes && err == nil {
			err = fmt.Errorf("the browser on the folder did not quit cleanly, so its cookies may not be written: %w", cerr)
		}
	}()
	if err := h.guard(ctx, b, func(context.Context, string) owner { return owner{workspaces: []string{p.WorkspaceID}} }); err != nil {
		return err
	}
	return fn(ctx, b)
}

// folderCookies reads the cookies of a full profile's folder, none when it never ran.
func (h *Host) folderCookies(ctx context.Context, p store.Profile) (json.RawMessage, error) {
	if !h.hasFolder(p.ID) {
		return json.RawMessage("[]"), nil
	}
	var c json.RawMessage
	err := h.onFolder(ctx, p, false, func(ctx context.Context, b Browser) (err error) {
		c, err = contextCookies(ctx, b, "")
		return err
	})
	return c, err
}

var (
	ErrNoProfileToFork = errors.New("no such profile to fork: a fork copies the logins of a profile that exists")
	ErrForkArgs        = errors.New(`a fork names the profile whose logins it copies ("profile"), and no session`)
)

// SetProfileMode changes a profile's mode and carries its cookies to what the new mode keeps: from the
// folder's browser into the file (full to light) or from the file into the folder (light to full).
// localStorage and IndexedDB stay where they were made: a light file keeps its sites when the profile
// goes full, and finds them again when it comes back.
func (h *Host) SetProfileMode(ctx context.Context, id, mode string, by store.Actor) (store.Profile, string, error) {
	if !store.ValidMode(mode) {
		return store.Profile{}, "", fmt.Errorf("profile mode %q: %w", mode, store.ErrBadMode)
	}
	h.openMu.Lock()
	p, err := h.cfg.Store.Profile(id)
	switch {
	case err != nil:
	case p.TrashedAt != 0:
		err = store.ErrTrashed
	case h.purging[id]:
		err = ErrPurging
	case h.busy[id]:
		err = ErrProfileBusy
	}
	if err != nil {
		h.openMu.Unlock()
		return store.Profile{}, "", err
	}
	if p.Mode == mode {
		h.openMu.Unlock()
		return p, "", nil
	}
	h.busy[id] = true
	h.openMu.Unlock()
	defer h.endAct(id)
	defer h.changing(id)()

	if x, err := h.cfg.Store.SessionOnProfile(id); err == nil {
		defer h.lockToEnd(x.ID)()
		if now, err := h.cfg.Store.Session(x.ID); err == nil && now.State != store.StateHibernated && now.State != store.StateClosed {
			if err := h.closeTurn(x.ID, true, "its profile became "+mode, by, false); err != nil {
				return store.Profile{}, "", err
			}
		}
		defer func() {
			if now, err := h.cfg.Store.Session(x.ID); err == nil {
				h.followMode(&now)
				h.cfg.OnChange()
			}
		}()
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Profile{}, "", err
	}

	note := ""
	switch mode {
	case store.ModeLight:
		c, err := h.folderCookies(ctx, p)
		if err != nil {
			return store.Profile{}, "", fmt.Errorf("the profile's cookies could not be read from its folder: %w", err)
		}
		st, _, err := h.readLight(id)
		if err != nil {
			return store.Profile{}, "", err
		}
		st.Cookies, st.SavedAt = c, h.now()
		if _, err := h.writeLight(id, st); err != nil {
			return store.Profile{}, "", err
		}
		note = "its cookies were carried into the light file; the folder's other site data stays on disk and is not used while it is light"
	case store.ModeFull:
		st, has, err := h.readLight(id)
		if err != nil {
			return store.Profile{}, "", err
		}
		// With a file the folder takes its cookies, none too: a sign-out of everything while light is not
		// undone by the folder's old ones.
		if has {
			err := h.onFolder(ctx, p, true, func(ctx context.Context, b Browser) error {
				if err := b.CDP().Browser().Call(ctx, "Storage.clearCookies", nil, nil); err != nil {
					return errors.New("the folder's old cookies could not be cleared")
				}
				if skipped, err := putSeed(ctx, b, "", st); err != nil {
					return err
				} else if skipped > 0 {
					h.cfg.Log.Warn("cookies the browser refused were left out", "profile", id, "cookies", skipped)
				}
				return nil
			})
			if err != nil {
				return store.Profile{}, "", fmt.Errorf("the profile's cookies could not be put into its folder: %w", err)
			}
		}
		note = "its cookies were carried into the folder; the light file's localStorage and IndexedDB stay in the file for a way back"
	}
	p, err = h.cfg.Store.SetProfileMode(id, mode)
	if err != nil {
		return store.Profile{}, "", err
	}
	h.forgetReads(id)
	h.cfg.OnChange()
	return p, note, nil
}

// lightSites names the sites that hold cookies in a light profile's file.
func (h *Host) lightSites(id string) []string {
	file := h.lightPath(id)
	fi, err := os.Stat(file)
	if err != nil {
		return []string{}
	}
	h.readMu.Lock()
	e, ok := h.sites[id]
	h.readMu.Unlock()
	if ok && e.size == fi.Size() && e.mtime.Equal(fi.ModTime()) {
		return e.sites
	}
	st, _, err := h.readLight(id)
	if err != nil {
		return []string{}
	}
	var cookies []struct {
		Domain string `json:"domain"`
	}
	_ = json.Unmarshal(st.Cookies, &cookies)
	seen := map[string]bool{}
	sites := []string{}
	for _, c := range cookies {
		d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if d != "" && !seen[d] {
			seen[d] = true
			sites = append(sites, d)
		}
	}
	slices.Sort(sites)
	h.readMu.Lock()
	h.sites[id] = sitesRead{size: fi.Size(), mtime: fi.ModTime(), sites: sites}
	h.readMu.Unlock()
	return sites
}
