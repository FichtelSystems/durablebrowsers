package page

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// A session's cookies and storage. Nothing here puts a value, or text a caller gave, in an error: what the browser says of a refused cookie is dropped too, since it may quote it.

// Cookie is a cookie as the browser reports it and as Playwright's storage state holds it: the same names.
type Cookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"` // Unix seconds, -1 for a session cookie
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite,omitempty"` // Strict, Lax or None
	// PartitionKey is a partitioned cookie's (CHIPS) key as the browser gives it, carried back unchanged: without it the cookie would come back unpartitioned and merge with a cookie of the same name.
	PartitionKey json.RawMessage `json:"partitionKey,omitempty"`
}

// Partitioned says whether the cookie has a partition key.
func (c Cookie) Partitioned() bool {
	k := bytes.TrimSpace(c.PartitionKey)
	return len(k) > 0 && string(k) != "null" && string(k) != `""`
}

// Pair is one name and value of a storage.
type Pair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Origin is the localStorage of one origin, in Playwright's format.
type Origin struct {
	Origin       string `json:"origin"`
	LocalStorage []Pair `json:"localStorage"`
}

// State is Playwright's storage state: the cookies of a context and the localStorage of some origins.
type State struct {
	Cookies []Cookie `json:"cookies"`
	Origins []Origin `json:"origins"`
}

// What a state may hold: an import is read whole, so each bound is on what it costs the daemon.
const (
	MaxStateBytes   = 4 << 20
	MaxStateCookies = 2000
	MaxStateOrigins = 100
	MaxStateItems   = 2000 // localStorage values over all origins
)

// SetContext tells the page which browser context it lives in: the session's own context of a shared browser.
func (p *Page) SetContext(id string) {
	p.mu.Lock()
	p.contextID = id
	p.mu.Unlock()
}

func (p *Page) context() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	params := map[string]any{}
	if p.contextID != "" {
		params["browserContextId"] = p.contextID
	}
	return params
}

// Cookies lists the session's cookies, every site's.
func (p *Page) Cookies(ctx context.Context) ([]Cookie, error) {
	var res struct {
		Cookies []Cookie `json:"cookies"`
	}
	if err := p.browser.Call(ctx, "Storage.getCookies", p.context(), &res); err != nil {
		return nil, errors.New("page: the browser did not give its cookies")
	}
	for i := range res.Cookies {
		if res.Cookies[i].SameSite == "" {
			res.Cookies[i].SameSite = "Lax" // what Chrome treats an unset one as
		}
	}
	return res.Cookies, nil
}

// CheckCookie says what is wrong with a cookie, by its place n in a list and never by its text.
func CheckCookie(n int, c Cookie) error {
	switch {
	case c.Name == "" || c.Domain == "":
		return fmt.Errorf("cookie %d needs a name and a domain", n)
	case c.SameSite != "" && c.SameSite != "Strict" && c.SameSite != "Lax" && c.SameSite != "None":
		return fmt.Errorf("cookie %d: sameSite is Strict, Lax or None", n)
	case c.SameSite == "None" && !c.Secure:
		return fmt.Errorf("cookie %d: sameSite None needs secure: true (Chrome refuses it otherwise)", n)
	}
	return nil
}

