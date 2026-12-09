package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/mcpserver"
)

const (
	benchOpens     = 10
	benchColdOpens = 3
	// benchInUse is how many of the held sessions are in use: called, from a client of their own, while
	// the rest are held.
	benchInUse     = 10
	benchSnapshots = 5
	benchElements  = 3000
	// Windows counts a process's CPU in 15.6 ms ticks: over 3 s right after the warm browser came up,
	// one to three ticks of the start's tail read as 0.5 to 1.6 % and flipped the 1 % budget. Settled
	// for 5 s and watched for 10 s, a tick is 0.16 %.
	benchIdleWatch = 10 * time.Second
	benchQuiet     = 5 * time.Second
	benchCallWait  = 45
)

type benchOptions struct {
	// Sessions is how many sessions with a profile are held.
	Sessions int
	Spawn    func(data string, extra []string) *exec.Cmd
	Log      io.Writer
}

func (o benchOptions) logf(format string, a ...any) {
	if o.Log != nil {
		fmt.Fprintf(o.Log, "bench: "+format+"\n", a...)
	}
}

// It listens on 127.0.0.1, never on the daemon's address.
func benchSite() (base string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/p/{n}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><title>bench page %[1]s</title><h1>bench page %[1]s</h1><button>Ok</button>", r.PathValue("n"))
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var b strings.Builder
		b.WriteString("<!doctype html><title>bench big</title><h1>bench big</h1>")
		for i := range benchElements {
			fmt.Fprintf(&b, "<button>Item %d</button>\n", i)
		}
		_, _ = io.WriteString(w, b.String())
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	return "http://" + ln.Addr().String(), func() { _ = srv.Close() }, nil
}

type benchDaemon struct {
	cmd    *exec.Cmd
	done   chan struct{}
	data   string
	base   string
	owner  string
	client *http.Client
}

func (d *benchDaemon) call(method, path, bearer, client string, in, out any) (status int, hdr http.Header, err error) {
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, d.base+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	if client != "" {
		req.Header.Set("Durable-Client", client)
	}
	res, err := d.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if out != nil && res.StatusCode < 300 && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return res.StatusCode, res.Header, err
		}
	}
	return res.StatusCode, res.Header, nil
}

func startBenchDaemon(o benchOptions, maxLive int) (*benchDaemon, error) {
	data, err := os.MkdirTemp("", "durablebrowsers-bench-")
	if err != nil {
		return nil, err
	}
	// 512GB: the daemon's own memory budget must not put sessions to sleep under the measurement.
	cmd := o.Spawn(data, []string{"--max-live", strconv.Itoa(maxLive), "--memory-budget", "512GB"})
	logs, err := os.OpenFile(filepath.Join(os.TempDir(), filepath.Base(data)+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer logs.Close()
	cmd.Stdout, cmd.Stderr = logs, logs
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	d := &benchDaemon{cmd: cmd, done: make(chan struct{}), data: data, client: &http.Client{Timeout: 3 * time.Minute, Transport: &http.Transport{Proxy: nil}}}
	go func() {
		_ = cmd.Wait()
		close(d.done)
	}()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		select {
		case <-d.done:
			return nil, fmt.Errorf("the daemon ended at its start; its output is in %s", logs.Name())
		default:
		}
		if base, err := findDaemon(common{data: data}); err == nil {
			token, err := os.ReadFile(filepath.Join(data, "owner.token"))
			if err != nil {
				return nil, err
			}
			d.base, d.owner = base, strings.TrimSpace(string(token))
			return d, nil
		}
	}
	d.stop()
	return nil, errors.New("the daemon did not answer within 30 s")
}

// A browser that was just closed may still hold its profile folder for a while: the removal tries
// again.
func (d *benchDaemon) stop() {
	if d.base != "" {
		_, _, _ = d.call("POST", "/api/v1/quit", d.owner, "", nil, nil)
	}
	select {
	case <-d.done:
	case <-time.After(60 * time.Second):
		_ = d.cmd.Process.Kill()
		<-d.done
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if os.RemoveAll(d.data) == nil {
			break
		}
	}
	_ = os.Remove(filepath.Join(os.TempDir(), filepath.Base(d.data)+".log"))
}

func serverTimingShare(h http.Header) (time.Duration, bool) {
	for part := range strings.SplitSeq(h.Get("Server-Timing"), ",") {
		name, rest, _ := strings.Cut(strings.TrimSpace(part), ";")
		if v, ok := strings.CutPrefix(rest, "dur="); ok && name == "daemon" {
			f, err := strconv.ParseFloat(v, 64)
			return time.Duration(f * float64(time.Millisecond)), err == nil
		}
	}
	return 0, false
}

type benchCall struct {
	text  string
	took  time.Duration
	share time.Duration
	woke  bool
}

func (d *benchDaemon) tool(key, client, session, name string, args map[string]any) (benchCall, error) {
	if args == nil {
		args = map[string]any{}
	}
	args["wait"] = benchCallWait
	var out struct {
		Text    string `json:"text"`
		IsError bool   `json:"isError"`
	}
	began := time.Now()
	status, hdr, err := d.call("POST", "/api/v1/sessions/"+session+"/tools/"+name, key, client, args, &out)
	c := benchCall{text: out.Text, took: time.Since(began)}
	if err != nil {
		return c, err
	}
	if status != 200 || out.IsError {
		first, _, _ := strings.Cut(out.Text, "\n")
		return c, fmt.Errorf("%s on %s: %d %s", name, session, status, first)
	}
	first, _, _ := strings.Cut(out.Text, "\n")
	c.woke = strings.Contains(first, "woke")
	c.share, _ = serverTimingShare(hdr)
	return c, nil
}

func benchHolders(dir string, shared bool) ([]chrome.Holder, error) {
	all, err := chrome.Holders(dir)
	if err != nil {
		return nil, err
	}
	var hs []chrome.Holder
	for _, h := range all {
		rel, err := filepath.Rel(dir, h.UserDataDir)
		inPool := err == nil && (rel == "pool" || strings.HasPrefix(rel, "pool"+string(filepath.Separator)))
		if inPool && !shared {
			continue
		}
		hs = append(hs, h)
	}
	return hs, nil
}

func browserMemory(dir string, shared bool) (private uint64, procs int, err error) {
	hs, err := benchHolders(dir, shared)
	if err != nil {
		return 0, 0, err
	}
	for _, h := range hs {
		if _, p, ok := chrome.Memory(h); ok {
			private += p
			procs++
		}
	}
	return private, procs, nil
}

func peakMemory(dir string, shared bool) (private uint64, procs int, err error) {
	for i := range 3 {
		if i > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		p, n, err := browserMemory(dir, shared)
		if err != nil {
			return 0, 0, err
		}
		if p > private {
			private, procs = p, n
		}
	}
	return private, procs, nil
}

func waitNoBrowsers(dir string) error {
	var left []chrome.Holder
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		hs, err := benchHolders(dir, false)
		if err != nil {
			return err
		}
		if len(hs) == 0 {
			return nil
		}
		left = hs
	}
	var folders []string
	for _, h := range left {
		if f, _ := filepath.Rel(dir, h.UserDataDir); !slices.Contains(folders, f) {
			folders = append(folders, f)
		}
	}
	return fmt.Errorf("%d browser processes of the bench are still there after 60 s, on %v", len(left), folders)
}

