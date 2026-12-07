package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A cookie's value is a secret: it is in an answer only when the caller asks for it, and in no log, event or
// error (the activity log keeps the arguments' names only, see argsSummary; the errors here never quote what
// they were given).

func init() {
	base = append(base, Tool{
		Name:  "browser_cookies",
		Title: "Read and change cookies",
		Description: "get, set or clear the session's cookies, by site. A get lists name, domain, path, expiry and flags; values only with values: true. " +
			"Long lists are paged. set takes cookies with name, value and domain (or url). clear needs a site, a name or all.",
		Schema: json.RawMessage(`{"type": "object", "properties": {
			"action": {"type": "string", "enum": ["get", "set", "clear"], "description": "Default get."},
			"site": {"type": "string", "description": "Host or address: cookies of it, its parents and its subdomains."},
			"cookie": {"type": "string", "description": "Only the cookie of this name."},
			"values": {"type": "boolean", "description": "Show values (secrets)."},
			"limit": {"type": "integer", "description": "Per page. Default 50."},
			"offset": {"type": "integer"},
			"all": {"type": "boolean", "description": "clear every cookie."},
			"cookies": {"type": "array", "maxItems": 100, "description": "For set.", "items": {"type": "object", "required": ["name", "value"], "properties": {
				"name": {"type": "string"}, "value": {"type": "string"},
				"domain": {"type": "string"}, "url": {"type": "string", "description": "Instead of domain."}, "path": {"type": "string"},
				"expires": {"type": "number", "description": "Unix seconds. Default: a session cookie."},
				"httpOnly": {"type": "boolean"}, "secure": {"type": "boolean"}, "sameSite": {"type": "string", "enum": ["Strict", "Lax", "None"]}}}},
			` + sessionArg + `}}`),
		Full: true,
		run:  cookies,
	}, Tool{
		Name:  "browser_state",
		Title: "Export and import logins",
		Description: "export the session's cookies and the open site's localStorage as Playwright's storage-state JSON, or import such a state. " +
			"export saves a file and answers with its name (inline: true returns the JSON instead, a secret in your context); import takes that file name or a state.",
		Schema: json.RawMessage(`{"type": "object", "required": ["action"], "properties": {
			"action": {"type": "string", "enum": ["export", "import"]},
			"inline": {"type": "boolean", "description": "export: answer with the JSON (small states only)."},
			"file": {"type": "string", "description": "import: a file name export gave, state-xxxxxxxxxx.json."},
			"state": {"type": "object", "description": "import: {cookies: [...], origins: [{origin, localStorage: [{name, value}]}]}."},
			` + sessionArg + `}}`),
		Full: true,
		run:  state,
	})
}

const (
	defaultCookieLimit = 50
	maxCookieLimit     = 200
	maxShownValue      = 200
	maxShownName       = 80 // of a name, a domain or a path in a line
	maxCookieField     = 4096
	maxSetCookies      = 100
	maxInlineState     = 64 << 10
	maxStateFiles      = 50 // exports a workspace keeps; the oldest go
)

type cookieArg struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	URL      string  `json:"url"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite"`
}

// A url becomes its host, and secure when it is https: the caller names it, never a page.
func (a cookieArg) cookie(n int) (page.Cookie, error) {
	c := page.Cookie{Name: a.Name, Value: a.Value, Domain: a.Domain, Path: a.Path, Expires: a.Expires,
		HTTPOnly: a.HTTPOnly, Secure: a.Secure, SameSite: a.SameSite}
	switch {
	case a.Domain != "" && a.URL != "":
		return c, fmt.Errorf("cookie %d: give a domain or a url, not both", n)
	case a.URL != "":
		u, err := url.Parse(a.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return c, fmt.Errorf("cookie %d: the url must be an http or https address", n)
		}
		c.Domain = u.Hostname()
		c.Secure = c.Secure || u.Scheme == "https"
		if c.Path == "" {
			c.Path = "/"
		}
	case a.Domain == "":
		return c, fmt.Errorf("cookie %d needs a domain or a url", n)
	}
	if len(a.Name) > maxCookieField || len(a.Domain) > maxCookieField || len(a.Path) > maxCookieField {
		return c, fmt.Errorf("cookie %d: name, domain and path are at most %d characters", n, maxCookieField)
	}
	return c, page.CheckCookie(n, c)
}

