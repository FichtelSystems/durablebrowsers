package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/api"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/web"
	"github.com/FichtelSystems/durablebrowsers/internal/web/webtest"
)

// The page's own tests: the built page (internal/web/dist) served by a daemon on the fake browser and driven
// by a headless Chrome. `bash scripts/check.sh web` runs them after it built the page.

// pageDaemon is a daemon that serves the built page, with room for maxLive live sessions.
func pageDaemon(t *testing.T, maxLive int) *daemon {
	t.Helper()
	webtest.Real(t)
	webtest.Built(t, "dist")
	tuneServer = func(s *api.Server) { s.Page, s.Embed = web.Handler(), web.EmbedPage() }
	tuneHost = func(c *host.Config) { c.MaxLive = maxLive }
	defer func() { tuneServer, tuneHost = nil, nil }()
	return start(t, t.TempDir(), false)
}

// signIn opens the page as `durablebrowsers open` does: a ticket and the daemon's key in the fragment.
func (d *daemon) signIn(b *webtest.Browser, hash string) {
	d.t.Helper()
	var tk struct{ Ticket, Origin, DaemonKey string }
	if code := d.call("POST", "/api/v1/owner/ticket", d.owner.Token(), nil, &tk); code != 200 && code != 201 {
		d.t.Fatalf("ticket: %d", code)
	}
	b.Goto(fmt.Sprintf("%s/?v=%d#ticket=%s&key=%s", tk.Origin, time.Now().UnixNano(), tk.Ticket, tk.DaemonKey))
	b.Wait(webtest.Signed, 15*time.Second, "the page signs in")
	// A page that holds no login asks for the state once without one before it takes the ticket, on purpose
	// (signIn in client.ts: a 401 tells a daemon that answers from one that is down); Chrome logs that 401.
	for _, e := range b.TakeErrors() {
		if !strings.Contains(e, "status of 401") || !strings.HasSuffix(e, "/api/v1/state") {
			d.t.Errorf("signing in: %s", e)
		}
	}
	if hash != "" {
		b.Must("location.hash = '"+hash+"'", nil)
	}
}

type pageSession struct {
	ID, State, Control string
}

func (d *daemon) pageSessions() []pageSession {
	d.t.Helper()
	var s struct{ Sessions []pageSession }
	if code := d.call("GET", "/api/v1/state", d.owner.Token(), nil, &s); code != 200 {
		d.t.Fatalf("state: %d", code)
	}
	return s.Sessions
}

