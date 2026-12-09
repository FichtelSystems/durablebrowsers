package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
	"github.com/FichtelSystems/durablebrowsers/internal/devices"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	ClientHeader        = "Durable-Client"
	ProjectHeader       = "Durable-Project"
	ProjectRemoteHeader = "Durable-Project-Remote"
	AgentHeader         = "Durable-Agent"
)

type Caller struct {
	WorkspaceID string
	KeyID       string // empty for the owner
	Client      string
	Tools       string
	View        bool

	Project, ProjectRemote, Agent string
}

func (c *Caller) FromHeaders(h http.Header, label string) {
	if label == "" {
		label = h.Get(ClientHeader)
	}
	c.Client = Label(label)
	c.Agent = Label(h.Get(AgentHeader))
	c.Project = ProjectPath(h.Get(ProjectHeader))
	c.ProjectRemote = Remote(h.Get(ProjectRemoteHeader))
}

func (c Caller) String() string {
	switch {
	case c.KeyID == "":
		return "owner"
	case c.Client == "":
		return c.KeyID
	}
	return c.KeyID + " " + c.Client
}

func Label(label string) string {
	label = strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7f {
			return -1
		}
		return r
	}, label)
	return cut(label, 80)
}

// cut shortens s to at most n bytes without splitting a character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// printable drops control characters and the spaces around s.
func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s))
}

