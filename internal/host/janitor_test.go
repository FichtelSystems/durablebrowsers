package host_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const day = 24 * time.Hour

func (b *bench) run() []host.Act {
	b.t.Helper()
	acts, err := b.h.RunJanitor()
	if err != nil {
		b.t.Fatalf("janitor: %v", err)
	}
	return acts
}

func rules(acts []host.Act) []string {
	out := []string{}
	for _, a := range acts {
		out = append(out, a.Rule)
	}
	return out
}

func (b *bench) janitorEvents() []store.Event {
	b.t.Helper()
	all, _, err := b.st.EventPage(store.EventQuery{WorkspaceID: b.ws, Limit: store.MaxEventPage})
	if err != nil {
		b.t.Fatal(err)
	}
	var out []store.Event
	for _, e := range slices.Backward(all) {
		if e.Kind == store.EventJanitor {
			out = append(out, e)
		}
	}
	return out
}

func (b *bench) lastJanitorEvent(rule, text string) store.Event {
	b.t.Helper()
	evs := b.janitorEvents()
	if len(evs) == 0 {
		b.t.Fatalf("no event of the janitor; want one of %s", rule)
	}
	e := evs[len(evs)-1]
	if e.Rule != rule || e.Actor != "janitor" || !strings.Contains(e.Text, text) {
		b.t.Fatalf("the janitor's event: %+v, want rule %s with %q", e, rule, text)
	}
	return e
}

func (b *bench) profileDir(id string) string {
	b.t.Helper()
	dir := filepath.Join(host.DataDir(b.h), "profiles", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestJanitorRunsEveryMinute(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"hibernatedClose": "2m"}}`)
	x := b.asleep("a", "gitlab")
	b.h.StartJanitor()
	b.later(time.Minute)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Fatalf("after 1 min asleep: %s", state)
	}
	b.later(time.Minute - time.Millisecond)
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Fatalf("closed between two runs: %s", state)
	}
	b.later(time.Millisecond)
	if state, reason := b.state(x.ID); state != store.StateClosed || reason != "hibernated 2m without use" {
		t.Fatalf("after the run at 2 min: %s (%s)", state, reason)
	}
	b.lastJanitorEvent(host.RuleHibernatedClose, "closed "+x.ID+": hibernated 2m without use")
}

func TestHibernatedCloseAfterSevenDays(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	b.later(7*day - time.Millisecond)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts before 7 d: %+v", acts)
	}
	if state, _ := b.state(x.ID); state != store.StateHibernated {
		t.Fatalf("before 7 d: %s", state)
	}
	b.later(time.Millisecond)
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleHibernatedClose}) || acts[0].SessionID != x.ID {
		t.Fatalf("acts at 7 d: %+v", acts)
	}
	if state, _ := b.state(x.ID); state != store.StateClosed {
		t.Fatalf("at 7 d: %s", state)
	}
	e := b.lastJanitorEvent(host.RuleHibernatedClose, "closed "+x.ID+": hibernated 7d without use")
	if e.SessionID != x.ID {
		t.Errorf("the event is of %q", e.SessionID)
	}
	if e.At != b.clock.Now().UnixMilli() {
		t.Errorf("the event is at %d, the host's clock at %d", e.At, b.clock.Now().UnixMilli())
	}
	evs, _ := b.st.Events(x.ID, 1)
	if len(evs) != 1 || evs[0].Kind != store.EventJanitor {
		t.Errorf("the close left another event after the janitor's: %+v", evs)
	}
	if acts := b.run(); len(acts) != 0 {
		t.Errorf("a second run acts again: %+v", acts)
	}
}

// A session a caller put to sleep with keep is never closed by the janitor; one the daemon put to
// sleep is.
func TestKeptSessionIsNotClosed(t *testing.T) {
	b := setup(t, 4)
	kept := b.open("a", "gitlab")
	if err := b.h.CloseBy(host.Everywhere(), kept.ID, true, "closed by a", store.Actor{KeyID: "k_a", Client: "a"}); err != nil {
		t.Fatal(err)
	}
	if !b.session(kept.ID).Keep {
		t.Fatal("a close with keep by a caller did not mark it kept")
	}
	idle := b.asleep("b", "shop")
	if b.session(idle.ID).Keep {
		t.Fatal("the daemon's own sleep marked a session kept")
	}
	b.later(30 * day)
	if acts := b.run(); len(acts) != 1 || acts[0].SessionID != idle.ID {
		t.Fatalf("acts: %+v", acts)
	}
	if state, _ := b.state(kept.ID); state != store.StateHibernated {
		t.Errorf("the kept session: %s", state)
	}
	if seen := b.call(kept.ID); !seen.Woke {
		t.Errorf("the kept session did not wake: %+v", seen)
	}
}

// A live session is never touched, whatever the rules say: not closed, its profile not trashed, its
// caches not trimmed.
func TestLiveSessionIsNeverTouched(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"idleHibernate": "60d", "hibernatedClose": "1m", "profileUnusedTrash": "1m", "profileCacheTrim": "1KB"}}`)
	x := b.open("a", "gitlab")
	dir := b.profileDir(x.ProfileID)
	cache := filepath.Join(dir, "Default", "Cache", "Cache_Data", "data_1")
	write(t, cache, 64<<10)
	b.later(30 * day)
	for _, a := range b.run() {
		if a.SessionID == x.ID || a.ProfileID == x.ProfileID {
			t.Errorf("an act on the live session: %+v", a)
		}
	}
	if state, _ := b.state(x.ID); state != store.StateLive {
		t.Errorf("the live session: %s", state)
	}
	if p, _ := b.st.Profile(x.ProfileID); p.TrashedAt != 0 {
		t.Error("the live session's profile went to the trash")
	}
	if !exists(cache) {
		t.Error("the live session's caches were trimmed")
	}

	y := b.asleep("b", "shop")
	b.later(day)
	started := make(chan struct{})
	release := make(chan struct{})
	b.setBefore(func(string) error {
		close(started)
		<-release
		return nil
	})
	woke := make(chan struct{})
	go func() {
		defer close(woke)
		b.call(y.ID)
	}()
	<-started
	for _, a := range b.run() {
		if a.SessionID == y.ID || a.ProfileID == y.ProfileID {
			t.Errorf("an act on a session a call holds: %+v", a)
		}
	}
	close(release)
	<-woke
	if state, _ := b.state(y.ID); state != store.StateLive {
		t.Errorf("the woken session: %s", state)
	}
}