// CookieParam is a cookie as Storage.setCookies takes it: a path of "/" when it has none, an expiry only when it has one (a session cookie's -1 is none), a sameSite and a partition key only when it has them.
func CookieParam(c Cookie) map[string]any {
	m := map[string]any{"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path, "httpOnly": c.HTTPOnly, "secure": c.Secure}
	if c.Path == "" {
		m["path"] = "/"
	}
	if c.Expires > 0 {
		m["expires"] = c.Expires
	}
	if c.SameSite != "" {
		m["sameSite"] = c.SameSite
	}
	if c.Partitioned() {
		m["partitionKey"] = c.PartitionKey
	}
	return m
}

// SetCookies puts cookies into the session's context. Each needs a name and a domain, which Chrome takes from the caller, never from a page.
func (p *Page) SetCookies(ctx context.Context, cookies []Cookie) error {
	if len(cookies) == 0 {
		return nil
	}
	list := make([]map[string]any, 0, len(cookies))
	for i, c := range cookies {
		if err := CheckCookie(i+1, c); err != nil {
			return err
		}
		list = append(list, CookieParam(c))
	}
	params := p.context()
	params["cookies"] = list
	if err := p.browser.Call(ctx, "Storage.setCookies", params, nil); err != nil {
		return errors.New("page: the browser refused the cookies: check each one's domain, path, secure and sameSite")
	}
	return nil
}

// DeleteCookies ends the given cookies (matched by name, domain, path and partition key).
func (p *Page) DeleteCookies(ctx context.Context, cookies []Cookie) error {
	for _, c := range cookies {
		params := map[string]any{"name": c.Name, "domain": c.Domain, "path": c.Path}
		if c.Partitioned() {
			params["partitionKey"] = c.PartitionKey
		}
		if err := p.s.Call(ctx, "Network.deleteCookies", params, nil); err != nil {
			return errors.New("page: the browser did not delete a cookie")
		}
	}
	return nil
}

// ClearCookies ends every cookie of the session's context.
func (p *Page) ClearCookies(ctx context.Context) error {
	if err := p.browser.Call(ctx, "Storage.clearCookies", p.context(), nil); err != nil {
		return errors.New("page: the browser did not clear its cookies")
	}
	return nil
}

// OnSite says whether a cookie belongs to a site, given as a host or an address: its domain is the host, a parent of it (a cookie the site sends) or a subdomain of it.
func OnSite(domain, site string) bool {
	host := site
	if strings.Contains(site, "://") {
		if u, err := url.Parse(site); err == nil {
			host = u.Hostname()
		}
	}
	host = strings.ToLower(strings.TrimPrefix(host, "."))
	d := strings.ToLower(strings.TrimPrefix(domain, "."))
	if host == "" || d == "" {
		return false
	}
	return host == d || strings.HasSuffix(host, "."+d) || strings.HasSuffix(d, "."+host)
}

// readLocal reads the localStorage of the main frame's origin, in the daemon's isolated world: the page's own scripts cannot change what it reads.
const readLocal = `(function () {
	try {
		if (location.protocol !== "http:" && location.protocol !== "https:") return null
		const items = []
		for (let i = 0; i < localStorage.length; i++) {
			const k = localStorage.key(i)
			items.push({name: k, value: localStorage.getItem(k)})
		}
		return {origin: location.origin, localStorage: items}
	} catch (e) { return null }
})()`

// LocalStorage reads the localStorage of the page's own origin.
func (p *Page) LocalStorage(ctx context.Context) (o Origin, ok bool, err error) {
	ctx, a, done := p.begin(ctx)
	defer done()
	var got *Origin
	if err := a.evaluate(ctx, readLocal, &got); err != nil {
		return Origin{}, false, errors.New("page: the page's localStorage could not be read")
	}
	if got == nil {
		return Origin{}, false, nil
	}
	if got.LocalStorage == nil {
		got.LocalStorage = []Pair{}
	}
	return *got, true, nil
}

// CheckOrigin says whether s is an origin as a browser writes one: scheme, host and port of an http or https address, no path. It never quotes s, which may hold a login.
func CheckOrigin(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || s != u.Scheme+"://"+u.Host {
		return errors.New("an origin of the state is not scheme://host[:port] of an http or https site")
	}
	return nil
}

// originOf is the origin of an address as location.origin writes it, "" for an address that has none.
func originOf(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	host := u.Host
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		host = u.Hostname()
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
	}
	return u.Scheme + "://" + strings.ToLower(host)
}

