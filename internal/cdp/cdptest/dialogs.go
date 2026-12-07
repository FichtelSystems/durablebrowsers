package cdptest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Dialog struct {
	Type, Message, Default string
}

type tabExtra struct {
	dialog          *Dialog
	blocked         []request // calls the open dialog holds back, answered when it is handled
	handled         []string
	dialogOnClick   *Dialog
	intercept       bool
	chooserOnClick  string
	downloadOnClick *delayedDownload
}

type delayedDownload struct {
	d     Download
	delay time.Duration
}

type browserExtra struct {
	replay           []request
	downloadPath     map[string]string
	downloadBehavior map[string]string
	downloadEvents   map[string]bool
	canceled         []string
	permissions      map[string]map[string]string
	nextGUID         int
}

func blocked(method string) bool {
	for _, d := range []string{"Runtime.", "Accessibility.", "Input.", "DOM.", "Page.navigate", "Page.captureScreenshot"} {
		if strings.HasPrefix(method, d) {
			return true
		}
	}
	return false
}

func (b *Browser) tabLevel(r request, tab *Tab, p map[string]any) (any, []map[string]any, string, bool) {
	none := map[string]any{}
	if tab.x.dialog != nil && blocked(r.Method) {
		tab.x.blocked = append(tab.x.blocked, r)
		return deferred{}, nil, "", true
	}
	switch r.Method {
	case "Page.handleJavaScriptDialog":
		d := tab.x.dialog
		if d == nil {
			return nil, nil, "No dialog is showing", true
		}
		accept, _ := p["accept"].(bool)
		text, _ := p["promptText"].(string)
		tab.x.dialog = nil
		if accept {
			tab.x.handled = append(tab.x.handled, strings.TrimSpace("accept "+text))
		} else {
			tab.x.handled = append(tab.x.handled, "dismiss")
		}
		b.ext.replay = append(b.ext.replay, tab.x.blocked...)
		tab.x.blocked = nil
		events := b.tabEvents(tab, "Page.javascriptDialogClosed", func(string) any {
			return map[string]any{"result": accept, "userInput": text}
		})
		return none, events, "", true
	case "Page.setInterceptFileChooserDialog":
		tab.x.intercept, _ = p["enabled"].(bool)
		return none, nil, "", true
	case "Input.dispatchMouseEvent":
		if str, _ := p["type"].(string); str != "mouseReleased" {
			return nil, nil, "", false
		}
		x, _ := p["x"].(float64)
		if int(x)/10 == NodeLink && tab.x.downloadOnClick != nil {
			dd := tab.x.downloadOnClick
			tab.x.downloadOnClick = nil
			tab.Clicks = append(tab.Clicks, NodeLink)
			id := tab.ID
			go func() {
				time.Sleep(dd.delay)
				b.StartDownload(id, dd.d)
			}()
			return none, nil, "", true
		}
		if int(x)/10 != NodeButton {
			return nil, nil, "", false
		}
		switch {
		case tab.x.dialogOnClick != nil:
			d := tab.x.dialogOnClick
			tab.x.dialogOnClick = nil
			tab.Clicks = append(tab.Clicks, NodeButton)
			return none, b.openDialog(tab, *d), "", true
		case tab.x.chooserOnClick != "" && tab.x.intercept:
			mode := "selectSingle"
			if tab.x.chooserOnClick == "multiple" {
				mode = "selectMultiple"
			}
			tab.x.chooserOnClick = ""
			tab.Clicks = append(tab.Clicks, NodeButton)
			return none, b.tabEvents(tab, "Page.fileChooserOpened", func(string) any {
				return map[string]any{"frameId": tab.ID, "mode": mode, "backendNodeId": NodeField}
			}), "", true
		}
	}
	return nil, nil, "", false
}

func (b *Browser) openDialog(tab *Tab, d Dialog) []map[string]any {
	tab.x.dialog = &d
	return b.tabEvents(tab, "Page.javascriptDialogOpening", func(string) any {
		return map[string]any{"url": tab.URL, "message": d.Message, "type": d.Type, "hasBrowserHandler": false, "defaultPrompt": d.Default}
	})
}

func (b *Browser) OpenDialog(tabID string, d Dialog) bool {
	b.mu.Lock()
	t := b.tabs[tabID]
	if t == nil {
		b.mu.Unlock()
		return false
	}
	events := b.openDialog(t, d)
	b.mu.Unlock()
	b.sendAll(events)
	return true
}

func (b *Browser) DialogOnClick(tabID string, d Dialog) bool {
	return b.Edit(tabID, func(t *Tab) { t.x.dialogOnClick = &d })
}

func (b *Browser) DownloadOnLinkClick(tabID string, d Download, delay time.Duration) bool {
	return b.Edit(tabID, func(t *Tab) { t.x.downloadOnClick = &delayedDownload{d, delay} })
}

func (b *Browser) Dialogs(tabID string) (handled []string, open bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.tabs[tabID]; t != nil {
		return slices.Clone(t.x.handled), t.x.dialog != nil
	}
	return nil, false
}

