package page

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// shortWait makes an action give up on its element at once.
func shortWait(t *testing.T) {
	t.Helper()
	was, pause := actWait, actPause
	actWait, actPause = 200*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { actWait, actPause = was, pause })
}

func tab(t *testing.T, b *cdptest.Browser) cdptest.Tab {
	t.Helper()
	for _, tb := range b.Tabs() {
		if tb.ID == "T0" {
			return tb
		}
	}
	t.Fatal("no tab T0")
	return cdptest.Tab{}
}

// The fake page's refs: e1 the field, e2 the button, e3 the link.

// An action waits for its element: one that moves or is hidden for a while is clicked once it is ready.
func TestClickWaitsUntilReady(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
		b.Ready[cdptest.NodeButton] = []string{"hidden", "moving", "covered", "moving"}
	})
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if got := tab(t, b).Clicks; !slices.Equal(got, []int{cdptest.NodeButton}) {
		t.Errorf("clicks %v", got)
	}
}

// What stays in the way is named with a ref, and that ref can be read.
func TestClickCoveredNamesWhatIsInTheWay(t *testing.T) {
	shortWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
		b.Ready[cdptest.NodeButton] = []string{"covered!"}
		b.Blocker = cdptest.NodeBanner
	})
	snap(t, ctx, p, SnapshotOptions{})
	_, _, err := p.Click(ctx, "e2")
	want := `e2 (button "Go") is covered by dialog "Cookies" [ref=e4]: close it first`
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
	if n, err := p.node("e4"); err != nil || n.backend != cdptest.NodeBanner {
		t.Errorf("the ref of what is in the way: %+v, %v", n, err)
	}
	if got := tab(t, b).Clicks; len(got) != 0 {
		t.Errorf("a covered element was clicked: %v", got)
	}
	// Asked again, it keeps its ref.
	if _, _, err := p.Click(ctx, "e2"); err == nil || !strings.Contains(err.Error(), "[ref=e4]") {
		t.Errorf("again: %v", err)
	}
	b.Blocker = 0
	if _, _, err := p.Click(ctx, "e2"); err == nil || !strings.Contains(err.Error(), "covered by another element") {
		t.Errorf("without a name: %v", err)
	}
}

func TestNotReadyErrors(t *testing.T) {
	shortWait(t)
	for state, want := range map[string]string{
		"hidden!":   `e2 (button "Go") is not visible`,
		"moving!":   `e2 (button "Go") did not stop moving`,
		"disabled!": `e2 (button "Go") is disabled`,
		"gone":      `e2 (button "Go") is gone from the page: take a new snapshot`,
	} {
		ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
			b.Ready[cdptest.NodeButton] = []string{state}
		})
		snap(t, ctx, p, SnapshotOptions{})
		if _, _, err := p.Click(ctx, "e2"); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v, want %q", state, err, want)
		}
	}
}

func TestClickOptions(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, err := p.ClickWith(ctx, "e2", ClickOptions{Button: "right", Double: true, Modifiers: []string{"Control", "shift"}}); err != nil {
		t.Fatal(err)
	}
	want := []string{"mouseMoved  0 10", "mousePressed right 1 10", "mouseReleased right 1 10", "mousePressed right 2 10", "mouseReleased right 2 10"}
	if got := tab(t, b).Mouse; !slices.Equal(got, want) {
		t.Errorf("mouse:\n%q\nwant\n%q", got, want)
	}
	if _, _, err := p.ClickWith(ctx, "e2", ClickOptions{Button: "back"}); err == nil {
		t.Error("an unknown button was taken")
	}
	if _, _, err := p.ClickWith(ctx, "e2", ClickOptions{Modifiers: []string{"Hyper"}}); err == nil {
		t.Error("an unknown modifier was taken")
	}
}

