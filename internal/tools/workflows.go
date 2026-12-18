package tools

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A step's JSON here is the contract the REST routes, the page's editor and a workflow's file share: a field
// is added, never renamed or given another meaning.

const WorkflowFormat = 1

const (
	maxWorkflowSteps  = 100
	maxWorkflowParams = 20
	maxStepValue      = 2000
	maxStepLine       = 300
	maxParamAbout     = 200
	maxVersionNote    = 200
)

type WorkflowStep struct {
	// Tool is the tool the step calls: browser_navigate, browser_click, browser_type, browser_fill,
	// browser_select, browser_press, browser_hover, browser_fill_secret or browser_dialog.
	Tool    string        `json:"tool" doc:"the tool it calls: browser_navigate, browser_click, browser_type, browser_fill, browser_select, browser_press, browser_hover, browser_fill_secret, browser_dialog"`
	Locator *page.Locator `json:"locator,omitempty" doc:"the element it acts on, found again without a ref"`
	Value   string        `json:"value,omitempty" doc:"the address, text, option or key; never a secret"`
	// Param is the parameter the value comes from.
	Param string `json:"param,omitempty" doc:"the parameter its value comes from"`
	// Secret is the name of the secret a fill of a secret fills.
	Secret string `json:"secret,omitempty" doc:"for browser_fill_secret: the secret's name, never its value"`
	// Options are the tool's switches.
	Options *WorkflowOptions `json:"options,omitempty"`
	// Expect is what the page shows once the step ran; nil for nothing.
	Expect *WorkflowExpect `json:"expect,omitempty"`
	// Line is the element as the replay's snapshot named it, for a person.
	Line string `json:"line,omitempty" doc:"the element as the replay's snapshot named it, without a value"`
	// From is the replay's step it was made from, 0 for none.
	From int `json:"from,omitempty" doc:"the replay's step it was made from"`
}

type WorkflowOptions struct {
	Double bool `json:"double,omitempty" doc:"browser_click: a double click"`
	Clear  bool `json:"clear,omitempty" doc:"browser_type: replace what the field holds"`
	Submit bool `json:"submit,omitempty" doc:"browser_type: press Enter afterwards"`
	Code   bool `json:"code,omitempty" doc:"browser_fill_secret: the secret's one-time code"`
	Accept bool `json:"accept,omitempty" doc:"browser_dialog: accept; false dismisses"`
}

type WorkflowExpect struct {
	// URL is how the page's address starts: scheme, host and path at least.
	URL string `json:"url,omitempty" doc:"the page's address starts with this"`
	// Shows is an element that is on the page.
	Shows *page.Locator `json:"shows,omitempty" doc:"an element that is on the page"`
	// Gone is an element that is not on the page any more.
	Gone *page.Locator `json:"gone,omitempty" doc:"an element that is not on the page any more"`
}

type WorkflowParam struct {
	Name string `json:"name"`
	// Kind is text (typed, selected, pressed, an address) or secret (the name of a workspace's secret, for a
	// fill of a secret).
	Kind    string `json:"kind" doc:"text, or secret: the name of a workspace's secret"`
	About   string `json:"about,omitempty" doc:"what it is, for whoever runs it"`
	Default string `json:"default,omitempty" doc:"its value when a run gives none; for a secret parameter a secret's name"`
}

type WorkflowPick struct {
	Step  int    `json:"step" doc:"the replay's step, from 1"`
	Field int    `json:"field,omitempty" doc:"for a browser_fill of several fields: which, from 1"`
	Param string `json:"param,omitempty" doc:"the parameter its value comes from: what varies"`
	Value string `json:"value,omitempty" doc:"its value, where the replay masked it and it does not vary"`
}

type WorkflowInvalid struct{ Field, Want string }

func (e *WorkflowInvalid) Error() string { return e.Field + ": " + e.Want }

func invalid(field, format string, a ...any) error {
	return &WorkflowInvalid{Field: field, Want: fmt.Sprintf(format, a...)}
}

const (
	argNone = iota
	argNeeded
	argOptional
)

type flowTool struct {
	locator, value int
	options        []string
}

var flowTools = map[string]flowTool{
	"browser_navigate":    {locator: argNone, value: argNeeded},
	"browser_click":       {locator: argNeeded, value: argNone, options: []string{"double"}},
	"browser_type":        {locator: argNeeded, value: argNeeded, options: []string{"clear", "submit"}},
	"browser_fill":        {locator: argNeeded, value: argNeeded},
	"browser_select":      {locator: argNeeded, value: argNeeded},
	"browser_press":       {locator: argOptional, value: argNeeded},
	"browser_hover":       {locator: argNeeded, value: argNone},
	"browser_fill_secret": {locator: argNeeded, value: argNone, options: []string{"code"}},
	"browser_dialog":      {locator: argNone, value: argOptional, options: []string{"accept"}},
}

