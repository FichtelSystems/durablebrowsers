package api_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRealActionTools(t *testing.T) {
	d, site, cs := startReal(t, "worker-1")
	page := tool(t, cs, false, "browser_open", map[string]any{"url": site.URL + "/cookies", "motion": "off"})
	if !strings.Contains(page, "motion off") {
		t.Errorf("open: %s", page)
	}
	buy := refIn(t, page, `button "Buy"`)
	covered := tool(t, cs, true, "browser_click", map[string]any{"ref": buy})
	if !strings.Contains(covered, `is covered by dialog "Cookies" [ref=`) {
		t.Errorf("the covered button: %s", covered)
	}
	tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `button "Accept"`)})
	if got := tool(t, cs, false, "browser_click", map[string]any{"ref": buy}); !strings.Contains(got, `clicked button "Buy"`) || !strings.Contains(got, "Bought.") {
		t.Errorf("after the banner: %s", got)
	}

	form := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/form"})
	got := tool(t, cs, false, "browser_fill", map[string]any{"fields": []map[string]any{
		{"ref": refIn(t, form, `textbox "Name"`), "value": "Dana"},
		{"ref": refIn(t, form, `checkbox "Subscribe"`), "value": "true"},
		{"ref": refIn(t, form, `combobox "Country"`), "value": "de"},
	}})
	if !strings.Contains(got, "filled 3 fields") {
		t.Errorf("fill: %s", got)
	}
	if got = tool(t, cs, false, "browser_select", map[string]any{"ref": refIn(t, form, `listbox "Colours"`), "values": []string{"Green"}}); !strings.Contains(got, `chose "Green" in listbox "Colours"`) {
		t.Errorf("select: %s", got)
	}
	got = tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, form, `button "Send"`)})
	if !strings.Contains(got, "Sent: name=Dana; email=; message=; subscribe=on; country=de; colours=green; arrival=") {
		t.Errorf("send: %s", got)
	}

	keys := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/keys"})
	got = tool(t, cs, false, "browser_press", map[string]any{"key": "Control+k", "ref": refIn(t, keys, `textbox "Type here"`)})
	if !strings.Contains(got, `pressed Control+k in textbox "Type here"`) || !strings.Contains(got, "Pressed Control+k") {
		t.Errorf("press: %s", got)
	}
	got = tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, keys, `button "Click me"`), "double": true, "modifiers": []string{"Shift"}})
	if !strings.Contains(got, `double-clicked button "Click me" with Shift`) || !strings.Contains(got, "Clicked dblclick left Shift") {
		t.Errorf("a double click with Shift: %s", got)
	}

	drag := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/drag"})
	if got = tool(t, cs, false, "browser_hover", map[string]any{"ref": refIn(t, drag, `button "Help"`)}); !strings.Contains(got, "Opens the manual") {
		t.Errorf("hover: %s", got)
	}
	// On a loaded machine the wheel's effect can come after the answer's reading: scroll again while the
	// box still reads 0, then it reads 100 or, when the first one landed late, 200.
	log := refIn(t, drag, `region "Log"`)
	for range 5 {
		got = tool(t, cs, false, "browser_scroll", map[string]any{"ref": log, "direction": "down", "pixels": 100})
		if !strings.Contains(got, "a scrolling box is at 0 of") {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !strings.Contains(got, "scrolled down: a scrolling box is at 100 of") && !strings.Contains(got, "scrolled down: a scrolling box is at 200 of") {
		t.Errorf("scroll: %s", got)
	}
	got = tool(t, cs, false, "browser_drag", map[string]any{"from": refIn(t, drag, `button "Card"`), "to": refIn(t, drag, `button "Done"`)})
	if !strings.Contains(got, `dragged button "Card" onto button "Done"`) || !strings.Contains(got, "Card dropped on Done.") {
		t.Errorf("drag: %s", got)
	}

	up := tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/upload"})
	data := base64.StdEncoding.EncodeToString([]byte("from MCP"))
	got = tool(t, cs, false, "browser_upload", map[string]any{"ref": refIn(t, up, `button "File"`), "files": []map[string]any{{"name": "mcp.txt", "data": data}}})
	if !strings.Contains(got, `gave button "File" mcp.txt`) {
		t.Errorf("upload: %s", got)
	}
	// A path needs a folder the workspace allows; none is set.
	if got = tool(t, cs, true, "browser_upload", map[string]any{"ref": refIn(t, up, `button "File"`), "paths": []string{site.URL}}); !strings.Contains(got, "uploadFolders") {
		t.Errorf("a path without folders: %s", got)
	}
	tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, up, `button "Upload"`)})
	if ups := site.Uploads(); len(ups) != 1 || ups[0].Name != "mcp.txt" || ups[0].Data != "from MCP" {
		t.Errorf("the site received %+v", ups)
	}

	// By path, from a folder the owner allowed.
	folder := t.TempDir()
	path := filepath.Join(folder, "report.txt")
	if err := os.WriteFile(path, []byte("from a folder"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := d.st.Workspace("default")
	if err != nil {
		t.Fatal(err)
	}
	setting, _ := json.Marshal(map[string]any{"uploadFolders": []string{folder}})
	if _, err := d.st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return string(setting), nil }); err != nil {
		t.Fatal(err)
	}
	up = tool(t, cs, false, "browser_navigate", map[string]any{"url": site.URL + "/upload"})
	if got = tool(t, cs, false, "browser_upload", map[string]any{"ref": refIn(t, up, `button "File"`), "paths": []string{path}}); !strings.Contains(got, `gave button "File" report.txt`) {
		t.Errorf("upload by path: %s", got)
	}
	tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, up, `button "Upload"`)})
	if ups := site.Uploads(); len(ups) != 2 || ups[1].Name != "report.txt" || ups[1].Data != "from a folder" {
		t.Errorf("the site received %+v", ups)
	}
}
