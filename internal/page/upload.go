package page

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// File is a file to upload: its name and its bytes.
type File struct {
	Name string
	Data []byte
}

// MaxKept is the most bytes of files one page keeps for its inputs, all uploads together.
const MaxKept = 100 << 20

// fileInput runs in the daemon's isolated world on an element and returns the file input it means: itself, the input of a label, or the one file input inside it.
const fileInput = `function(count) {
	let el = this
	if (!(el.tagName === 'INPUT' && el.type === 'file')) {
		if (el.control && el.control.type === 'file') el = el.control
		else {
			const all = el.querySelectorAll ? el.querySelectorAll('input[type=file]') : []
			if (all.length !== 1) return all.length ? 'several' : 'none'
			el = all[0]
		}
	}
	if (el.disabled) return 'disabled'
	if (count > 1 && !el.multiple) return 'single'
	return el
}`

// SetUploads names the folder the page keeps the files given to its inputs in.
func (p *Page) SetUploads(dir string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.uploads = dir
}

// errKeep is the error of a file that could not be kept: it names no folder.
var errKeep = errors.New("could not keep the file for the page")

// Upload gives a file input files, as a person who chose them in the file chooser would: the page gets its input and change events.
func (p *Page) Upload(ctx context.Context, ref string, files []File) (desc string, names []string, err error) {
	if len(files) == 0 {
		return "", nil, errors.New("no files: give paths or files")
	}
	actx, a, done := p.begin(ctx)
	defer done()
	n, err := p.node(ref)
	if err != nil {
		return "", nil, err
	}
	a.announce(actx, ref, n, nil)
	s := n.session(p)
	obj, err := a.object(actx, n)
	if err != nil {
		return "", nil, gone(ref, n, err)
	}
	var res struct {
		Result struct {
			Value    json.RawMessage `json:"value"`
			ObjectID string          `json:"objectId"`
		} `json:"result"`
	}
	params := map[string]any{"objectId": obj, "functionDeclaration": fileInput, "objectGroup": objectGroup, "arguments": []map[string]any{{"value": len(files)}}}
	if err := s.Call(actx, "Runtime.callFunctionOn", params, &res); err != nil {
		return "", nil, gone(ref, n, err)
	}
	what := fmt.Sprintf("%s (%s)", ref, n.desc)
	if res.Result.ObjectID == "" {
		var why string
		_ = json.Unmarshal(res.Result.Value, &why)
		switch why {
		case "disabled":
			return "", nil, fmt.Errorf("the file input of %s is disabled", what)
		case "single":
			return "", nil, fmt.Errorf("the file input of %s takes one file", what)
		case "several":
			return "", nil, fmt.Errorf("%s holds several file inputs: give the ref of one", what)
		}
		return "", nil, fmt.Errorf("%s is no file input and holds none", what)
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		path, err := p.keep(f)
		if err != nil {
			return "", nil, err
		}
		paths = append(paths, path)
		names = append(names, filepath.Base(path))
	}
	if err := s.Call(actx, "DOM.setFileInputFiles", map[string]any{"files": paths, "objectId": res.Result.ObjectID}, nil); err != nil {
		return "", nil, gone(ref, n, err)
	}
	return n.desc, names, nil
}

// keep writes a file's bytes into a folder of its own under the page's, so that two files of one name are both kept, and answers with its path.
func (p *Page) keep(f File) (string, error) {
	p.mu.Lock()
	dir := p.uploads
	switch {
	case dir == "":
		p.mu.Unlock()
		return "", errors.New("this page takes no uploads")
	case p.kept+int64(len(f.Data)) > MaxKept:
		p.mu.Unlock()
		return "", fmt.Errorf("this page keeps at most %d MB of uploaded files: open a new session for more", MaxKept>>20)
	}
	p.kept += int64(len(f.Data))
	p.mu.Unlock()
	// What was not kept goes back to the budget.
	failed := func() (string, error) {
		p.mu.Lock()
		p.kept -= int64(len(f.Data))
		p.mu.Unlock()
		return "", errKeep
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return failed()
	}
	sub, err := os.MkdirTemp(dir, "f")
	if err != nil {
		return failed()
	}
	path := filepath.Join(sub, FileName(f.Name))
	if err := os.WriteFile(path, f.Data, 0o600); err != nil {
		return failed()
	}
	return path, nil
}

// reserved are the names Windows gives to devices, in any case and with any extension: a file named so is no file.
var reserved = func() map[string]bool {
	m := map[string]bool{"con": true, "prn": true, "aux": true, "nul": true, "conin$": true, "conout$": true}
	for i := 0; i <= 9; i++ {
		m[fmt.Sprintf("com%d", i)] = true
		m[fmt.Sprintf("lpt%d", i)] = true
	}
	for _, r := range "¹²³" {
		m["com"+string(r)] = true
		m["lpt"+string(r)] = true
	}
	return m
}()

// FileName makes a name a caller gave a file into one a folder takes: its last part, without separators or control characters, at most 100 characters, and never a device's name.
func FileName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, filepath.Base(strings.ReplaceAll(name, `\`, "/")))
	name = strings.Trim(name, " .")
	if r := []rune(name); len(r) > 100 {
		name = string(r[len(r)-100:])
	}
	if name == "" || name == "_" {
		return "upload"
	}
	stem, _, _ := strings.Cut(name, ".")
	if reserved[strings.ToLower(strings.TrimRight(stem, " "))] || !filepath.IsLocal(name) {
		name = "_" + name
	}
	return name
}