func TestParseChord(t *testing.T) {
	for in, want := range map[string]string{
		"Enter": "Enter", "enter": "Enter", "a": "a", "Control+a": "Control+a", "ctrl+shift+K": "Control+Shift+K",
		"Shift+a": "Shift+A", "Control++": "Control++", "+": "+", "Space": "Space", "F5": "F5", "Cmd+Enter": "Meta+Enter",
	} {
		c, err := parseChord(in)
		if err != nil || c.String() != want {
			t.Errorf("parseChord(%q) = %q, %v; want %q", in, c.String(), err, want)
		}
	}
	for _, in := range []string{"", "Hyper+a", "a+b", "NoSuchKey"} {
		if _, err := parseChord(in); err == nil {
			t.Errorf("parseChord(%q) took it", in)
		}
	}
	c, _ := parseChord("Control+a")
	if c.key.text != "" || c.bits() != modControl || c.key.code != "KeyA" || c.key.vk != 'A' {
		t.Errorf("Control+a: %+v", c)
	}
	c, _ = parseChord("Shift+a")
	if c.key.text != "A" {
		t.Errorf("Shift+a types %q", c.key.text)
	}
}

func TestPress(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	pressed, desc, _, err := p.Press(ctx, "e1", "Control+Shift+k")
	if err != nil || pressed != "Control+Shift+K" || desc != `textbox "Search"` {
		t.Fatalf("press: %q %q %v", pressed, desc, err)
	}
	want := []string{"rawKeyDown Control 2", "rawKeyDown Shift 10", "rawKeyDown K 10", "keyUp K 10", "keyUp Shift 2", "keyUp Control 0"}
	if got := tab(t, b).Keys; !slices.Equal(got, want) {
		t.Errorf("keys:\n%q\nwant\n%q", got, want)
	}
	if _, _, _, err := p.Press(ctx, "e2", "Enter"); err == nil || !strings.Contains(err.Error(), "cannot take the focus") {
		t.Errorf("a button the fake cannot focus: %v", err)
	}
}

func TestSelect(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "select" })
	snap(t, ctx, p, SnapshotOptions{})
	desc, chosen, err := p.Select(ctx, "e1", []string{"de", "English"})
	if err != nil || desc != `textbox "Search"` || !slices.Equal(chosen, []string{"de", "English"}) {
		t.Fatalf("select: %q %v %v", desc, chosen, err)
	}
	if got := tab(t, b).Selected; !slices.Equal(got, []string{"de", "English"}) {
		t.Errorf("selected %v", got)
	}
	if _, _, err := p.Select(ctx, "e2", []string{"x"}); err == nil || !strings.Contains(err.Error(), "not a select") {
		t.Errorf("a button: %v", err)
	}
	if _, _, err := p.Select(ctx, "e1", nil); err == nil {
		t.Error("no values was taken")
	}
}

func TestFill(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
		b.Kinds[cdptest.NodeButton] = "checkbox:off"
		b.Kinds[cdptest.NodeLink] = "file"
	})
	snap(t, ctx, p, SnapshotOptions{})
	filled, err := p.Fill(ctx, []Field{{"e1", "shoes"}, {"e2", "true"}})
	if err != nil || len(filled) != 2 {
		t.Fatalf("fill: %v %v", filled, err)
	}
	tb := tab(t, b)
	if tb.Field != "shoes" || !slices.Equal(tb.Clicks, []int{cdptest.NodeButton}) {
		t.Errorf("field %q, clicks %v", tb.Field, tb.Clicks)
	}
	filled, err = p.Fill(ctx, []Field{{"e1", "boots"}, {"e3", "x"}})
	if err == nil || !strings.Contains(err.Error(), "browser_upload") || !strings.Contains(err.Error(), `filled before it: textbox "Search"`) || len(filled) != 1 {
		t.Errorf("a file input: %v %v", filled, err)
	}
	if _, err := p.Fill(ctx, []Field{{"e2", "maybe"}}); err == nil || !strings.Contains(err.Error(), `"true" or "false"`) {
		t.Errorf("a checkbox given maybe: %v", err)
	}
	if got := tab(t, b).Field; got != "boots" {
		t.Errorf("field %q", got)
	}
}

