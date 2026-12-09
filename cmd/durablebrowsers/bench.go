package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

var benchBudgets = []struct{ What, Budget string }{
	{"30 sessions held by 30 clients, 10 of them in use", "under 4 GB for all browsers"},
	{"Five live browsers with profiles (M1's proof)", "under 2 GB private working set for all their processes"},
	{"Open an ephemeral session, warm (a browser kept ready)", "under 300 ms"},
	{"Open an ephemeral session, cold (warm browser off: a browser starts for it)", "none: stated beside the warm one"},
	{"Wake a hibernated profile session", "under 1.5 s to the restored page"},
	{"The daemon's own share of a tool call", "under 10 ms"},
	{"Snapshot of a page with 3000 elements", "the daemon's part under 50 ms (Chrome's tree read stated beside it), paged at 6000 tokens"},
	{"The daemon idle, no session live", "under 60 MB, no CPU"},
	{"The app with 30 tiles of still pages", "under 3 % of one core"},
	{"The focused pane", "60 frames a second, under 100 ms from input to picture"},
	{"The `core` tool list", "under 2000 tokens as a client receives it (`TestCoreListOnTheWire`)"},
}

const (
	budgetHeld       = 4 << 30
	budgetHeldFor    = 30
	budgetFive       = 2 << 30
	budgetOpen       = 300 * time.Millisecond
	budgetWake       = 1500 * time.Millisecond
	budgetShare      = 10 * time.Millisecond
	budgetSnapshot   = 50 * time.Millisecond
	budgetPageToken  = 6000
	budgetIdle       = 60 << 20
	budgetIdleCPU    = 0.01
	budgetCoreTokens = 2000
	// charsPerToken is the rule of thumb of every token count of this repository.
	charsPerToken = 4
)

const (
	verdictOK   = "ok"
	verdictOver = "OVER"
	verdictNA   = "n/a"
	verdictNone = "not measured"
)

const liveFive = 5

type benchMeasured struct {
	Sessions int

	// Held: the private working set of every browser process with all sessions live, and how many of the
	// sessions were in use.
	HeldPrivate uint64
	HeldProcs   int
	HeldInUse   int

	FivePrivate uint64
	FiveLive    int

	Opens         []time.Duration
	ColdOpens     []time.Duration
	Wakes         []time.Duration
	WakesRestored int

	Share []time.Duration

	Snapshots      []time.Duration
	SnapshotShares []time.Duration // the daemon's part of each: the rest is Chrome reading its tree
	SnapshotTokens int             // the longest answer, in tokens
	Elements       int

	IdlePrivate uint64
	IdleCPU     float64
	IdleSeen    bool

	CoreChars int
}

type benchRow struct {
	What, Budget, Measured, Verdict string
}

func median(ds []time.Duration) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[len(s)/2]
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.0f ms", float64(d)/float64(time.Millisecond))
}

func ms1(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d)/float64(time.Millisecond))
}

