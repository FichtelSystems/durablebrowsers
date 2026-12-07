package host_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func (b *bench) exportFile(workspaceID, name string, size int) string {
	b.t.Helper()
	path := filepath.Join(b.h.StatesDir(workspaceID), name)
	write(b.t, path, size)
	if err := os.Chtimes(path, b.clock.Now(), b.clock.Now()); err != nil {
		b.t.Fatal(err)
	}
	return path
}

func TestJanitorDeletesOldStates(t *testing.T) {
	b := setup(t, 4)
	old := b.exportFile(b.ws, "state-aaaaaaaaaa.json", 10)
	b.later(6 * day)
	fresh := b.exportFile(b.ws, "state-bbbbbbbbbb.json", 10)
	if acts := b.run(); len(acts) != 0 {
		t.Fatalf("acts at six days: %+v", acts)
	}
	b.later(2 * day)
	acts, err := b.h.PlanJanitor()
	if err != nil || !slices.Equal(rules(acts), []string{host.RuleStateDelete}) || !exists(old) {
		t.Fatalf("the plan: %+v %v; old file there %v", acts, err, exists(old))
	}
	if acts := b.run(); !slices.Equal(rules(acts), []string{host.RuleStateDelete}) {
		t.Fatalf("acts at eight days: %+v", acts)
	}
	b.lastJanitorEvent(host.RuleStateDelete, "deleted 1 exported states: older than 7d")
	if exists(old) || !exists(fresh) {
		t.Errorf("old file there %v, fresh file there %v", exists(old), exists(fresh))
	}
}

func TestDeletingAWorkspaceDeletesItsStates(t *testing.T) {
	b := setup(t, 4)
	other, err := b.st.CreateWorkspace("gone", "")
	if err != nil {
		t.Fatal(err)
	}
	gone := b.exportFile(other.ID, "state-aaaaaaaaaa.json", 10)
	kept := b.exportFile(b.ws, "state-aaaaaaaaaa.json", 10)
	if err := b.h.DeleteWorkspace(other.ID, "by the owner"); err != nil {
		t.Fatal(err)
	}
	if exists(gone) || exists(filepath.Dir(gone)) || !exists(kept) {
		t.Errorf("the deleted workspace's state there %v, the other's %v", exists(gone), exists(kept))
	}
}

func TestStatesCountForTheQuota(t *testing.T) {
	b := setup(t, 4)
	b.set(`{"retention": {"diskQuota": "1MB"}}`)
	b.exportFile(b.ws, "state-aaaaaaaaaa.json", 2<<20)
	acts := b.run()
	if !slices.Equal(rules(acts), []string{host.RuleDiskQuota}) || !strings.HasPrefix(acts[0].Text, "new profiles stopped: 2.0MB of 1MB") {
		t.Fatalf("acts with 2 MB of exports over a 1 MB quota: %+v", acts)
	}
	b.later(8*day + time.Minute)
	if acts := b.run(); !slices.Contains(rules(acts), host.RuleStateDelete) || !slices.Contains(rules(acts), host.RuleDiskQuota) {
		t.Errorf("acts after a week: %+v", acts)
	}
	if err := b.h.QuotaReached(b.ws); err != nil {
		t.Errorf("the quota after the exports went: %v", err)
	}
}