func TestClosedDeleteAfterThirtyDays(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(host.DataDir(b.h), "sessions", x.ID)
	write(t, filepath.Join(folder, "left.txt"), 10)
	b.later(30*day - time.Millisecond)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts before 30 d: %+v", acts)
	}
	if _, err := b.st.Session(x.ID); err != nil {
		t.Fatalf("deleted before 30 d: %v", err)
	}
	b.later(time.Millisecond)
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleClosedDelete}) {
		t.Fatalf("acts at 30 d: %+v", acts)
	}
	if _, err := b.st.Session(x.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the record stays: %v", err)
	}
	if exists(folder) {
		t.Error("the session's folder stays")
	}
	evs, _ := b.st.Events(x.ID, 10)
	if len(evs) != 1 || evs[0].Rule != host.RuleClosedDelete || evs[0].Text != "deleted "+x.ID+": closed 30d ago" {
		t.Errorf("what stays of its log: %+v", evs)
	}
}

// profileUnusedTrash ("never" by default) puts a profile no session used for its time in the trash;
// one that a session has open stays.
func TestProfileUnusedTrash(t *testing.T) {
	b := setup(t, 4)
	unused, err := b.st.EnsureProfile(b.ws, "old")
	if err != nil {
		t.Fatal(err)
	}
	b.later(400 * day)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts with the rule at never: %+v", acts)
	}
	b.set(`{"retention": {"profileUnusedTrash": "3d", "hibernatedClose": "never"}}`)
	held := b.asleep("a", "held")
	b.later(3*day - time.Millisecond)
	if acts := b.run(); len(acts) != 1 || acts[0].ProfileID != unused.ID {
		t.Fatalf("acts before the held profile's 3 d: %+v", acts)
	}
	b.lastJanitorEvent(host.RuleProfileUnusedTrash, `trashed profile "old" (`+unused.ID+`): no session used it for 3d`)
	if p, _ := b.st.Profile(unused.ID); p.TrashedAt == 0 {
		t.Error("the unused profile is not in the trash")
	}
	b.later(time.Hour)
	if acts := b.run(); len(acts) != 0 {
		t.Errorf("acts on a profile a sleeping session has: %+v", acts)
	}
	if p, _ := b.st.Profile(held.ProfileID); p.TrashedAt != 0 {
		t.Error("a profile with a session went to the trash")
	}
}