func TestUpload(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeLink] = "file" })
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, err := p.Upload(ctx, "e3", []File{{Name: "a.txt", Data: []byte("x")}}); err == nil || !strings.Contains(err.Error(), "takes no uploads") {
		t.Errorf("a page without a folder for uploads: %v", err)
	}
	// A folder that cannot be made keeps nothing, and counts nothing.
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p.SetUploads(filepath.Join(notADir, "uploads"))
	if _, _, err := p.Upload(ctx, "e3", []File{{Name: "a.txt", Data: []byte("abc")}}); err == nil || strings.Contains(err.Error(), notADir) {
		t.Errorf("a folder that cannot be made: %v", err)
	}
	if p.kept != 0 {
		t.Errorf("a file that was not kept counts %d bytes", p.kept)
	}
	dir := filepath.Join(t.TempDir(), "uploads", "s_1")
	p.SetUploads(dir)
	_, names, err := p.Upload(ctx, "e3", []File{{Name: "a.txt", Data: []byte("a")}, {Name: `..\..\evil:name.txt`, Data: []byte("hello")}})
	if err != nil || !slices.Equal(names, []string{"a.txt", "evil_name.txt"}) {
		t.Fatalf("upload: %v %v", names, err)
	}
	files := tab(t, b).Files
	if len(files) != 2 {
		t.Fatalf("files %v", files)
	}
	for _, f := range files {
		if rel, err := filepath.Rel(dir, f); err != nil || strings.HasPrefix(rel, "..") {
			t.Errorf("%s is not in the page's folder", f)
		}
	}
	if data, err := os.ReadFile(files[1]); err != nil || string(data) != "hello" {
		t.Errorf("the bytes: %q, %v", data, err)
	}
	if _, _, err := p.Upload(ctx, "e2", []File{{Name: "a.txt"}}); err == nil || !strings.Contains(err.Error(), "no file input") {
		t.Errorf("a button: %v", err)
	}
	big := make([]byte, MaxKept)
	_, _, err = p.Upload(ctx, "e3", []File{{Name: "big.bin", Data: big}})
	if err == nil || !strings.Contains(err.Error(), "at most") || strings.Contains(err.Error(), dir) {
		t.Errorf("over the page's cap: %v", err)
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf": "report.pdf", "../../x.txt": "x.txt", `C:\Users\x\y.txt`: "y.txt", "": "upload", "..": "upload",
		"a\x00b": "a_b", "con?.txt": "con_.txt",
		// The names of devices, which Windows opens instead of a file.
		"NUL": "_NUL", "CON": "_CON", "COM1": "_COM1", "CONOUT$": "_CONOUT$", "nul.txt": "_nul.txt", "lpt9.log": "_lpt9.log",
		"console.txt": "console.txt",
	} {
		if got := FileName(in); got != want {
			t.Errorf("FileName(%q) = %q, want %q", in, got, want)
		}
	}
}

// One deadline bounds an action: a page that never answers the check does not hold the call.
func TestActionHasOneDeadline(t *testing.T) {
	shortWait(t)
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Silent["Runtime.callFunctionOn"] = true })
	snap(t, ctx, p, SnapshotOptions{})
	start := time.Now()
	_, _, err := p.Click(ctx, "e2")
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("a page that does not answer: %v", err)
	}
	if d := time.Since(start); d > actWait+time.Second {
		t.Errorf("the click took %v, over its bound of %v", d, actWait)
	}
}

// A drag waits for both of its elements within one deadline, not one each.
func TestDragHasOneDeadline(t *testing.T) {
	shortWait(t)
	ctx, _, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) {
		b.Ready[cdptest.NodeField] = []string{"moving!"}
		b.Ready[cdptest.NodeButton] = []string{"moving!"}
	})
	snap(t, ctx, p, SnapshotOptions{})
	start := time.Now()
	if _, _, _, err := p.Drag(ctx, "e1", "e2"); err == nil {
		t.Fatal("a drag of moving elements")
	}
	if d := time.Since(start); d > actWait+500*time.Millisecond {
		t.Errorf("the drag took %v, over its bound of %v", d, actWait)
	}
}

func TestTooManyItems(t *testing.T) {
	ctx, _, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	if _, err := p.Fill(ctx, make([]Field, MaxItems+1)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many fields: %v", err)
	}
	if _, _, err := p.Select(ctx, "e1", make([]string, MaxItems+1)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many values: %v", err)
	}
}

// A frame of another process attached before motion is set off gets it too.
func TestMotionReachesEveryFrame(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.RemoteFrame)
	snap(t, ctx, p, SnapshotOptions{}) // the frame is attached
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	if n := len(tab(t, b).Scripts); n != 2 {
		t.Errorf("%d scripts, want one for the tab and one for its frame", n)
	}
	if err := p.SetMotion(ctx, MotionPage); err != nil {
		t.Fatal(err)
	}
	if n := len(tab(t, b).Scripts); n != 0 {
		t.Errorf("%d scripts are left", n)
	}
}