func cookies(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Action, Site, Cookie, Session string
		Values, All                   bool
		Limit, Offset                 int
		Cookies                       []cookieArg
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	var set []page.Cookie
	switch a.Action {
	case "", "get":
		a.Action = "get"
	case "set":
		if len(a.Cookies) == 0 {
			return nil, errors.New("set needs cookies")
		}
		if len(a.Cookies) > maxSetCookies {
			return nil, fmt.Errorf("set takes at most %d cookies in one call", maxSetCookies)
		}
		for i, c := range a.Cookies {
			c, err := c.cookie(i + 1)
			if err != nil {
				return nil, err
			}
			set = append(set, c)
		}
	case "clear":
		if a.Site == "" && a.Cookie == "" && !a.All {
			return nil, errors.New("clear needs a site, a name or all: true")
		}
	default:
		return nil, errors.New("action is get, set or clear")
	}
	if a.Limit <= 0 {
		a.Limit = defaultCookieLimit
	}
	a.Limit, a.Offset = min(a.Limit, maxCookieLimit), max(a.Offset, 0)
	switch a.Action {
	case "set":
		for _, c := range set {
			k.reaches(c.Domain, c.Path, true)
		}
	case "clear":
		if a.Site != "" {
			k.reachesSite(a.Site)
		}
	}
	return k.on(ctx, a.Session, a.Action != "get", "browser_cookies "+a.Action, func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
		switch a.Action {
		case "set":
			if err := p.SetCookies(ctx, set); err != nil {
				return "", err
			}
			return fmt.Sprintf("set %s", plural(len(set), "cookie")), nil
		case "clear":
			if a.All && a.Site == "" && a.Cookie == "" {
				if err := p.ClearCookies(ctx); err != nil {
					return "", err
				}
				return "cleared all cookies", nil
			}
			all, err := p.Cookies(ctx)
			if err != nil {
				return "", err
			}
			found := matching(all, a.Site, a.Cookie)
			if err := p.DeleteCookies(ctx, found); err != nil {
				return "", err
			}
			return "cleared " + plural(len(found), "cookie"), nil
		}
		all, err := p.Cookies(ctx)
		if err != nil {
			return "", err
		}
		found := matching(all, a.Site, a.Cookie)
		sort.SliceStable(found, func(i, j int) bool {
			if found[i].Domain != found[j].Domain {
				return found[i].Domain < found[j].Domain
			}
			return found[i].Name < found[j].Name
		})
		note := plural(len(found), "cookie")
		if a.Offset >= len(found) {
			if a.Offset > 0 {
				note += fmt.Sprintf(", none at offset %d", a.Offset)
			}
			return note, nil
		}
		end := min(len(found)-a.Offset, a.Limit) + a.Offset
		for _, c := range found[a.Offset:end] {
			out.WriteString(cookieLine(c, a.Values))
			out.WriteByte('\n')
		}
		if end < len(found) || a.Offset > 0 {
			note += fmt.Sprintf(", %d to %d shown", a.Offset+1, end)
			if end < len(found) {
				fmt.Fprintf(out, "more: offset %d\n", end)
			}
		}
		return note, nil
	})
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// matching are the cookies of a site and a name; empty means every one.
func matching(all []page.Cookie, site, name string) []page.Cookie {
	var found []page.Cookie
	for _, c := range all {
		if (site == "" || page.OnSite(c.Domain, site)) && (name == "" || c.Name == name) {
			found = append(found, c)
		}
	}
	return found
}

// cookieLine is a cookie as a line: no value unless asked for.
func cookieLine(c page.Cookie, values bool) string {
	exp := "session"
	if c.Expires > 0 {
		exp = "expires " + time.Unix(int64(c.Expires), 0).UTC().Format("2006-01-02 15:04")
	}
	line := fmt.Sprintf("%s · %s%s · %s", cutRunes(c.Name, maxShownName), cutRunes(c.Domain, maxShownName), cutRunes(c.Path, maxShownName), exp)
	if c.Partitioned() {
		line += " · partitioned"
	}
	if c.HTTPOnly {
		line += " · httpOnly"
	}
	if c.Secure {
		line += " · secure"
	}
	if c.SameSite != "" {
		line += " · sameSite " + c.SameSite
	}
	if values {
		v, more := c.Value, ""
		if r := []rune(v); len(r) > maxShownValue {
			v, more = string(r[:maxShownValue]), fmt.Sprintf(" … (%d characters)", len(r))
		}
		line += " · value " + fmt.Sprintf("%q", v) + more
	}
	return line
}

// cutRunes shortens s to n characters, never inside one.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func state(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Action, File, Session string
		Inline                bool
		State                 json.RawMessage
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	switch a.Action {
	case "export":
		return k.on(ctx, a.Session, false, "browser_state export", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
			_, note, err := k.r.export(ctx, k.c.WorkspaceID, p, a.Inline, out)
			return note, err
		})
	case "import":
		var data []byte
		switch {
		case a.File != "" && len(a.State) > 0:
			return nil, errors.New("give a file or a state, not both")
		case a.File != "":
			var err error
			if data, err = k.r.readState(k.c.WorkspaceID, a.File); err != nil {
				return nil, err
			}
		case len(a.State) > 0:
			data = a.State
		default:
			return nil, errors.New("import needs a file (the name export gave) or a state")
		}
		st, err := page.ParseState(data)
		if err != nil {
			return nil, err
		}
		for _, c := range st.Cookies {
			k.reaches(c.Domain, c.Path, true)
		}
		for _, o := range st.Origins {
			k.goesToReach(o.Origin)
		}
		return k.on(ctx, a.Session, true, "browser_state import", func(ctx context.Context, p *page.Page, out *strings.Builder) (string, error) {
			if err := p.SetCookies(ctx, st.Cookies); err != nil {
				return "", err
			}
			if err := p.PutLocalStorage(ctx, st.Origins); err != nil {
				return "", err
			}
			note := "imported " + plural(len(st.Cookies), "cookie")
			if len(st.Origins) > 0 {
				note += fmt.Sprintf(" and localStorage of %s; it is written once, into this tab's next page of each origin", plural(len(st.Origins), "origin"))
			}
			return note + ". Load or reload the site to use them", nil
		})
	}
	return nil, errors.New("action is export or import")
}

