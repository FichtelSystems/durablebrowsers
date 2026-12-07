package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func (g *rig) replay(n int) (session string, steps []store.Step) {
	g.t.Helper()
	x := g.current()
	deadline := time.Now().Add(10 * time.Second)
	for {
		steps, err := g.r.store.Steps(x, 0, 100)
		if err != nil {
			g.t.Fatal(err)
		}
		done := len(steps) == n
		for _, st := range steps {
			done = done && (st.After != "" || st.Held != "")
		}
		if done {
			return x, steps
		}
		if time.Now().After(deadline) {
			g.t.Fatalf("the replay of %s: want %d finished steps, have %+v", x, n, steps)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (g *rig) current() string {
	g.t.Helper()
	text := g.ok("browser_tabs", `{}`)
	id, _, _ := strings.Cut(text, " · ")
	if !strings.HasPrefix(id, "s_") {
		g.t.Fatalf("no session in %q", text)
	}
	return id
}

func (g *rig) files(session string) []string {
	g.t.Helper()
	entries, _ := os.ReadDir(g.r.host.ReplayDir(session))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestRecordingSteps(t *testing.T) {
	g := newRig(t)
	const secret = "hunter2"
	g.ok("browser_navigate", `{"url": "https://shop.test/start?q=`+secret+`"}`)
	g.ok("browser_snapshot", `{}`)
	g.ok("browser_type", `{"ref": "e1", "text": "`+secret+`"}`)
	g.ok("browser_click", `{"ref": "e2"}`)
	g.ok("browser_batch", `{"steps": [{"tool": "fill", "args": {"fields": [{"ref": "e1", "value": "`+secret+`"}]}},
		{"tool": "snapshot"}, {"tool": "press", "args": {"key": "Enter"}}]}`)
	g.ok("browser_screenshot", `{}`)
	x, steps := g.replay(5)

	want := []string{"browser_navigate", "browser_type", "browser_click", "browser_fill", "browser_press"}
	for i, st := range steps {
		if st.N != i+1 || st.Tool != want[i] {
			t.Errorf("step %d: %s, want %s", st.N, st.Tool, want[i])
		}
		if st.Before == "" || st.After == "" || st.Width != page.ViewWidth || st.At == 0 {
			t.Errorf("step %d lacks its pictures or its size: %+v", st.N, st)
		}
		row, _ := json.Marshal(st)
		if strings.Contains(string(row), secret) {
			t.Errorf("step %d holds what was typed: %s", st.N, row)
		}
	}
	if got := steps[0].URLAfter; got != "https://shop.test/start?q=••••" {
		t.Errorf("the address after the navigation: %q", got)
	}
	if steps[1].URLBefore != steps[0].URLAfter {
		t.Errorf("the address before the second step: %q", steps[1].URLBefore)
	}
	if !strings.Contains(steps[1].Args, "text=••••") || !strings.Contains(steps[1].Args, "ref=e1") {
		t.Errorf("the arguments of browser_type: %q", steps[1].Args)
	}
	var els []page.Element
	if err := json.Unmarshal([]byte(steps[1].Elements), &els); err != nil || len(els) != 1 {
		t.Fatalf("the element of browser_type: %q %v", steps[1].Elements, err)
	}
	e := els[0]
	if e.Ref != "e1" || e.Line != `textbox "Search" [ref=e1]` || e.Locator == nil || e.Locator.Role != "textbox" || e.Locator.Name != "Search" || e.Box == nil || e.Box.Width <= 0 {
		t.Errorf("the element: %+v %+v %+v", e, e.Locator, e.Box)
	}
	if steps[3].Elements == "" || steps[4].Elements != "" {
		t.Errorf("the elements of the batch's steps: %q, %q", steps[3].Elements, steps[4].Elements)
	}
	for _, name := range g.files(x) {
		b, err := os.ReadFile(filepath.Join(g.r.host.ReplayDir(x), name))
		if err != nil || strings.Contains(string(b), secret) {
			t.Errorf("%s holds what was typed, or cannot be read: %v", name, err)
		}
	}

	// The page does not change: the step's pictures are the last ones.
	files := len(g.files(x))
	g.ok("browser_hover", `{"ref": "e3"}`)
	_, steps = g.replay(6)
	if last := steps[5]; last.Before != steps[4].After || last.After != last.Before || last.Clip != 0 {
		t.Errorf("a step without a change: %+v after %+v", last, steps[4])
	}
	if n := len(g.files(x)); n != files {
		t.Errorf("a step without a change wrote %d files", n-files)
	}
}

// A fill of a secret is a step that keeps the secret's name and no value; from it until another document
// loads, the tab's steps keep no picture and say why.
func TestRecordingHoldsPicturesOfSecrets(t *testing.T) {
	g, _, dbPath := secretRig(t, nil)
	g.setSettings(`{"recording": "everything"}`)
	g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.ok("browser_snapshot", `{}`)
	g.ok("browser_fill_secret", `{"ref": "e1", "secret": "shop"}`)
	tab := g.tab().ID
	g.browser().Screencast(tab) // dropped by the page: a secret shows
	g.ok("browser_click", `{"ref": "e2"}`)
	g.browser().Screencast(tab)
	x, steps := g.replay(3)

	fill, click := steps[1], steps[2]
	if fill.Tool != "browser_fill_secret" || fill.Args != "ref=e1 secret=shop" || fill.Held != heldWhy || fill.After != "" || fill.Clip != 0 {
		t.Errorf("the fill: %+v", fill)
	}
	if click.Before != "" || click.After != "" || click.Clip != 0 || click.Held != heldWhy {
		t.Errorf("the step after the fill: %+v", click)
	}
	if steps[0].Held != "" || steps[0].After == "" {
		t.Errorf("the step before the fill: %+v", steps[0])
	}
	if !strings.Contains(fill.Elements, `textbox \"Search\" [ref=e1]`) {
		t.Errorf("the fill's element: %s", fill.Elements)
	}
	var places []string
	for _, st := range steps {
		row, _ := json.Marshal(st)
		places = append(places, string(row))
	}
	for _, name := range g.files(x) {
		b, _ := os.ReadFile(filepath.Join(g.r.host.ReplayDir(x), name))
		places = append(places, string(b))
		if (strings.HasPrefix(name, "0002-") && name != fill.Before) || strings.HasPrefix(name, "0003-") {
			t.Errorf("a picture of a step while a secret shows: %s", name)
		}
	}
	for _, f := range []string{dbPath, dbPath + "-wal"} {
		b, _ := os.ReadFile(f)
		places = append(places, string(b))
	}
	for i, s := range places {
		if strings.Contains(s, fillValue) || strings.Contains(s, fillCode) {
			t.Errorf("place %d holds the secret", i)
		}
	}
}

func TestRecordingClips(t *testing.T) {
	for _, tc := range []struct {
		setting string
		clip    int
	}{{`{}`, 0}, {`{"recording": "clips"}`, 2}, {`{"recording": "everything"}`, 2}} {
		t.Run(tc.setting, func(t *testing.T) {
			g := newRig(t)
			g.setSettings(tc.setting)
			g.ok("browser_navigate", `{"url": "https://shop.test/start"}`)
			g.ok("browser_snapshot", `{}`)
			x, _ := g.replay(1)
			g.ok("browser_click", `{"ref": "e2"}`)
			tab := g.tab().ID
			for range 3 {
				g.browser().Screencast(tab)
			}
			_, steps := g.replay(2)
			st := steps[1]
			if st.Clip != tc.clip || st.After != "0002-a.jpg" || st.Before == "" {
				t.Fatalf("the step: %+v, want a clip of %d", st, tc.clip)
			}
			files := strings.Join(g.files(x), " ")
			for i := 1; i <= 3; i++ {
				name := "0002-c00" + string(rune('0'+i)) + ".jpg"
				if has := strings.Contains(files, name); has != (i <= tc.clip) {
					t.Errorf("%s in %s: %v", name, files, has)
				}
			}
		})
	}
}

func TestStepAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"https://shop.test/a/b":                         "https://shop.test/a/b",
		"https://dw:pw@shop.test/login?user=dw&pass=pw": "https://shop.test/login?pass=••••&user=••••",
		"https://shop.test/cb#access_token=abc&state=1": "https://shop.test/cb#••••",
		"https://shop.test/app#/settings":               "https://shop.test/app#/settings",
		"about:blank":                                   "about:blank",
		"https://shop.test/?q=a+b&q=c":                  "https://shop.test/?q=••••",
	} {
		if got := stepAddress(raw); got != want {
			t.Errorf("stepAddress(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestActingStep(t *testing.T) {
	for _, tc := range []struct {
		tool, args string
		want       bool
	}{
		{"browser_click", `{"ref": "e1"}`, true},
		{"browser_navigate", `{"url": "x"}`, true},
		{"browser_snapshot", `{}`, false},
		{"browser_screenshot", `{}`, false},
		{"browser_open", `{}`, false},
		{"browser_open", `{"url": "https://x.test"}`, true},
		{"browser_tabs", `{}`, false},
		{"browser_tabs", `{"action": "select", "tab": "t2"}`, true},
		{"browser_animation", `{}`, false},
		{"browser_animation", `{"ref": "e2"}`, true},
		{"browser_viewport", `{}`, false},
		{"browser_viewport", `{"device": "iphone 15"}`, true},
		{"browser_batch", `{"steps": []}`, false},
		{"browser_wait", `{"text": "x"}`, false},
		{"browser_fill_secret", `{"ref": "e1", "secret": "shop"}`, true},
	} {
		if got := actingStep(tc.tool, json.RawMessage(tc.args)); got != tc.want {
			t.Errorf("%s %s: %v", tc.tool, tc.args, got)
		}
	}
}
