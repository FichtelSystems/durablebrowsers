package host_test

import (
	"context"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

// Real headless Chrome on temporary folders only. DURABLEBROWSERS_REAL_CHROME=1 go test
// ./internal/host -run TestRealWarmOpen -v
func TestRealWarmOpen(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	var launched atomic.Int32
	b := setupWith(t, 4, t.TempDir(), func(c *host.Config) {
		c.Launch = func(dir string) (host.Browser, error) {
			launched.Add(1)
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir})
			if err != nil {
				return nil, err
			}
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)
	open := func() time.Duration {
		t.Helper()
		began := time.Now()
		x, err := b.h.Open(context.Background(), host.OpenRequest{WorkspaceID: b.ws, KeyID: "k_warm", Client: "warm", New: true})
		took := time.Since(began)
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		if err := b.h.Close(host.Everywhere(), x.Session.ID, false, "measured"); err != nil {
			t.Fatal(err)
		}
		return took
	}
	median := func(ds []time.Duration) time.Duration {
		s := slices.Clone(ds)
		slices.Sort(s)
		return s[len(s)/2]
	}

	b.h.SetWarm(false)
	var cold []time.Duration
	for range 3 {
		cold = append(cold, open())
	}

	b.h.SetWarm(true)
	b.h.StartWarm()
	waitForLong(t, "the warm browser", 30*time.Second, func() bool { return slices.Equal(b.h.SharedBrowsers(), []int{0}) })
	b.h.ReadMemory()
	idle := b.h.Memory().Total
	var warm []time.Duration
	for range 7 {
		warm = append(warm, open())
	}
	t.Logf("ephemeral open: warm median %s (%v), cold median %s (%v); the kept browser idle holds %.1f MB private",
		median(warm), warm, median(cold), cold, float64(idle)/(1<<20))
	if median(warm) >= 300*time.Millisecond {
		t.Errorf("warm open median %s, the budget is under 300 ms", median(warm))
	}
	if n := launched.Load(); n != 4 {
		t.Errorf("%d browsers started, want 3 cold and 1 kept", n)
	}
}

func waitForLong(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited %s for %s", d, what)
}
