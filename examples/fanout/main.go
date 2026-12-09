// Command fanout is what an app does with an app key: it makes a workspace of its own, opens ten
// sessions, drives them at once over REST, drives one of them through the CDP door with raw
// DevTools Protocol, reads the event stream, and deletes the workspace.
//
//	DURABLEBROWSERS_KEY=dbk_... fanout --url http://127.0.0.1:4330
//
// The key is an app key with the CDP door (the owner makes it with `app-key create` and grants
// `cdp` on it). The pages it opens are a small site of its own on 127.0.0.1.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const sessionCount = 10

func main() {
	url := flag.String("url", "http://127.0.0.1:4330", "the daemon's address")
	name := flag.String("workspace", fmt.Sprintf("fanout-%d", time.Now().Unix()), "the name of the workspace to make")
	flag.Parse()
	key := os.Getenv("DURABLEBROWSERS_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "fanout: set DURABLEBROWSERS_KEY to an app key")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	rep, err := Run(ctx, Config{URL: strings.TrimRight(*url, "/"), Key: key, Workspace: *name, Log: os.Stdout})
	if err != nil {
		fmt.Fprintln(os.Stderr, "fanout:", err)
		os.Exit(1)
	}
	fmt.Println(rep)
}

// Config is what a run needs.
type Config struct {
	URL       string // the daemon's address
	Key       string // an app key
	Workspace string // the name of the workspace to make
	Log       io.Writer
}

// Report is what a run saw.
type Report struct {
	Sessions   int
	Drive      time.Duration // ten sessions, three calls each, at once
	Calls      int           // REST tool calls that answered
	DoorTitle  string        // what the raw CDP client read through the door
	DoorTime   time.Duration // the door's connect and its calls
	Events     map[string]int
	EventsSeen int
	Cleanup    time.Duration // the workspace's delete
}

func (r Report) String() string {
	types := make([]string, 0, len(r.Events))
	for t, n := range r.Events {
		types = append(types, fmt.Sprintf("%s=%d", t, n))
	}
	sort.Strings(types)
	return fmt.Sprintf("%d sessions, %d REST calls in %s; door read %q in %s; %d events (%s); workspace deleted in %s",
		r.Sessions, r.Calls, r.Drive.Round(time.Millisecond), r.DoorTitle, r.DoorTime.Round(time.Millisecond),
		r.EventsSeen, strings.Join(types, " "), r.Cleanup.Round(time.Millisecond))
}

type client struct {
	base, key string
	http      *http.Client
}

func newClient(base, key string) *client {
	// No proxy: the daemon is on this machine.
	return &client{base: base, key: key, http: &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{Proxy: nil, MaxIdleConnsPerHost: 32}}}
}

func (c *client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		data, _ := json.Marshal(in)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Durable-Client", "fanout")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s: %s", method, path, res.Status, strings.TrimSpace(string(data)))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

type toolResult struct {
	Text    string `json:"text"`
	IsError bool   `json:"isError"`
}

func (c *client) tool(ctx context.Context, session, name string, args map[string]any) (string, error) {
	if args == nil {
		args = map[string]any{}
	}
	var res toolResult
	if err := c.do(ctx, "POST", "/api/v1/sessions/"+session+"/tools/"+name, args, &res); err != nil {
		return "", err
	}
	if res.IsError {
		return "", fmt.Errorf("%s: %s", name, res.Text)
	}
	return res.Text, nil
}

// site is the pages the sessions open: one title each, on 127.0.0.1 and nowhere else.
func site() (base string, stop func(), err error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/page/{n}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<!doctype html><title>fanout page %[1]s</title><main><h1>Page %[1]s</h1><p>Ten sessions read ten pages.</p><button>Press %[1]s</button></main>", r.PathValue("n"))
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	return "http://" + ln.Addr().String(), func() { _ = srv.Close() }, nil
}

type event struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	Tool      string `json:"tool"`
}

