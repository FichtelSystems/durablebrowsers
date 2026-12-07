package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExpandDir(t *testing.T) {
	base := t.TempDir()
	writeFiles(t, filepath.Join(base, "site"), map[string]string{
		"index.html":           "<p>hi</p>",
		"css/style.css":        "p{color:red}",
		"pic.png":              "\x89PNG\x00\x01",
		"odd.txt":              "base64:not really",
		".env":                 "SECRET=1",
		".git/HEAD":            "ref",
		"node_modules/x/a.js":  "x",
		"css/.cache/style.map": "{}",
	})
	out, note, err := expandDir(json.RawMessage(`{"dir": "site", "keep": true}`), base)
	if err != nil {
		t.Fatal(err)
	}
	var args struct {
		Files map[string]string
		Dir   *string
		Keep  bool
	}
	if err := json.Unmarshal(out, &args); err != nil {
		t.Fatal(err)
	}
	if args.Dir != nil || !args.Keep || len(args.Files) != 4 {
		t.Fatalf("arguments: %s", out)
	}
	if args.Files["index.html"] != "<p>hi</p>" || args.Files["css/style.css"] != "p{color:red}" ||
		args.Files["pic.png"] != "base64:iVBORwAB" || !strings.HasPrefix(args.Files["odd.txt"], "base64:") {
		t.Errorf("files: %q", args.Files)
	}
	if note != "the bridge left out .env, .git/, css/.cache/, node_modules/ (dot files and folders, node_modules)" {
		t.Errorf("note: %q", note)
	}

	// Without dir the arguments pass as they are.
	raw := json.RawMessage(`{"files": {"index.html": "x"}}`)
	if out, note, err := expandDir(raw, base); err != nil || string(out) != string(raw) || note != "" {
		t.Errorf("no dir: %s %q %v", out, note, err)
	}
	for args, want := range map[string]string{
		`{"dir": "site", "files": {}}`: "not both",
		`{"dir": ""}`:                  "a folder's path",
		`{"dir": "nowhere"}`:           "dir:",
		`{"dir": "site/index.html"}`:   "is not a folder",
	} {
		if _, _, err := expandDir(json.RawMessage(args), base); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", args, err, want)
		}
	}

	many := filepath.Join(base, "many")
	list := map[string]string{}
	for i := range 201 {
		list[strconv.Itoa(i)+".txt"] = ""
	}
	writeFiles(t, many, list)
	if _, _, err := expandDir(json.RawMessage(`{"dir": "many"}`), base); err == nil || !strings.Contains(err.Error(), "more than 200 files") {
		t.Errorf("201 files: %v", err)
	}
	writeFiles(t, filepath.Join(base, "big"), map[string]string{"a": strings.Repeat("x", 6<<20), "b": strings.Repeat("x", 6<<20)})
	if _, _, err := expandDir(json.RawMessage(`{"dir": "big"}`), base); err == nil || !strings.Contains(err.Error(), "10 MB") {
		t.Errorf("12 MB: %v", err)
	}
}

// The bridge shows dir in the tool's schema, reads the folder and sends its files: the daemon never sees dir.
func TestBridgeRendersADir(t *testing.T) {
	rec := &seen{}
	c, key := memDaemonWith(t, rec, "full")
	project := t.TempDir()
	writeFiles(t, filepath.Join(project, "site"), map[string]string{"index.html": "<p>hi</p>", "style.css": "p{}", ".git/HEAD": "ref"})
	b := &bridge{common: c, key: key, client: "claude-code", dir: project,
		startDaemon: func(common) error { t.Error("a daemon runs; none must start"); return nil }, waitFor: time.Second}
	cs := stdioClient(t, b)

	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var schema string
	for _, tl := range list.Tools {
		if tl.Name == "browser_render" {
			data, _ := json.Marshal(tl.InputSchema)
			schema = string(data)
		}
	}
	if !strings.Contains(schema, `"dir"`) || !strings.Contains(schema, `"files"`) {
		t.Fatalf("browser_render's schema through the bridge: %s", schema)
	}

	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "browser_render", Arguments: map[string]any{"dir": "site"}})
	if err != nil || res.IsError {
		t.Fatalf("render: %v %+v", err, res)
	}
	var texts []string
	images := 0
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			texts = append(texts, c.Text)
		case *mcp.ImageContent:
			images++
		}
	}
	all := strings.Join(texts, "\n")
	if images != 1 || !strings.Contains(all, "rendered 2 files, the tab is closed") || !strings.Contains(all, "the bridge left out .git/") {
		t.Errorf("%d pictures, text:\n%s", images, all)
	}
}