var stateFile = regexp.MustCompile(`^state-[a-z0-9]{10}\.json$`)

func (r *Registry) statesDir(workspaceID string) string { return r.host.StatesDir(workspaceID) }

// Only the origin the page shows has its localStorage read: opening a page of every site a cookie names would
// make a page's data an address the daemon opens.
func (r *Registry) export(ctx context.Context, workspaceID string, p *page.Page, inline bool, out *strings.Builder) (name, note string, err error) {
	cs, err := p.Cookies(ctx)
	if err != nil {
		return "", "", err
	}
	st := page.State{Cookies: cs, Origins: []page.Origin{}}
	o, ok, err := p.LocalStorage(ctx)
	if err != nil {
		return "", "", err
	}
	if ok && len(o.LocalStorage) > 0 {
		st.Origins = append(st.Origins, o)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return "", "", err
	}
	dropped := ""
	if len(data) > page.MaxStateBytes && len(st.Origins) > 0 {
		// A page that filled its localStorage must not stop its cookies from being exported.
		st.Origins = []page.Origin{}
		if data, err = json.MarshalIndent(st, "", "  "); err != nil {
			return "", "", err
		}
		dropped = fmt.Sprintf("; the localStorage was left out: with it the state is over %d MB", page.MaxStateBytes>>20)
	}
	if len(data) > page.MaxStateBytes {
		return "", "", fmt.Errorf("the state is over %d MB: clear cookies first", page.MaxStateBytes>>20)
	}
	what := plural(len(st.Cookies), "cookie")
	if len(st.Origins) > 0 {
		what += fmt.Sprintf(" and %s of localStorage", plural(len(st.Origins[0].LocalStorage), "value"))
	}
	what += dropped
	if inline && len(data) <= maxInlineState {
		out.Write(data)
		out.WriteByte('\n')
		return "", "exported " + what + " (secrets: do not log them)", nil
	}
	dir := r.statesDir(workspaceID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", errors.New("the state could not be written")
	}
	trimStates(dir)
	name = "state-" + store.NewID("", 10) + ".json"
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		return "", "", errors.New("the state could not be written")
	}
	note = "exported " + what + " as " + name + " (import it with file; it is kept 7 days)"
	if inline {
		note += " (too large for the answer)"
	}
	return name, note, nil
}

// ExportState saves a page's state, cookies and the open origin's localStorage, as a file of the workspace's
// folder and answers with the file's name.
func (r *Registry) ExportState(ctx context.Context, workspaceID string, p *page.Page) (string, error) {
	var out strings.Builder
	name, _, err := r.export(ctx, workspaceID, p, false, &out)
	return name, err
}

// trimStates keeps room for one more export: the oldest go.
func trimStates(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) < maxStateFiles {
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		a, _ := entries[i].Info()
		b, _ := entries[j].Info()
		return a != nil && b != nil && a.ModTime().Before(b.ModTime())
	})
	for _, e := range entries[:len(entries)-maxStateFiles+1] {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

// A caller's text never reaches the file system as a path: only a name of the exact shape export makes is
// joined to the workspace's folder, so a network path, a device or a parent folder is refused before anything
// is opened.
func (r *Registry) readState(workspaceID, name string) ([]byte, error) {
	refused := errors.New("that is not a state this workspace exported: import the file name export gave, or the state itself")
	if !stateFile.MatchString(name) {
		return nil, refused
	}
	dir, err := realDir(r.statesDir(workspaceID))
	if err != nil {
		return nil, refused
	}
	f, err := os.Open(filepath.Join(r.statesDir(workspaceID), name))
	if err != nil {
		return nil, refused
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > page.MaxStateBytes {
		return nil, refused
	}
	real, err := finalPath(f)
	if err != nil || !within(real, dir) {
		return nil, refused
	}
	if at, err := os.Stat(real); err != nil || !os.SameFile(info, at) {
		return nil, refused
	}
	data := make([]byte, info.Size())
	if _, err := f.ReadAt(data, 0); err != nil && info.Size() > 0 {
		return nil, refused
	}
	return data, nil
}
