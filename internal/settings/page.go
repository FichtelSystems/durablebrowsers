package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
)

// PageName is the daemon setting that keeps what the owner's page remembers: its theme, the workspace
// its views of one workspace show, and the panes an earlier page kept. The page lives at a new origin at every start of the
// daemon, so localStorage cannot keep them (#140). None of it is a secret.
const PageName = "page"

const (
	maxPageBytes   = 64 << 10
	maxPageLayouts = 200
	maxLayoutPanes = 9
)

var pageID = regexp.MustCompile(`^[\w-]{1,64}$`)

// Page is the stored form and the answer.
type Page struct {
	Theme     string                     `json:"theme,omitempty" doc:"dark or light; absent: dark"`
	Workspace string                     `json:"workspace,omitempty" doc:"the workspace the page's views of one workspace show; all (from an earlier page) is read as none"`
	Layouts   map[string]json.RawMessage `json:"layouts,omitempty" doc:"each workspace's panes by its id, those of All workspaces under all: {kind, panes, focus, auto}"`
}

// ReadPage is the stored page; an unreadable value is an empty page.
func ReadPage(raw string, ok bool) Page {
	var p Page
	if ok {
		_ = json.Unmarshal([]byte(raw), &p)
	}
	return p
}

// MergePage applies a merge patch (null puts a member back to unset) to the stored page and returns the
// new value to store, "" for an empty page. Anything wrong is an error "field: what", and changes nothing.
func MergePage(raw string, ok bool, patch json.RawMessage) (string, error) {
	p := ReadPage(raw, ok)
	if bytes.Equal(bytes.TrimSpace(patch), []byte("null")) {
		return "", nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(patch, &in); err != nil || in == nil {
		return "", errors.New("page: an object, or null")
	}
	for name, v := range in {
		null := string(bytes.TrimSpace(v)) == "null"
		switch name {
		case "theme":
			var t string
			if null {
				p.Theme = ""
			} else if json.Unmarshal(v, &t) != nil || (t != "dark" && t != "light") {
				return "", errors.New("page.theme: dark or light")
			} else {
				p.Theme = t
			}
		case "workspace":
			var w string
			if null {
				p.Workspace = ""
			} else if json.Unmarshal(v, &w) != nil || !pageID.MatchString(w) {
				return "", errors.New("page.workspace: a workspace's id")
			} else {
				p.Workspace = w
			}
		case "layouts":
			if null {
				p.Layouts = nil
				continue
			}
			var ls map[string]json.RawMessage
			if json.Unmarshal(v, &ls) != nil || ls == nil {
				return "", errors.New("page.layouts: an object of layouts by workspace id")
			}
			if p.Layouts == nil {
				p.Layouts = map[string]json.RawMessage{}
			}
			for id, l := range ls {
				if !pageID.MatchString(id) {
					return "", errors.New("page.layouts: not a workspace's id")
				}
				if string(bytes.TrimSpace(l)) == "null" {
					delete(p.Layouts, id)
					continue
				}
				clean, err := cleanLayout(l)
				if err != nil {
					return "", fmt.Errorf("page.layouts.%s: %v", id, err)
				}
				p.Layouts[id] = clean
			}
		default:
			return "", fmt.Errorf("page.%s: not a member of the page", name)
		}
	}
	if len(p.Layouts) > maxPageLayouts {
		return "", fmt.Errorf("page.layouts: at most %d", maxPageLayouts)
	}
	if len(p.Layouts) == 0 {
		p.Layouts = nil
	}
	out, _ := json.Marshal(p)
	if string(out) == "{}" {
		return "", nil
	}
	if len(out) > maxPageBytes {
		return "", errors.New("page: too large")
	}
	return string(out), nil
}

func cleanLayout(raw json.RawMessage) (json.RawMessage, error) {
	var l struct {
		Kind  string    `json:"kind"`
		Panes []*string `json:"panes"`
		Focus int       `json:"focus"`
		Auto  bool      `json:"auto,omitempty"` // the grid follows the sessions; kind is its size now
	}
	if err := json.Unmarshal(raw, &l); err != nil {
		return nil, errors.New("{kind, panes, focus}")
	}
	switch l.Kind {
	case "1", "2", "3", "4", "6", "9":
	default:
		return nil, errors.New("kind is 1, 2, 3, 4, 6 or 9")
	}
	if len(l.Panes) > maxLayoutPanes || l.Focus < 0 || l.Focus >= maxLayoutPanes {
		return nil, errors.New("at most 9 panes")
	}
	for _, p := range l.Panes {
		if p != nil && !pageID.MatchString(*p) {
			return nil, errors.New("a pane is a session's id or null")
		}
	}
	if l.Panes == nil {
		l.Panes = []*string{}
	}
	return json.Marshal(l)
}