func TestProfileUnusedTrashWaitsItsTime(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"profileUnusedTrash": "3d"}}`)
	x := b.open("a", "shop")
	if err := b.h.Close(host.Everywhere(), x.ID, false, "done"); err != nil {
		t.Fatal(err)
	}
	p, _ := b.st.Profile(x.ProfileID)
	used := time.UnixMilli(max(p.LastUsedAt, p.CreatedAt))
	b.later(used.Add(3*day - time.Millisecond).Sub(b.clock.Now()))
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts 3 d less a moment after the last use: %+v", acts)
	}
	b.later(time.Millisecond)
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleProfileUnusedTrash}) {
		t.Fatalf("acts 3 d after the last use: %+v", acts)
	}
}

func TestTrashPurgeAfterSevenDays(t *testing.T) {
	b := setup(t, 4)
	p, err := b.st.EnsureProfile(b.ws, "shop")
	if err != nil {
		t.Fatal(err)
	}
	dir := b.profileDir(p.ID)
	write(t, filepath.Join(dir, "Default", "Network", "Cookies"), 100)
	if err := b.h.TrashProfile(p.ID, "by the owner"); err != nil {
		t.Fatal(err)
	}
	b.later(7*day - time.Millisecond)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts before 7 d: %+v", acts)
	}
	b.later(time.Millisecond)
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleTrashPurge}) {
		t.Fatalf("acts at 7 d: %+v", acts)
	}
	if exists(dir) {
		t.Error("the folder stays")
	}
	if _, err := b.st.Profile(p.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the record stays: %v", err)
	}
	b.lastJanitorEvent(host.RuleTrashPurge, `purged profile "shop" (`+p.ID+`): in the trash for 7d`)
}

// chromeProfile writes a fake profile folder with Chrome's own file names: caches of 8 KB each, and
// the cookies and storage it must keep.
func chromeProfile(t *testing.T, dir string, extra int) (caches, kept []string) {
	t.Helper()
	caches = []string{
		"Default/Cache/Cache_Data/data_0",
		"Default/Cache/Cache_Data/f_000001",
		"Default/Code Cache/js/index-dir/the-real-index",
		"Default/Code Cache/wasm/index",
		"Default/GPUCache/data_1",
		"Default/DawnGraphiteCache/data_0",
		"Default/DawnWebGPUCache/index",
		"GrShaderCache/data_0",
		"GraphiteDawnCache/data_0",
		"ShaderCache/data_0",
		"component_crx_cache/abc.crx3",
	}
	kept = []string{
		"Local State",
		"Default/Preferences",
		"Default/Secure Preferences",
		"Default/Network/Cookies",
		"Default/Network/Cookies-journal",
		"Default/Login Data",
		"Default/Web Data",
		"Default/History",
		"Default/Local Storage/leveldb/000003.log",
		"Default/Session Storage/000003.log",
		"Default/IndexedDB/https_a.test_0.indexeddb.leveldb/000003.log",
		"Default/Service Worker/CacheStorage/abc/index",
		"Default/Service Worker/Database/000003.log",
		"Default/Service Worker/ScriptCache/index",
		"Default/blob_storage/abc/1",
		"Default/WebStorage/1/CacheStorage/index",
	}
	for _, c := range caches {
		write(t, filepath.Join(dir, filepath.FromSlash(c)), 8<<10)
	}
	for _, k := range kept {
		write(t, filepath.Join(dir, filepath.FromSlash(k)), 100)
	}
	if extra > 0 {
		write(t, filepath.Join(dir, "Default", "IndexedDB", "big.leveldb", "000005.ldb"), extra)
	}
	return caches, kept
}

// profileCacheTrim takes Chrome's caches of a sleeping profile above its size, and nothing else: its
// cookies and storage stay.
func TestProfileCacheTrimKeepsCookiesAndStorage(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	dir := b.profileDir(x.ProfileID)
	caches, kept := chromeProfile(t, dir, 0)
	b.set(`{"retention": {"profileCacheTrim": "1MB"}}`)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts below the size: %+v", acts)
	}
	b.set(`{"retention": {"profileCacheTrim": "64KB"}}`)
	plan, err := b.h.PlanJanitor()
	if err != nil || !slices.Equal(rules(plan), []string{host.RuleProfileCacheTrim}) {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if !exists(filepath.Join(dir, filepath.FromSlash(caches[0]))) {
		t.Fatal("the plan removed a cache")
	}
	acts := b.run()
	if !slices.Equal(rules(acts), []string{host.RuleProfileCacheTrim}) || acts[0].Text != plan[0].Text {
		t.Fatalf("acts above the size: %+v, the plan said %+v", acts, plan)
	}
	for _, c := range caches {
		if exists(filepath.Join(dir, filepath.FromSlash(c))) {
			t.Errorf("a cache stays: %s", c)
		}
	}
	for _, k := range kept {
		if !exists(filepath.Join(dir, filepath.FromSlash(k))) {
			t.Errorf("trimmed what must stay: %s", k)
		}
	}
	b.lastJanitorEvent(host.RuleProfileCacheTrim, "88KB of caches removed")
	if acts := b.run(); len(acts) != 0 {
		t.Errorf("a second run acts again: %+v", acts)
	}
	if seen := b.call(x.ID); !seen.Woke {
		t.Errorf("the trimmed session did not wake: %+v", seen)
	}
}

func TestDiskQuotaStopsNewProfiles(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	dir := b.profileDir(x.ProfileID)
	caches, _ := chromeProfile(t, dir, 2<<20)
	b.set(`{"retention": {"diskQuota": "1MB"}}`)
	if err := b.h.QuotaReached(b.ws); err != nil {
		t.Fatalf("a quota before any run: %v", err)
	}
	acts := b.run()
	if !slices.Equal(rules(acts), []string{host.RuleDiskQuota, host.RuleDiskQuota}) {
		t.Fatalf("acts above the quota: %+v", acts)
	}
	if exists(filepath.Join(dir, filepath.FromSlash(caches[0]))) {
		t.Error("the caches stay above the quota")
	}
	b.lastJanitorEvent(host.RuleDiskQuota, "new profiles stopped: 2.0MB of 1MB in use")
	if err := b.h.QuotaReached(b.ws); !errors.Is(err, host.ErrQuota) || !strings.Contains(err.Error(), "2.0MB of 1MB") {
		t.Fatalf("quota reached: %v", err)
	}
	if q := b.h.Quotas(); len(q) != 1 || q[0].WorkspaceID != b.ws || q[0].UsedText() != "2.0MB" || q[0].LimitText() != "1MB" {
		t.Errorf("quotas: %+v", q)
	}
	_, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_b", Client: "b", Profile: "new"})
	if !errors.Is(err, host.ErrQuota) {
		t.Errorf("a new profile above the quota: %v", err)
	}
	if _, err := b.st.ProfileByName(b.ws, "new"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the refused profile was made: %v", err)
	}
	if _, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_a", Client: "a", Profile: "gitlab"}); err != nil {
		t.Errorf("a profile that exists above the quota: %v", err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	if acts := b.run(); len(acts) != 0 {
		t.Errorf("a second run above the quota acts again: %+v", acts)
	}
	b.later(time.Second)
	b.call(x.ID)
	if err := os.RemoveAll(filepath.Join(dir, "Default", "IndexedDB", "big.leveldb")); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleDiskQuota}) || !strings.HasPrefix(acts[0].Text, "new profiles allowed again") {
		t.Fatalf("acts below the quota: %+v", acts)
	}
	if err := b.h.QuotaReached(b.ws); err != nil || len(b.h.Quotas()) != 0 {
		t.Errorf("below the quota: %v %+v", err, b.h.Quotas())
	}
}

func TestSizesAtRestAreWalkedOnce(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"diskQuota": "10GB", "idleHibernate": "60d"}}`)
	x := b.asleep("a", "gitlab")
	chromeProfile(t, b.profileDir(x.ProfileID), 0)
	if _, err := b.st.EnsureProfile(b.ws, "idle"); err != nil {
		t.Fatal(err)
	}
	trashed, err := b.st.EnsureProfile(b.ws, "old")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.h.TrashProfile(trashed.ID, "by the owner"); err != nil {
		t.Fatal(err)
	}
	var walked []string
	defer host.SetProfileWalked(func(id string) { walked = append(walked, id) })()
	b.run()
	if len(walked) != 3 {
		t.Fatalf("the first run walked %v, want the 3 profiles", walked)
	}
	walked = nil
	b.later(time.Minute)
	b.run()
	if len(walked) != 0 {
		t.Errorf("a second run with nothing changed walked %v", walked)
	}
	b.later(time.Second)
	b.call(x.ID)
	b.run()
	b.run()
	if len(walked) != 2 || walked[0] != x.ProfileID || walked[1] != x.ProfileID {
		t.Errorf("two runs with the session live walked %v, want its profile twice", walked)
	}
	walked = nil
	if err := b.h.Close(host.Everywhere(), x.ID, true, "paused"); err != nil {
		t.Fatal(err)
	}
	b.run()
	b.run()
	if len(walked) != 1 || walked[0] != x.ProfileID {
		t.Errorf("two runs after it slept again walked %v, want its profile once", walked)
	}
}

