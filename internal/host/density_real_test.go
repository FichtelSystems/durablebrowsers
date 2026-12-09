package host_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

const thirtyBudget = 2.5e9

const (
	envDensityArgs   = "DURABLEBROWSERS_DENSITY_ARGS"
	envDensityShared = "DURABLEBROWSERS_DENSITY_SHARED"
	envDensityTabs   = "DURABLEBROWSERS_DENSITY_TABS"
)

func rowsPage(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("<!doctype html><title>Rows</title><h1>Rows</h1><table><tr><th>#</th><th>Name</th><th>Amount</th><th>Link</th></tr>")
	for i := range 3000 {
		fmt.Fprintf(&b, `<tr><td>%d</td><td>Row number %d</td><td>%d.%02d EUR</td><td><a href="#r%d">open</a></td></tr>`, i, i, i*7, i%100, i)
	}
	b.WriteString("</table>")
	html := b.String()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(html))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/rows"
}

// sample is the daemon's browser processes at one moment: found by chrome.Holders on the data folder,
// never by name.
type sample struct {
	private, workingSet uint64
	procs               int
	browsers            int
	byType              map[string]int
	privByType          map[string]uint64
}

func measure(t *testing.T, dataDir string) sample {
	t.Helper()
	hs, err := chrome.Holders(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	s := sample{byType: map[string]int{}, privByType: map[string]uint64{}}
	for _, h := range hs {
		w, p, ok := chrome.Memory(h)
		if !ok {
			continue
		}
		s.private += p
		s.workingSet += w
		s.procs++
		s.byType[h.Type]++
		s.privByType[h.Type] += p
		if h.Type == "browser" {
			s.browsers++
		}
	}
	return s
}

func (s sample) String() string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(s.byType)) {
		parts = append(parts, fmt.Sprintf("%s %d (%.0f MB)", k, s.byType[k], float64(s.privByType[k])/1e6))
	}
	return fmt.Sprintf("%.2f GB private, %.2f GB whole working sets, %d processes in %d browsers: %s",
		float64(s.private)/1e9, float64(s.workingSet)/1e9, s.procs, s.browsers, strings.Join(parts, ", "))
}

// Two sessions' cookies stay apart, in one shared browser and in two.
func TestRealThirtyManagedTabs(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	extra := strings.Fields(os.Getenv(envDensityArgs))
	shared := host.DefaultSharedContexts
	if v, err := strconv.Atoi(os.Getenv(envDensityShared)); err == nil && v > 0 {
		shared = v
	}
	tabs := 30
	if v, err := strconv.Atoi(os.Getenv(envDensityTabs)); err == nil && v > 0 {
		tabs = v
	}
	rows := rowsPage(t)
	site := fixture.Start(t)
	dir := t.TempDir()
	var mu sync.Mutex
	var procs []*chrome.Process
	b := setupWith(t, tabs+2, dir, func(c *host.Config) {
		c.SharedContexts = shared
		c.Launch = func(dir string) (host.Browser, error) {
			p, err := chrome.Launch(chrome.Options{UserDataDir: dir, Args: extra})
			if err != nil {
				return nil, err
			}
			mu.Lock()
			procs = append(procs, p)
			mu.Unlock()
			return realChrome{p}, nil
		}
	})
	b.set(`{"retention":{"idleHibernate":"never"}}`)

	began := time.Now()
	var ids []string
	for i := range tabs {
		x := b.open("c"+strconv.Itoa(i), "")
		b.navigate(x.ID, rows)
		ids = append(ids, x.ID)
	}
	opened := time.Since(began)
	wantBrowsers := (tabs + shared - 1) / shared
	mu.Lock()
	launched := len(procs)
	mu.Unlock()
	if launched != wantBrowsers {
		t.Errorf("%d shared browsers for %d tabs of %d each", launched, tabs, shared)
	}

	var top sample
	for range 20 {
		time.Sleep(250 * time.Millisecond)
		if s := measure(t, dir); s.private > top.private {
			top = s
		}
	}
	t.Logf("%d tabs in %d shared browsers of %d, args %q: opened and loaded in %.1f s (%.0f ms each); %s",
		tabs, launched, shared, extra, opened.Seconds(), float64(opened.Milliseconds())/float64(tabs), top)
	if runtime.GOOS == "windows" && tabs == 30 && top.private >= thirtyBudget {
		t.Errorf("%.2f GB private for thirty managed tabs, over the budget of %.1f GB", float64(top.private)/1e9, thirtyBudget/1e9)
	}
	// Chrome on Linux gave each context of a shared browser a renderer for the reload button's top-chrome WebUI
	// and a spare one (71 for 30 tabs in 3 browsers on Chrome 158, #142); chrome.args turns both off (33), so
	// the bound is the same on both systems.
	if renderers := top.byType["renderer"]; len(extra) == 0 && renderers > tabs+2*launched {
		t.Errorf("%d renderers for %d tabs in %d browsers", renderers, tabs, launched)
	}

	// Cookies: the first session signs in; the second, in the same shared browser, and the last, in
	// another one, are not signed in.
	signedIn := func(id string) string {
		t.Helper()
		b.navigate(id, site.URL+"/account")
		var text string
		if err := b.h.Do(context.Background(), host.Everywhere(), id, "", func(ctx context.Context, p *page.Page, _ bool) error {
			snap, err := p.Snapshot(ctx, page.SnapshotOptions{})
			text = snap.Text
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return text
	}
	b.navigate(ids[0], site.URL+"/login/submit?user=alice")
	if text := signedIn(ids[0]); !strings.Contains(text, "Signed in as alice") {
		t.Fatalf("the session that signed in is not:\n%s", text)
	}
	in := func(p *chrome.Process, id string) bool {
		t.Helper()
		target := b.targetOf(id)
		var res struct {
			TargetInfos []struct {
				TargetID string `json:"targetId"`
			} `json:"targetInfos"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := p.Conn.Browser().Call(ctx, "Target.getTargets", nil, &res); err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(res.TargetInfos, func(i struct {
			TargetID string `json:"targetId"`
		}) bool {
			return i.TargetID == target
		})
	}
	mu.Lock()
	first := procs[0]
	mu.Unlock()
	if !in(first, ids[0]) || !in(first, ids[1]) {
		t.Fatal("the first two sessions are not in the first shared browser")
	}
	others := []string{ids[1]}
	if tabs > shared {
		if in(first, ids[tabs-1]) {
			t.Fatal("the last session is in the first shared browser")
		}
		others = append(others, ids[tabs-1])
	}
	for _, id := range others {
		if text := signedIn(id); strings.Contains(text, "alice") {
			t.Errorf("session %s sees the cookie of another session:\n%s", id, text)
		}
	}
	// And the other way round: a cookie of the last one is not the first's.
	if tabs > shared {
		b.navigate(ids[tabs-1], site.URL+"/login/submit?user=bob")
		if text := signedIn(ids[tabs-1]); !strings.Contains(text, "Signed in as bob") {
			t.Fatalf("the session in the other browser is not signed in:\n%s", text)
		}
		if text := signedIn(ids[0]); !strings.Contains(text, "Signed in as alice") {
			t.Errorf("the first session lost its own login to another browser's:\n%s", text)
		}
	}
}
