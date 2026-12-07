package tools

import (
	"strings"
	"testing"
)

const renderArgs = `{"files": {"index.html": "<p>hi</p>", "style.css": "p{color:red}", "a.png": "base64:iVBORw0K"}`

func TestRenderToolClosesOrKeepsItsTab(t *testing.T) {
	g := newRig(t)
	res := g.call("browser_render", renderArgs+`}`)
	if res.IsError || len(res.Image) == 0 {
		t.Fatalf("render: %s", res.Text)
	}
	if !strings.Contains(res.Text, "rendered 3 files, the tab is closed") || !strings.Contains(res.Text, "new browser") {
		t.Errorf("render:\n%s", res.Text)
	}
	for _, tab := range g.browser().Tabs() {
		if strings.Contains(tab.URL, ".render.invalid") {
			t.Errorf("the render's tab is open after a render that closes it: %s", tab.URL)
		}
	}
	if len(res.Text) > 400 {
		t.Errorf("the answer is %d characters:\n%s", len(res.Text), res.Text)
	}

	res = g.call("browser_render", renderArgs+`, "keep": true, "width": 600, "height": 400, "delay": 10}`)
	if res.IsError || !strings.Contains(res.Text, "kept as tab t3") || !strings.Contains(res.Text, "tab t3 (2 open)") {
		t.Fatalf("keep:\n%s", res.Text)
	}
	if !strings.Contains(res.Address, ".render.invalid/index.html") {
		t.Errorf("the kept tab is at %q", res.Address)
	}
	if list := g.call("browser_tabs", `{}`); !strings.Contains(list.Text, "> t3 ") {
		t.Errorf("list:\n%s", list.Text)
	}
}

func TestRenderToolRefuses(t *testing.T) {
	g := newRig(t)
	for args, want := range map[string]string{
		`{"dir": "site"}`:                       "dir is read by the stdio bridge",
		`{"files": {"../x.html": "x"}}`:         "no empty, . or .. parts",
		`{"files": {"C:/x.html": "x"}}`:         "drive letter",
		`{"files": {"a.html": "x"}}`:            `entry "index.html" is not one of the files`,
		`{"files": {"index.html": "base64:%"}}`: "is not base64",
		renderArgs + `, "delay": 20000}`:        "delay is 0 to 10000 ms",
		renderArgs + `, "width": 20}`:           "width and height are 100 to 8000",
	} {
		if got := g.failing("browser_render", args); !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", args, got, want)
		}
	}
	if !LargeBody("browser_render") || LargeBody("browser_click") {
		t.Error("only the tools that take files take a large body")
	}
}

func TestRenderFilesLimits(t *testing.T) {
	many := map[string]string{}
	for i := 0; i <= 200; i++ {
		many[strings.Repeat("a", i+1)] = ""
	}
	if _, err := RenderFiles(many); err == nil {
		t.Error("201 files were taken")
	}
	big := strings.Repeat("x", 6<<20)
	if _, err := RenderFiles(map[string]string{"a": big, "b": big}); err == nil || !strings.Contains(err.Error(), "10 MB") {
		t.Errorf("12 MB: %v", err)
	}
	got, err := RenderFiles(map[string]string{"a.bin": "base64:AAEC", "t.txt": "base64"})
	if err != nil || string(got["a.bin"]) != "\x00\x01\x02" || string(got["t.txt"]) != "base64" {
		t.Errorf("%q %v", got, err)
	}
}
