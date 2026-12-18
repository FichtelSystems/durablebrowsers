package tools

import (
	"encoding/json"
	"testing"
)

func TestCheckStepArgsAcceptsWhatRecordingWrites(t *testing.T) {
	for tool, args := range map[string]string{
		"browser_click":       `{"ref":"e2","button":"left","double":true}`,
		"browser_type":        `{"ref":"t2e14","text":"hunter2","submit":true,"clear":false}`,
		"browser_fill":        `{"fields":[{"ref":"e1","value":"x"},{"ref":"e2","value":"y"}]}`,
		"browser_select":      `{"ref":"e3","values":["a","b"]}`,
		"browser_press":       `{"key":"Control+a"}`,
		"browser_navigate":    `{"url":"https://shop.test/path?pass=hunter2#x=1"}`,
		"browser_open":        `{"url":"shop.test/login","profile":"work shop","device":"iPhone 12"}`,
		"browser_fill_secret": `{"ref":"e4","secret":"shop","code":true}`,
		"browser_dialog":      `{"accept":true,"text":"hunter2"}`,
		"browser_tabs":        `{"action":"select","tab":"t2"}`,
		"browser_viewport":    `{"width":800,"height":600}`,
		"browser_evaluate":    `{"expression":"document.cookie"}`,
		"browser_hover":       `{"ref":"e5","x":12.5,"y":3}`,
		"browser_scroll":      `{"ref":"e5","x":1,"y":2,"deltaX":0,"deltaY":-120,"modifiers":["Control"]}`,
		"browser_drag":        `{"from":"e1","to":"e2","x":1,"y":1,"dx":null,"steps":20,"pause":100}`,
	} {
		got := stepArgs(tool, json.RawMessage(args))
		if !CheckStepArgs(tool, got) {
			t.Errorf("%s: recording wrote %q and the check refuses it", tool, got)
		}
		if !ReplayTool(tool) {
			t.Errorf("%s is not a replay tool", tool)
		}
	}
	for _, args := range []string{
		"text=hunter2", "ref=e1 text=hunter2", "ref=e1  text=••••", "ref=e1\ntext=••••", "ref=e1 secret=has space",
		"url=https://shop.test/login?pass=1", "url=https://bob:pw@shop.test", "values=a", "key=hunter2", "submit=yes", "=x", "ref=",
		"profile=" + string(make([]byte, 90)), "x=••••" + string(make([]byte, 3000)),
	} {
		if CheckStepArgs("browser_press", args) {
			t.Errorf("%q passes the check", args)
		}
	}
}