func gbOf(n uint64) string { return fmt.Sprintf("%.2f GB", float64(n)/(1<<30)) }
func mbOf(n uint64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// benchRows holds the measurements against the budgets: one row for each line of benchBudgets, in its
// order.
func benchRows(m benchMeasured) []benchRow {
	rows := make([]benchRow, len(benchBudgets))
	for i, b := range benchBudgets {
		rows[i] = benchRow{What: b.What, Budget: b.Budget, Measured: "-", Verdict: verdictNone}
	}
	set := func(i int, measured, verdict string) {
		rows[i].Measured, rows[i].Verdict = measured, verdict
	}
	verdict := func(ok bool) string {
		if ok {
			return verdictOK
		}
		return verdictOver
	}

	if m.HeldPrivate > 0 {
		text := fmt.Sprintf("%s private for %d sessions (%d in use, %d processes)", gbOf(m.HeldPrivate), m.Sessions, m.HeldInUse, m.HeldProcs)
		if m.Sessions == budgetHeldFor {
			set(0, text, verdict(m.HeldPrivate < budgetHeld))
		} else {
			set(0, text, verdictNA+": the budget is for 30 sessions")
		}
	}
	if m.FivePrivate > 0 {
		text := fmt.Sprintf("%s private for %d live", gbOf(m.FivePrivate), m.FiveLive)
		if m.FiveLive == liveFive {
			set(1, text, verdict(m.FivePrivate < budgetFive))
		} else {
			set(1, text, verdictNA+": needs 5 sessions")
		}
	}
	if len(m.Opens) > 0 {
		set(2, fmt.Sprintf("median %s, longest %s, of %d", ms(median(m.Opens)), ms(slices.Max(m.Opens)), len(m.Opens)),
			verdict(median(m.Opens) < budgetOpen))
	}
	if len(m.ColdOpens) > 0 {
		set(3, fmt.Sprintf("median %s, longest %s, of %d", ms(median(m.ColdOpens)), ms(slices.Max(m.ColdOpens)), len(m.ColdOpens)),
			verdictNA+": no budget")
	}
	// 4: wake, judged on the median, and every wake must show its page.
	if len(m.Wakes) > 0 {
		text := fmt.Sprintf("median %s, longest %s, of %d; %d of them with the page restored", ms(median(m.Wakes)), ms(slices.Max(m.Wakes)), len(m.Wakes), m.WakesRestored)
		set(4, text, verdict(median(m.Wakes) < budgetWake && m.WakesRestored == len(m.Wakes)))
	}
	if len(m.Share) > 0 {
		set(5, fmt.Sprintf("median %s, longest %s, of %d calls", ms1(median(m.Share)), ms1(slices.Max(m.Share)), len(m.Share)),
			verdict(median(m.Share) < budgetShare))
	}
	if len(m.Snapshots) > 0 {
		share := time.Duration(0)
		if len(m.SnapshotShares) > 0 {
			share = median(m.SnapshotShares)
		}
		set(6, fmt.Sprintf("daemon median %s, whole call median %s, of %d; answer about %d tokens (%d elements)", ms1(share), ms(median(m.Snapshots)), len(m.Snapshots), m.SnapshotTokens, m.Elements),
			verdict(len(m.SnapshotShares) > 0 && share < budgetSnapshot && m.SnapshotTokens <= budgetPageToken))
	}
	if m.IdleSeen {
		set(7, fmt.Sprintf("%s private, %.2f %% of one core", mbOf(m.IdlePrivate), m.IdleCPU*100),
			verdict(m.IdlePrivate < budgetIdle && m.IdleCPU < budgetIdleCPU))
	}
	set(8, "the page's own: not measured here", verdictNone)
	set(9, "the page's own: not measured here", verdictNone)
	if m.CoreChars > 0 {
		tokens := m.CoreChars / charsPerToken
		set(10, fmt.Sprintf("about %d tokens", tokens), verdict(tokens < budgetCoreTokens))
	}
	return rows
}

var benchKnownGaps = map[int]int{}

// benchLinuxGaps are the rows over their budget on Linux alone: Chrome there still holds more memory per
// browser than on Windows (5.22 GB for 30 sessions in 248 processes, with the reload button's WebUI and the spare
// renderer off), and the budgets are this PC's (#142).
var benchLinuxGaps = map[int]int{
	0: 142,
}

// benchGapsOn are the known gaps on a system.
func benchGapsOn(goos string) map[int]int {
	gaps := maps.Clone(benchKnownGaps)
	if goos == "linux" {
		maps.Copy(gaps, benchLinuxGaps)
	}
	return gaps
}

var benchPageRows = []int{8, 9}

// holdRows is what TestRealBench holds: the rows over their budget and the rows not measured fail,
// unless the row is a known gap (over only), which is returned in known with its issue, or a row of
// the page.
func holdRows(rows []benchRow, gaps map[int]int) (failures, known []string) {
	for i, r := range rows {
		switch {
		case slices.Contains(benchPageRows, i):
		case r.Verdict == verdictOver && gaps[i] != 0:
			known = append(known, fmt.Sprintf("%s: %s (known gap, #%d)", r.What, r.Measured, gaps[i]))
		case r.Verdict == verdictOver:
			failures = append(failures, "over its budget: "+r.What+": "+r.Measured)
		case r.Verdict == verdictNone:
			failures = append(failures, "not measured: "+r.What)
		}
	}
	return failures, known
}

func overBudget(rows []benchRow) []string {
	var over []string
	for _, r := range rows {
		if r.Verdict == verdictOver {
			over = append(over, r.What)
		}
	}
	return over
}

func renderBench(w io.Writer, rows []benchRow) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WHAT\tBUDGET\tMEASURED\tVERDICT")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.What, r.Budget, r.Measured, r.Verdict)
	}
	_ = tw.Flush()
}

// benchCommand is `durablebrowsers bench`: it starts a daemon of its own on a temporary data folder
// and a port the system picks (never the user's data folder, never port 4330), measures it, prints the
// table and stops it.
func benchCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	sessions := fs.Int("sessions", budgetHeldFor, "how many sessions with a profile to hold at once (the budget is for 30)")
	_ = fs.Parse(args)
	if *sessions < 1 || *sessions > 200 {
		return fmt.Errorf("--sessions %d: a number from 1 to 200", *sessions)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := runBench(context.Background(), benchOptions{
		Sessions: *sessions,
		Spawn: func(data string, extra []string) *exec.Cmd {
			return exec.Command(exe, append([]string{"serve", "--data", data, "--port", "0"}, extra...)...)
		},
		Log: os.Stderr,
	})
	if err != nil {
		return err
	}
	rows := benchRows(m)
	renderBench(out, rows)
	if over := overBudget(rows); len(over) > 0 {
		return errors.New("over the budget: " + strings.Join(over, "; "))
	}
	return nil
}
