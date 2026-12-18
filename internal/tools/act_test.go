package tools

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestActionTools(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	g.browser().Change(func() {
		g.browser().Kinds[cdptest.NodeField] = "select"
		g.browser().Kinds[cdptest.NodeButton] = "checkbox:off"
	})
	for _, tc := range []struct{ tool, args, want string }{
		{"browser_click", `{"ref": "e2", "button": "right", "double": true, "modifiers": ["Control"]}`, `right-double-clicked button "Go" with Control`},
		{"browser_click", `{"ref": "e2"}`, `clicked button "Go"`},
		{"browser_press", `{"key": "Shift+Tab"}`, "pressed Shift+Tab"},
		{"browser_select", `{"ref": "e1", "values": ["de"]}`, `chose "de" in textbox "Search"`},
		{"browser_fill", `{"fields": [{"ref": "e2", "value": "true"}, {"ref": "e1", "value": "en"}]}`, "filled 2 fields"},
		{"browser_hover", `{"ref": "e3"}`, `hovered link "Next page"`},
		{"browser_scroll", `{"direction": "down"}`, "scrolled down: the page is at 720 of 1100 px"},
		{"browser_scroll", `{"ref": "e2"}`, `scrolled button "Go" into view`},
		{"browser_drag", `{"from": "e1", "to": "e2"}`, `dragged textbox "Search" onto button "Go": no drop event and no element changed`},
		{"browser_click", `{"ref": "e2", "x": 6, "y": 2}`, `clicked button "Go" at 6, 2`},
		{"browser_hover", `{"ref": "e2", "x": 1, "y": 1}`, `hovered button "Go" at 1, 1`},
		{"browser_scroll", `{"ref": "e2", "x": 2, "y": 3, "deltaY": -120, "modifiers": ["Control"]}`, `turned the wheel by 0, -120 over button "Go" at 2, 3 with Control: the page let the browser scroll or zoom`},
		{"browser_scroll", `{"deltaX": 50}`, `turned the wheel by 50, 0: the page let the browser scroll or zoom`},
		{"browser_drag", `{"from": "e1", "to": "e2", "x": 1, "y": 1, "steps": 3, "pause": 20}`, `dragged textbox "Search" onto button "Go" at 1, 1:`},
		{"browser_drag", `{"from": "e1", "dy": 20}`, `dragged textbox "Search" by 0, 20:`},
	} {
		res := g.call(tc.tool, tc.args)
		head, _, _ := strings.Cut(res.Text, "\n")
		if res.IsError || !strings.Contains(head, " · "+tc.want) {
			t.Errorf("%s %s:\n%s\nwant %q on the head line", tc.tool, tc.args, res.Text, tc.want)
		}
	}
	tab := g.tab()
	if !slices.Contains(tab.Mouse, "mousePressed right 2 2") {
		t.Errorf("the right double click with Control: %q", tab.Mouse)
	}
	if !slices.Contains(tab.Keys, "rawKeyDown Tab 8") {
		t.Errorf("Shift+Tab: %q", tab.Keys)
	}
	if !slices.Equal(tab.Selected, []string{"en"}) {
		t.Errorf("the select of the fill: %v", tab.Selected)
	}
	for args, want := range map[string]string{
		`{"ref": "e2", "button": "back"}`:    "button",
		`{"ref": "e2", "modifiers": ["Fn"]}`: "modifier",
	} {
		if res := g.call("browser_click", args); !res.IsError || !strings.Contains(res.Text, want) {
			t.Errorf("browser_click %s: %+v", args, res)
		}
	}
	if res := g.call("browser_press", `{"key": "Hyper+x"}`); !res.IsError {
		t.Errorf("an unknown chord: %+v", res)
	}
	for _, tc := range []struct{ tool, args, want string }{
		{"browser_click", `{"ref": "e2", "x": 6}`, "give x and y together"},
		{"browser_click", `{"ref": "e2", "x": 60, "y": 2}`, "is outside e2"},
		{"browser_scroll", `{"direction": "down", "deltaY": 100}`, "not both"},
		{"browser_scroll", `{"ref": "e2", "x": 1, "y": 1}`, "go with deltaX or deltaY"},
		{"browser_drag", `{"from": "e1"}`, "give to (a ref), or dx and dy"},
		{"browser_drag", `{"from": "e1", "to": "e2", "dx": 5}`, "not both"},
		{"browser_drag", `{"from": "e1", "to": "e2", "steps": 51}`, "steps is 1 to 50"},
	} {
		if res := g.call(tc.tool, tc.args); !res.IsError || !strings.Contains(res.Text, tc.want) {
			t.Errorf("%s %s: %+v, want %q", tc.tool, tc.args, res, tc.want)
		}
	}
}