// Run does the whole example and always tries to delete the workspace it made.
func Run(ctx context.Context, cfg Config) (rep Report, err error) {
	logf := func(format string, a ...any) {
		if cfg.Log != nil {
			fmt.Fprintf(cfg.Log, format+"\n", a...)
		}
	}
	base, stopSite, err := site()
	if err != nil {
		return rep, err
	}
	defer stopSite()
	c := newClient(cfg.URL, cfg.Key)

	// 1. A workspace of the app's own.
	var ws struct{ ID, Name string }
	if err := c.do(ctx, "POST", "/api/v1/workspaces", map[string]any{"name": cfg.Workspace}, &ws); err != nil {
		return rep, err
	}
	logf("workspace %s (%s)", ws.Name, ws.ID)
	defer func() {
		start := time.Now()
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		if derr := c.do(dctx, "DELETE", "/api/v1/workspaces/"+ws.ID, nil, nil); derr != nil {
			err = errors.Join(err, derr)
			return
		}
		rep.Cleanup = time.Since(start)
		logf("workspace deleted in %s", rep.Cleanup.Round(time.Millisecond))
	}()

	// 2. The stream, from now on: opened before anything happens, so that it misses nothing.
	sctx, stopStream := context.WithCancel(ctx)
	defer stopStream()
	var mu sync.Mutex
	rep.Events = map[string]int{}
	navigated := map[string]bool{}
	streamDone := make(chan error, 1)
	connected := make(chan struct{})
	onEvent := func(e event) {
		mu.Lock()
		defer mu.Unlock()
		rep.Events[e.Type]++
		rep.EventsSeen++
		if e.Type == "action.done" && e.Tool == "browser_navigate" {
			navigated[e.SessionID] = true
		}
	}
	go func() { streamDone <- readEvents(sctx, c, connected, onEvent) }()
	select {
	case <-connected:
	case err := <-streamDone:
		return rep, fmt.Errorf("event stream: %w", err)
	case <-time.After(30 * time.Second):
		return rep, errors.New("event stream: no answer")
	}

	// 3. Ten sessions.
	ids := make([]string, sessionCount)
	for i := range ids {
		var s struct{ ID string }
		if err := c.do(ctx, "POST", "/api/v1/workspaces/"+ws.ID+"/sessions", map[string]any{"name": fmt.Sprintf("fan-%d", i)}, &s); err != nil {
			return rep, err
		}
		ids[i] = s.ID
	}
	rep.Sessions = len(ids)
	logf("%d sessions open", len(ids))

	// 4. Ten at once over REST: navigate, snapshot, read.
	var wg sync.WaitGroup
	errs := make(chan error, len(ids))
	start := time.Now()
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			page := fmt.Sprintf("%s/page/%d", base, i)
			if _, err := c.tool(ctx, id, "browser_navigate", map[string]any{"url": page}); err != nil {
				errs <- err
				return
			}
			snap, err := c.tool(ctx, id, "browser_snapshot", nil)
			if err != nil {
				errs <- err
				return
			}
			if !strings.Contains(snap, fmt.Sprintf("Press %d", i)) {
				errs <- fmt.Errorf("session %s: its snapshot has no button of page %d", id, i)
				return
			}
			text, err := c.tool(ctx, id, "browser_read", nil)
			if err != nil {
				errs <- err
				return
			}
			if !strings.Contains(text, fmt.Sprintf("Page %d", i)) {
				errs <- fmt.Errorf("session %s: its read has not page %d", id, i)
				return
			}
			mu.Lock()
			rep.Calls += 3
			mu.Unlock()
		}()
	}
	wg.Wait()
	close(errs)
	rep.Drive = time.Since(start)
	if err := <-errs; err != nil {
		return rep, err
	}
	logf("%d REST calls over %d sessions in %s", rep.Calls, len(ids), rep.Drive.Round(time.Millisecond))

	// 5. One session through the CDP door, raw protocol on the WebSocket.
	start = time.Now()
	title, err := throughDoor(ctx, c, ids[0], base+"/page/door")
	if err != nil {
		return rep, fmt.Errorf("the CDP door: %w", err)
	}
	rep.DoorTitle, rep.DoorTime = title, time.Since(start)
	logf("the door read %q in %s", title, rep.DoorTime.Round(time.Millisecond))

	// 6. The stream has told what happened: wait for the ten navigations.
	deadline := time.Now().Add(30 * time.Second)
	for {
		mu.Lock()
		n := len(navigated)
		mu.Unlock()
		if n == len(ids) {
			break
		}
		if time.Now().After(deadline) {
			return rep, fmt.Errorf("the stream told of %d navigations, not %d", n, len(ids))
		}
		time.Sleep(50 * time.Millisecond)
	}
	stopStream()
	<-streamDone
	mu.Lock()
	defer mu.Unlock()
	logf("the stream sent %d events: %v", rep.EventsSeen, rep.Events)
	return rep, nil
}

