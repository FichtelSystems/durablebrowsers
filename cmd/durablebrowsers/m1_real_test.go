package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

const (
	envM1Proof  = "DURABLEBROWSERS_M1_PROOF"
	envM1Length = "DURABLEBROWSERS_M1_LENGTH"

	fiveBudget = 2 << 30

	thirtySessions = 30
	thirtyCap      = 5
	// thirtyWorkers call at once, each its own six sessions in turn: one more caller than places, so that
	// the line forms.
	thirtyWorkers = 6
	thirtyEvict   = "2s"
	// thirtyBound ends the calling phase when some session is still not answered twice: the run measures
	// the code, not how long a loaded machine takes, but it must end.
	thirtyBound     = 5 * time.Minute
	thirtyLineWait  = 45
	thirtyQuietOpen = 40 * time.Second
)

func proofLength(t *testing.T) time.Duration {
	if v := os.Getenv(envM1Length); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			t.Fatalf("%s=%q: not a duration", envM1Length, v)
		}
		return d
	}
	if os.Getenv(envM1Proof) == "1" {
		return 10 * time.Minute
	}
	return 0
}

// thirtyStats is what the run records; guarded by mu.
type thirtyStats struct {
	mu        sync.Mutex
	calls     int
	answered  int
	woke      int
	failures  []string
	perSess   map[string]int
	longest   time.Duration
	lineWait  time.Duration
	lineMost  int
	peakLive  int
	peakDirs  int
	peakProcs int
	peakWS    uint64
	peakPriv  uint64
	samples   int
}

func (s *thirtyStats) fail(format string, a ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) < 10 {
		s.failures = append(s.failures, fmt.Sprintf(format, a...))
	}
}

func gb(n uint64) string { return fmt.Sprintf("%.2f GB", float64(n)/(1<<30)) }