func waitWarm(dir string) error {
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		hs, err := benchHolders(dir, true)
		if err != nil {
			return err
		}
		if len(hs) > 0 {
			return nil
		}
	}
	return errors.New("the daemon's warm browser did not start within 60 s")
}

// It never touches another daemon or data folder.
func runBench(ctx context.Context, o benchOptions) (benchMeasured, error) {
	n := o.Sessions
	m := benchMeasured{Sessions: n, Elements: benchElements}
	if chars, err := mcpserver.CoreListChars(); err == nil {
		m.CoreChars = chars
	}
	site, stopSite, err := benchSite()
	if err != nil {
		return m, err
	}
	defer stopSite()
	d, err := startBenchDaemon(o, max(n, liveFive)+2)
	if err != nil {
		return m, err
	}
	defer d.stop()
	o.logf("a daemon of its own on %s, data folder %s", d.base, d.data)

	if err := waitWarm(d.data); err != nil {
		return m, err
	}
	pid := d.cmd.Process.Pid
	time.Sleep(benchQuiet)
	if priv0, cpu0, ok := chrome.ProcessStats(pid); ok {
		began := time.Now()
		time.Sleep(benchIdleWatch)
		if priv1, cpu1, ok := chrome.ProcessStats(pid); ok {
			m.IdleSeen = true
			m.IdlePrivate = max(priv0, priv1)
			m.IdleCPU = float64(cpu1-cpu0) / float64(time.Since(began))
		}
	}
	o.logf("idle: %s private, %.2f %% of one core", mbOf(m.IdlePrivate), m.IdleCPU*100)

	var state struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if code, _, err := d.call("GET", "/api/v1/state", d.owner, "", nil, &state); err != nil || code != 200 || len(state.Workspaces) == 0 {
		return m, fmt.Errorf("state: %d %v", code, err)
	}
	ws := state.Workspaces[0].ID
	var made struct {
		Secret string `json:"secret"`
	}
	if code, _, err := d.call("POST", "/api/v1/workspaces/"+ws+"/keys", d.owner, "", map[string]any{"name": "bench"}, &made); err != nil || code != 201 || made.Secret == "" {
		return m, fmt.Errorf("key: %d %v", code, err)
	}
	key := made.Secret
	open := func(body map[string]any) (string, time.Duration, error) {
		var s struct {
			ID string `json:"id"`
		}
		began := time.Now()
		code, _, err := d.call("POST", "/api/v1/workspaces/"+ws+"/sessions", key, "", body, &s)
		took := time.Since(began)
		if err != nil || code != 201 || s.ID == "" {
			return "", took, fmt.Errorf("open: %d %v", code, err)
		}
		return s.ID, took, nil
	}
	closeSession := func(id string) {
		_, _, _ = d.call("DELETE", "/api/v1/sessions/"+id, key, "", nil, nil)
	}

	// Ephemeral opens, one after the other, each closed: warm (the daemon's default), then cold, with the
	// warm browser off, so that each waits for a browser of its own to start and the close ends it.
	o.logf("opening %d ephemeral sessions warm", benchOpens)
	for range benchOpens {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		id, took, err := open(map[string]any{})
		if err != nil {
			return m, err
		}
		m.Opens = append(m.Opens, took)
		closeSession(id)
	}
	warm := func(v any) error {
		if code, _, err := d.call("PATCH", "/api/v1/daemon", d.owner, "", map[string]any{"warmBrowser": v}, nil); err != nil || code != 200 {
			return fmt.Errorf("warmBrowser %v: %d %v", v, code, err)
		}
		return nil
	}
	o.logf("opening %d ephemeral sessions cold", benchColdOpens)
	if err := warm(false); err != nil {
		return m, err
	}
	for range benchColdOpens {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		id, took, err := open(map[string]any{})
		if err != nil {
			return m, err
		}
		m.ColdOpens = append(m.ColdOpens, took)
		closeSession(id)
	}
	if err := warm(nil); err != nil {
		return m, err
	}

	o.logf("snapshots of a page with %d elements", benchElements)
	big, _, err := open(map[string]any{"url": site + "/big"})
	if err != nil {
		return m, err
	}
	for i := range benchSnapshots + 1 {
		c, err := d.tool(key, "bench-big", big, "browser_snapshot", nil)
		if err != nil {
			return m, err
		}
		if i == 0 {
			continue
		}
		m.Snapshots = append(m.Snapshots, c.took)
		m.SnapshotShares = append(m.SnapshotShares, c.share)
		m.SnapshotTokens = max(m.SnapshotTokens, len(c.text)/charsPerToken)
	}
	closeSession(big)

	o.logf("opening %d sessions with a profile", n)
	ids := make([]string, n)
	for i := range ids {
		id, _, err := open(map[string]any{"profile": fmt.Sprintf("bench%02d", i), "url": fmt.Sprintf("%s/p/%02d", site, i)})
		if err != nil {
			return m, err
		}
		ids[i] = id
	}
	label := func(i int) string { return fmt.Sprintf("bench-%02d", i) }
	marker := func(i int) string { return fmt.Sprintf("bench page %02d", i) }

	inUse := min(benchInUse, n)
	o.logf("%d of them in use", inUse)
	for round := range 2 {
		var wg sync.WaitGroup
		var mu sync.Mutex
		var first error
		for i := range inUse {
			wg.Go(func() {
				c, err := d.tool(key, label(i), ids[i], "browser_snapshot", nil)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					first = errors.Join(first, err)
					return
				}
				if !strings.Contains(c.text, marker(i)) {
					first = errors.Join(first, fmt.Errorf("session %d does not show its page", i))
				}
				if round == 1 {
					m.Share = append(m.Share, c.share)
				}
			})
		}
		wg.Wait()
		if first != nil {
			return m, first
		}
	}
	var err2 error
	if m.HeldPrivate, m.HeldProcs, err2 = peakMemory(d.data, true); err2 != nil {
		return m, err2
	}
	m.HeldInUse = inUse
	o.logf("%d sessions held: %s private in %d browser processes", n, gbOf(m.HeldPrivate), m.HeldProcs)

	o.logf("hibernating %d sessions", n)
	for _, id := range ids {
		if code, _, err := d.call("DELETE", "/api/v1/sessions/"+id+"?keep=1", key, "", nil, nil); err != nil || code != http.StatusNoContent {
			return m, fmt.Errorf("hibernate %s: %d %v", id, code, err)
		}
	}
	if err := waitNoBrowsers(d.data); err != nil {
		return m, err
	}
	wake := func(i int) error {
		c, err := d.tool(key, label(i), ids[i], "browser_snapshot", nil)
		if err != nil {
			return err
		}
		m.Wakes = append(m.Wakes, c.took)
		if c.woke && strings.Contains(c.text, marker(i)) {
			m.WakesRestored++
		}
		return nil
	}
	five := min(liveFive, n)
	o.logf("waking %d sessions", n)
	for i := range five {
		if err := wake(i); err != nil {
			return m, err
		}
	}
	if m.FivePrivate, _, err2 = peakMemory(d.data, false); err2 != nil {
		return m, err2
	}
	m.FiveLive = five
	for i := five; i < n; i++ {
		if err := wake(i); err != nil {
			return m, err
		}
	}
	return m, nil
}