// The walk: every place, tab and project chip of the signed-in page on a daemon, then a session opened from the page,
// shown enlarged, its control switched and given back, and closed.
func TestPageWalk(t *testing.T) {
	d := pageDaemon(t, 4)
	b := webtest.Start(t, 1440, 900)
	d.signIn(b, "")
	shown := b.Walk()
	t.Logf("walked %d views: %v", len(shown), shown)

	b.Must("location.hash = '#/'", nil)
	b.Wait(`document.querySelector('button[aria-label="New session"]')`, 5*time.Second, "the grid's new session")
	b.Click(`button[aria-label="New session"]`, "")
	var id string
	end := time.Now().Add(10 * time.Second)
	for id == "" && time.Now().Before(end) {
		for _, s := range d.pageSessions() {
			if s.State == "live" {
				id = s.ID
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if id == "" {
		t.Fatalf("no live session after New session: %+v", d.pageSessions())
	}
	pane := `section.pane:has(.name[title="` + id + `"])`
	b.Wait(`document.querySelector('`+pane+`')`, 5*time.Second, "the session opens enlarged")
	b.Wait(`document.querySelector('`+pane+` canvas.shown')`, 5*time.Second, "the enlarged session draws its picture")
	b.Check("the session enlarged")

	for _, want := range []string{"you", "agent", "both"} {
		label := map[string]string{"you": "You", "agent": "Agent", "both": "Both"}[want]
		b.Click(pane+` .seg button[aria-label="`+label+`"]`, "")
		b.Wait(`document.querySelector('`+pane+` .seg button[aria-label="`+label+`"][aria-pressed="true"]')`, 5*time.Second, "control "+want+" shown")
		if i := slices.IndexFunc(d.pageSessions(), func(s pageSession) bool { return s.ID == id }); i < 0 || d.pageSessions()[i].Control != want {
			t.Errorf("control %s: the daemon has %+v", want, d.pageSessions())
		}
		b.Check("control " + want)
	}

	b.Click(pane+` button[aria-label="Close"]`, "")
	b.Wait(`!document.querySelector('`+pane+`') && document.querySelector('.livegrid')`, 5*time.Second, "the closed session goes, back to the grid")
	if slices.ContainsFunc(d.pageSessions(), func(s pageSession) bool { return s.ID == id && s.State != "closed" }) {
		t.Errorf("the session is still open: %+v", d.pageSessions())
	}
	b.Settle(2 * time.Second)
	b.Check("after the close")
}

// Thirty tiles of still pages cost the page under 3 % of one core (docs/budgets.md).
func TestPageThirtyStillTiles(t *testing.T) {
	d := pageDaemon(t, 40)
	for i := range 30 {
		if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]any{"name": fmt.Sprintf("tile-%02d", i)}, nil); code != 201 && code != 200 {
			t.Fatalf("open %d: %d", i, code)
		}
	}
	// Tall enough that every tile is in view: a tile out of view has no socket and costs nothing.
	b := webtest.Start(t, 1920, 3000)
	d.signIn(b, "#/")
	b.Wait(`document.querySelectorAll('.tile canvas.shown').length === 30`, 20*time.Second, "thirty tiles draw their picture")
	b.Check("the live grid")
	time.Sleep(2 * time.Second) // the first frames and the layout are done
	cpu := b.CPU(10 * time.Second)
	t.Logf("thirty still tiles: %.2f %% of one core (the page's main thread, 10 s)", cpu*100)
	if cpu >= 0.03 {
		t.Errorf("thirty still tiles take %.2f %% of one core, the budget is 3 %%", cpu*100)
	}
	b.Check("after the measure")
}

// boardSessions is the large board: sessions asleep in one workspace, written to the store directly.
const boardSessions = 2000

// firstStateBudget is the most bytes of the first state the page gets on the large board (the page's
// budgets): it carries the first page of sessions and counts, so it does not grow with the board.
const firstStateBudget = 64 << 10

// The first state of a large board stays within its size, and the page shows the board.
func TestPageFirstStateOfALargeBoard(t *testing.T) {
	d := pageDaemon(t, 4)
	ws, err := d.st.Workspaces()
	if err != nil {
		t.Fatal(err)
	}
	for i := range boardSessions {
		_, err := d.st.CreateSession(store.Session{WorkspaceID: ws[0].ID, Name: fmt.Sprintf("board-%04d", i), Kind: "tab", State: "hibernated",
			Client: "board", URL: fmt.Sprintf("https://site-%d.example/a/page/of/some/length", i), Title: fmt.Sprintf("A page of the board, %d", i)})
		if err != nil {
			t.Fatal(err)
		}
	}
	req, _ := http.NewRequest("GET", d.url+"/api/v1/state", nil)
	req.Header.Set("Authorization", "Bearer "+d.owner.Token())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	var st struct {
		Sessions []json.RawMessage
		Counts   struct{ Sessions int }
	}
	if err := json.Unmarshal(body, &st); err != nil || st.Counts.Sessions != boardSessions {
		t.Fatalf("state: %v, %d sessions counted", err, st.Counts.Sessions)
	}

	b := webtest.Start(t, 1440, 900)
	at := time.Now()
	d.signIn(b, "#/")
	b.Wait(`document.querySelector('.livegrid .asleep summary')`, 10*time.Second, "the grid shows the board's asleep sessions")
	took := time.Since(at)
	b.Settle(3 * time.Second)
	b.Check("the large board")
	socket := slices.Max(append(b.Frames("/api/v1/state/socket"), 0))
	t.Logf("a board of %d sessions: first state %d bytes over REST (%d sessions in it), %d bytes on the state socket; signed in to tiles in %v",
		boardSessions, len(body), len(st.Sessions), socket, took.Round(time.Millisecond))
	for what, n := range map[string]int{"the state over REST": len(body), "the state socket's whole state": socket} {
		if n > firstStateBudget {
			t.Errorf("%s of a board of %d sessions is %d bytes, the budget is %d", what, boardSessions, n, firstStateBudget)
		}
	}
	if socket == 0 {
		t.Error("the page received no state on its socket")
	}
}
