package main

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	mb  = 1 << 20
	gib = 1 << 30
)

func planBudgets(t *testing.T) [][2]string {
	t.Helper()
	data, err := os.ReadFile("../../docs/budgets.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "# Budgets\n")
	if !ok {
		t.Fatal("docs/budgets.md has no Budgets section")
	}
	var rows [][2]string
	for line := range strings.SplitSeq(rest, "\n") {
		if strings.HasPrefix(line, "# ") {
			break
		}
		if !strings.HasPrefix(line, "|") || strings.HasPrefix(line, "|---") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) != 2 {
			t.Fatalf("a row of the budget table with %d cells: %s", len(cells), line)
		}
		rows = append(rows, [2]string{strings.TrimSpace(cells[0]), strings.TrimSpace(cells[1])})
	}
	return rows[1:]
}

func TestBenchHasARowForEveryBudgetOfThePlan(t *testing.T) {
	plan := planBudgets(t)
	rows := benchRows(benchMeasured{})
	if len(plan) != len(benchBudgets) || len(plan) != len(rows) {
		t.Fatalf("the plan has %d budgets, the bench %d, its table %d rows", len(plan), len(benchBudgets), len(rows))
	}
	for i, p := range plan {
		if rows[i].What != p[0] || rows[i].Budget != p[1] {
			t.Errorf("row %d: the plan says %q / %q, the bench %q / %q", i, p[0], p[1], rows[i].What, rows[i].Budget)
		}
	}
}

func ds(ms ...int) []time.Duration {
	var out []time.Duration
	for _, m := range ms {
		out = append(out, time.Duration(m)*time.Millisecond)
	}
	return out
}

func verdicts(rows []benchRow) []string {
	var v []string
	for _, r := range rows {
		v = append(v, r.Verdict)
	}
	return v
}

func TestBenchSaysWhatItDidNotMeasure(t *testing.T) {
	for i, r := range benchRows(benchMeasured{}) {
		if r.Verdict != verdictNone {
			t.Errorf("row %d (%s) with nothing measured: %q", i, r.What, r.Verdict)
		}
	}
	if over := overBudget(benchRows(benchMeasured{})); len(over) != 0 {
		t.Errorf("nothing measured is over: %v", over)
	}
}

func TestBenchHoldsMeasurementsAgainstTheBudgets(t *testing.T) {
	good := benchMeasured{
		Sessions: 30, HeldPrivate: 3 * gib, HeldProcs: 90, HeldInUse: 10,
		FivePrivate: gib, FiveLive: 5,
		Opens: ds(200, 250, 280), ColdOpens: ds(900, 1200, 4000),
		Wakes: ds(900, 1000, 1100), WakesRestored: 3,
		Share:     ds(2, 3, 4),
		Snapshots: ds(90, 100, 110), SnapshotShares: ds(20, 30, 40), SnapshotTokens: 5900, Elements: 3000,
		IdlePrivate: 40 * mb, IdleCPU: 0.001, IdleSeen: true,
		CoreChars: 4 * 1900,
	}
	rows := benchRows(good)
	// The cold open has no budget: it is stated, never over.
	want := []string{"ok", "ok", "ok", "n/a: no budget", "ok", "ok", "ok", "ok", "not measured", "not measured", "ok"}
	for i, v := range verdicts(rows) {
		if v != want[i] {
			t.Errorf("row %d (%s): %q, want %q: %s", i, rows[i].What, v, want[i], rows[i].Measured)
		}
	}

	over := map[int]func(m *benchMeasured){
		0:  func(m *benchMeasured) { m.HeldPrivate = 4 * gib },
		1:  func(m *benchMeasured) { m.FivePrivate = 2 * gib },
		2:  func(m *benchMeasured) { m.Opens = ds(100, 300, 900) },
		4:  func(m *benchMeasured) { m.Wakes = ds(900, 1500, 2000) },
		5:  func(m *benchMeasured) { m.Share = ds(2, 10, 40) },
		6:  func(m *benchMeasured) { m.SnapshotShares = ds(50, 60, 70) },
		7:  func(m *benchMeasured) { m.IdlePrivate = 60 * mb },
		10: func(m *benchMeasured) { m.CoreChars = 4 * 2000 },
	}
	for row, bad := range over {
		m := good
		bad(&m)
		got := verdicts(benchRows(m))
		for i := range got {
			wantV := want[i]
			if i == row {
				wantV = verdictOver
			}
			if got[i] != wantV {
				t.Errorf("row %d made bad: row %d is %q, want %q", row, i, got[i], wantV)
			}
		}
	}
	for name, bad := range map[string]func(m *benchMeasured){
		"paged longer":  func(m *benchMeasured) { m.SnapshotTokens = 6001 },
		"wake restored": func(m *benchMeasured) { m.WakesRestored = 2 },
		"idle cpu":      func(m *benchMeasured) { m.IdleCPU = 0.05 },
	} {
		m := good
		bad(&m)
		if got := overBudget(benchRows(m)); len(got) != 1 {
			t.Errorf("%s: over is %v, want one row", name, got)
		}
	}
}

