package page

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

func shortDialogWait(t *testing.T, d time.Duration) {
	old := dialogWait
	dialogWait = d
	t.Cleanup(func() { dialogWait = old })
}

// A dialog nobody answers is dismissed after dialogWait, and the next answer says so.
func TestUnansweredDialogIsDismissed(t *testing.T) {
	shortDialogWait(t, 100*time.Millisecond)
	_, b, p := fakePage(t, cdptest.NoFrame)
	b.OpenDialog("T0", cdptest.Dialog{Type: "alert", Message: "Hi"})
	waitFor(t, "the dialog is known", func() bool { _, open := p.Dialog(); return open })
	waitFor(t, "the dialog is dismissed", func() bool { _, open := p.Dialog(); return !open })
	if handled, open := b.Dialogs("T0"); open || !slices.Equal(handled, []string{"dismiss"}) {
		t.Errorf("the browser: %v open %v", handled, open)
	}
	waitFor(t, "the notice", func() bool { return len(notices(p)) == 1 })
	if n := notices(p); n[0] != "the alert dialog was dismissed: nobody answered it in 0s" {
		t.Errorf("notices: %q", n)
	}
}

// A dialog that was answered keeps its timer from dismissing the next one.
func TestAnsweredDialogStopsItsTimer(t *testing.T) {
	shortDialogWait(t, 150*time.Millisecond)
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	b.OpenDialog("T0", cdptest.Dialog{Type: "prompt", Message: "Name?"})
	waitFor(t, "known", func() bool { _, open := p.Dialog(); return open })
	if _, err := p.HandleDialog(ctx, true, "Ada"); err != nil {
		t.Fatal(err)
	}
	b.OpenDialog("T0", cdptest.Dialog{Type: "confirm", Message: "Sure?"})
	waitFor(t, "known again", func() bool { _, open := p.Dialog(); return open })
	time.Sleep(100 * time.Millisecond) // the first one's time would be up by now
	if _, open := p.Dialog(); !open {
		t.Error("the first dialog's timer dismissed the second")
	}
	if handled, _ := b.Dialogs("T0"); !slices.Equal(handled, []string{"accept Ada"}) {
		t.Errorf("answered %v", handled)
	}
}

