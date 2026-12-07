package page

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"encoding/json"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// Dialogs and file choosers of the browser itself.

// dialogWait is how long a dialog may stay open before the daemon dismisses it; chooserWait how long an upload without a ref waits for a file chooser that a click just opened.
var (
	dialogWait  = 60 * time.Second
	chooserWait = 2 * time.Second
)

// maxDialogText is the most of a dialog's message a caller sees.
const maxDialogText = 200

var errDialogOpen = errors.New("a dialog is open")

// DialogInfo is the dialog that is open: its type (alert, confirm, prompt or beforeunload) and its message, cut and on one line.
type DialogInfo struct {
	Type    string
	Message string
}

// Line says it in one line for an answer, the message quoted as page text.
func (d DialogInfo) Line() string {
	kind := "a " + d.Type
	if d.Type == "alert" {
		kind = "an alert"
	}
	if d.Message == "" {
		return fmt.Sprintf("%s dialog is open: browser_dialog accepts or dismisses it", kind)
	}
	return fmt.Sprintf("%s dialog is open: %q (browser_dialog accepts or dismisses it)", kind, d.Message)
}

type openDialog struct {
	seq     int
	kind    string
	message string
	timer   *time.Timer
}

type chooser struct {
	multiple bool
	backend  int64
}

// dialogState is a page's dialog and file chooser; guarded by Page.mu.
type dialogState struct {
	open    *openDialog
	seq     int
	wake    chan struct{} // closed and replaced when the open dialog changes
	chooser *chooser
}

// dialogKind is the dialog's type as the daemon words it: only a type of the closed set, never what the browser sent as is.
func dialogKind(t string) string {
	switch t {
	case "alert", "confirm", "prompt", "beforeunload":
		return t
	}
	return "JavaScript"
}

// wakeLocked is the channel that is closed when the open dialog changes.
func (p *Page) wakeLocked() chan struct{} {
	if p.dlg.wake == nil {
		p.dlg.wake = make(chan struct{})
	}
	return p.dlg.wake
}

// changedLocked wakes whoever waits for the dialog to change.
func (p *Page) changedLocked() {
	close(p.wakeLocked())
	p.dlg.wake = make(chan struct{})
}

func (p *Page) onDialogOpening(e cdp.Event) {
	var ev struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.detached {
		return
	}
	if old := p.dlg.open; old != nil {
		old.timer.Stop()
	}
	p.dlg.seq++
	d := &openDialog{seq: p.dlg.seq, kind: dialogKind(ev.Type), message: clean(p.scrubText(ev.Message), maxDialogText)}
	d.timer = time.AfterFunc(dialogWait, func() { p.expireDialog(d.seq) })
	p.dlg.open = d
	p.changedLocked()
}

func (p *Page) onDialogClosed(cdp.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeDialogLocked(0)
}

// closeDialogLocked forgets the open dialog, when it is the one numbered seq (0 for any).
func (p *Page) closeDialogLocked(seq int) bool {
	d := p.dlg.open
	if d == nil || (seq != 0 && d.seq != seq) {
		return false
	}
	d.timer.Stop()
	p.dlg.open = nil
	p.changedLocked()
	return true
}

// expireDialog dismisses a dialog nobody answered, and says so in the next answer.
func (p *Page) expireDialog(seq int) {
	p.mu.Lock()
	d := p.dlg.open
	if d == nil || d.seq != seq || p.detached {
		p.mu.Unlock()
		return
	}
	kind := d.kind
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := p.s.Call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": false}, nil)
	var ce *cdp.Error
	if err != nil && !errors.As(err, &ce) {
		return // the tab is gone: nothing to say
	}
	p.mu.Lock()
	p.closeDialogLocked(seq)
	p.mu.Unlock()
	if err == nil {
		p.Notice(fmt.Sprintf("the %s dialog was dismissed: nobody answered it in %s", kind, dialogWait.Round(time.Second)))
	}
}

// Dialog is the dialog that is open on the tab, if one is.
func (p *Page) Dialog() (DialogInfo, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.dlg.open; d != nil {
		return DialogInfo{Type: d.kind, Message: d.message}, true
	}
	return DialogInfo{}, false
}

