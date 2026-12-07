package host_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestJanitorDeletesOldReplays(t *testing.T) {
	b := setup(t, 2)
	at := b.clock.Now().UnixMilli()
	for _, id := range []string{"s_old", "s_saved", "s_newer"} {
		if err := b.st.AddStep(b.ws, store.Step{SessionID: id, N: 1, Tool: "browser_click", At: at, Before: "0001-b.jpg"}, 10); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(b.h.ReplayDir(id), "0001-b.jpg"), 10)
	}
	if err := b.st.SaveReplay("s_saved", at); err != nil {
		t.Fatal(err)
	}
	if err := b.st.AddStep(b.ws, store.Step{SessionID: "s_newer", N: 2, Tool: "browser_click", At: at + time.Hour.Milliseconds()}, 0); err != nil {
		t.Fatal(err)
	}

	b.later(14*day - time.Millisecond)
	if acts := b.run(); slices.Contains(rules(acts), host.RuleReplayDelete) {
		t.Fatalf("a replay deleted before its time: %+v", acts)
	}
	b.later(time.Millisecond)
	acts := b.run()
	if got := rules(acts); !slices.Equal(got, []string{host.RuleReplayDelete}) || acts[0].SessionID != "s_old" {
		t.Fatalf("the acts: %+v", acts)
	}
	b.lastJanitorEvent(host.RuleReplayDelete, "deleted the replay of s_old: nobody saved it and its last step was 14d ago")
	if exists(b.h.ReplayDir("s_old")) {
		t.Error("the old replay's folder is still there")
	}
	if _, err := b.st.Replay("s_old"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the old replay's row: %v", err)
	}
	if steps, _ := b.st.Steps("s_old", 0, 10); len(steps) != 0 {
		t.Errorf("the old replay's steps: %+v", steps)
	}
	for _, id := range []string{"s_saved", "s_newer"} {
		if _, err := b.st.Replay(id); err != nil || !exists(filepath.Join(b.h.ReplayDir(id), "0001-b.jpg")) {
			t.Errorf("%s was deleted: %v", id, err)
		}
	}
	b.later(time.Hour)
	plan, err := b.h.PlanJanitor()
	if err != nil || !slices.Equal(rules(plan), []string{host.RuleReplayDelete}) || plan[0].SessionID != "s_newer" {
		t.Fatalf("the plan: %+v %v", plan, err)
	}
	if _, err := b.st.Replay("s_newer"); err != nil {
		t.Errorf("a dry run deleted: %v", err)
	}
}