// The tabs' own close and save never wait for a dialog: it is dismissed first, and the page that was stopped answers the read.
func TestCloseAndSaveDoNotWaitForADialog(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	id, _ := b.OpenPopup("T0", "https://shop.test/popup/child")
	waitTabs(t, ctx, tabs, 2)
	b.OpenDialog("T0", cdptest.Dialog{Type: "beforeunload"})
	waitFor(t, "known", func() bool { _, open := tabs.Selected().Dialog(); return open })

	start := time.Now()
	saved, err := tabs.Save(ctx)
	if err != nil || saved.URL != "https://shop.test/start" {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("save took %v", time.Since(start))
	}
	if _, open := b.Dialogs("T0"); open {
		t.Error("the dialog is still open")
	}

	// A tab closed with a dialog open: dismissed, then closed.
	if err := tabs.Select(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	b.OpenDialog(id, cdptest.Dialog{Type: "beforeunload"})
	waitFor(t, "known in t2", func() bool { _, open := tabs.Selected().Dialog(); return open })
	start = time.Now()
	if _, err := tabs.Close(ctx, "t2"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("close took %v", time.Since(start))
	}
	sent := strings.Join(b.Calls(), " ")
	if i, j := strings.LastIndex(sent, "Page.handleJavaScriptDialog"), strings.LastIndex(sent, "Target.closeTarget"); i < 0 || j < i {
		t.Errorf("the dialog was not dismissed before the tab was closed: %s", sent)
	}
}

// A click that is under way when a dialog opens ends at once.
func TestActionEndsWhenADialogOpens(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if _, err := p.Snapshot(ctx, SnapshotOptions{}); err != nil {
		t.Fatal(err)
	}
	b.OpenDialog("T0", cdptest.Dialog{Type: "alert", Message: "Hi"})
	waitFor(t, "known", func() bool { _, open := p.Dialog(); return open })
	start := time.Now()
	if _, _, err := p.Click(ctx, "e2"); err == nil {
		t.Error("a click on a stopped page worked")
	}
	if time.Since(start) > time.Second {
		t.Errorf("the click took %v", time.Since(start))
	}
}

// A file chooser a click opened is waited for a moment by the upload, and the files go to the input the browser named.
func TestChooserGetsFiles(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	p.SetUploads(t.TempDir())
	if _, err := p.Snapshot(ctx, SnapshotOptions{}); err != nil {
		t.Fatal(err)
	}
	b.ChooserOnClick("T0", "multiple")
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if n := notices(p); len(n) != 1 || n[0] != "a file chooser opened (several files): browser_upload without a ref answers it" {
		t.Errorf("notices: %q", n)
	}
	names, err := p.UploadChooser(ctx, []File{{Name: "a.txt", Data: []byte("a")}, {Name: "b.txt", Data: []byte("b")}})
	if err != nil || !slices.Equal(names, []string{"a.txt", "b.txt"}) {
		t.Fatalf("%v %v", names, err)
	}
	tab, _ := b.TabAt("https://shop.test/start")
	if len(tab.Files) != 2 {
		t.Errorf("the input got %v", tab.Files)
	}
	if open, _ := p.Chooser(); open {
		t.Error("the chooser stayed open")
	}
	// A navigation ends a chooser of the document that is gone.
	b.ChooserOnClick("T0", "single")
	if _, _, err := p.Click(ctx, "e2"); err != nil {
		t.Fatal(err)
	}
	if open, _ := p.Chooser(); !open {
		t.Fatal("no chooser")
	}
	if _, err := p.Navigate(ctx, "https://shop.test/other"); err != nil {
		t.Fatal(err)
	}
	if open, _ := p.Chooser(); open {
		t.Error("a chooser outlived its document")
	}
	old := chooserWait
	chooserWait = 20 * time.Millisecond
	defer func() { chooserWait = old }()
	if _, err := p.UploadChooser(ctx, []File{{Name: "a.txt", Data: []byte("a")}}); err == nil || !strings.Contains(err.Error(), "no file chooser is open") {
		t.Errorf("without a chooser: %v", err)
	}
}

// fakeDownloads is tabs whose browser has a folder for downloads.
func fakeDownloads(t *testing.T) (context.Context, *cdptest.Browser, *Tabs, string) {
	t.Helper()
	ctx, b, tabs := fakeTabs(t)
	dir := filepath.Join(t.TempDir(), "downloads")
	if err := tabs.EnableDownloads(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if behavior, path := b.DownloadPath(""); behavior != "allowAndName" || path != dir {
		t.Fatalf("the browser was told %q %q", behavior, path)
	}
	return ctx, b, tabs, dir
}

func downloadStates(tabs *Tabs) []string {
	var out []string
	for _, d := range tabs.Downloads() {
		out = append(out, d.ID+" "+d.Name+" "+d.State)
	}
	return out
}

// A session keeps at most MaxDownloads; one more is canceled, and a counted notice says so once.
func TestDownloadsAreBoundedInNumber(t *testing.T) {
	_, b, tabs, _ := fakeDownloads(t)
	for range MaxDownloads + 3 {
		b.StartDownload("T0", cdptest.Download{Name: "f.txt", URL: "https://files.test/f", Data: []byte("x")})
	}
	waitFor(t, "all are done", func() bool {
		n := 0
		for _, d := range tabs.Downloads() {
			if d.State == DownloadDone {
				n++
			}
		}
		return n == MaxDownloads && len(b.Canceled()) == 3
	})
	var refused []string
	for _, n := range notices(tabs.Selected()) {
		if strings.Contains(n, "refused") {
			refused = append(refused, n)
		}
	}
	if len(refused) != 1 || refused[0] != "3 downloads were refused: a session keeps at most 20" {
		t.Errorf("the refusal: %q", refused)
	}
}

// A download that takes the session over its bytes is canceled and its file removed; the others stay.
func TestDownloadsAreBoundedInBytes(t *testing.T) {
	old := downloadCap
	downloadCap = 1000
	defer func() { downloadCap = old }()
	_, b, tabs, dir := fakeDownloads(t)
	b.StartDownload("T0", cdptest.Download{Name: "one.bin", URL: "https://files.test/1", Data: make([]byte, 600), Chunks: 4})
	b.StartDownload("T0", cdptest.Download{Name: "two.bin", URL: "https://files.test/2", Data: make([]byte, 1000), Chunks: 4})
	waitFor(t, "the second is over the cap", func() bool {
		s := downloadStates(tabs)
		return len(s) == 2 && s[0] == "d1 one.bin done" && s[1] == "d2 two.bin too big" && len(b.Canceled()) == 1
	})
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("the folder holds %d files", len(entries))
	}
	if _, _, err := tabs.ReadDownload(context.Background(), "d2", 0, 10); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("read of a download over the cap: %v", err)
	}
}

