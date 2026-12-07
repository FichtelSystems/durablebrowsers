package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const janitorEvery = time.Minute

const (
	RuleHibernatedClose    = "hibernatedClose"
	RuleClosedDelete       = "closedDelete"
	RuleProfileUnusedTrash = "profileUnusedTrash"
	RuleTrashPurge         = "trashPurge"
	RuleProfileCacheTrim   = "profileCacheTrim"
	RuleDiskQuota          = "diskQuota"
)

// ProfileCaches are the folders of a profile (a user data folder, relative to it) that are Chrome's
// caches: what Chrome makes again by itself, so that losing them costs a slower first page and nothing
// else.
var ProfileCaches = []string{
	"Default/Cache",
	"Default/Code Cache",
	"Default/GPUCache",
	"Default/DawnCache", // WebGPU's, before Chrome 120
	"Default/DawnGraphiteCache",
	"Default/DawnWebGPUCache",
	"GrShaderCache",
	"GraphiteDawnCache",
	"ShaderCache",
	"component_crx_cache",
}

var ErrQuota = errors.New("the workspace is above its disk quota (retention.diskQuota): no new profile until it uses less; a profile that exists still opens")

type Act struct {
	Rule        string
	WorkspaceID string
	SessionID   string
	ProfileID   string
	Text        string
}

type Quota struct {
	WorkspaceID string
	Used, Limit int64
	Since       int64
}

func (q Quota) UsedText() string { return SizeText(q.Used) }

func (q Quota) LimitText() string { return settings.Size(q.Limit).String() }

type janitorState struct {
	run    sync.Mutex
	ctx    context.Context
	cancel context.CancelFunc
	timer  Timer
	quotas map[string]Quota
	sizes  map[string]profileSize
}

type sizeKey struct {
	profileUsed, trashedAt int64
	sessionUsed, savedAt   int64
}

type profileSize struct {
	key    sizeKey
	size   int64
	caches int64 // of it, Chrome's caches (ProfileCaches)
}

func (j *janitorState) init() {
	j.ctx, j.cancel = context.WithCancel(context.Background())
	j.quotas = map[string]Quota{}
	j.sizes = map[string]profileSize{}
}

var profileWalked func(profileID string)

var openResolved func(sessionID string)

func (h *Host) StartJanitor() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopped || h.janitor.timer != nil {
		return
	}
	h.janitor.timer = h.cfg.Clock.AfterFunc(janitorEvery, h.janitorTick)
}

func (h *Host) stopJanitor() {
	if h.janitor.timer != nil {
		h.janitor.timer.Stop()
	}
	h.janitor.cancel()
}

func (h *Host) janitorTick() {
	if _, err := h.RunJanitor(); err != nil && !errors.Is(err, errStopping) {
		h.cfg.Log.Error("janitor", "err", err)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.stopped {
		h.janitor.timer = h.cfg.Clock.AfterFunc(janitorEvery, h.janitorTick)
	}
}

func (h *Host) RunJanitor() ([]Act, error) { return h.janitorRun(true) }

func (h *Host) PlanJanitor() ([]Act, error) { return h.janitorRun(false) }

func (h *Host) QuotaReached(workspaceID string) error {
	h.mu.Lock()
	q, ok := h.janitor.quotas[workspaceID]
	h.mu.Unlock()
	if !ok {
		return nil
	}
	return fmt.Errorf("it uses %s of %s: %w", q.UsedText(), q.LimitText(), ErrQuota)
}

func (h *Host) Quotas() []Quota {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Quota, 0, len(h.janitor.quotas))
	for _, q := range h.janitor.quotas {
		out = append(out, q)
	}
	slices.SortFunc(out, func(a, b Quota) int { return cmp.Compare(a.WorkspaceID, b.WorkspaceID) })
	return out
}

type sweep struct {
	h       *Host
	do      bool
	ctx     context.Context
	now     int64
	acts    []Act
	closed  map[string]bool
	trimmed map[string]int64
	purged  map[string]bool
	seen    map[string]bool
}

