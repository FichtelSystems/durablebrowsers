package host_test

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type logLines struct{ t *testing.T }

func (l logLines) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "renderer of a tab") {
		l.t.Log(strings.TrimSpace(string(p)))
	}
	return len(p), nil
}

// The system's figure is chrome.Memory summed over the processes chrome.Holders finds on the data
// folder.
func TestRealMemoryPerSession(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	const profiles, tabs = 3, 6
	rows := rowsPage(t)
	dir := t.TempDir()
	var mu sync.Mutex
	launched := 0
	b := setupWith(t, profiles+tabs, dir, func(c *host.Config) {
		c.SharedContexts = 3
		c.Log = slog.New(slog.NewTextHandler(logLines{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			launched++
			mu.Unlock()
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)

	var ids, kinds []string
	for i := range profiles {
		x := b.open("p"+strconv.Itoa(i), "prof"+strconv.Itoa(i))
		b.navigate(x.ID, rows)
		ids, kinds = append(ids, x.ID), append(kinds, "profile")
	}
	for i := range tabs {
		x := b.open("t"+strconv.Itoa(i), "")
		b.navigate(x.ID, rows)
		ids, kinds = append(ids, x.ID), append(kinds, "tab")
	}

	deadline := time.Now().Add(20 * time.Second)
	for b.h.ReadMemory(); b.h.Memory().Placed < tabs && time.Now().Before(deadline); b.h.ReadMemory() {
		time.Sleep(500 * time.Millisecond)
	}

	began := time.Now()
	for range 20 {
		b.h.ReadMemory()
	}
	cost := time.Since(began) / 20

	// The sessions and the system, read one after the other, three times; every pair must agree within a
	// tenth.
	for round := range 3 {
		b.h.ReadMemory()
		m := b.h.Memory()
		sys := measure(t, dir)
		var sum uint64
		line := ""
		for i, id := range ids {
			sum += m.Sessions[id]
			line += fmt.Sprintf(" %s %.0f", kinds[i], float64(m.Sessions[id])/1e6)
		}
		ratio := float64(sum) / float64(sys.private)
		t.Logf("round %d: %d sessions %.0f MB (total %.0f MB, %d of %d tabs with a renderer of their own) against the system's %.0f MB in %d processes: %.3f; MB by session:%s",
			round, len(ids), float64(sum)/1e6, float64(m.Total)/1e6, m.Placed, tabs, float64(sys.private)/1e6, sys.procs, ratio, line)
		if ratio < 0.9 || ratio > 1.1 {
			t.Errorf("round %d: the sessions add to %.0f MB, the system says %.0f MB", round, float64(sum)/1e6, float64(sys.private)/1e6)
		}
		if m.Placed < tabs {
			t.Errorf("round %d: %d of %d tabs have their renderer found", round, m.Placed, tabs)
		}
		for i, id := range ids {
			if m.Sessions[id] == 0 {
				t.Errorf("round %d: session %d (%s) has no memory", round, i, kinds[i])
			}
		}
		time.Sleep(time.Second)
	}
	mu.Lock()
	t.Logf("%d browsers (%d with a profile); a reading costs %v with %d processes", launched, profiles, cost, measure(t, dir).procs)
	mu.Unlock()
}