// A download that is still coming is waited for a moment, then the read says how far it is.
func TestReadDownloadWaitsThenSaysStillComing(t *testing.T) {
	old := downloadWait
	downloadWait = 50 * time.Millisecond
	defer func() { downloadWait = old }()
	ctx, b, tabs, _ := fakeDownloads(t)
	b.StartDownload("T0", cdptest.Download{Name: "slow.bin", URL: "https://files.test/s", Data: make([]byte, 100), Stall: true})
	waitFor(t, "started", func() bool { return len(tabs.Downloads()) == 1 })
	if _, _, err := tabs.ReadDownload(ctx, "d1", 0, 10); err == nil || !strings.Contains(err.Error(), "still coming") {
		t.Errorf("a stalled download: %v", err)
	}
}

// A download is the session's, not another session's: in a shared browser a frame that is in none of the tabs is not ours.
func TestDownloadOfAnotherContextIsNotOurs(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	tabs, err := NewTabs(ctx, b.CDP(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	defer tabs.Detach()
	tabs.createCtx = "C-other" // as the tabs of a session in a shared browser
	if tabs.ownsDownload("T-nobody") {
		t.Error("a download of a frame that is in none of the tabs is the session's")
	}
	if !tabs.ownsDownload("T0") {
		t.Error("a download of the tab's own frame is not")
	}
}

// Every permission the setting can name is one that internal/page knows to set, so a name added to the setting cannot be granted by nothing.
func TestEveryPermissionOfTheSettingIsMapped(t *testing.T) {
	for _, name := range settings.Permissions {
		if !KnownPermission(name) {
			t.Errorf("%s is in settings.Permissions but SetPermissions has no browser permission for it", name)
		}
	}
	if len(permissionNames) != len(settings.Permissions) {
		t.Errorf("%d mapped, %d in the setting", len(permissionNames), len(settings.Permissions))
	}
}

func TestSourceHostAndNames(t *testing.T) {
	for raw, want := range map[string]string{
		"https://files.example:8443/a/b.csv?x=1": "files.example",
		"blob:https://app.example/uuid":          "app.example",
		"data:text/plain,hi":                     "this page",
		"":                                       "unknown",
	} {
		if got := sourceHost(raw); got != want {
			t.Errorf("%q: %q, want %q", raw, got, want)
		}
	}
}

// A click on a link that starts a download says so in its own answer, also when the browser announces the download well after the click's grace for a navigation (150 ms) is over, and a click that downloads nothing is not held.
func TestClickAnswersWithALateDownloadNotice(t *testing.T) {
	ctx, b, tabs, _ := fakeDownloads(t)
	p := tabs.Selected()
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b.DownloadOnLinkClick("T0", cdptest.Download{Name: "late.csv", URL: "https://files.test/late.csv", Data: []byte("a,b")}, 400*time.Millisecond)
	if _, navigated, err := p.Click(ctx, refOf(t, snap, `link "Next page"`)); err != nil || navigated {
		t.Fatalf("click: navigated %v, %v", navigated, err)
	}
	got := notices(p)
	if len(got) != 1 || !strings.Contains(got[0], `a download started: "late.csv"`) {
		t.Errorf("the click's answer lacks the notice: %q", got)
	}
}

// A click on a link that goes nowhere and downloads nothing waits no longer than the grace.
func TestLinkClickWithoutDownloadWaitsOnlyTheGrace(t *testing.T) {
	ctx, b, tabs, _ := fakeDownloads(t)
	p := tabs.Selected()
	old := downloadGrace
	downloadGrace = 300 * time.Millisecond
	defer func() { downloadGrace = old }()
	snap, err := p.Snapshot(ctx, SnapshotOptions{})
	if err != nil {
		t.Fatal(err)
	}
	b.DownloadOnLinkClick("T0", cdptest.Download{Name: "never.csv", URL: "https://files.test/n", Data: []byte("x")}, time.Hour)
	start := time.Now()
	if _, _, err := p.Click(ctx, refOf(t, snap, `link "Next page"`)); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > actionGrace+downloadGrace+400*time.Millisecond {
		t.Errorf("the click took %v", d)
	}
}