func (h *Host) janitorRun(do bool) ([]Act, error) {
	h.janitor.run.Lock()
	defer h.janitor.run.Unlock()
	s := &sweep{h: h, do: do, ctx: h.janitor.ctx, now: h.now(), acts: []Act{},
		closed: map[string]bool{}, trimmed: map[string]int64{}, purged: map[string]bool{}, seen: map[string]bool{}}
	if do && s.ctx.Err() != nil {
		return s.acts, errStopping
	}
	all, err := h.cfg.Store.Workspaces()
	if err != nil {
		return s.acts, err
	}
	for _, ws := range all {
		if err := s.workspace(ws); err != nil {
			return s.acts, err
		}
	}
	if do {
		h.mu.Lock()
		for id := range h.janitor.quotas {
			if !slices.ContainsFunc(all, func(ws store.Workspace) bool { return ws.ID == id }) {
				delete(h.janitor.quotas, id)
			}
		}
		h.mu.Unlock()
		for id := range h.janitor.sizes {
			if !s.seen[id] {
				delete(h.janitor.sizes, id)
			}
		}
		if len(s.acts) > 0 {
			h.cfg.OnChange()
		}
	}
	return s.acts, nil
}

func (s *sweep) act(a Act, take func(a *Act) bool) bool {
	if s.do {
		if s.ctx.Err() != nil || !take(&a) {
			return false
		}
		if err := s.h.cfg.Store.JanitorActAt(s.h.now(), a.WorkspaceID, a.SessionID, a.Rule, a.Text); err != nil {
			s.h.cfg.Log.Error("janitor: save its act", "rule", a.Rule, "err", err)
		}
	}
	s.acts = append(s.acts, a)
	return true
}

// A rule of "never" is never due.
func (s *sweep) due(since int64, d settings.Duration) bool {
	return !d.Never() && s.now-since >= time.Duration(d).Milliseconds()
}

func (s *sweep) workspace(ws store.Workspace) error {
	w, _ := settings.Effective(ws.Settings)
	r := w.Retention
	open, err := s.h.cfg.Store.OpenSessions(ws.ID)
	if err != nil {
		return err
	}
	if err := s.hibernatedClose(ws, r.HibernatedClose, open); err != nil {
		return err
	}
	if err := s.closedDelete(ws, r.ClosedDelete); err != nil {
		return err
	}
	if err := s.profileUnusedTrash(ws, r.ProfileUnusedTrash, open); err != nil {
		return err
	}
	if err := s.trashPurge(ws, r.TrashPurge); err != nil {
		return err
	}
	if err := s.replayDelete(ws, r.ReplayDelete); err != nil {
		return err
	}
	s.statesExpire(ws)
	f := folders{profiles: map[string]store.Profile{}, live: map[string]bool{}}
	for _, trashed := range []bool{false, true} {
		list, err := s.h.cfg.Store.Profiles(ws.ID, trashed)
		if err != nil {
			return err
		}
		for _, p := range list {
			if !s.purged[p.ID] {
				f.profiles[p.ID] = p
				s.seen[p.ID] = true
			}
		}
	}
	for _, x := range open {
		switch {
		case x.ProfileID == "" || s.closed[x.ID]:
		case x.State == store.StateHibernated:
			f.resting = append(f.resting, x)
		default:
			f.live[x.ProfileID] = true
		}
	}
	if err := s.profileCacheTrim(ws, r.ProfileCacheTrim, f); err != nil {
		return err
	}
	return s.diskQuota(ws, r.DiskQuota, f)
}

type folders struct {
	profiles map[string]store.Profile
	resting  []store.Session
	live     map[string]bool
}