// readEvents reads GET /api/v1/events until its context ends; connected closes at the first message.
func readEvents(ctx context.Context, c *client, connected chan struct{}, on func(event)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+"/api/v1/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "text/event-stream")
	// No timeout: a stream lasts.
	res, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("GET /api/v1/events: %s", res.Status)
	}
	var once sync.Once
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "id:") {
			once.Do(func() { close(connected) })
		}
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			var e event
			if json.Unmarshal([]byte(strings.TrimSpace(data)), &e) == nil {
				on(e)
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

// cdpConn is the raw protocol: ids, results and events by hand.
type cdpConn struct {
	ws   *websocket.Conn
	next int
}

type cdpMsg struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (c *cdpConn) call(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	c.next++
	id := c.next
	msg := map[string]any{"id": id, "method": method, "params": params}
	if sessionID != "" {
		msg["sessionId"] = sessionID
	}
	data, _ := json.Marshal(msg)
	if err := c.ws.Write(ctx, websocket.MessageText, data); err != nil {
		return nil, err
	}
	for {
		_, raw, err := c.ws.Read(ctx)
		if err != nil {
			return nil, err
		}
		var m cdpMsg
		if err := json.Unmarshal(raw, &m); err != nil || m.ID != id {
			continue // an event, or an answer to nothing here
		}
		if m.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, m.Error.Message)
		}
		return m.Result, nil
	}
}

// throughDoor opens the session's CDP door, finds its page, goes to address and reads the title.
// Playwright's chromium.connectOverCDP does the same over this socket.
func throughDoor(ctx context.Context, c *client, session, address string) (string, error) {
	wsURL := "ws" + strings.TrimPrefix(c.base, "http") + "/api/v1/sessions/" + session + "/cdp"
	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.http,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + c.key}},
	})
	if err != nil {
		return "", err
	}
	defer ws.CloseNow()
	ws.SetReadLimit(32 << 20)
	conn := &cdpConn{ws: ws}
	raw, err := conn.call(ctx, "", "Target.getTargets", map[string]any{})
	if err != nil {
		return "", err
	}
	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := json.Unmarshal(raw, &targets); err != nil {
		return "", err
	}
	var target string
	for _, t := range targets.TargetInfos {
		if t.Type == "page" {
			target = t.TargetID
			break
		}
	}
	if target == "" {
		return "", errors.New("the door shows no page")
	}
	raw, err = conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true})
	if err != nil {
		return "", err
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &att); err != nil {
		return "", err
	}
	if _, err := conn.call(ctx, att.SessionID, "Page.navigate", map[string]any{"url": address}); err != nil {
		return "", err
	}
	// Page.navigate answers when the navigation has started; the title may follow.
	var title string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		raw, err = conn.call(ctx, att.SessionID, "Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true})
		if err != nil {
			return "", err
		}
		var ev struct {
			Result struct {
				Value string `json:"value"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &ev); err != nil {
			return "", err
		}
		if title = ev.Result.Value; strings.HasPrefix(title, "fanout page") {
			break
		}
	}
	if !strings.HasPrefix(title, "fanout page") {
		return "", fmt.Errorf("the page has the title %q", title)
	}
	_ = ws.Close(websocket.StatusNormalClosure, "")
	return title, nil
}
