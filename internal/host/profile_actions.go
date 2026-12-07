package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type sizeRead struct {
	size int64
	key  sizeKey
	top  time.Time
	at   time.Time
}

// sitesRead is the sites of a cookie file as they were read, and the file's size and time then.
type sitesRead struct {
	size  int64
	mtime time.Time
	sites []string
}

const liveSizeTTL = 15 * time.Second

func (h *Host) ProfileSize(p store.Profile) int64 {
	key := sizeKey{profileUsed: p.LastUsedAt, trashedAt: p.TrashedAt}
	running := false
	if x, err := h.cfg.Store.SessionOnProfile(p.ID); err == nil {
		key.sessionUsed = x.LastUsedAt
		running = x.State != store.StateHibernated
		if t, err := h.cfg.Store.SavedTab(x.ID); err == nil {
			key.savedAt = t.SavedAt
		}
	}
	var top time.Time
	if fi, err := os.Stat(h.profileDir(p.ID)); err == nil {
		top = fi.ModTime()
	}
	h.readMu.Lock()
	e, ok := h.sizes[p.ID]
	h.readMu.Unlock()
	if ok && e.key == key && e.top.Equal(top) && (!running || time.Since(e.at) < liveSizeTTL) {
		return e.size
	}
	size := dirSize(h.profileDir(p.ID))
	h.readMu.Lock()
	h.sizes[p.ID] = sizeRead{size: size, key: key, top: top, at: time.Now()}
	h.readMu.Unlock()
	return size
}

func (h *Host) forgetReads(id string) {
	h.readMu.Lock()
	delete(h.sizes, id)
	delete(h.sites, id)
	h.readMu.Unlock()
}

// It reads the folder's cookie file and never starts a browser; the file is read again only when its
// size or time changed.
func (h *Host) ProfileSites(id string) []string {
	if p, err := h.cfg.Store.Profile(id); err == nil && p.Mode == store.ModeLight {
		// A light profile's cookies are in its file.
		return h.lightSites(id)
	}
	file := filepath.Join(h.profileDir(id), "Default", "Network", "Cookies")
	fi, err := os.Stat(file)
	if err != nil {
		h.readMu.Lock()
		delete(h.sites, id)
		h.readMu.Unlock()
		return []string{}
	}
	h.readMu.Lock()
	e, ok := h.sites[id]
	h.readMu.Unlock()
	if ok && e.size == fi.Size() && e.mtime.Equal(fi.ModTime()) {
		return e.sites
	}
	sites, err := store.CookieSites(file)
	if err != nil {
		if ok {
			return e.sites
		}
		return []string{}
	}
	h.readMu.Lock()
	h.sites[id] = sitesRead{size: fi.Size(), mtime: fi.ModTime(), sites: sites}
	h.readMu.Unlock()
	return sites
}

func busyError(what string, x store.Session) error {
	return fmt.Errorf("profile is in use by session %s: close or hibernate it before you %s it: %w", x.ID, what, store.ErrOpenSession)
}

func (h *Host) startAct(id, what string) (src store.Profile, x *store.Session, err error) {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	src, err = h.cfg.Store.Profile(id)
	switch {
	case err != nil:
		return
	case src.TrashedAt != 0:
		err = store.ErrTrashed
	case h.purging[id]:
		err = ErrPurging
	case h.busy[id]:
		err = ErrProfileBusy
	default:
		var s store.Session
		if s, err = h.cfg.Store.SessionOnProfile(id); err == nil {
			if s.State != store.StateHibernated {
				return src, nil, busyError(what, s)
			}
			x = &s
		} else if errors.Is(err, store.ErrNotFound) {
			err = nil
		}
		if err == nil {
			h.busy[id] = true
		}
	}
	return
}

func (h *Host) endAct(id string) {
	h.openMu.Lock()
	delete(h.busy, id)
	h.openMu.Unlock()
}

// restingTurn takes the turn of the session that sleeps on a profile, so that a wake waits until the
// act is over, and checks that it still sleeps: a wake that won the turn first left a browser on the
// folder.
func (h *Host) restingTurn(ctx context.Context, x *store.Session, what string) (unlock func(), err error) {
	if x == nil {
		return func() {}, nil
	}
	unlock, err = h.lock(ctx, x.ID)
	if err != nil {
		return nil, err
	}
	now, err := h.cfg.Store.Session(x.ID)
	if err == nil && now.State != store.StateHibernated && now.State != store.StateClosed {
		unlock()
		return nil, busyError(what, now)
	}
	return unlock, err
}

var copying func(profileID string)

