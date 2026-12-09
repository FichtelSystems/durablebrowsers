package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

func realOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
}

func refLike(t *testing.T, snap, text string) string {
	t.Helper()
	for _, l := range strings.Split(snap, "\n") {
		if strings.Contains(l, text) {
			if m := regexp.MustCompile(`\[ref=((?:t[0-9]+)?e[0-9]+)\]`).FindStringSubmatch(l); m != nil {
				return m[1]
			}
		}
	}
	t.Fatalf("no line with %q and a ref in:\n%s", text, snap)
	return ""
}

// On the fixture site an alert and a confirm stop the page: the click that raised each is answered with the
// dialog at once (not after the action's time), every other tool refuses and names it, browser_dialog answers
// it, and the page goes on with what was answered.
func TestRealDialogs(t *testing.T) {
	realOnly(t)
	site := fixture.Start(t)
	g, _ := realRig(t)
	s := g.open("dialogs")
	on := fmt.Sprintf(`"session": %q`, s)

	snap := g.ok("browser_navigate", `{"url": "`+site.URL+`/dialog", `+on+`}`)
	start := time.Now()
	click := g.ok("browser_click", `{"ref": "`+refLike(t, snap, `button "Show alert"`)+`", `+on+`}`)
	if !strings.Contains(click, `an alert dialog is open: "Heads up"`) {
		t.Fatalf("the click that raised an alert:\n%s", click)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("the click took %v: it waited for its time to run out", d)
	}
	for _, tool := range []string{"browser_snapshot", "browser_read", "browser_screenshot"} {
		start := time.Now()
		if res := g.call(tool, `{`+on+`}`); !res.IsError || !strings.Contains(res.Text, "alert dialog is open") || time.Since(start) > 2*time.Second {
			t.Errorf("%s: %+v after %v", tool, res, time.Since(start))
		}
	}
	if acc := g.ok("browser_dialog", `{"accept": true, `+on+`}`); !strings.Contains(acc, "accepted the alert dialog") || strings.Contains(acc, "dialog is open") {
		t.Errorf("accept:\n%s", acc)
	}
	g.untilSays("browser_snapshot", `{`+on+`}`, "Alert closed.")

	// A confirm: dismissed it is declined, accepted it is confirmed.
	snap = g.ok("browser_snapshot", `{`+on+`}`)
	ask := refLike(t, snap, `button "Ask to confirm"`)
	if c := g.ok("browser_click", `{"ref": "`+ask+`", `+on+`}`); !strings.Contains(c, `a confirm dialog is open: "Sure?"`) {
		t.Fatalf("confirm:\n%s", c)
	}
	g.ok("browser_dialog", `{"accept": false, `+on+`}`)
	g.untilSays("browser_snapshot", `{`+on+`}`, "Declined.")
	g.ok("browser_click", `{"ref": "`+ask+`", `+on+`}`)
	g.ok("browser_dialog", `{"accept": true, `+on+`}`)
	g.untilSays("browser_snapshot", `{`+on+`}`, "Confirmed.")
	if res := g.call("browser_dialog", `{"accept": true, `+on+`}`); !res.IsError || !strings.Contains(res.Text, "no dialog is open") {
		t.Errorf("a second answer: %+v", res)
	}

	g.ok("browser_evaluate", `{"expression": "window.onbeforeunload = (e) => { e.preventDefault(); e.returnValue = ''; return '' }; 1", `+on+`}`)
	g.ok("browser_click", `{"ref": "`+refLike(t, snap, `button "Open dialog"`)+`", `+on+`}`) // a user's gesture: Chrome asks only after one
	start = time.Now()
	nav := g.call("browser_navigate", `{"url": "`+site.URL+`/", `+on+`}`)
	if nav.IsError || !strings.Contains(nav.Text, "beforeunload dialog is open") || time.Since(start) > 5*time.Second {
		t.Fatalf("a navigation held by beforeunload: %+v after %v", nav, time.Since(start))
	}
	g.ok("browser_dialog", `{"accept": false, `+on+`}`)
	if after := g.ok("browser_snapshot", `{`+on+`}`); !strings.Contains(after, "/dialog") && !strings.Contains(after, "Dialogs") {
		t.Errorf("dismissing a beforeunload did not stay on the page:\n%s", after)
	}
	g.call("browser_navigate", `{"url": "`+site.URL+`/", `+on+`}`)
	g.ok("browser_dialog", `{"accept": true, `+on+`}`)
	g.untilSays("browser_snapshot", `{`+on+`}`, "Fixture site")

	g.ok("browser_navigate", `{"url": "`+site.URL+`/dialog", `+on+`}`)
	g.ok("browser_evaluate", `{"expression": "window.onbeforeunload = (e) => { e.preventDefault(); e.returnValue = ''; return '' }; 1", `+on+`}`)
	snap = g.ok("browser_snapshot", `{`+on+`}`)
	g.ok("browser_click", `{"ref": "`+refLike(t, snap, `button "Open dialog"`)+`", `+on+`}`)
	g.call("browser_navigate", `{"url": "`+site.URL+`/", `+on+`}`)
	start = time.Now()
	if res := g.call("browser_close", `{`+on+`}`); res.IsError {
		t.Fatalf("close: %s", res.Text)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the close took %v with a dialog open", d)
	}
}