func TestOpenWithMotion(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_open", `{"motion": "off"}`)
	if res.IsError || !strings.Contains(res.Text, "motion off") {
		t.Fatalf("open: %+v", res)
	}
	tab := g.tab()
	if !tab.ReducedMotion || len(tab.Scripts) != 1 {
		t.Errorf("the page: reduced %v, %d scripts", tab.ReducedMotion, len(tab.Scripts))
	}
	if res := g.call("browser_open", `{"motion": "slow"}`); !res.IsError {
		t.Errorf("an unknown motion: %+v", res)
	}
}

// A path is uploaded only from a folder the workspace names, never from the data folder, and bytes always.
func TestUploadRule(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.call("browser_snapshot", `{}`)
	g.browser().Change(func() { g.browser().Kinds[cdptest.NodeLink] = "file" })

	allowed, other := t.TempDir(), t.TempDir()
	write := func(dir, name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	ok := write(allowed, "ok.txt")
	no := write(other, "no.txt")
	data := g.r.host.DataDir()
	secret := write(data, "secret.txt")
	upload := func(paths ...string) *Result {
		args, _ := json.Marshal(map[string]any{"ref": "e3", "paths": paths})
		return g.call("browser_upload", string(args))
	}
	if res := upload(ok); !res.IsError || !strings.Contains(res.Text, "uploadFolders names no folder") {
		t.Errorf("no folders set: %+v", res)
	}
	setting, _ := json.Marshal(map[string]any{"uploadFolders": []string{allowed, data}})
	if _, err := g.r.store.UpdateWorkspace(g.c.WorkspaceID, "", func(string) (string, error) { return string(setting), nil }); err != nil {
		t.Fatal(err)
	}
	res := upload(ok)
	if res.IsError || !strings.Contains(res.Text, "gave link \"Next page\" ok.txt") {
		t.Fatalf("an allowed path: %+v", res)
	}
	if files := g.tab().Files; len(files) != 1 || filepath.Base(files[0]) != "ok.txt" {
		t.Errorf("the input has %v", files)
	}
	for path, want := range map[string]string{
		no:                          notInFolder,
		secret:                      inDataFolder,
		"ok.txt":                    notAbsolute,
		`\\server\share\x.txt`:      networkPath,
		filepath.Join(allowed, "x"): notReadable,
		allowed:                     notReadable,
		filepath.Join(allowed, "..", filepath.Base(other), "no.txt"): notInFolder,
	} {
		res := upload(path)
		if !res.IsError || res.Text != want {
			t.Errorf("%s: %q, want %q", path, res.Text, want)
		}
		if strings.Contains(res.Text, filepath.Base(path)) && filepath.Base(path) != "" && path != "ok.txt" {
			t.Errorf("the refusal repeats the path: %q", res.Text)
		}
	}
	// A link inside an allowed folder does not lead out of it.
	link := filepath.Join(allowed, "link.txt")
	if err := os.Symlink(no, link); err == nil {
		if res := upload(link); !res.IsError || res.Text != notInFolder {
			t.Errorf("a link out of the folder: %+v", res)
		}
	} else {
		t.Logf("no link made (%v): the link case is not tried here", err)
	}
	bytes := base64.StdEncoding.EncodeToString([]byte("hello"))
	if res := g.call("browser_upload", `{"ref": "e3", "files": [{"name": "a.txt", "data": "`+bytes+`"}]}`); res.IsError || !strings.Contains(res.Text, "a.txt") {
		t.Errorf("bytes: %+v", res)
	}
	if res := g.call("browser_upload", `{"ref": "e3", "files": [{"name": "a.txt", "data": "not base64!"}]}`); !res.IsError {
		t.Errorf("bad bytes: %+v", res)
	}
	if res := g.call("browser_upload", `{"ref": "e3"}`); !res.IsError {
		t.Errorf("nothing to upload: %+v", res)
	}
}

func TestWithRef(t *testing.T) {
	for ref, want := range map[string]string{
		"e12": "browser_click e12", "": "browser_click", "e12 and more": "browser_click", "<b>secret</b>": "browser_click", "E1": "browser_click",
	} {
		if got := withRef("browser_click", ref); got != want {
			t.Errorf("withRef(%q) = %q, want %q", ref, got, want)
		}
	}
}