func (s *sweep) size(p store.Profile, f folders) profileSize {
	h := s.h
	if f.live[p.ID] {
		delete(h.janitor.sizes, p.ID)
		return walkProfile(h.profileDir(p.ID), p.ID)
	}
	key := sizeKey{profileUsed: p.LastUsedAt, trashedAt: p.TrashedAt}
	for _, x := range f.resting {
		if x.ProfileID == p.ID {
			key.sessionUsed = x.LastUsedAt
			if t, err := h.cfg.Store.SavedTab(x.ID); err == nil {
				key.savedAt = t.SavedAt
			}
		}
	}
	if e, ok := h.janitor.sizes[p.ID]; ok && e.key == key {
		return e
	}
	e := walkProfile(h.profileDir(p.ID), p.ID)
	e.key = key
	h.janitor.sizes[p.ID] = e
	return e
}

func walkProfile(dir, id string) profileSize {
	if profileWalked != nil {
		profileWalked(id)
	}
	return profileSize{size: dirSize(dir), caches: cacheSize(dir)}
}

func trimmedText(x store.Session, why string, freed int64) string {
	return fmt.Sprintf("trimmed profile %s of %s: %s; %s of caches removed", x.ProfileID, x.ID, why, SizeText(freed))
}

func (s *sweep) trim(rule string, ws store.Workspace, x store.Session, why string, caches int64) (freed int64, ok bool) {
	h := s.h
	a := Act{Rule: rule, WorkspaceID: ws.ID, SessionID: x.ID, ProfileID: x.ProfileID, Text: trimmedText(x, why, caches)}
	freed = caches
	ok = s.act(a, func(a *Act) bool {
		got, left, done := h.trimResting(x.ID, x.ProfileID)
		if !done {
			return false
		}
		freed = got
		a.Text = trimmedText(x, why, got)
		if e, kept := h.janitor.sizes[x.ProfileID]; kept && left == 0 {
			e.size -= got
			e.caches = 0
			h.janitor.sizes[x.ProfileID] = e
		} else {
			delete(h.janitor.sizes, x.ProfileID)
		}
		return true
	})
	if ok {
		s.trimmed[x.ProfileID] = freed
	}
	return freed, ok
}

func (h *Host) sleptSince(x store.Session) int64 {
	since := x.LastUsedAt
	if t, err := h.cfg.Store.SavedTab(x.ID); err == nil {
		since = max(since, t.SavedAt)
	}
	return since
}

// hibernatedClose closes a hibernated session nobody woke for the rule's time, unless a caller asked
// to keep it.
func (s *sweep) hibernatedClose(ws store.Workspace, d settings.Duration, open []store.Session) error {
	if d.Never() {
		return nil
	}
	h := s.h
	for _, x := range open {
		if x.State != store.StateHibernated || x.Keep || !s.due(h.sleptSince(x), d) {
			continue
		}
		reason := "hibernated " + d.String() + " without use"
		a := Act{Rule: RuleHibernatedClose, WorkspaceID: ws.ID, SessionID: x.ID, ProfileID: x.ProfileID, Text: "closed " + x.ID + ": " + reason}
		if s.act(a, func(*Act) bool {
			unlock, ok := h.tryLock(x.ID)
			if !ok {
				return false
			}
			defer unlock()
			now, err := h.cfg.Store.Session(x.ID)
			if err != nil || now.State != store.StateHibernated || now.Keep || !s.due(h.sleptSince(now), d) {
				return false
			}
			if err := h.closeAs(x.ID, false, reason, store.Actor{}, false, true); err != nil {
				h.cfg.Log.Error("janitor: close", "session", x.ID, "err", err)
				return false
			}
			return true
		}) {
			s.closed[x.ID] = true
		}
	}
	return nil
}