func TestScroll(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	_, where, err := p.Scroll(ctx, "", "down", 0)
	if err != nil || where != "the page is at 720 of 1100 px" {
		t.Fatalf("scroll: %q %v", where, err)
	}
	if _, where, err = p.Scroll(ctx, "e2", "down", 5000); err != nil || where != "the page is at 1100 of 1100 px (the end)" {
		t.Errorf("scroll over e2: %q %v", where, err)
	}
	if _, _, err := p.Scroll(ctx, "", "sideways", 0); err == nil {
		t.Error("an unknown direction was taken")
	}
	if desc, where, err := p.Scroll(ctx, "e3", "", 0); err != nil || desc != `link "Next page"` || where != "" {
		t.Errorf("into view: %q %q %v", desc, where, err)
	}
	if n := tab(t, b).ScrollY; n != 1100 {
		t.Errorf("scrolled to %v", n)
	}
}

// On a page scrolled down the hit test asks about the document's point under the element, not the view's: the click is not taken for covered.
func TestClickOnAScrolledPage(t *testing.T) {
	shortWait(t)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	if _, _, err := p.Scroll(ctx, "", "down", 600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if got := tab(t, b).Clicks; !slices.Equal(got, []int{cdptest.NodeButton}) {
		t.Errorf("clicks %v", got)
	}
}

func TestDrag(t *testing.T) {
	for _, html := range []bool{false, true} {
		ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.HTMLDrag = html })
		snap(t, ctx, p, SnapshotOptions{})
		from, to, _, err := p.Drag(ctx, "e1", "e2")
		if err != nil || from != `textbox "Search"` || to != `button "Go"` {
			t.Fatalf("drag: %q %q %v", from, to, err)
		}
		got := strings.Join(tab(t, b).Mouse, ", ")
		want := "mouseMoved left 0 0, mousePressed left 1 0, mouseMoved left 0 0, mouseMoved left 0 0, mouseMoved left 0 0, mouseReleased left 1 0"
		if html {
			want = "mouseMoved left 0 0, mousePressed left 1 0, mouseMoved left 0 0, mouseMoved left 0 0, mouseMoved left 0 0, drag dragEnter, drag dragOver, drag drop, mouseReleased left 1 0"
		}
		if got != want {
			t.Errorf("html drag %v:\n%s\nwant\n%s", html, got, want)
		}
	}
}

// A motion the tab did not take is not the page's: the next call asks again.
func TestMotionThatFailedIsAskedAgain(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Fail["Emulation.setEmulatedMedia"] = "no" })
	if err := p.SetMotion(ctx, MotionOff); err == nil {
		t.Fatal("a motion the tab refused")
	}
	if got := p.Motion(); got != MotionPage {
		t.Errorf("the page has %q after a failure", got)
	}
	b.Change(func() { delete(b.Fail, "Emulation.setEmulatedMedia") })
	if err := p.SetMotion(ctx, MotionOff); err != nil || p.Motion() != MotionOff {
		t.Errorf("asked again: %q, %v", p.Motion(), err)
	}
}

func TestMotion(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if p.Motion() != MotionPage {
		t.Errorf("motion %q before any", p.Motion())
	}
	if err := p.SetMotion(ctx, MotionOff); err != nil {
		t.Fatal(err)
	}
	tb := tab(t, b)
	if !tb.ReducedMotion || len(tb.Scripts) != 1 {
		t.Fatalf("off: reduced %v, scripts %d", tb.ReducedMotion, len(tb.Scripts))
	}
	for _, src := range tb.Scripts {
		if !strings.Contains(src, "animation-duration: 0s") {
			t.Errorf("the script: %s", src)
		}
	}
	if err := p.SetMotion(ctx, MotionReduced); err != nil {
		t.Fatal(err)
	}
	if tb = tab(t, b); !tb.ReducedMotion || len(tb.Scripts) != 0 {
		t.Errorf("reduced: reduced %v, scripts %d", tb.ReducedMotion, len(tb.Scripts))
	}
	if err := p.SetMotion(ctx, MotionPage); err != nil {
		t.Fatal(err)
	}
	if tb = tab(t, b); tb.ReducedMotion || p.Motion() != MotionPage {
		t.Errorf("page: reduced %v, %q", tb.ReducedMotion, p.Motion())
	}
	if err := p.SetMotion(ctx, "slow"); err == nil {
		t.Error("an unknown motion was taken")
	}
}