func ProjectPath(path string) string {
	path = cut(printable(path), 400)
	if trimmed := strings.TrimRight(path, `/\`); trimmed != "" {
		path = trimmed
	}
	return path
}

// A user and password, a query and a fragment are dropped: a remote is shown, a secret never is.
func Remote(remote string) string {
	remote = printable(remote)
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Host != "" {
		u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
		return cut(u.String(), 400)
	}
	// What comes before the last '@' ahead of the host may be a login, and goes: before the query and the
	// fragment are cut, because a password may hold a '/', a '?' or a '#'.
	remote = withoutLogin(remote)
	if i := strings.IndexAny(remote, "?#"); i >= 0 {
		remote = remote[:i]
	}
	return cut(remote, 400)
}

// A '@' further on, in a path or a query, costs the host of an address that has one; a secret kept would cost
// more.
func withoutLogin(s string) string {
	scheme, rest, withScheme := strings.Cut(s, "://")
	if !withScheme {
		rest = s
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	if withScheme {
		rest = scheme + "://" + rest
	}
	return rest
}

func projectName(path, remote string) string {
	name := path
	if remote != "" {
		name = strings.TrimSuffix(strings.TrimRight(remote, "/"), ".git")
	}
	if i := strings.LastIndexAny(name, `/\:`); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}
	return cut(name, 80)
}

type Result struct {
	Text    string
	Address string
	// Image is a JPEG, for the tools that take a picture.
	Image  []byte
	Images [][]byte
	// IsError marks an answer that says what went wrong and what to do next.
	IsError        bool
	Total, Browser time.Duration

	note  string
	cause error
}

type Tool struct {
	Name        string
	Title       string
	Description string
	Schema      json.RawMessage
	ReadOnly    bool
	Full        bool
	// Hidden names arguments the tool takes that its schema leaves out (for the REST face, or to
	// refuse in words of its own).
	Hidden []string

	run func(ctx context.Context, k *call, args json.RawMessage) (*Result, error)
	// vet, when set, refuses a call before it runs and before it is logged, as the tool set does: browser_batch
	// holds its steps to the caller's set.
	vet func(c Caller, args json.RawMessage) error
}

// SecretProbes is the guard of writes refused for holding a secret's value, by caller: a key's id, or "owner"
// for the owner's token and page.
type SecretProbes interface {
	// Held says whether the caller's checked writes are refused for now.
	Held(who string) bool
	// Refused counts a refusal of the caller's.
	Refused(who string)
}

type Registry struct {
	host  *host.Host
	store *store.Store
	tools []Tool
	// No session may open them: a page must never reach the daemon.
	Self       []string
	OwnDevices func(workspaceID string) []devices.Device
	OnChange   func()
	// Secrets are the workspaces' secrets browser_fill_secret types.
	Secrets *secrets.Box
	// Probes counts the writes refused for holding a secret's value and holds a caller refused often, shared
	// with the REST routes (api/probes.go): browser_workflow save is one of those writes.
	Probes SecretProbes

	rec recorder
	// watches are the browser_watch jobs (watchtime.go).
	watches watchJobs
	// arrivals is the site each caller's last answer was on (sites.go).
	arrivals arrivals
	packs    []Pack
}

func (r *Registry) Changed() {
	if r.OnChange != nil {
		r.OnChange()
	}
}

var ErrUnknown = errors.New("unknown tool")

func New(h *host.Host, st *store.Store) *Registry {
	r := &Registry{host: h, store: st, tools: base, packs: shipped}
	r.OwnDevices = func(workspaceID string) []devices.Device {
		ws, err := st.Workspace(workspaceID)
		if err != nil {
			return nil
		}
		set, _ := settings.Effective(ws.Settings)
		return set.OwnDevices()
	}
	// The browsers stop what a page asks for by the rule a call meets.
	h.SetAddresses(r)
	return r
}

// Tools lists the tools in the order they are shown.
func (r *Registry) Tools() []Tool { return r.tools }

func (r *Registry) Call(ctx context.Context, c Caller, name string, args json.RawMessage) (*Result, error) {
	var tool *Tool
	for i := range r.tools {
		if r.tools[i].Name == name {
			tool = &r.tools[i]
		}
	}
	if tool == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnknown, name)
	}
	if c.KeyID != "" && c.View {
		return nil, ErrViewRole
	}
	if c.KeyID != "" && !tool.In(c.Tools) {
		return nil, fmt.Errorf("%s is %w; the owner can add it to the key (durablebrowsers key tools)", name, ErrNotInSet)
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if err := unknownArgs(tool, args); err != nil {
		return &Result{Text: err.Error(), IsError: true}, nil
	}
	if tool.vet != nil {
		if err := tool.vet(c, args); err != nil {
			return nil, err
		}
	}
	start := time.Now()
	k := &call{r: r, c: c, tool: name, args: args, started: start}
	ctx, meter := cdp.WithMeter(ctx)
	by, err := r.Actor(c)
	var res *Result
	if err == nil {
		k.by = by
		res, err = tool.run(withWait(ctx, args), k, args)
	}
	if err != nil {
		res = &Result{Text: err.Error(), IsError: true}
	} else if res.cause != nil {
		err = res.cause
	}
	if c.KeyID != "" {
		res.Text += r.setHints(c, res.Text)
	}
	// The log holds structure, never text of a page or a caller: see callEvent.
	r.store.AddEventLater(callEvent(c, k.by, name, args, res, err, k.session, time.Since(start).Milliseconds()))
	r.Changed()
	res.Total, res.Browser = time.Since(start), meter.Waited()
	return res, nil
}

var toolName = regexp.MustCompile(`browser_[a-z_]+`)

func (r *Registry) setHints(c Caller, text string) string {
	have := "a list"
	switch c.Tools {
	case "", SetCore:
		have = SetCore
	case SetFull:
		have = SetFull
	}
	var out string
	var seen []string
	for _, name := range toolName.FindAllString(text, -1) {
		if slices.Contains(seen, name) {
			continue
		}
		seen = append(seen, name)
		i := slices.IndexFunc(r.tools, func(t Tool) bool { return t.Name == name })
		if i < 0 || r.tools[i].In(c.Tools) {
			continue
		}
		out += "\n" + name + " is in the full tool set; this key has " + have + " (the owner can add it: durablebrowsers key tools)"
		if strings.Count(out, "\n") == 2 {
			break
		}
	}
	return out
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

func (r *Registry) Actor(c Caller) (store.Actor, error) {
	by := store.Actor{KeyID: c.KeyID, Client: c.Client, Agent: c.Agent}
	if c.Project != "" {
		p, err := r.store.EnsureProject(c.WorkspaceID, c.Project, projectName(c.Project, c.ProjectRemote), c.ProjectRemote)
		if err != nil {
			return store.Actor{}, err
		}
		by.ProjectID = p.ID
	}
	return by, nil
}

type call struct {
	r  *Registry
	c  Caller
	by store.Actor
	// session is the session the call worked on, for the log.
	session string
	batch   *batchRun
	tool    string
	args    json.RawMessage
	started time.Time
	targets []approvalTarget
}

func woke(slept time.Duration, unkept int) string {
	note := "woke: the page was loaded again"
	if slept > 0 {
		note = "woke after " + ago(slept) + " asleep; the page was loaded again"
	}
	switch {
	case unkept == 1:
		note += fmt.Sprintf("; 1 sessionStorage value was not kept (over the %d KB cap)", page.MaxStorage>>10)
	case unkept > 1:
		note += fmt.Sprintf("; %d sessionStorage values were not kept (over the %d KB cap)", unkept, page.MaxStorage>>10)
	}
	return note
}

func (k *call) scope() host.Scope { return host.InWorkspace(k.c.WorkspaceID) }

func (k *call) on(ctx context.Context, named string, create bool, action string, fn func(ctx context.Context, p *page.Page, out *strings.Builder) (note string, err error), notes ...string) (*Result, error) {
	// What the call does to the page is announced to the owner's view with its tool and client label (page.Aim),
	// never a key.
	tool, _, _ := strings.Cut(action, " ")
	ctx = page.WithCause(ctx, tool, k.c.Client)
	if actingStep(k.tool, k.args) {
		fn = k.recorded(k.tool, k.args, fn)
	}
	if k.batch != nil {
		p := k.batch.sel()
		if err := k.approve(ctx, k.session, p, action); err != nil {
			return nil, err
		}
		return k.batch.on(ctx, p, action, fn)
	}
	o, err := k.r.host.Use(ctx, host.UseRequest{WorkspaceID: k.c.WorkspaceID, By: k.by, Session: named, Create: create})
	if err != nil {
		return nil, err
	}
	if o.New {
		notes = append([]string{"new browser"}, notes...)
	}
	x := o.Session
	k.session = x.ID
	var text, addr string
	err = k.r.host.Call(ctx, k.scope(), x.ID, action, k.by, func(ctx context.Context, p *page.Page, seen host.Seen) error {
		var body strings.Builder
		if d, open := p.Dialog(); open && !dialogOK(action) {
			return scrubErr(p, errors.New(d.Line()))
		}
		// A rule of the workspace may hold the call for the owner's word.
		if err := k.approve(ctx, x.ID, p, action); err != nil {
			return err
		}
		note, err := fn(ctx, p, &body)
		if err != nil && !dialogHandles(action) && dialogOpen(p) {
			body.Reset()
			note, err = "a dialog opened", nil
		}
		if err != nil {
			if !p.GoneAfter(err) {
				return scrubErr(p, err)
			}
			body.Reset()
			note = fmt.Sprintf("tab %s closed", p.TabID())
		}
		all := append([]string{note}, notes...)
		if ts := p.Tabs(); ts != nil {
			p = ts.Selected()
			if n := ts.Count(); n > 1 {
				all = append(all, fmt.Sprintf("tab %s (%d open)", p.TabID(), n))
			}
		}
		// What the browser stopped since the last answer: a page that tried the daemon's address or a refused
		// scheme, by a link, a script or on its own.
		if stops := p.TakeStops(); stops != "" {
			all = append(all, stops)
		}
		if seen.WaitedForControl > 0 {
			all = append(all, "waited "+seen.WaitedForControl.Round(time.Millisecond).String()+" for the owner to give control back")
		}
		if seen.Woke {
			all = append(all, woke(seen.Slept, seen.Unkept))
		}
		if seen.Recycled != "" {
			all = append(all, seen.Recycled)
		}
		if !seen.Other.Zero() {
			all = append(all, k.alsoUsed(seen.Other, seen.Ago))
		}
		var line string
		line, addr = head(ctx, x, p, all...)
		text = line + "\n" + k.onSite(x, addr)
		// A dialog that is open is in every answer until it is handled.
		if d, open := p.Dialog(); open {
			text += d.Line() + "\n"
		}
		text += body.String()
		// No answer holds a value a fill of a secret typed, whatever the page did with it (page/secret.go).
		text = p.Scrub(text)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%s · %w%s", x.ID, err, k.r.busyNote(x.ID))
	}
	return &Result{Text: text, Address: addr}, nil
}

// alsoUsed is the note that another caller acted on the session d ago.
func (k *call) alsoUsed(other store.Actor, d time.Duration) string {
	return "also used by " + k.describe(other) + " " + ago(d) + " ago"
}

func (k *call) describe(a store.Actor) string {
	name := a.Client
	switch {
	case a.KeyID == "" && (name == "" || name == "owner"):
		return "the owner"
	case name == "":
		name = a.KeyID
	}
	if a.KeyID != k.by.KeyID || a.Client != k.by.Client {
		return name
	}
	var more []string
	if a.Agent != "" && a.Agent != k.by.Agent {
		more = append(more, a.Agent)
	}
	switch {
	case a.ProjectID == k.by.ProjectID:
	case a.ProjectID == "":
		more = append(more, "in no project")
	default:
		if p, err := k.r.store.Project(a.ProjectID); err == nil {
			more = append(more, "in "+p.Name)
		}
	}
	if len(more) == 0 {
		more = append(more, "another program")
	}
	return name + " (" + strings.Join(more, ", ") + ")"
}

// ago says a time span the way a person reads it: 12 s, 4 min, 2 h, 3 d.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d/time.Hour))
	}
	return fmt.Sprintf("%d d", int(d/(24*time.Hour)))
}

// Every refusal is a refusal (ErrRefused, which the log files as "refused") in the rule's own words, which
// never repeat what was typed.
func (r *Registry) address(workspaceID, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", refusal{"url is empty"}
	}
	if raw == "about:blank" {
		return raw, nil
	}
	switch before, after, colon := strings.Cut(raw, ":"); {
	case strings.HasPrefix(after, "//"), colon && (after == "" || after[0] < '0' || after[0] > '9'):
		// A scheme, with slashes or without (javascript:, data:): one that is refused is refused before the rest is
		// read.
		scheme := strings.ToLower(before)
		if why := r.refusedScheme(workspaceID, scheme); why != "" {
			return "", refusal{why}
		}
		if scheme == "ws" || scheme == "wss" {
			// A page opens web sockets; a call opens http and https only.
			return "", refusal{badScheme}
		}
	default:
		name, _, _ := strings.Cut(before, "/")
		raw = defaultScheme(name) + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Host == "" && (u.Scheme == "http" || u.Scheme == "https")) {
		return "", refusal{"url is not an address"}
	}
	if why := r.refused(workspaceID, u); why != "" {
		return "", refusal{why}
	}
	return u.String(), nil
}

const (
	isSelf     = "this address is durablebrowsers itself: a session may not open it"
	maySelf    = "a name on durablebrowsers' own port may lead to durablebrowsers itself: on that port a session opens only the IP address of another machine"
	unreadable = "an address the rule cannot read is refused"
	badScheme  = "this scheme is refused here: only http and https open"

	whyMetadata   = "this address is a cloud's instance metadata service: always refused"
	whyPrivate    = "this address is on this machine or a private network: refused unless the owner allows it (settings addresses.allowPrivate)"
	whyUnreadable = "the rules of this workspace could not be read, so the request is refused"
	whyBlocked    = "this host is on the workspace's blocked list (settings addresses.blockedHosts)"
	whyNotAllowed = "this host is not on the workspace's allowed list (settings addresses.allowedHosts)"
)

// refusable are the reasons for the schemes a workspace may allow, one for each scheme of settings.Refusable.
var refusable = func() map[string]string {
	m := map[string]string{}
	for _, s := range settings.Refusable {
		m[s] = s + ": addresses are refused here: only http and https open, unless the workspace's setting allowSchemes names " + s
	}
	return m
}()

// Refused is the address rule: why a session of a workspace may not open an address, "" when it may.
func (r *Registry) Refused(workspaceID, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return unreadable
	}
	return r.refused(workspaceID, u)
}

// refused is Refused on an address that was read.
func (r *Registry) refused(workspaceID string, u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	if scheme == "about" && u.Opaque == "blank" {
		return ""
	}
	if why := r.refusedScheme(workspaceID, scheme); why != "" || !webScheme(scheme) {
		return why
	}
	if u.Hostname() == "" {
		return unreadable // an address of the web with no host
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443"}[scheme]
	}
	host := u.Hostname()
	for _, self := range r.Self {
		h, p, err := net.SplitHostPort(self)
		switch {
		case err != nil || p != port:
		case sameHost(h, host):
			return isSelf
		case net.ParseIP(host) == nil && oldIPv4(host) == nil:
			return maySelf
		}
	}
	return r.refusedHost(workspaceID, host, port)
}

func webScheme(scheme string) bool {
	return scheme == "http" || scheme == "https" || scheme == "ws" || scheme == "wss"
}

// refusedHost applies the workspace's address rules to a host on a port: a cloud's metadata address (always),
// this machine and the private networks unless the workspace allows them, its blocked hosts, and its allowed
// hosts when it has any.
func (r *Registry) refusedHost(workspaceID, host, port string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	set, ok := r.addressRules(workspaceID)
	if !ok {
		return whyUnreadable
	}
	var kind address.Kind
	switch ip, isIP := hostIP(host); {
	case isIP:
		kind = address.Classify(ip)
	case address.MetadataName(host):
		kind = address.Metadata
	case thisMachine(host) || privateName(host):
		kind = address.Private // localhost, and names that only a private network knows
	}
	switch {
	case kind == address.Metadata:
		return whyMetadata
	case kind == address.Private && !set.AllowPrivate:
		return whyPrivate
	case set.Blocked(host, port):
		return whyBlocked
	case set.NotAllowed(host, port):
		return whyNotAllowed
	}
	return ""
}

// defaultScheme is the scheme an address typed without one gets, as Chrome's address bar gives it: a dev
// server on this machine or a private network seldom has a certificate.
func defaultScheme(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if _, isIP := hostIP(host); isIP || thisMachine(host) || privateName(host) {
		return "http://"
	}
	return "https://"
}

func privateName(host string) bool {
	if !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range []string{".local", ".internal", ".lan", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func hostIP(host string) (netip.Addr, bool) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a, true
	}
	if ip := oldIPv4(host); ip != nil {
		if a, ok := netip.AddrFromSlice(ip); ok {
			return a, true
		}
	}
	return netip.Addr{}, false
}

// addressRules are a workspace's address rules, read each time: a change holds for the next request. ok is
// false when they cannot be read (the store failed, or the workspace is gone): the request is refused, the
// rules never fall back to a looser set.
func (r *Registry) addressRules(workspaceID string) (settings.Addresses, bool) {
	if r.store == nil || workspaceID == "" {
		return settings.Default().Addresses, true
	}
	ws, err := r.store.Workspace(workspaceID)
	if err != nil {
		return settings.Addresses{}, false
	}
	set, err := settings.EffectiveFor(ws.Settings, ws.Narrowing)
	if err != nil {
		return settings.Addresses{}, false
	}
	return set.Addresses, true
}

// refusedScheme says why a session of a workspace may not open addresses of a scheme, "" for http and https
// and for a scheme the workspace allows.
func (r *Registry) refusedScheme(workspaceID, scheme string) string {
	switch {
	case webScheme(scheme):
		return ""
	case slices.Contains(settings.Refusable, scheme):
		if r.allows(workspaceID, scheme) {
			return ""
		}
		return refusable[scheme]
	}
	return badScheme
}

func (r *Registry) allows(workspaceID, scheme string) bool {
	if r.store == nil || workspaceID == "" {
		return false
	}
	ws, err := r.store.Workspace(workspaceID)
	if err != nil {
		return false
	}
	set, _ := settings.Effective(ws.Settings)
	return set.Allows(scheme)
}

// Patterns are the requests a browser stops to ask the rule about, as Fetch writes them: every address on the
// daemon's port, whatever its host, and every address of a scheme a workspace may refuse.
func (r *Registry) Patterns() []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, self := range r.Self {
		_, port, err := net.SplitHostPort(self)
		if err != nil {
			continue
		}
		add("*:" + port + "/*")
		switch port {
		case "80":
			add("http://*")
		case "443":
			add("https://*")
		}
	}
	for _, s := range settings.Refusable {
		add(s + ":*")
	}
	// Chrome's own cost of a stopped request is small (guard.go); a page's request waits for one read of the
	// workspace.
	for _, s := range []string{"http://*", "https://*", "ws://*", "wss://*"} {
		add(s)
	}
	return out
}

// sameHost reports whether two names are equal or both mean this machine.
// sameHost reports whether two hosts are one: by name, both of this machine, or one IP address however it is
// written (an IPv4 address written short, or inside IPv6, is that IPv4 address): the daemon's address beyond
// loopback is not opened as [::ffff:100.64.0.5] either.
func sameHost(a, b string) bool {
	if strings.EqualFold(a, b) || (thisMachine(a) && thisMachine(b)) {
		return true
	}
	x, ok1 := hostAddr(a)
	y, ok2 := hostAddr(b)
	return ok1 && ok2 && x == y
}

// hostAddr is a host's IP address in one form, false for a name.
func hostAddr(h string) (netip.Addr, bool) {
	h = strings.Trim(h, "[]")
	ip := net.ParseIP(h)
	if ip == nil {
		ip = oldIPv4(h)
	}
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return netip.Addr{}, false
	}
	return address.Unembed(a), true
}

func thisMachine(h string) bool {
	h = strings.ToLower(strings.TrimRight(h, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	if ip == nil {
		ip = oldIPv4(h)
	}
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

func oldIPv4(h string) net.IP {
	parts := strings.Split(h, ".")
	if len(parts) > 4 {
		return nil
	}
	var addr uint64
	for i, p := range parts {
		base := 10
		switch {
		case strings.HasPrefix(p, "0x"):
			base, p = 16, p[2:]
			if p == "" {
				p = "0"
			}
		case len(p) > 1 && p[0] == '0':
			base, p = 8, p[1:]
		}
		n, err := strconv.ParseUint(p, base, 64)
		if err != nil {
			return nil
		}
		left := 4 - i // the bytes this part may fill when it is the last
		if i < len(parts)-1 {
			left = 1
		}
		if n >= 1<<(8*left) {
			return nil
		}
		addr = addr<<(8*left) | n
	}
	return net.IPv4(byte(addr>>24), byte(addr>>16), byte(addr>>8), byte(addr))
}

const maxHeadTitle = 120

// head is the first line of every answer: which session, and where it is.
func head(ctx context.Context, x store.Session, p *page.Page, notes ...string) (line, address string) {
	url, title, err := p.Info(ctx)
	if err != nil {
		url, title = x.URL, x.Title
	}
	parts := []string{x.ID}
	title = cutRunes(strings.Join(strings.Fields(title), " "), maxHeadTitle)
	if title != "" {
		parts = append(parts, title)
	}
	parts = append(parts, url)
	for _, n := range notes {
		if n != "" {
			parts = append(parts, n)
		}
	}
	return strings.Join(parts, " · "), url
}

// unknownArgs refuses a top-level argument the tool's schema does not name: a guessed name would
// otherwise be dropped in silence and the call answer as if it had been taken.
func unknownArgs(tool *Tool, args json.RawMessage) error {
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(tool.Schema, &schema) != nil || schema.Properties == nil {
		return nil
	}
	var got map[string]json.RawMessage
	if json.Unmarshal(args, &got) != nil {
		return nil // not an object: decode says so in the tool's words
	}
	var unknown []string
	for k := range got {
		// Every call may carry a wait: the host reads it whatever the tool (withWait).
		if k == "wait" || slices.Contains(tool.Hidden, k) {
			continue
		}
		if _, ok := schema.Properties[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	known := make([]string, 0, len(schema.Properties))
	for k := range schema.Properties {
		known = append(known, k)
	}
	sort.Strings(known)
	return fmt.Errorf("%s takes no argument %s; it takes: %s", tool.Name, strings.Join(unknown, ", "), strings.Join(known, ", "))
}

func decode(args json.RawMessage, into any) error {
	if err := json.Unmarshal(args, into); err != nil {
		return fmt.Errorf("the arguments do not fit the tool's schema: %v", err)
	}
	return nil
}
