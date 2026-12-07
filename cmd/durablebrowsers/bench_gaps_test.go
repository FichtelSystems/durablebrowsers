package main

import (
	"strings"
	"testing"
)

func TestBenchHoldsRowsExceptKnownGaps(t *testing.T) {
	rows := benchRows(benchMeasured{
		Sessions: 30, HeldPrivate: 3 * gib, FivePrivate: gib, FiveLive: 5,
		Opens: ds(200), ColdOpens: ds(1500), Wakes: ds(900), WakesRestored: 1, Share: ds(2),
		Snapshots: ds(480), SnapshotTokens: 5000, Elements: 3000,
		IdlePrivate: 40 * mb, IdleSeen: true, CoreChars: 4 * 1900,
	})
	failures, known := holdRows(rows, map[int]int{6: 118})
	if len(failures) != 0 || len(known) != 1 || !strings.Contains(known[0], "#118") {
		t.Fatalf("a known gap: failures %v, known %v", failures, known)
	}
	if failures, known := holdRows(rows, nil); len(failures) != 1 || len(known) != 0 {
		t.Errorf("without the gap: failures %v, known %v", failures, known)
	}
	rows[2].Verdict = verdictOver
	rows[7].Verdict = verdictNone
	if failures, known := holdRows(rows, map[int]int{6: 118}); len(failures) != 2 || len(known) != 1 {
		t.Errorf("other rows: failures %v, known %v", failures, known)
	}
	rows[3].Verdict = verdictNone
	if failures, _ := holdRows(rows, map[int]int{6: 118}); len(failures) != 3 {
		t.Errorf("the cold open not measured: failures %v", failures)
	}
	rows[6].Verdict = verdictOK
	if _, known := holdRows(rows, map[int]int{6: 118}); len(known) != 0 {
		t.Errorf("a met budget logged as a gap: %v", known)
	}
	if benchKnownGaps[6] != 118 || len(benchKnownGaps) != 1 {
		t.Errorf("known gaps: %v", benchKnownGaps)
	}
}