func (s *sweep) closedDelete(ws store.Workspace, d settings.Duration) error {
	if d.Never() {
		return nil
	}
	h := s.h
	old, err := h.cfg.Store.ClosedBefore(ws.ID, s.now-time.Duration(d).Milliseconds()+1)
	if err != nil {
		return err
	}
	for _, x := range old {
		a := Act{Rule: RuleClosedDelete, WorkspaceID: ws.ID, SessionID: x.ID, Text: "deleted " + x.ID + ": closed " + d.String() + " ago"}
		s.act(a, func(*Act) bool {
			unlock, ok := h.tryLock(x.ID)
			if !ok {
				return false
			}
			defer unlock()
			if _, err := h.cfg.Store.DeleteSession(x.ID); err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					h.cfg.Log.Error("janitor: delete", "session", x.ID, "err", err)
				}
				return false
			}
			_ = h.cfg.RemoveAll(filepath.Join(h.cfg.DataDir, "sessions", x.ID))
			return true
		})
	}
	return nil
}

func (s *sweep) profileUnusedTrash(ws store.Workspace, d settings.Duration, open []store.Session) error {
	if d.Never() {
		return nil
	}
	h := s.h
	profiles, err := h.cfg.Store.Profiles(ws.ID, false)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		if !s.due(max(p.LastUsedAt, p.CreatedAt), d) || slices.ContainsFunc(open, func(x store.Session) bool { return x.ProfileID == p.ID && !s.closed[x.ID] }) {
			continue
		}
		a := Act{Rule: RuleProfileUnusedTrash, WorkspaceID: ws.ID, ProfileID: p.ID,
			Text: fmt.Sprintf("trashed profile %s (%s): no session used it for %s", strconv.Quote(p.Name), p.ID, d)}
		s.act(a, func(*Act) bool { return h.trashUnused(p.ID, s.now-time.Duration(d).Milliseconds()) })
	}
	return nil
}

// Under the open lock: no session opens on it meanwhile.
func (h *Host) trashUnused(id string, before int64) bool {
	h.openMu.Lock()
	defer h.openMu.Unlock()
	st := h.cfg.Store
	p, err := st.Profile(id)
	if err != nil || p.TrashedAt != 0 || h.purging[id] || max(p.LastUsedAt, p.CreatedAt) > before {
		return false
	}
	if _, err := st.SessionOnProfile(id); !errors.Is(err, store.ErrNotFound) {
		return false
	}
	return st.TrashProfile(id, h.now()) == nil
}

// A folder that stays held leaves it in the trash for the next run.
func (s *sweep) trashPurge(ws store.Workspace, d settings.Duration) error {
	if d.Never() {
		return nil
	}
	h := s.h
	trashed, err := h.cfg.Store.Profiles(ws.ID, true)
	if err != nil {
		return err
	}
	for _, p := range trashed {
		if !s.due(p.TrashedAt, d) {
			continue
		}
		a := Act{Rule: RuleTrashPurge, WorkspaceID: ws.ID, ProfileID: p.ID,
			Text: fmt.Sprintf("purged profile %s (%s): in the trash for %s", strconv.Quote(p.Name), p.ID, d)}
		if s.act(a, func(*Act) bool {
			if err := h.PurgeProfile(s.ctx, p.ID); err != nil {
				h.cfg.Log.Warn("janitor: purge", "profile", p.ID, "err", err)
				return false
			}
			return true
		}) {
			s.purged[p.ID] = true
		}
	}
	return nil
}

// profileCacheTrim removes Chrome's caches (ProfileCaches) of a profile at rest that is larger than
// the rule's size.
func (s *sweep) profileCacheTrim(ws store.Workspace, limit settings.Size, f folders) error {
	if limit.None() {
		return nil
	}
	for _, x := range f.resting {
		p, ok := f.profiles[x.ProfileID]
		if !ok {
			continue
		}
		e := s.size(p, f)
		if e.size <= int64(limit) || e.caches == 0 {
			continue
		}
		s.trim(RuleProfileCacheTrim, ws, x, SizeText(e.size)+", above "+limit.String(), e.caches)
	}
	return nil
}

