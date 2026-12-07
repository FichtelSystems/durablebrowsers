package page

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"
)

// MaxStorage caps the sessionStorage a saved tab keeps, in bytes of its keys and values together.
const MaxStorage = 256 << 10

// Tab is what is kept of a tab while its session sleeps: the page that was shown, where it was scrolled to, and the sessionStorage of its origin.
type Tab struct {
	URL   string `json:"url"`
	Title string `json:"title"`
	// ScrollX and ScrollY are the page's scroll position in CSS pixels.
	ScrollX float64 `json:"scrollX,omitempty"`
	ScrollY float64 `json:"scrollY,omitempty"`
	// Origin is the page's origin, and the one whose sessionStorage Storage is; empty for a page without one (about:blank, a data: page, Chrome's error page).
	Origin string `json:"origin,omitempty"`
	// Storage is the origin's sessionStorage as pairs of key and value, in the order the page has them.
	Storage [][2]string `json:"storage,omitempty"`
	// Unkept is how many values were left out above MaxStorage; on a session's saved tab, over all its tabs.
	Unkept int `json:"unkept,omitempty"`
	// Others are the session's other tabs, in their order, when it had more than one: this tab is the selected one, and Position says how many of Others came before it.
	Others []Tab `json:"others,omitempty"`
	// ID is the tab's id in its session ("t3"), which a wake gives it again.
	ID       string `json:"id,omitempty"`
	Position int    `json:"position,omitempty"`
}

// readTab reads what Save keeps beyond the address.
const readTab = `(() => {
	const out = {x: scrollX, y: scrollY, origin: location.origin, items: []}
	try {
		for (let i = 0; i < sessionStorage.length; i++) {
			const k = sessionStorage.key(i)
			out.items.push([k, sessionStorage.getItem(k)])
		}
	} catch (e) { out.items = [] }
	return out
})()`

// Save reads what a tab is to come back to: the page that is shown (Info: not one the tab was sent to and whose server has not answered), its title, its scroll position and its sessionStorage, the latter capped at MaxStorage.
func (p *Page) Save(ctx context.Context) (Tab, error) {
	url, title, err := p.Info(ctx)
	if err != nil {
		return Tab{}, err
	}
	// What is kept holds no value a fill of a secret typed (secret.go).
	t := Tab{URL: p.Scrub(url), Title: p.Scrub(title)}
	var res struct {
		Result struct {
			Value struct {
				X      float64     `json:"x"`
				Y      float64     `json:"y"`
				Origin string      `json:"origin"`
				Items  [][2]string `json:"items"`
			} `json:"value"`
		} `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	params := map[string]any{"expression": readTab, "returnByValue": true}
	if err := p.s.Call(ctx, "Runtime.evaluate", params, &res); err != nil || len(res.ExceptionDetails) > 0 {
		return t, nil
	}
	v := res.Result.Value
	t.ScrollX, t.ScrollY = v.X, v.Y
	if v.Origin != "" && v.Origin != "null" {
		t.Origin = v.Origin
		if len(v.Items) > 0 {
			for i := range v.Items {
				v.Items[i] = [2]string{p.Scrub(v.Items[i][0]), p.Scrub(v.Items[i][1])}
			}
			t.Storage, t.Unkept = capStorage(v.Items, MaxStorage)
		}
	}
	return t, nil
}

// capStorage keeps the pairs that fit into max bytes, the smallest first, and counts the ones it left out.
func capStorage(items [][2]string, max int) (kept [][2]string, unkept int) {
	size := func(kv [2]string) int { return len(kv[0]) + len(kv[1]) }
	total := 0
	for _, kv := range items {
		total += size(kv)
	}
	if total <= max {
		return items, 0
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return size(items[a]) - size(items[b]) })
	keep := make([]bool, len(items))
	total = 0
	for _, i := range order {
		if total+size(items[i]) > max {
			unkept++
			continue
		}
		total += size(items[i])
		keep[i] = true
	}
	for i, kv := range items {
		if keep[i] {
			kept = append(kept, kv)
		}
	}
	return kept, unkept
}

// restoreWait is how long Restore may take to put back the scroll position and to take its script away again, on its own time.
const restoreWait = 5 * time.Second

// scriptGrace is how long after the navigation would give up the script that puts sessionStorage back still writes.
var scriptGrace = 5 * time.Second

// Restore loads a saved tab: its sessionStorage first, then the page, then the scroll position.
func (p *Page) Restore(ctx context.Context, t Tab) (note string, err error) {
	if t.URL == "" || t.URL == "about:blank" {
		return "", nil
	}
	if t.Origin != "" && len(t.Storage) > 0 {
		deadline := time.Now().Add(navigateWait + scriptGrace).UnixMilli()
		src, err := storageScript(t.Origin, t.Storage, deadline)
		if err != nil {
			return "", err
		}
		var added struct {
			Identifier string `json:"identifier"`
		}
		if err := p.s.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": src}, &added); err != nil {
			return "", fmt.Errorf("page: put back sessionStorage: %w", err)
		}
		defer func() {
			rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restoreWait)
			defer cancel()
			_ = p.s.Call(rctx, "Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": added.Identifier}, nil)
		}()
	}
	note, err = p.Navigate(ctx, t.URL)
	if err != nil {
		return note, err
	}
	if t.ScrollX != 0 || t.ScrollY != 0 {
		// Numbers the daemon formats, not text of the page.
		expr := "scrollTo(" + strconv.FormatFloat(t.ScrollX, 'f', -1, 64) + ", " + strconv.FormatFloat(t.ScrollY, 'f', -1, 64) + ")"
		rctx, cancel := context.WithTimeout(ctx, restoreWait)
		defer cancel()
		_ = p.s.Call(rctx, "Runtime.evaluate", map[string]any{"expression": expr}, nil)
	}
	return note, nil
}

// storageScript is the script that puts sessionStorage back until deadline, in Unix milliseconds by the browser's clock.
func storageScript(origin string, items [][2]string, deadline int64) (string, error) {
	o, err := json.Marshal(origin)
	if err != nil {
		return "", err
	}
	d, err := json.Marshal(items)
	if err != nil {
		return "", err
	}
	return `(function (origin, items, deadline) {
	if (Date.now() > deadline || window !== window.top || location.origin !== origin) return
	try { for (const [k, v] of items) sessionStorage.setItem(k, v) } catch (e) {}
})(` + string(o) + `, ` + string(d) + `, ` + strconv.FormatInt(deadline, 10) + `)`, nil
}