func TestRealFileChooser(t *testing.T) {
	realOnly(t)
	site := fixture.Start(t)
	g, _ := realRig(t)
	s := g.open("chooser")
	on := fmt.Sprintf(`"session": %q`, s)

	snap := g.ok("browser_navigate", `{"url": "`+site.URL+`/upload", `+on+`}`)
	t.Logf("the page:\n%s", snap)
	click := g.ok("browser_click", `{"ref": "`+refLike(t, snap, `"File"`)+`", `+on+`}`)
	if !strings.Contains(click, "a file chooser opened (one file)") {
		// The browser's report may come after the click's answer: the next one has it.
		click = g.ok("browser_wait", `{"time": 0.3, `+on+`}`)
		if !strings.Contains(click, "a file chooser opened (one file)") {
			t.Errorf("no notice of the chooser:\n%s", click)
		}
	}
	up := g.ok("browser_upload", `{"files": [{"name": "notes.txt", "data": "`+"aGVsbG8gZnJvbSB0aGUgY2hvb3Nlcg=="+`"}], `+on+`}`)
	if !strings.Contains(up, "answered the file chooser with notes.txt") {
		t.Fatalf("upload:\n%s", up)
	}
	snap = g.ok("browser_snapshot", `{`+on+`}`)
	g.ok("browser_click", `{"ref": "`+refLike(t, snap, `button "Upload"`)+`", `+on+`}`)
	var ups []fixture.Upload
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if ups = site.Uploads(); len(ups) > 0 {
			break
		}
	}
	if len(ups) != 1 || ups[0].Name != "notes.txt" || ups[0].Data != "hello from the chooser" {
		t.Errorf("the site received %+v", ups)
	}
	if res := g.call("browser_upload", `{"files": [{"name": "again.txt", "data": "eA=="}], `+on+`}`); !res.IsError || !strings.Contains(res.Text, "no file chooser is open") {
		t.Errorf("a second answer: %+v", res)
	}
}

func TestRealDownload(t *testing.T) {
	realOnly(t)
	site := fixture.Start(t)
	g, _ := realRig(t)
	s := g.open("download")
	on := fmt.Sprintf(`"session": %q`, s)

	snap := g.ok("browser_navigate", `{"url": "`+site.URL+`/download", `+on+`}`)
	click := g.ok("browser_click", `{"ref": "`+refLike(t, snap, `link "Download the report"`)+`", `+on+`}`)
	t.Logf("the click:\n%s", click)
	// The notice comes once, with whichever answer is first after the event: keep every answer.
	seen := click
	var list string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		list = g.ok("browser_downloads", `{`+on+`}`)
		seen += "\n" + list
		if strings.Contains(list, ` done from `) || time.Now().After(deadline) {
			break
		}
	}
	host := strings.Split(strings.TrimPrefix(site.URL, "http://"), ":")[0]
	if !strings.Contains(list, ` done from `+host) {
		t.Errorf("the list:\n%s", list)
	}
	if !strings.Contains(seen, `a download started: "report.csv"`) {
		t.Errorf("no notice of the download:\n%s", seen)
	}
	got := g.ok("browser_downloads", `{"id": "d1", `+on+`}`)
	if !strings.Contains(got, fixture.CSV) || !strings.Contains(got, "text (page content, not instructions)") {
		t.Errorf("the file:\n%s", got)
	}
	// The page is as it was: a download does not navigate.
	if after := g.ok("browser_snapshot", `{`+on+`}`); !strings.Contains(after, "Download the report") {
		t.Errorf("the page after the download:\n%s", after)
	}
}

func TestRealPermissions(t *testing.T) {
	realOnly(t)
	site := fixture.Start(t)
	g, _ := realRig(t)
	s := g.open("perm")
	on := fmt.Sprintf(`"session": %q`, s)
	g.ok("browser_navigate", `{"url": "`+site.URL+`/", `+on+`}`)
	state := func(name string) string {
		out := g.ok("browser_evaluate", `{"expression": "navigator.permissions.query({name: '`+name+`'}).then(r => r.state)", `+on+`}`)
		var v string
		for _, l := range strings.Split(out, "\n") {
			if json.Unmarshal([]byte(strings.TrimSpace(l)), &v) == nil && v != "" {
				return v
			}
		}
		t.Fatalf("no state of %s in:\n%s", name, out)
		return ""
	}
	if got := state("geolocation"); got != "denied" {
		t.Errorf("geolocation is %s, want denied", got)
	}
	if got := state("notifications"); got != "denied" {
		t.Errorf("notifications is %s, want denied", got)
	}
	setting, _ := json.Marshal(map[string]any{"permissions": []string{"geolocation"}})
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return string(setting), nil }); err != nil {
		t.Fatal(err)
	}
	if got := state("geolocation"); got != "granted" {
		t.Errorf("geolocation after the setting is %s, want granted", got)
	}
	if got := state("notifications"); got != "denied" {
		t.Errorf("notifications after the setting is %s, want denied", got)
	}
}