func (s *sweep) diskQuota(ws store.Workspace, limit settings.Size, f folders) error {
	h := s.h
	h.mu.Lock()
	q, reached := h.janitor.quotas[ws.ID]
	h.mu.Unlock()
	if limit.None() {
		if reached {
			s.act(Act{Rule: RuleDiskQuota, WorkspaceID: ws.ID, Text: "new profiles allowed again: the workspace has no disk quota"},
				func(*Act) bool { return h.setQuota(ws.ID, nil) })
		}
		return nil
	}
	used := s.used(f) + h.statesSize(ws.ID, s.now)
	for _, x := range f.resting {
		if used <= int64(limit) {
			break
		}
		p, ok := f.profiles[x.ProfileID]
		if _, done := s.trimmed[x.ProfileID]; done || !ok {
			continue
		}
		e := s.size(p, f)
		if e.caches == 0 {
			continue
		}
		why := "the workspace uses " + SizeText(used) + " of " + limit.String()
		if freed, ok := s.trim(RuleDiskQuota, ws, x, why, e.caches); ok {
			used -= freed
		}
	}
	over := used > int64(limit)
	text := SizeText(used) + " of " + limit.String() + " in use"
	switch {
	case over && !reached:
		s.act(Act{Rule: RuleDiskQuota, WorkspaceID: ws.ID, Text: "new profiles stopped: " + text},
			func(*Act) bool {
				return h.setQuota(ws.ID, &Quota{WorkspaceID: ws.ID, Used: used, Limit: int64(limit), Since: s.now})
			})
	case over && s.do && (q.Used != used || q.Limit != int64(limit)):
		q.Used, q.Limit = used, int64(limit)
		h.setQuota(ws.ID, &q)
		h.cfg.OnChange()
	case !over && reached:
		s.act(Act{Rule: RuleDiskQuota, WorkspaceID: ws.ID, Text: "new profiles allowed again: " + text},
			func(*Act) bool { return h.setQuota(ws.ID, nil) })
	}
	return nil
}

func (s *sweep) used(f folders) int64 {
	var used int64
	for _, p := range f.profiles {
		used += s.size(p, f).size
		if !s.do {
			used -= s.trimmed[p.ID]
		}
	}
	return used
}

func (h *Host) setQuota(workspaceID string, q *Quota) bool {
	h.mu.Lock()
	if q == nil {
		delete(h.janitor.quotas, workspaceID)
	} else {
		h.janitor.quotas[workspaceID] = *q
	}
	h.mu.Unlock()
	return true
}

func (h *Host) profileDir(id string) string { return filepath.Join(h.cfg.DataDir, "profiles", id) }

func (h *Host) trimResting(sessionID, profileID string) (freed, left int64, ok bool) {
	unlock, ok := h.tryLock(sessionID)
	if !ok {
		return 0, 0, false
	}
	defer unlock()
	x, err := h.cfg.Store.Session(sessionID)
	if err != nil || x.State != store.StateHibernated || x.ProfileID != profileID {
		return 0, 0, false
	}
	dir := h.profileDir(profileID)
	for _, c := range ProfileCaches {
		path := filepath.Join(dir, filepath.FromSlash(c))
		before := dirSize(path)
		if before == 0 {
			continue
		}
		_ = h.cfg.RemoveAll(path)
		after := dirSize(path)
		freed += before - after
		left += after
	}
	return freed, left, true
}

// cacheSize is what Chrome's caches take in a profile folder.
func cacheSize(dir string) int64 {
	var n int64
	for _, c := range ProfileCaches {
		n += dirSize(filepath.Join(dir, filepath.FromSlash(c)))
	}
	return n
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

func SizeText(n int64) string {
	unit := func(u settings.Size, name string) string {
		return strconv.FormatFloat(float64(n)/float64(u), 'f', 1, 64) + name
	}
	switch {
	case n >= int64(settings.GB):
		return unit(settings.GB, "GB")
	case n >= int64(settings.MB):
		return unit(settings.MB, "MB")
	}
	return strconv.FormatInt((n+int64(settings.KB)-1)/int64(settings.KB), 10) + "KB"
}
