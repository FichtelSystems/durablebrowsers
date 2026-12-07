package tools

import (
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func fakeTree(extra ...map[string]any) []map[string]any {
	node := func(id, role, name string, backend int, kids ...string) map[string]any {
		n := map[string]any{
			"nodeId": id, "ignored": false, "childIds": kids, "backendDOMNodeId": backend,
			"role": map[string]any{"value": role}, "name": map[string]any{"value": name},
		}
		if id != "1" {
			n["parentId"] = "1"
		}
		return n
	}
	kids := []string{"2", "3", "4", "5"}
	nodes := []map[string]any{
		node("1", "RootWebArea", "Fake page", 1),
		node("2", "heading", "Fake page", 2),
		node("3", "textbox", "Search", cdptest.NodeField),
		node("4", "button", "Go", cdptest.NodeButton),
		node("5", "link", "Next page", cdptest.NodeLink),
	}
	for _, e := range extra {
		kids = append(kids, e["nodeId"].(string))
		nodes = append(nodes, e)
	}
	nodes[0]["childIds"] = kids
	return nodes
}

func TestActAnswersWithTheDifference(t *testing.T) {
	g := newRig(t)
	g.call("browser_navigate", `{"url": "https://shop.test/start"}`)
	g.browser().SetTree(fakeTree())
	g.call("browser_snapshot", `{}`)
	added := map[string]any{
		"nodeId": "6", "ignored": false, "parentId": "1", "backendDOMNodeId": 60,
		"role": map[string]any{"value": "link"}, "name": map[string]any{"value": "Undo"},
	}
	g.browser().SetTree(fakeTree(added))
	res := g.call("browser_click", `{"ref": "e2"}`)
	if res.IsError {
		t.Fatalf("click: %s", res.Text)
	}
	want := "changed:\n" +
		"  - link \"Next page\" [ref=e3]\n" +
		"+ - link \"Undo\" [ref=e4]\n"
	if !strings.HasSuffix(res.Text, want) || strings.Contains(res.Text, "Search") {
		t.Errorf("the answer after a click:\n%s\nwant it to end with\n%s", res.Text, want)
	}
}