func (b *Browser) ChooserOnClick(tabID, mode string) bool {
	return b.Edit(tabID, func(t *Tab) { t.x.chooserOnClick = mode })
}

func (b *Browser) Intercepting(tabID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.tabs[tabID]
	return t != nil && t.x.intercept
}

func (b *Browser) replayBlocked() {
	b.mu.Lock()
	rs := b.ext.replay
	b.ext.replay = nil
	b.mu.Unlock()
	for _, r := range rs {
		data, _ := json.Marshal(r)
		select {
		case b.in <- data:
		default:
		}
	}
}

// Stall leaves it started and never finished.
type Download struct {
	Name, URL string
	Data      []byte
	Chunks    int
	Stall     bool
}

func (b *Browser) StartDownload(tabID string, d Download) string {
	b.mu.Lock()
	t := b.tabs[tabID]
	if t == nil || !b.ext.downloadEvents[t.Context] {
		b.mu.Unlock()
		return ""
	}
	dir := b.ext.downloadPath[t.Context]
	b.ext.nextGUID++
	guid := fmt.Sprintf("0000%04d-aaaa-bbbb-cccc-dddddddddddd", b.ext.nextGUID)
	b.mu.Unlock()
	b.send(event("", "Browser.downloadWillBegin", map[string]any{"frameId": tabID, "guid": guid, "url": d.URL, "suggestedFilename": d.Name}))
	chunks := max(d.Chunks, 1)
	for i := 1; i <= chunks; i++ {
		got := len(d.Data) * i / chunks
		state := "inProgress"
		if i == chunks && !d.Stall {
			state = "completed"
		}
		if d.Stall && i == chunks {
			got = len(d.Data) / 2
		}
		b.mu.Lock()
		stopped := slices.Contains(b.ext.canceled, guid)
		if !stopped && dir != "" {
			_ = os.MkdirAll(dir, 0o700)
			_ = os.WriteFile(filepath.Join(dir, guid), d.Data[:got], 0o600)
		}
		b.mu.Unlock()
		if stopped {
			break // a canceled download sends nothing more
		}
		b.send(event("", "Browser.downloadProgress", map[string]any{"guid": guid, "totalBytes": len(d.Data), "receivedBytes": got, "state": state}))
	}
	return guid
}

func (b *Browser) DownloadPath(contextID string) (behavior, path string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ext.downloadBehavior[contextID], b.ext.downloadPath[contextID]
}

func (b *Browser) Canceled() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.ext.canceled)
}

func (b *Browser) Permissions(contextID string) map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]string{}
	for k, v := range b.ext.permissions[contextID] {
		out[k] = v
	}
	return out
}

func (b *Browser) browserLevel(r request, p map[string]any) (any, []map[string]any, string, bool) {
	str := func(k string) string { s, _ := p[k].(string); return s }
	none := map[string]any{}
	if r.SessionID != "" {
		return nil, nil, "", false
	}
	switch r.Method {
	case "Browser.setDownloadBehavior", "Browser.cancelDownload", "Browser.setPermission", "Browser.grantPermissions":
		if c := str("browserContextId"); c != "" && !b.contexts[c] {
			return nil, nil, "Failed to find browser context with id " + c, true
		}
	}
	ctx := str("browserContextId")
	switch r.Method {
	case "Browser.setDownloadBehavior":
		if b.ext.downloadPath == nil {
			b.ext.downloadPath, b.ext.downloadBehavior, b.ext.downloadEvents = map[string]string{}, map[string]string{}, map[string]bool{}
		}
		b.ext.downloadBehavior[ctx] = str("behavior")
		b.ext.downloadPath[ctx] = str("downloadPath")
		b.ext.downloadEvents[ctx], _ = p["eventsEnabled"].(bool)
		return none, nil, "", true
	case "Browser.cancelDownload":
		b.ext.canceled = append(b.ext.canceled, str("guid"))
		if dir := b.ext.downloadPath[ctx]; dir != "" && !strings.ContainsAny(str("guid"), `/\.:`) {
			_ = os.Remove(filepath.Join(dir, str("guid")))
		}
		return none, []map[string]any{event("", "Browser.downloadProgress", map[string]any{"guid": str("guid"), "state": "canceled"})}, "", true
	case "Browser.setPermission", "Browser.grantPermissions":
		if b.ext.permissions == nil {
			b.ext.permissions = map[string]map[string]string{}
		}
		if b.ext.permissions[ctx] == nil {
			b.ext.permissions[ctx] = map[string]string{}
		}
		if r.Method == "Browser.setPermission" {
			perm, _ := p["permission"].(map[string]any)
			name, _ := perm["name"].(string)
			if name == "" {
				return nil, nil, "Invalid parameters", true
			}
			b.ext.permissions[ctx][name] = str("setting")
			return none, nil, "", true
		}
		list, _ := p["permissions"].([]any)
		for _, v := range list {
			name, _ := v.(string)
			b.ext.permissions[ctx][name] = "granted"
		}
		return none, nil, "", true
	}
	return nil, nil, "", false
}