func TestPartialTrimIsTriedAgain(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	dir := b.profileDir(x.ProfileID)
	chromeProfile(t, dir, 0)
	b.set(`{"retention": {"profileCacheTrim": "1KB"}}`)
	held := filepath.Join(dir, "GrShaderCache")
	b.h.SetRemoveAll(func(path string) error {
		if path == held {
			return errors.New("held")
		}
		return os.RemoveAll(path)
	})
	acts := b.run()
	if len(acts) != 1 || !strings.HasSuffix(acts[0].Text, "; 80KB of caches removed") {
		t.Fatalf("the partial trim: %+v", acts)
	}
	b.lastJanitorEvent(host.RuleProfileCacheTrim, "; 80KB of caches removed")
	b.h.SetRemoveAll(nil)
	acts = b.run()
	if len(acts) != 1 || !strings.HasSuffix(acts[0].Text, "; 8KB of caches removed") || exists(held) {
		t.Fatalf("the next run: %+v", acts)
	}
	if acts := b.run(); len(acts) != 0 {
		t.Errorf("a run after a whole trim: %+v", acts)
	}
}

func TestOpenWhileTheJanitorClosesTheSession(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	b.later(8 * day)
	once := false
	defer host.SetOpenResolved(func(id string) {
		if once || id != x.ID {
			return
		}
		once = true
		if acts := b.run(); len(acts) != 1 || acts[0].SessionID != x.ID {
			t.Errorf("the janitor between the look and the call: %+v", acts)
		}
	})()
	o, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_a", Client: "a", Profile: "gitlab"})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !once || o.ID == x.ID || o.ProfileID != x.ProfileID || o.State != store.StateLive {
		t.Errorf("opened %+v, the closed one was %s", o.Session, x.ID)
	}
}

