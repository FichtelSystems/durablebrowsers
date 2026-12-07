package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// browser_render's dir is read here, on the agent's machine: the daemon takes only files.

const renderTool = "browser_render"

// withDir shows dir in browser_render's schema as the bridge gives it.
func withDir(t *mcp.Tool) *mcp.Tool {
	data, err := json.Marshal(t.InputSchema)
	if err != nil {
		return t
	}
	var schema map[string]any
	if json.Unmarshal(data, &schema) != nil {
		return t
	}
	props, _ := schema["properties"].(map[string]any)
	if props == nil {
		return t
	}
	props["dir"] = map[string]any{"type": "string", "description": "A folder on your machine, read instead of files."}
	delete(schema, "required")
	c := *t
	c.InputSchema = schema
	return &c
}

// expandDir replaces dir in browser_render's arguments with the files of that folder (relative to base), and
// says what it left out.
func expandDir(raw json.RawMessage, base string) (json.RawMessage, string, error) {
	var args map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &args) != nil {
		return raw, "", nil
	}
	d, ok := args["dir"]
	if !ok {
		return raw, "", nil
	}
	var dir string
	if err := json.Unmarshal(d, &dir); err != nil || dir == "" {
		return nil, "", errors.New("dir is a folder's path")
	}
	if _, given := args["files"]; given {
		return nil, "", errors.New("give dir or files, not both")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	files, skipped, err := readRenderDir(dir)
	if err != nil {
		return nil, "", err
	}
	delete(args, "dir")
	if args["files"], err = json.Marshal(files); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(args)
	if err != nil {
		return nil, "", err
	}
	note := ""
	if len(skipped) > 0 {
		note = "the bridge left out " + strings.Join(skipped, ", ") + " (dot files and folders, node_modules)"
	}
	return out, note, nil
}

// readRenderDir reads a folder's files as browser_render takes them, without dot files and folders,
// node_modules and anything that is not a plain file, within the render's limits.
func readRenderDir(dir string) (files map[string]string, skipped []string, err error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("dir: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("dir %s is not a folder", dir)
	}
	files = map[string]string{}
	total := 0
	err = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		name := e.Name()
		if strings.HasPrefix(name, ".") || (e.IsDir() && name == "node_modules") {
			if e.IsDir() {
				skipped = append(skipped, rel+"/")
				return filepath.SkipDir
			}
			skipped = append(skipped, rel)
			return nil
		}
		if e.IsDir() || !e.Type().IsRegular() {
			return nil
		}
		if len(files) == page.MaxRenderFiles {
			return fmt.Errorf("dir holds more than %d files: a render takes at most that", page.MaxRenderFiles)
		}
		if err := page.CheckRenderPath(rel); err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if total += len(data); total > page.MaxRenderBytes {
			return fmt.Errorf("dir holds more than %d MB: a render takes at most that", page.MaxRenderBytes>>20)
		}
		files[rel] = renderValue(data)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(skipped)
	return files, skipped, nil
}

// renderValue is a file's content as browser_render takes it: text as it is, anything else as base64.
func renderValue(data []byte) string {
	s := string(data)
	if utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !strings.HasPrefix(s, tools.RenderPrefix) {
		return s
	}
	return tools.RenderPrefix + base64.StdEncoding.EncodeToString(data)
}