// Browser processes are the test's own: chrome.Holders finds them by a command line that Launch wrote
// with a profile folder inside the test's data folder, never by name.
func TestRealThirtyUnderFive(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	length := proofLength(t)
	site := fixture.Start(t)
	dir := t.TempDir()
	d := startDaemonProc(t, dir, "", "--max-live", fmt.Sprint(thirtyCap))
	owner, err := keys.LoadOwner(dir)
	if err != nil {
		t.Fatal(err)
	}
	token := owner.Token()

	var state struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if code := d.call("GET", "/api/v1/state", token, nil, &state); code != 200 || len(state.Workspaces) == 0 {
		t.Fatalf("state: %d %+v", code, state)
	}
	ws := state.Workspaces[0].ID
	if code := d.call("PATCH", "/api/v1/workspaces/"+ws, token,
		map[string]any{"settings": map[string]any{"limits": map[string]any{"evictAfterIdle": thirtyEvict}}}, nil); code != 200 {
		t.Fatalf("evictAfterIdle: %d", code)
	}
	var made struct {
		Secret string `json:"secret"`
	}
	if code := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", token, map[string]any{"name": "thirty"}, &made); code != 201 || made.Secret == "" {
		t.Fatalf("key: %d", code)
	}
	key := made.Secret

	ids := make([]string, thirtySessions)
	users := map[string]string{}
	opened := time.Now()
	busyOpens := 0
	for i := range ids {
		user := fmt.Sprintf("u%02d", i)
		var session struct {
			ID string `json:"id"`
		}
		body := map[string]any{"profile": fmt.Sprintf("p%02d", i), "url": site.URL + "/login/submit?user=" + user}
		for deadline := time.Now().Add(45 * time.Second); ; {
			code := d.call("POST", "/api/v1/workspaces/"+ws+"/sessions", key, body, &session)
			if code == 201 && session.ID != "" {
				break
			}
			if code != http.StatusServiceUnavailable || time.Now().After(deadline) {
				t.Fatalf("open %d: %d", i, code)
			}
			busyOpens++
			time.Sleep(250 * time.Millisecond)
		}
		ids[i] = session.ID
		users[session.ID] = user
	}
	openTook := time.Since(opened)
	t.Logf("thirty sessions opened in %.1f s (%d answers busy, asked again)", openTook.Seconds(), busyOpens)
	if openTook > 2*thirtyQuietOpen {
		t.Logf("the machine is loaded: opening thirty sessions took %.1f s, a quiet machine needs about %.0f s; the numbers below are of a slow machine", openTook.Seconds(), thirtyQuietOpen.Seconds())
	}

	st := &thirtyStats{perSess: map[string]int{}}
	client := &http.Client{Timeout: 4 * time.Minute}

	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			hs, err := benchHolders(dir, false)
			if err != nil {
				st.fail("browser processes: %v", err)
				continue
			}
			var wsSum, privSum uint64
			dirs := map[string]bool{}
			procs := 0
			for _, h := range hs {
				w, p, ok := chrome.Memory(h)
				if !ok {
					continue
				}
				wsSum += w
				privSum += p
				procs++
				dirs[h.UserDataDir] = true
			}
			var s struct {
				Limits struct {
					Live int `json:"live"`
					Line []struct {
						Since int64 `json:"since"`
					} `json:"line"`
				} `json:"limits"`
			}
			got := false
			if req, err := http.NewRequest("GET", d.base+"/api/v1/state", nil); err == nil {
				req.Header.Set("Authorization", "Bearer "+token)
				if res, err := client.Do(req); err == nil {
					got = res.StatusCode == 200 && json.NewDecoder(res.Body).Decode(&s) == nil
					res.Body.Close()
				}
			}
			now := time.Now().UnixMilli()
			st.mu.Lock()
			st.samples++
			st.peakWS = max(st.peakWS, wsSum)
			st.peakPriv = max(st.peakPriv, privSum)
			st.peakProcs = max(st.peakProcs, procs)
			st.peakDirs = max(st.peakDirs, len(dirs))
			if got {
				st.peakLive = max(st.peakLive, s.Limits.Live)
				st.lineMost = max(st.lineMost, len(s.Limits.Line))
				for _, w := range s.Limits.Line {
					st.lineWait = max(st.lineWait, time.Duration(now-w.Since)*time.Millisecond)
				}
			}
			st.mu.Unlock()
		}
	}()

	// One call: a snapshot, which must answer signed in as the session's user.
	call := func(worker int, id string) {
		body := bytes.NewReader(fmt.Appendf(nil, `{"wait":%d}`, thirtyLineWait))
		req, _ := http.NewRequest("POST", d.base+"/api/v1/sessions/"+id+"/tools/browser_snapshot", body)
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Durable-Client", fmt.Sprintf("worker-%d", worker))
		began := time.Now()
		res, err := client.Do(req)
		took := time.Since(began)
		st.mu.Lock()
		st.calls++
		st.longest = max(st.longest, took)
		st.mu.Unlock()
		if err != nil {
			st.fail("%s: %v", id, err)
			return
		}
		defer res.Body.Close()
		var out struct {
			Text    string `json:"text"`
			IsError bool   `json:"isError"`
		}
		_ = json.NewDecoder(res.Body).Decode(&out)
		first, _, _ := strings.Cut(out.Text, "\n")
		if res.StatusCode != 200 || out.IsError || !strings.Contains(out.Text, "Signed in as "+users[id]) {
			st.fail("%s after %.1f s: %d %s", id, took.Seconds(), res.StatusCode, first)
			return
		}
		st.mu.Lock()
		st.answered++
		st.perSess[id]++
		if strings.Contains(first, "woke") {
			st.woke++
		}
		st.mu.Unlock()
	}

	began := time.Now()
	minEnd := began.Add(length)
	bound := began.Add(max(thirtyBound, length+thirtyBound))
	finished := func() bool {
		now := time.Now()
		if !now.Before(bound) {
			return true
		}
		if now.Before(minEnd) {
			return false
		}
		st.mu.Lock()
		defer st.mu.Unlock()
		for _, id := range ids {
			if st.perSess[id] < 2 {
				return false
			}
		}
		return true
	}
	var wg sync.WaitGroup
	for w := range thirtyWorkers {
		var mine []string
		for i := w; i < len(ids); i += thirtyWorkers {
			mine = append(mine, ids[i])
		}
		wg.Go(func() {
			for !finished() {
				for _, id := range mine {
					if finished() {
						return
					}
					call(w, id)
				}
			}
		})
	}
	progress := make(chan struct{})
	go func() {
		wg.Wait()
		close(progress)
	}()
	for done := false; !done; {
		select {
		case <-progress:
			done = true
		case <-time.After(time.Minute):
			st.mu.Lock()
			t.Logf("after %s: %d of %d calls answered, peak %s private working set", time.Since(began).Round(time.Second), st.answered, st.calls, gb(st.peakPriv))
			st.mu.Unlock()
		}
	}
	ran := time.Since(began)
	close(stop)
	<-sampled

	evictions := 0
	for cursor := ""; ; {
		var page struct {
			Events []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"events"`
			Next string `json:"next"`
		}
		if code := d.call("GET", "/api/v1/workspaces/"+ws+"/events?limit=200&cursor="+url.QueryEscape(cursor), token, nil, &page); code != 200 {
			t.Fatalf("events: %d", code)
		}
		for _, e := range page.Events {
			if e.Kind == "lifecycle" && strings.Contains(e.Text, "make room") {
				evictions++
			}
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	loadNote := ""
	if openTook > 2*thirtyQuietOpen {
		loadNote = fmt.Sprintf(", on a loaded machine: opening thirty sessions took %.1f s", openTook.Seconds())
	}
	t.Logf("M1 proof, thirty under five: %d sessions with profiles, cap %d live, %d callers, evictAfterIdle %s, for %s (until every session was answered twice, bound %s; opening them took %.1f s)", thirtySessions, thirtyCap, thirtyWorkers, thirtyEvict, ran.Round(time.Second), max(thirtyBound, length+thirtyBound), openTook.Seconds())
	t.Logf("M1 proof, thirty under five: %d of %d calls answered signed in (%d woke a session), %d evictions, longest wait in line %.1f s (at most %d in line), longest call %.1f s",
		st.answered, st.calls, st.woke, evictions, st.lineWait.Seconds(), st.lineMost, st.longest.Seconds())
	t.Logf("M1 proof, thirty under five: peak %d live (state), peak %d profile folders with browser processes, peak %d browser processes; peak private working set %s (budget %s), peak sum of whole working sets %s; %d samples",
		st.peakLive, st.peakDirs, st.peakProcs, gb(st.peakPriv), gb(fiveBudget), gb(st.peakWS), st.samples)

	for _, f := range st.failures {
		t.Errorf("a call did not answer: %s", f)
	}
	if st.answered == 0 || st.answered != st.calls {
		t.Errorf("%d of %d calls answered%s", st.answered, st.calls, loadNote)
	}
	var few []string
	for _, id := range ids {
		if st.perSess[id] < 2 {
			few = append(few, fmt.Sprintf("%s %d", id, st.perSess[id]))
		}
	}
	if len(few) > 0 {
		slices.Sort(few)
		t.Errorf("sessions answered fewer than twice in %s (the bound)%s: %v", ran.Round(time.Second), loadNote, few)
	}
	if st.peakLive > thirtyCap {
		t.Errorf("the state showed %d live, over the cap of %d", st.peakLive, thirtyCap)
	}
	if evictions == 0 {
		t.Error("no session was put to sleep to make room")
	}
	if st.peakPriv == 0 {
		t.Error("no browser process was measured")
	}
	if st.peakPriv >= fiveBudget {
		t.Errorf("peak private working set %s, over the budget of %s for five browsers", gb(st.peakPriv), gb(fiveBudget))
	}

	if code := d.call("POST", "/api/v1/quit", token, nil, nil); code != 204 {
		t.Errorf("quit: %d", code)
	}
	select {
	case <-d.done:
	case <-time.After(60 * time.Second):
		t.Error("the daemon did not stop within 60 s")
	}
}