func TestJanitorLeavesADeletedWorkspaceAlone(t *testing.T) {
	b := setup(t, 4)
	other, err := b.st.CreateWorkspace("gone", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.st.EnsureProfile(other.ID, "shop")
	if err != nil {
		t.Fatal(err)
	}
	dir := b.profileDir(p.ID)
	x, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: other.ID, KeyID: "k_a", Client: "a", New: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.h.DeleteWorkspace(other.ID, "by the owner"); err != nil {
		t.Fatal(err)
	}
	b.later(60 * day)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts on a deleted workspace: %+v", acts)
	}
	if got, err := b.st.Profile(p.ID); err != nil || got.TrashedAt == 0 || !exists(dir) {
		t.Errorf("the deleted workspace's profile: %+v %v, folder there %v", got, err, exists(dir))
	}
	if _, err := b.st.Session(x.ID); err != nil {
		t.Errorf("the deleted workspace's closed session: %v", err)
	}
}

func TestPlanChangesNothing(t *testing.T) {
	b := setup(t, 4)
	x := b.asleep("a", "gitlab")
	b.later(8 * day)
	plan, err := b.h.PlanJanitor()
	if err != nil || len(plan) != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if state, _ := b.state(x.ID); state != store.StateHibernated || len(b.janitorEvents()) != 0 {
		t.Fatalf("the plan acted: %s, %+v", state, b.janitorEvents())
	}
	if acts := b.run(); len(acts) != 1 || acts[0] != plan[0] {
		t.Errorf("the run did %+v, the plan said %+v", acts, plan)
	}
}

func TestSizeText(t *testing.T) {
	for n, want := range map[int64]string{0: "0KB", 1: "1KB", 1500: "2KB", 5 << 20: "5.0MB", 10944 << 20: "10.7GB"} {
		if got := host.SizeText(n); got != want {
			t.Errorf("SizeText(%d) = %q, want %q", n, got, want)
		}
	}
}