// WorkflowTools are the tools a step may call, in a stable order.
func WorkflowTools() []string {
	out := make([]string, 0, len(flowTools))
	for name := range flowTools {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

var (
	workflowName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,79}$`)
	paramName    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)
	siteForm     = regexp.MustCompile(`^([a-z0-9]([a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(:[0-9]{1,5})?$`)
)

func ValidWorkflowName(name string) error {
	if !workflowName.MatchString(name) || strings.HasSuffix(name, " ") || strings.Contains(name, "  ") {
		return invalid("name", "1 to 80 letters, digits, single spaces, '.', '_' or '-', starting with a letter or digit and not ending in a space")
	}
	return nil
}

func WorkflowSite(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		return host
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port)
}

func ValidSite(site string) error {
	if !siteForm.MatchString(site) || len(site) > 260 {
		return invalid("site", "a host in small letters, with a port when it is not the scheme's own: shop.example or 127.0.0.1:8080")
	}
	return nil
}

func CheckWorkflow(params []WorkflowParam, steps []WorkflowStep) error {
	if len(steps) == 0 || len(steps) > maxWorkflowSteps {
		return invalid("steps", "1 to %d steps", maxWorkflowSteps)
	}
	if len(params) > maxWorkflowParams {
		return invalid("params", "at most %d parameters", maxWorkflowParams)
	}
	kinds := map[string]string{}
	for i, p := range params {
		f := fmt.Sprintf("params.%d", i)
		switch {
		case !paramName.MatchString(p.Name):
			return invalid(f+".name", "1 to 40 letters, digits or '_', starting with a letter")
		case kinds[p.Name] != "":
			return invalid(f+".name", "%q is there twice", p.Name)
		case p.Kind != store.ParamText && p.Kind != store.ParamSecret:
			return invalid(f+".kind", "text or secret")
		case p.Kind == store.ParamSecret && p.Default != "" && !secrets.ValidName(p.Default):
			return invalid(f+".default", "a secret's name: 1 to 60 letters, digits, '.', '_' or '-'")
		case utf8.RuneCountInString(p.Default) > maxStepValue:
			return invalid(f+".default", "at most %d characters", maxStepValue)
		case utf8.RuneCountInString(p.About) > maxParamAbout || strings.ContainsAny(p.About, "\r\n"):
			return invalid(f+".about", "one line of at most %d characters", maxParamAbout)
		case strings.Contains(p.Default, masked):
			return invalid(f+".default", "the replay masked this value: type it")
		}
		kinds[p.Name] = p.Kind
	}
	used := map[string]bool{}
	for i, st := range steps {
		f := fmt.Sprintf("steps.%d", i)
		t, ok := flowTools[st.Tool]
		if !ok {
			return invalid(f+".tool", "one of %s", strings.Join(WorkflowTools(), ", "))
		}
		switch {
		case t.locator == argNeeded && st.Locator == nil:
			return invalid(f+".locator", "%s needs the element it acts on", st.Tool)
		case t.locator == argNone && st.Locator != nil:
			return invalid(f+".locator", "%s acts on no element", st.Tool)
		}
		if st.Locator != nil {
			if err := st.Locator.Check(); err != nil {
				return invalid(f+".locator", "%v", err)
			}
		}
		if st.Param != "" && st.Value != "" {
			return invalid(f+".value", "a value or a parameter, not both")
		}
		if st.Param != "" {
			kind, ok := kinds[st.Param]
			switch {
			case !ok:
				return invalid(f+".param", "%q is not one of the parameters", st.Param)
			case st.Tool == "browser_fill_secret" && kind != store.ParamSecret:
				return invalid(f+".param", "a fill of a secret takes a parameter of kind secret")
			case st.Tool != "browser_fill_secret" && kind != store.ParamText:
				return invalid(f+".param", "a parameter of kind secret is only for browser_fill_secret")
			}
			used[st.Param] = true
		}
		if st.Tool == "browser_fill_secret" {
			switch {
			case st.Value != "":
				return invalid(f+".value", "a fill of a secret has no value: it names the secret")
			case st.Secret != "" && st.Param != "":
				return invalid(f+".secret", "a secret or a parameter, not both")
			case st.Secret == "" && st.Param == "":
				return invalid(f+".secret", "the secret's name, or a parameter of kind secret")
			case st.Secret != "" && !secrets.ValidName(st.Secret):
				return invalid(f+".secret", "a secret's name: 1 to 60 letters, digits, '.', '_' or '-'")
			}
		} else if st.Secret != "" {
			return invalid(f+".secret", "only a fill of a secret names one")
		}
		hasValue := st.Value != "" || st.Param != ""
		switch {
		case t.value == argNeeded && !hasValue:
			return invalid(f+".value", "%s needs a value or a parameter", st.Tool)
		case t.value == argNone && hasValue && st.Tool != "browser_fill_secret":
			return invalid(f+".value", "%s takes no value", st.Tool)
		case utf8.RuneCountInString(st.Value) > maxStepValue:
			return invalid(f+".value", "at most %d characters", maxStepValue)
		case strings.Contains(st.Value, masked):
			return invalid(f+".value", "the replay masked this value: type it, or make it a parameter")
		}
		if st.Tool == "browser_navigate" && st.Value != "" {
			if WorkflowSite(st.Value) == "" {
				return invalid(f+".value", "an http or https address")
			}
			if address.Bare(st.Value) != st.Value {
				return invalid(f+".value", "an address without a login: use a secret")
			}
		}
		if st.Options != nil {
			for name, on := range map[string]bool{"double": st.Options.Double, "clear": st.Options.Clear, "submit": st.Options.Submit, "code": st.Options.Code, "accept": st.Options.Accept} {
				if on && !slices.Contains(t.options, name) {
					return invalid(f+".options."+name, "%s does not take it", st.Tool)
				}
			}
		}
		if e := st.Expect; e != nil {
			if e.URL != "" && (WorkflowSite(e.URL) == "" || strings.Contains(e.URL, masked) || len(e.URL) > maxStepValue) {
				return invalid(f+".expect.url", "the start of an http or https address, with its host")
			}
			if address.Bare(e.URL) != e.URL {
				return invalid(f+".expect.url", "an address without a login: use a secret")
			}
			for name, l := range map[string]*page.Locator{"shows": e.Shows, "gone": e.Gone} {
				if l == nil {
					continue
				}
				if err := l.Check(); err != nil {
					return invalid(f+".expect."+name, "%v", err)
				}
			}
		}
		if utf8.RuneCountInString(st.Line) > maxStepLine || strings.ContainsAny(st.Line, "\r\n") {
			return invalid(f+".line", "one line of at most %d characters", maxStepLine)
		}
	}
	for i, p := range params {
		if !used[p.Name] {
			return invalid(fmt.Sprintf("params.%d", i), "%q is used by no step", p.Name)
		}
	}
	return nil
}

func CheckVersionNote(note string) error {
	if utf8.RuneCountInString(note) > maxVersionNote || strings.ContainsAny(note, "\r\n") {
		return invalid("note", "one line of at most %d characters", maxVersionNote)
	}
	return nil
}

func stepArg(args, name string) string {
	for _, part := range strings.Split(args, " ") {
		if k, v, ok := strings.Cut(part, "="); ok && k == name {
			return v
		}
	}
	return ""
}

// WorkflowFromReplay makes the steps of a workflow from the chosen steps of a replay (all of them, in order:
// steps), in the order they were chosen.
func WorkflowFromReplay(steps []store.Step, picks []WorkflowPick) (site string, out []WorkflowStep, params []WorkflowParam, err error) {
	if len(picks) == 0 || len(picks) > maxWorkflowSteps {
		return "", nil, nil, invalid("from.steps", "1 to %d steps of the replay", maxWorkflowSteps)
	}
	byN := map[int]store.Step{}
	for _, st := range steps {
		byN[st.N] = st
	}
	declared := map[string]int{}
	declare := func(f, name, kind, def string) error {
		if i, ok := declared[name]; ok {
			if params[i].Kind != kind {
				return invalid(f+".param", "%q is a parameter of kind %s already", name, params[i].Kind)
			}
			return nil
		}
		declared[name] = len(params)
		params = append(params, WorkflowParam{Name: name, Kind: kind, Default: def})
		return nil
	}
	tab, tabOf := "", 0
	for i, pk := range picks {
		f := fmt.Sprintf("from.steps.%d", i)
		st, ok := byN[pk.Step]
		if !ok {
			return "", nil, nil, invalid(f+".step", "step %d is not in the replay", pk.Step)
		}
		if i == 0 {
			tab, tabOf = st.Tab, st.N
		} else if st.Tab != tab {
			return "", nil, nil, invalid(f+".step", "step %d is of another tab than step %d: a workflow runs in one tab", pk.Step, tabOf)
		}
		if st.Failed {
			return "", nil, nil, invalid(f+".step", "step %d failed in the replay", pk.Step)
		}
		if _, ok := flowTools[st.Tool]; !ok {
			return "", nil, nil, invalid(f+".step", "step %d calls %s, which a workflow does not: it takes %s", pk.Step, st.Tool, strings.Join(WorkflowTools(), ", "))
		}
		if pk.Param != "" && pk.Value != "" {
			return "", nil, nil, invalid(f+".value", "a value or a parameter, not both")
		}
		asked := ""
		if st.Tool == "browser_navigate" {
			asked = WorkflowSite(stepArg(st.Args, "url"))
			if landed := WorkflowSite(st.URLAfter); asked != "" && landed != "" && !sameSite(asked, landed) {
				return "", nil, nil, invalid(f+".step", "step %d went to %s and landed on %s (a sign-in elsewhere?): a workflow takes no navigation another site answered; begin with a step on %s", pk.Step, asked, landed, landed)
			}
		}
		if site == "" {
			if site = asked; site == "" {
				site = WorkflowSite(st.URLBefore)
			}
			if site == "" && st.Tool == "browser_navigate" {
				site = WorkflowSite(st.URLAfter)
			}
			if site == "" {
				return "", nil, nil, invalid(f+".step", "step %d started on no web page: begin with a step on the site", pk.Step)
			}
			if err := ValidSite(site); err != nil {
				return "", nil, nil, invalid(f+".step", "step %d started on %s, which is no site a workflow keeps", pk.Step, site)
			}
		}
		var els []page.Element
		if st.Elements != "" {
			_ = json.Unmarshal([]byte(st.Elements), &els)
		}
		ws := WorkflowStep{Tool: st.Tool, From: st.N, Param: pk.Param, Value: pk.Value}
		el := 0
		if st.Tool == "browser_fill" {
			switch {
			case pk.Field == 0 && len(els) == 1:
			case pk.Field >= 1 && pk.Field <= len(els):
				el = pk.Field - 1
			default:
				return "", nil, nil, invalid(f+".field", "step %d fills %d fields: pick each by its field, from 1", pk.Step, len(els))
			}
		} else if pk.Field != 0 {
			return "", nil, nil, invalid(f+".field", "only a step of browser_fill has fields")
		}
		if t := flowTools[st.Tool]; t.locator != argNone && el < len(els) {
			ws.Locator = els[el].Locator
			ws.Line = els[el].Line
			if els[el].Password && pk.Value != "" {
				return "", nil, nil, invalid(f+".value", "this field took a password: use browser_fill_secret with a secret's name")
			}
		}
		if ws.Locator == nil && flowTools[st.Tool].locator == argNeeded {
			return "", nil, nil, invalid(f+".step", "step %d: the replay did not find its element again (no locator)", pk.Step)
		}
		if stepArg(st.Args, "x") != "" || stepArg(st.Args, "y") != "" {
			return "", nil, nil, invalid(f+".step", "step %d acted at a point in its element, which a workflow does not keep: it acts on an element's middle", pk.Step)
		}
		switch st.Tool {
		case "browser_navigate":
			if ws.Value == "" && ws.Param == "" {
				ws.Value = landedAt(st)
			}
		case "browser_select":
			if strings.Contains(stepArg(st.Args, "values"), "(") {
				return "", nil, nil, invalid(f+".step", "step %d chose several options: a workflow's select takes one", pk.Step)
			}
		case "browser_dialog":
			if stepArg(st.Args, "text") == masked && ws.Value == "" && ws.Param == "" {
				return "", nil, nil, invalid(f+".value", "step %d (%s) typed what the replay does not keep: mark it as a parameter, or give its value", pk.Step, st.Tool)
			}
		case "browser_press":
			if key := stepArg(st.Args, "key"); ws.Value == "" && ws.Param == "" && key != masked {
				ws.Value = key
			}
		case "browser_fill_secret":
			name := stepArg(st.Args, "secret")
			if pk.Value != "" {
				return "", nil, nil, invalid(f+".value", "a fill of a secret has no value: it names the secret")
			}
			if ws.Param == "" {
				ws.Secret = name
			} else if err := declare(f, ws.Param, store.ParamSecret, name); err != nil {
				return "", nil, nil, err
			}
			if stepArg(st.Args, "code") == "true" {
				ws.Options = &WorkflowOptions{Code: true}
			}
		}
		if ws.Param != "" && st.Tool != "browser_fill_secret" {
			if err := declare(f, ws.Param, store.ParamText, ""); err != nil {
				return "", nil, nil, err
			}
		}
		if flowTools[st.Tool].value == argNeeded && ws.Value == "" && ws.Param == "" {
			return "", nil, nil, invalid(f+".value", "step %d (%s) typed what the replay does not keep: mark it as a parameter, or give its value", pk.Step, st.Tool)
		}
		opts := WorkflowOptions{}
		for _, name := range flowTools[st.Tool].options {
			on := stepArg(st.Args, name) == "true"
			switch name {
			case "double":
				opts.Double = on
			case "clear":
				opts.Clear = on
			case "submit":
				opts.Submit = on
			case "accept":
				opts.Accept = on
			case "code":
				opts.Code = on
			}
		}
		if opts != (WorkflowOptions{}) {
			ws.Options = &opts
		}
		if ws.Param == "" {
			ws.Expect = expectAfter(st)
		}
		out = append(out, ws)
	}
	if params == nil {
		params = []WorkflowParam{}
	}
	return site, out, params, CheckWorkflow(params, out)
}

// sameSite says whether two sites are one, www. or not.
func sameSite(a, b string) bool {
	return strings.TrimPrefix(a, "www.") == strings.TrimPrefix(b, "www.")
}

// landedAt is the address a navigation of a replay went to: where it landed, without a query or fragment the
// replay masked; else its origin.
func landedAt(st store.Step) string {
	u, err := url.Parse(st.URLAfter)
	if err != nil || WorkflowSite(st.URLAfter) == "" {
		return strings.ReplaceAll(stepArg(st.Args, "url"), masked, "")
	}
	if strings.Contains(u.RawQuery, url.QueryEscape(masked)) || strings.Contains(u.RawQuery, masked) {
		u.RawQuery = ""
	}
	if strings.Contains(u.Fragment, masked) || strings.Contains(u.RawFragment, url.QueryEscape(masked)) {
		u.Fragment, u.RawFragment = "", ""
	}
	if s := u.String(); !strings.Contains(s, masked) && !strings.Contains(s, url.QueryEscape(masked)) {
		return s
	}
	return u.Scheme + "://" + u.Host
}

func expectAfter(st store.Step) *WorkflowExpect {
	if st.Tool == "browser_navigate" {
		return nil
	}
	before, after := pathOf(st.URLBefore), pathOf(st.URLAfter)
	if after == "" || after == before {
		return nil
	}
	return &WorkflowExpect{URL: after}
}

// pathOf is an address up to its path: scheme, host and path.
func pathOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || WorkflowSite(raw) == "" || strings.Contains(u.Path, masked) {
		return ""
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

func WorkflowToStore(params []WorkflowParam, steps []WorkflowStep) ([]store.WorkflowParam, []store.WorkflowStep) {
	ps := make([]store.WorkflowParam, 0, len(params))
	for _, p := range params {
		ps = append(ps, store.WorkflowParam{Name: p.Name, Kind: p.Kind, About: p.About, Default: p.Default})
	}
	ss := make([]store.WorkflowStep, 0, len(steps))
	for i, st := range steps {
		ss = append(ss, store.WorkflowStep{
			N: i + 1, Tool: st.Tool, Locator: jsonOrEmpty(st.Locator), Value: st.Value, Param: st.Param, Secret: st.Secret,
			Options: jsonOrEmpty(st.Options), Expect: jsonOrEmpty(st.Expect), Line: st.Line, FromStep: st.From,
		})
	}
	return ps, ss
}

func jsonOrEmpty[T any](v *T) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func fromJSON[T any](s string) *T {
	if s == "" {
		return nil
	}
	v := new(T)
	if json.Unmarshal([]byte(s), v) != nil {
		return nil
	}
	return v
}

func WorkflowFromStore(v store.WorkflowVersion) ([]WorkflowParam, []WorkflowStep) {
	ps := make([]WorkflowParam, 0, len(v.Params))
	for _, p := range v.Params {
		ps = append(ps, WorkflowParam{Name: p.Name, Kind: p.Kind, About: p.About, Default: p.Default})
	}
	ss := make([]WorkflowStep, 0, len(v.Steps))
	for _, st := range v.Steps {
		ss = append(ss, WorkflowStep{
			Tool: st.Tool, Locator: fromJSON[page.Locator](st.Locator), Value: st.Value, Param: st.Param, Secret: st.Secret,
			Options: fromJSON[WorkflowOptions](st.Options), Expect: fromJSON[WorkflowExpect](st.Expect), Line: st.Line, From: st.FromStep,
		})
	}
	return ps, ss
}

func ParseWorkflowVersion(s string) (int, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 1
}