// writeLocal is the script that puts localStorage pairs into a document of an origin: the top frame only, and it says whether it wrote.
func writeLocal(origin string, items []Pair) (string, error) {
	pairs := make([][2]string, len(items))
	for i, it := range items {
		pairs[i] = [2]string{it.Name, it.Value}
	}
	o, err := json.Marshal(origin)
	if err != nil {
		return "", err
	}
	d, err := json.Marshal(pairs)
	if err != nil {
		return "", err
	}
	return `(function (origin, items) {
	if (window !== window.top || location.origin !== origin) return false
	try {
		for (const [k, v] of items) localStorage.setItem(k, v)
		return true
	} catch (e) { return false }
})(` + string(o) + `, ` + string(d) + `)`, nil
}

// removeWait is how long taking a script away may take, on its own time.
const removeWait = 5 * time.Second

// PutLocalStorage gives the tab localStorage for origins: at once when the page is of one of them, else by a script that runs before the next document of that origin's own. A script that was never used stays until the tab ends.
func (p *Page) PutLocalStorage(ctx context.Context, origins []Origin) error {
	p.dropLocal(ctx)
	if len(origins) == 0 {
		return nil
	}
	ctx, a, done := p.begin(ctx)
	defer done()
	for _, o := range origins {
		if err := CheckOrigin(o.Origin); err != nil {
			return err
		}
		if len(o.LocalStorage) == 0 {
			continue
		}
		src, err := writeLocal(o.Origin, o.LocalStorage)
		if err != nil {
			return err
		}
		var wrote bool
		if err := a.evaluate(ctx, src, &wrote); err != nil {
			return errors.New("page: localStorage could not be written into the page")
		}
		if wrote {
			continue
		}
		var added struct {
			Identifier string `json:"identifier"`
		}
		if err := p.s.Call(ctx, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": src}, &added); err != nil {
			return errors.New("page: localStorage could not be prepared for the tab")
		}
		p.mu.Lock()
		if p.localScripts == nil {
			p.localScripts = map[string][]string{}
		}
		p.localScripts[o.Origin] = append(p.localScripts[o.Origin], added.Identifier)
		p.mu.Unlock()
	}
	return nil
}

// dropLocal takes away every script PutLocalStorage left.
func (p *Page) dropLocal(ctx context.Context) {
	p.mu.Lock()
	var ids []string
	for _, l := range p.localScripts {
		ids = append(ids, l...)
	}
	p.localScripts = nil
	p.mu.Unlock()
	p.removeScripts(ctx, ids)
}

func (p *Page) removeScripts(ctx context.Context, ids []string) {
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeWait)
	defer cancel()
	for _, id := range ids {
		_ = p.s.Call(ctx, "Page.removeScriptToEvaluateOnNewDocument", map[string]any{"identifier": id}, nil)
	}
}

// takenLocal is called when the main frame has loaded a document: the scripts of that document's origin have run, and go.
func (p *Page) takenLocal() {
	p.mu.Lock()
	ids := p.localScripts[p.docOrigin]
	delete(p.localScripts, p.docOrigin)
	p.mu.Unlock()
	p.removeScripts(context.Background(), ids)
}

// ParseState reads a Playwright storage state and checks it against the bounds. Its errors never quote the text.
func ParseState(data []byte) (State, error) {
	var s State
	if len(data) > MaxStateBytes {
		return s, fmt.Errorf("the state is over %d MB", MaxStateBytes>>20)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, errors.New("the state is not Playwright's storage-state JSON: {cookies: [...], origins: [...]}")
	}
	if len(s.Cookies) > MaxStateCookies || len(s.Origins) > MaxStateOrigins {
		return State{}, fmt.Errorf("a state holds at most %d cookies and %d origins", MaxStateCookies, MaxStateOrigins)
	}
	items := 0
	for _, o := range s.Origins {
		if err := CheckOrigin(o.Origin); err != nil {
			return State{}, err
		}
		items += len(o.LocalStorage)
	}
	if items > MaxStateItems {
		return State{}, fmt.Errorf("a state holds at most %d localStorage values", MaxStateItems)
	}
	for i, c := range s.Cookies {
		if err := CheckCookie(i+1, c); err != nil {
			return State{}, err
		}
	}
	return s, nil
}