// The copy is not a new login: Chrome's encryption is of this Windows account, and so is the clone's
// use.
func (h *Host) CloneProfile(ctx context.Context, id, name string) (store.Profile, error) {
	src, x, err := h.startAct(id, "clone")
	if err != nil {
		return store.Profile{}, err
	}
	defer h.endAct(id)
	if err := h.QuotaReached(src.WorkspaceID); err != nil {
		return store.Profile{}, err
	}
	unlock, err := h.restingTurn(ctx, x, "clone")
	if err != nil {
		return store.Profile{}, err
	}
	defer unlock()
	// The clone keeps the source's mode: a light profile's folder is its file, which opens as the clone's
	// (secrets.SealState).
	p, err := h.cfg.Store.CreateProfileMode(src.WorkspaceID, name, src.Settings, src.Mode)
	if err != nil {
		return store.Profile{}, err
	}
	dst := h.profileDir(p.ID)
	deadline := time.Now().Add(h.cfg.RemoveWait)
	for {
		if copying != nil {
			copying(id)
		}
		if err = copyFolder(ctx, h.profileDir(id), dst); err == nil {
			break
		}
		_ = os.RemoveAll(dst)
		if ctx.Err() != nil || time.Now().After(deadline) {
			_ = h.cfg.Store.TrashProfile(p.ID, h.now())
			_ = h.cfg.Store.PurgeProfile(p.ID)
			return store.Profile{}, errors.New("the profile's folder could not be copied")
		}
		select {
		case <-ctx.Done():
		case <-time.After(removeEvery):
		}
	}
	h.cfg.OnChange()
	return p, nil
}

// skipOnCopy are the files of a running Chrome that a copy leaves out.
func skipOnCopy(name string) bool {
	switch name {
	case "lockfile", "SingletonLock", "SingletonCookie", "SingletonSocket", "DevToolsActivePort":
		return true
	}
	return strings.HasPrefix(name, lightTemp)
}

func copyFolder(ctx context.Context, from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		// A profile that never ran has no folder: its clone has none.
		return nil
	}
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(to, rel)
		switch {
		case skipOnCopy(d.Name()):
			return nil
		case d.IsDir():
			return os.MkdirAll(dst, 0o700)
		case !d.Type().IsRegular():
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	})
}

// A hibernated session on it is closed, since it would wake on a profile that has none of what it
// saved; its turn is held from the check to the end, so no wake gets in between.
func (h *Host) ResetProfile(ctx context.Context, id, reason string) error {
	defer h.changing(id)()
	_, x, err := h.startAct(id, "reset")
	if err != nil {
		return err
	}
	defer h.endAct(id)
	unlock, err := h.restingTurn(ctx, x, "reset")
	if err != nil {
		return err
	}
	defer unlock()
	if x != nil {
		if err := h.closeTurn(x.ID, false, reason, store.Actor{}, false); err != nil {
			return err
		}
	}
	h.closeForks(id, reason)
	dir := h.profileDir(id)
	deadline := time.Now().Add(h.cfg.RemoveWait)
	for {
		if err = h.cfg.RemoveAll(dir); err == nil {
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
	h.forgetReads(id)
	h.mu.Lock()
	h.janitor.forget(id)
	h.mu.Unlock()
	h.cfg.OnChange()
	return nil
}

func (j *janitorState) forget(id string) { delete(j.sizes, id) }

// ProfileSession is the session that has a browser on the profile now, for a call that needs one: its
// cookies, an export.
func (h *Host) ProfileSession(id string) (store.Session, bool) {
	x, err := h.cfg.Store.SessionOnProfile(id)
	if err != nil || x.State != store.StateLive {
		return store.Session{}, false
	}
	return x, true
}

// Hands runs fn on the selected tab of a session's running browser for the owner's own hands: a click,
// a key, a read of its cookies.
func (h *Host) Hands(ctx context.Context, scope Scope, sessionID, tab string, fn func(ctx context.Context, p *page.Page) error) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	switch unlock, err := h.lock(ctx, sessionID); {
	case errors.Is(err, ErrDoorOpen):
	case err != nil:
		return fmt.Errorf("session %s is %w: %w", sessionID, errNoTurn, err)
	default:
		defer unlock()
		if !h.running(sessionID, stop) {
			return ErrInterrupted
		}
		defer h.running(sessionID, nil)
	}
	h.mu.Lock()
	rt := h.live[sessionID]
	h.mu.Unlock()
	if rt == nil {
		return ErrNotLive
	}
	select {
	case <-rt.browser.Exited():
		return ErrNotLive
	case <-rt.gone:
		return ErrNotLive
	default:
	}
	cur := rt.tabs.Selected()
	if tab != "" && cur.TabID() != tab {
		return ErrTabMoved
	}
	if err := fn(ctx, cur); err != nil {
		if ended(ctx) {
			return context.Cause(ctx)
		}
		return err
	}
	return nil
}
