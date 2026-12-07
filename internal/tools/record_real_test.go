package tools

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
)

func refIn(t *testing.T, text, role, name string) string {
	t.Helper()
	m := regexp.MustCompile(role + ` "` + regexp.QuoteMeta(name) + `"[^\n]*\[ref=((?:t[0-9]+)?e[0-9]+)\]`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no %s %q in:\n%s", role, name, text)
	}
	return m[1]
}

// A sign-in on the fixture site is five steps, each with a picture before and after, and the password typed
// into it is in none of them: not in the arguments, the lines, the addresses, the index or the files.
func TestRealRecordingFiveSteps(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	const secret = "Kettle-7731-secret"

	login := g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	user, pass := refIn(t, login, "textbox", "Username"), refIn(t, login, "textbox", "Password")
	remember, button := refIn(t, login, "checkbox", "Remember me"), refIn(t, login, "button", "Sign in")
	g.ok("browser_type", `{"ref": "`+user+`", "text": "dw"}`)
	g.ok("browser_type", `{"ref": "`+pass+`", "text": "`+secret+`"}`)
	g.ok("browser_click", `{"ref": "`+remember+`"}`)
	g.ok("browser_click", `{"ref": "`+button+`"}`)
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, "Signed in as dw") {
		t.Fatalf("not signed in:\n%s", text)
	}
	x, steps := g.replay(5)

	want := []string{"browser_navigate", "browser_type", "browser_type", "browser_click", "browser_click"}
	dir := g.r.host.ReplayDir(x)
	for i, st := range steps {
		t.Logf("step %d %s %s · %s → %s · %d ms · before %s after %s clip %d · %s", st.N, st.Tool, st.Args, st.URLBefore, st.URLAfter, st.Millis, st.Before, st.After, st.Clip, st.Elements)
		if st.Tool != want[i] {
			t.Errorf("step %d is %s, want %s", st.N, st.Tool, want[i])
		}
		for _, name := range []string{st.Before, st.After} {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !bytes.HasPrefix(b, []byte{0xff, 0xd8}) {
				t.Errorf("step %d: the picture %q is not a JPEG: %v", st.N, name, err)
			}
		}
		row, _ := json.Marshal(st)
		if strings.Contains(string(row), secret) {
			t.Errorf("step %d holds the password: %s", st.N, row)
		}
	}
	var els []page.Element
	if err := json.Unmarshal([]byte(steps[2].Elements), &els); err != nil || len(els) != 1 ||
		els[0].Line != `textbox "Password" [ref=`+pass+`]` || els[0].Locator == nil || els[0].Box == nil || els[0].Box.Width < 10 {
		t.Errorf("the password field: %q %v", steps[2].Elements, err)
	}
	if !strings.Contains(steps[2].Args, "text=••••") {
		t.Errorf("the password's arguments: %q", steps[2].Args)
	}
	if !strings.HasSuffix(steps[4].URLAfter, "/account") || steps[1].URLBefore != site.URL+"/login" {
		t.Errorf("the addresses: %q, %q", steps[1].URLBefore, steps[4].URLAfter)
	}
	if steps[4].After == steps[1].Before || steps[4].After == steps[4].Before {
		t.Errorf("the pictures did not follow the page: %+v", steps)
	}

	// Not in a file of the replay, and not in the database's files.
	data := filepath.Dir(filepath.Dir(dir))
	var files []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		files = append(files, filepath.Join(dir, e.Name()))
	}
	for _, name := range []string{"t.db", "t.db-wal"} {
		files = append(files, filepath.Join(data, name))
	}
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds the password", f)
		}
	}
}

// What recording adds to a call: a step whose page does not change, and one that changes it, measured as the
// time the recorder spent around the act.
func TestRealRecordingCost(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	login := g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	remember := refIn(t, login, "checkbox", "Remember me")
	first := g.r.rec.last()
	g.replay(1)
	time.Sleep(time.Second) // the screencast's first frame

	measure := func(tool, args string) (median, worst time.Duration) {
		var spent []time.Duration
		for range 20 {
			g.ok(tool, args)
			spent = append(spent, g.r.rec.last())
		}
		slices.Sort(spent)
		return spent[len(spent)/2], spent[len(spent)-1]
	}
	still, stillWorst := measure("browser_press", `{"key": "Shift"}`)
	changed, changedWorst := measure("browser_click", `{"ref": "`+remember+`"}`)
	t.Logf("recording per step: first step (no frame yet, screenshots) %v; page unchanged median %v, worst %v; page changed median %v, worst %v",
		first, still, stillWorst, changed, changedWorst)
	// The limit catches what would cost an order of magnitude more on any machine (a screenshot on every step is
	// 40 to 120 ms), not a busy one.
	if still > 60*time.Millisecond || changed > 60*time.Millisecond {
		t.Errorf("recording costs too much: unchanged %v, changed %v", still, changed)
	}
}