// HandleDialog accepts or dismisses the open dialog. text answers a prompt (the prompt's own default when empty).
func (p *Page) HandleDialog(ctx context.Context, accept bool, text string) (DialogInfo, error) {
	p.mu.Lock()
	d := p.dlg.open
	p.mu.Unlock()
	if d == nil {
		return DialogInfo{}, errors.New("no dialog is open on this tab")
	}
	info := DialogInfo{Type: d.kind, Message: d.message}
	if text != "" && d.kind != "prompt" {
		return info, fmt.Errorf("a %s dialog takes no text: only a prompt does", d.kind)
	}
	params := map[string]any{"accept": accept}
	if accept && text != "" {
		params["promptText"] = text
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := p.s.Call(cctx, "Page.handleJavaScriptDialog", params, nil)
	var ce *cdp.Error
	switch {
	case errors.As(err, &ce):
		// The browser has none showing: somebody else answered it.
		p.mu.Lock()
		p.closeDialogLocked(d.seq)
		p.mu.Unlock()
		return info, errors.New("the dialog is gone: it was answered or closed meanwhile")
	case err != nil:
		return info, err
	}
	p.mu.Lock()
	p.closeDialogLocked(d.seq)
	p.mu.Unlock()
	return info, nil
}

// ReleaseDialog dismisses an open dialog on the daemon's own time, so that something the daemon does next (reading the tab to save it) does not wait for it.
func (p *Page) ReleaseDialog() {
	p.mu.Lock()
	d := p.dlg.open
	p.mu.Unlock()
	if d == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = p.s.Call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": false}, nil)
	p.mu.Lock()
	p.closeDialogLocked(d.seq)
	p.mu.Unlock()
}

// dialogCancel returns a context that ends, with errDialogOpen, as soon as a dialog is open on the tab: a call that would wait for the page then returns at once instead of when its time is up.
func (p *Page) dialogCancel(ctx context.Context) (context.Context, context.CancelFunc) {
	cctx, cancel := context.WithCancelCause(ctx)
	go func() {
		for {
			p.mu.Lock()
			open := p.dlg.open != nil
			ch := p.wakeLocked()
			p.mu.Unlock()
			if open {
				cancel(errDialogOpen)
				return
			}
			select {
			case <-ch:
			case <-cctx.Done():
				return
			}
		}
	}()
	return cctx, func() { cancel(nil) }
}

func (p *Page) stopDialog() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closeDialogLocked(0)
}

// onChooser notes a file chooser a click opened.
func (p *Page) onChooser(e cdp.Event) {
	var ev struct {
		Mode          string `json:"mode"`
		BackendNodeID int64  `json:"backendNodeId"`
	}
	if json.Unmarshal(e.Params, &ev) != nil {
		return
	}
	c := &chooser{multiple: ev.Mode == "selectMultiple", backend: ev.BackendNodeID}
	p.mu.Lock()
	p.dlg.chooser = c
	p.signal()
	p.mu.Unlock()
	how := "one file"
	if c.multiple {
		how = "several files"
	}
	p.Notice(fmt.Sprintf("a file chooser opened (%s): browser_upload without a ref answers it", how))
}

// Chooser reports whether a file chooser is open, and whether it takes several files.
func (p *Page) Chooser() (open, multiple bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c := p.dlg.chooser; c != nil {
		return true, c.multiple
	}
	return false, false
}

// UploadChooser answers the file chooser that is open, as a person who chose the files in it would: the page gets its input and change events.
func (p *Page) UploadChooser(ctx context.Context, files []File) (names []string, err error) {
	if len(files) == 0 {
		return nil, errors.New("no files: give paths or files")
	}
	if !p.until(ctx, chooserWait, func() bool { return p.dlg.chooser != nil }) {
		return nil, errors.New("no file chooser is open: click what opens one first, or give the ref of a file input")
	}
	p.mu.Lock()
	c := p.dlg.chooser
	p.mu.Unlock()
	switch {
	case len(files) > 1 && !c.multiple:
		return nil, errors.New("the file chooser takes one file")
	case c.backend == 0:
		return nil, errors.New("this file chooser has no input to give files to")
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		path, err := p.keep(f)
		if err != nil {
			return nil, err
		}
		paths = append(paths, path)
		names = append(names, filepath.Base(path))
	}
	cctx, cancel := context.WithTimeout(ctx, actWait)
	defer cancel()
	if err := p.s.Call(cctx, "DOM.setFileInputFiles", map[string]any{"files": paths, "backendNodeId": c.backend}, nil); err != nil {
		var ce *cdp.Error
		if errors.As(err, &ce) {
			return nil, errors.New("the file chooser's input is gone from the page")
		}
		return nil, err
	}
	p.mu.Lock()
	if p.dlg.chooser == c {
		p.dlg.chooser = nil
	}
	p.mu.Unlock()
	return names, nil
}