func TestBenchJudgesNothingOnTheWrongNumberOfSessions(t *testing.T) {
	rows := benchRows(benchMeasured{Sessions: 3, HeldPrivate: 100 * gib, FivePrivate: 100 * gib, FiveLive: 3})
	for _, i := range []int{0, 1} {
		if !strings.HasPrefix(rows[i].Verdict, verdictNA) {
			t.Errorf("row %d on three sessions: %q", i, rows[i].Verdict)
		}
	}
	if len(overBudget(rows)) != 0 {
		t.Errorf("rows over on three sessions: %v", overBudget(rows))
	}
}

func TestBenchPrintsTheTable(t *testing.T) {
	var out bytes.Buffer
	renderBench(&out, benchRows(benchMeasured{Sessions: 30, Opens: ds(200, 250, 280)}))
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != len(benchBudgets)+1 {
		t.Fatalf("%d lines for %d budgets:\n%s", len(lines), len(benchBudgets), out.String())
	}
	if !strings.HasPrefix(lines[0], "WHAT") || !strings.Contains(lines[0], "VERDICT") {
		t.Errorf("the header: %q", lines[0])
	}
	for i, b := range benchBudgets {
		if !strings.Contains(lines[i+1], b.What) || !strings.Contains(lines[i+1], b.Budget) {
			t.Errorf("line %d lacks its budget %q: %q", i+1, b.What, lines[i+1])
		}
	}
	if !strings.Contains(lines[3], "median 250 ms, longest 280 ms, of 3") || !strings.HasSuffix(lines[3], verdictOK) {
		t.Errorf("the ephemeral open: %q", lines[3])
	}
}

func TestBenchMedianAndShare(t *testing.T) {
	if median(nil) != 0 || median(ds(5, 1, 9)) != 5*time.Millisecond || median(ds(4, 1, 2, 9)) != 4*time.Millisecond {
		t.Errorf("median: %s %s", median(ds(5, 1, 9)), median(ds(4, 1, 2, 9)))
	}
	h := http.Header{"Server-Timing": {"daemon;dur=3.25, browser;dur=41.50"}}
	if got, ok := serverTimingShare(h); !ok || got != 3250*time.Microsecond {
		t.Errorf("share: %s %v", got, ok)
	}
	for _, bad := range []string{"", "browser;dur=4", "daemon;dur=x"} {
		if _, ok := serverTimingShare(http.Header{"Server-Timing": {bad}}); ok {
			t.Errorf("a share out of %q", bad)
		}
	}
}

func TestBenchRefusesWhatItWillNotMeasure(t *testing.T) {
	for _, n := range []string{"0", "-1", "500"} {
		if err := benchCommand([]string{"--sessions", n}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "--sessions") {
			t.Errorf("--sessions %s: %v", n, err)
		}
	}
}
