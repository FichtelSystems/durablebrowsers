package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A caller sees every workflow of its workspace (a workflow is the workspace's, as a profile is), its
// project's first, then those of every project (project ""), then other projects': an agent of one project
// runs the sign-in an agent of another saved.

func init() {
	base = append(base, Tool{
		Name:  "browser_workflow",
		Title: "Workflows",
		Description: "A site's saved steps, run in one call. list: this site's. show: its steps. " +
			"run: name, params. save: your last steps as name.",
		Schema: json.RawMessage(`{"type": "object", "required": ["action"], "properties": {
			"action": {"enum": ["list", "show", "run", "save"]},
			"name": {"type": "string"},
			"params": {"type": "object", "description": "run: values by name; a secret's name for a secret."},
			"steps": {"type": "integer", "description": "save: how many. Default: back to your last navigation."},
			` + sessionArg + `}}`),
		run: workflowTool,
	})
}

const clientTime = 57 * time.Second

const leastRun = 5 * time.Second

const scanSteps = 200

const (
	maxListed = 30
	maxNamed  = 5
)

func workflowTool(ctx context.Context, k *call, args json.RawMessage) (*Result, error) {
	var a struct {
		Action, Name, Session string
		Params                map[string]string
		Steps                 *int
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if a.Action != "run" && a.Params != nil {
		return nil, errors.New("params: only run takes them; a saved workflow keeps no value you typed, a run is given them")
	}
	if a.Action != "save" && a.Steps != nil {
		return nil, errors.New("steps: only save takes it")
	}
	switch a.Action {
	case "list":
		return k.listFlows(ctx, a.Session)
	case "show":
		return k.showFlow(ctx, a.Session, a.Name)
	case "run":
		return k.runFlowCall(ctx, a.Session, a.Name, a.Params)
	case "save":
		return k.saveFlow(ctx, a.Session, a.Name, a.Steps)
	}
	return nil, errors.New("action: list, show, run or save")
}

func (k *call) flowSession(ctx context.Context, named string) (x store.Session, site string, err error) {
	o, err := k.r.host.Use(ctx, host.UseRequest{WorkspaceID: k.c.WorkspaceID, By: k.by, Session: named})
	if errors.Is(err, host.ErrNoBrowser) {
		return store.Session{}, "", nil
	}
	if err != nil {
		return store.Session{}, "", err
	}
	k.session = o.Session.ID
	return o.Session, WorkflowSite(o.Session.URL), nil
}

const (
	ownProject = iota
	noProject
	inPack
	otherProject
)

type flow struct {
	store.Workflow
	pack *Pack
	pw   *PackWorkflow
}

// packFlow is a pack's workflow as a caller sees it.
func packFlow(p *Pack, pw *PackWorkflow) flow {
	names := make([]string, 0, len(pw.Params))
	for _, pr := range pw.Params {
		names = append(names, pr.Name)
	}
	slices.Sort(names)
	return flow{Workflow: store.Workflow{Name: pw.Name, Site: p.Site, Version: p.Version, Steps: len(pw.Steps), Params: names}, pack: p, pw: pw}
}

// place is where a workflow is for the caller.
func (k *call) place(w flow) int {
	switch {
	case w.pack != nil:
		return inPack
	case w.ProjectID == "":
		return noProject
	case w.ProjectID == k.by.ProjectID:
		return ownProject
	}
	return otherProject
}

func (k *call) flowsOn(site string) ([]flow, error) {
	saved, err := k.r.store.Workflows(k.c.WorkspaceID, site)
	if err != nil {
		return nil, err
	}
	packs, err := k.r.packsOn(k.c.WorkspaceID, site)
	if err != nil {
		return nil, err
	}
	all := make([]flow, 0, len(saved))
	taken := map[string]bool{} // the site and name of a saved one that hides a pack's
	for _, w := range saved {
		f := flow{Workflow: w}
		if k.place(f) != otherProject {
			taken[w.Site+"\x00"+strings.ToLower(w.Name)] = true
		}
		all = append(all, f)
	}
	var fromPacks []flow
	for i := range packs {
		for j := range packs[i].Workflows {
			pf := packFlow(&packs[i], &packs[i].Workflows[j])
			if !taken[pf.Site+"\x00"+strings.ToLower(pf.Name)] {
				fromPacks = append(fromPacks, pf)
			}
		}
	}
	slices.SortStableFunc(fromPacks, func(a, b flow) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	all = append(all, fromPacks...)
	slices.SortStableFunc(all, func(a, b flow) int {
		if a.Site != b.Site {
			return strings.Compare(a.Site, b.Site)
		}
		return k.place(a) - k.place(b)
	})
	return all, nil
}

func (k *call) version(w flow) (int, []WorkflowParam, []WorkflowStep, error) {
	if w.pack != nil {
		return w.pack.Version, w.pw.Params, w.pw.Steps, nil
	}
	v, err := k.r.store.WorkflowVersionOf(w.ID, 0)
	if err != nil {
		return 0, nil, nil, err
	}
	params, steps := WorkflowFromStore(v)
	return v.Version, params, steps, nil
}

func (k *call) findFlow(name, site string) (flow, error) {
	if strings.TrimSpace(name) == "" {
		return flow{}, errors.New("name: the workflow's name (browser_workflow list)")
	}
	// One site's workflows of the name are as the site has them in flowsOn's order; a site that has none is not
	// in bySite.
	bySite := map[string][]flow{}
	var sites []string
	all, err := k.flowsOn(site) // "" is every site
	if err != nil {
		return flow{}, err
	}
	if site != "" && !slices.ContainsFunc(all, func(w flow) bool { return strings.EqualFold(w.Name, name) }) {
		if all, err = k.flowsOn(""); err != nil {
			return flow{}, err
		}
	}
	for _, w := range all {
		if strings.EqualFold(w.Name, name) {
			if _, ok := bySite[w.Site]; !ok {
				sites = append(sites, w.Site)
			}
			bySite[w.Site] = append(bySite[w.Site], w)
		}
	}
	switch len(sites) {
	case 0:
		where := ""
		if site != "" {
			where = " for " + site
		}
		return flow{}, fmt.Errorf("no workflow %s%s: browser_workflow {\"action\": \"list\"} lists them", strconv.Quote(cut(name, 80)), where)
	case 1:
		same := bySite[sites[0]]
		if len(same) > 1 && k.place(same[0]) == otherProject {
			return flow{}, fmt.Errorf("%s is saved by %d other projects for %s: save your own, or ask the owner to keep one", strconv.Quote(same[0].Name), len(same), sites[0])
		}
		return same[0], nil
	}
	return flow{}, fmt.Errorf("%s is saved for %s: go to the site first, then run it", strconv.Quote(bySite[sites[0]][0].Name), strings.Join(sites, ", "))
}

func flowHead(x store.Session, text string) string {
	if x.ID == "" {
		return text
	}
	return x.ID + " · " + text
}

func flowName(w store.Workflow) string {
	s := strconv.Quote(w.Name)
	if len(w.Params) > 0 {
		s += " (" + strings.Join(w.Params, ", ") + ")"
	}
	return s
}

// runExample is the call that runs a workflow, its parameters to be filled.
func runExample(w store.Workflow) string {
	s := `browser_workflow {"action": "run", "name": ` + strconv.Quote(w.Name)
	if len(w.Params) > 0 {
		var ps []string
		for _, p := range w.Params {
			ps = append(ps, strconv.Quote(p)+`: "…"`)
		}
		s += `, "params": {` + strings.Join(ps, ", ") + `}`
	}
	return s + "}"
}

func (k *call) listFlows(ctx context.Context, named string) (*Result, error) {
	x, site, err := k.flowSession(ctx, named)
	if err != nil {
		return nil, err
	}
	flows, err := k.flowsOn(site)
	if err != nil {
		return nil, err
	}
	where := "every site"
	if site != "" {
		where = site
	}
	if len(flows) == 0 {
		return &Result{Text: flowHead(x, "no workflows for "+where+
			": do the steps, then browser_workflow {\"action\": \"save\", \"name\": \"…\"}") + "\n"}, nil
	}
	var out strings.Builder
	out.WriteString(flowHead(x, fmt.Sprintf("%s for %s", plural(len(flows), "workflow"), where)) + "\n")
	projects := map[string]string{} // the names of other projects, as a line says them
	for i, w := range flows {
		if i == maxListed {
			fmt.Fprintf(&out, "… %d more\n", len(flows)-maxListed)
			break
		}
		line := "- " + flowName(w.Workflow) + " · " + plural(w.Steps, "step")
		if site == "" {
			line = "- " + w.Site + " " + flowName(w.Workflow) + " · " + plural(w.Steps, "step")
		}
		switch k.place(w) {
		case ownProject:
			line += " · this project's"
		case inPack:
			line += fmt.Sprintf(" · pack %s v%d", w.pack.ID, w.pack.Version)
		case otherProject:
			name, ok := projects[w.ProjectID]
			if !ok {
				name = "another project's"
				if p, err := k.r.store.Project(w.ProjectID); err == nil {
					name = "project " + strconv.Quote(cut(printable(p.Name), 80)) + "'s"
				}
				projects[w.ProjectID] = name
			}
			line += " · " + name
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("run one: " + runExample(flows[0].Workflow) + "\n")
	return &Result{Text: out.String()}, nil
}

func (k *call) showFlow(ctx context.Context, named, name string) (*Result, error) {
	x, site, err := k.flowSession(ctx, named)
	if err != nil {
		return nil, err
	}
	w, err := k.findFlow(name, site)
	if err != nil {
		return nil, err
	}
	version, params, steps, err := k.version(w)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	of := fmt.Sprintf("version %d", version)
	if w.pack != nil {
		of = fmt.Sprintf("pack %s v%d", w.pack.ID, version)
	}
	out.WriteString(flowHead(x, fmt.Sprintf("%s for %s · %s · %s", strconv.Quote(w.Name), w.Site, of, plural(len(steps), "step"))) + "\n")
	if w.pack != nil && w.pw.About != "" {
		out.WriteString("about: " + w.pw.About + "\n")
	}
	writeFlow(&out, params, steps)
	out.WriteString("run it: " + runExample(w.Workflow) + "\n")
	if w.pack != nil {
		out.WriteString("a pack's workflow is not changed in place: do the steps and save them under its name, and yours runs instead\n")
	}
	return &Result{Text: out.String()}, nil
}

// writeFlow writes a version's parameters and steps, a line each step.
func writeFlow(out *strings.Builder, params []WorkflowParam, steps []WorkflowStep) {
	if len(params) > 0 {
		var ps []string
		for _, p := range params {
			s := p.Name + " (" + p.Kind
			if p.Default != "" {
				s += ", default " + strconv.Quote(cutRunes(p.Default, 80))
			}
			s += ")"
			if p.About != "" {
				s += " " + strconv.Quote(p.About)
			}
			ps = append(ps, s)
		}
		out.WriteString("params: " + strings.Join(ps, ", ") + "\n")
	}
	for i, st := range steps {
		out.WriteString(flowStepLine(i+1, st) + "\n")
	}
}

func flowStepLine(n int, st WorkflowStep) string {
	parts := []string{fmt.Sprintf("%d %s", n, short(st.Tool))}
	if st.Locator != nil {
		parts = append(parts, st.Locator.String())
	}
	switch {
	case st.Param != "" && st.Tool == "browser_fill_secret":
		parts = append(parts, "← the secret "+st.Param+" names")
	case st.Param != "":
		parts = append(parts, "← "+st.Param)
	case st.Secret != "":
		parts = append(parts, "← secret "+st.Secret)
	case st.Tool == "browser_navigate":
		parts = append(parts, cutRunes(st.Value, 200))
	case st.Value != "":
		parts = append(parts, strconv.Quote(cutRunes(st.Value, 200)))
	}
	if o := st.Options; o != nil {
		for _, sw := range []struct {
			on   bool
			name string
		}{{o.Double, "double"}, {o.Clear, "clear"}, {o.Submit, "submit"}, {o.Code, "code"}, {o.Accept, "accept"}} {
			if sw.on {
				parts = append(parts, sw.name)
			}
		}
	}
	if e := st.Expect; e != nil {
		if e.URL != "" {
			parts = append(parts, "· then at "+cutRunes(e.URL, 200))
		}
		if e.Shows != nil {
			parts = append(parts, "· then shows "+e.Shows.String())
		}
		if e.Gone != nil {
			parts = append(parts, "· then gone: "+e.Gone.String())
		}
	}
	return strings.Join(parts, " ")
}

func (k *call) runFlowCall(ctx context.Context, named, name string, values map[string]string) (*Result, error) {
	x, site, err := k.flowSession(ctx, named)
	if err != nil {
		return nil, err
	}
	w, err := k.findFlow(name, site)
	if err != nil {
		return nil, err
	}
	version, params, steps, err := k.version(w)
	if err != nil {
		return nil, err
	}
	if site != w.Site && !startsOn(steps, w.Site) {
		return nil, fmt.Errorf("%s is for %s: go there first, or run it on a session that is there", strconv.Quote(w.Name), w.Site)
	}
	res, _, err := k.runWorkflow(ctx, WorkflowRun{
		Session: x.ID, Name: w.Name, Version: version, Params: params, Steps: steps, Values: values,
		Deadline: k.started.Add(clientTime - snapTime),
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// startsOn says whether a workflow's first step goes to site by an address of its own: a navigation with a
// fixed value, never a parameter's.
func startsOn(steps []WorkflowStep, site string) bool {
	return len(steps) > 0 && steps[0].Tool == "browser_navigate" && steps[0].Param == "" && WorkflowSite(steps[0].Value) == site
}

func (k *call) saveFlow(ctx context.Context, named, name string, count *int) (*Result, error) {
	if err := ValidWorkflowName(name); err != nil {
		return nil, err
	}
	if count != nil && (*count < 1 || *count > maxWorkflowSteps) {
		return nil, fmt.Errorf("steps: 1 to %d", maxWorkflowSteps)
	}
	x, pageSite, err := k.flowSession(ctx, named)
	if err != nil {
		return nil, err
	}
	if x.ID == "" {
		return nil, errors.New("no session: do the steps on the site first, then save them")
	}
	if k.c.KeyID != "" && x.KeyID != k.c.KeyID {
		return nil, fmt.Errorf("%s is held by another caller: a key saves the steps of a session it holds", x.ID)
	}
	rp, err := k.r.store.Replay(x.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && rp.Steps == 0) {
		return nil, fmt.Errorf("%s has no steps to save yet: act on the site first", x.ID)
	}
	if err != nil {
		return nil, err
	}
	recent, err := k.r.store.Steps(x.ID, max(0, rp.Steps-scanSteps), scanSteps)
	if err != nil {
		return nil, err
	}
	picks, left, passwords := lastSteps(recent, count)
	if len(picks) == 0 {
		return nil, errors.New("no steps a workflow takes: it takes navigate, click, type, fill, select, press, hover, fill_secret and dialog")
	}
	site, steps, params, err := WorkflowFromReplay(asFlowSteps(recent), picks)
	if err != nil {
		var inv *WorkflowInvalid
		if errors.As(err, &inv) {
			return nil, errors.New("not saved: " + inv.Want)
		}
		return nil, err
	}
	switch {
	case startsOn(steps, site):
	case count == nil:
		return nil, errors.New("not saved: your last steps have no navigation to begin with; go to the site's page with browser_navigate and do them again, or give steps")
	case site != pageSite:
		return nil, fmt.Errorf("not saved: these steps began on %s and the page is on %s now; save them from there, or count back to a navigation", site, cmp.Or(pageSite, "no site"))
	}
	// The values are what the replay kept (an address, a named key), never typed text; still none may be one of
	// the workspace's secret values.
	if k.r.Secrets != nil {
		who := cmp.Or(k.c.KeyID, "owner")
		if k.r.Probes != nil && k.r.Probes.Held(who) {
			return nil, errors.New("not saved: several writes were refused for holding a secret's value: wait before saving again")
		}
		var texts []string
		for _, st := range steps {
			texts = append(texts, st.Value)
		}
		held, err := k.r.Secrets.Holds(k.c.WorkspaceID, texts)
		if err != nil {
			return nil, err
		}
		if held {
			if k.r.Probes != nil {
				k.r.Probes.Refused(who)
			}
			return nil, errors.New("not saved: a step's value is one of the workspace's secrets: use browser_fill_secret with the secret's name")
		}
	}
	client := k.c.Client
	if k.c.KeyID == "" {
		client = "owner"
	}
	var changed string
	kept, keptSteps := params, steps
	build := func(prev *store.WorkflowVersion) store.WorkflowVersion {
		changed = ""
		kept, keptSteps = params, steps
		if prev != nil {
			kept, keptSteps = slices.Clone(params), slices.Clone(steps)
			pp, pst := WorkflowFromStore(*prev)
			changed = keepParams(pp, pst, kept, keptSteps)
		}
		sp, sst := WorkflowToStore(kept, keptSteps)
		return store.WorkflowVersion{KeyID: k.c.KeyID, Client: client, FromSession: x.ID, Params: sp, Steps: sst}
	}
	w, version, err := k.storeFlow(store.Workflow{WorkspaceID: k.c.WorkspaceID, Name: name, Site: site, ProjectID: k.by.ProjectID}, build)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	out.WriteString(flowHead(x, fmt.Sprintf("saved %s for %s · version %d · %s", strconv.Quote(w.Name), site, version, plural(len(steps), "step"))) + "\n")
	writeFlow(&out, kept, keptSteps)
	if changed != "" {
		out.WriteString(changed + "\n")
	}
	if len(left) > 0 {
		out.WriteString("left out: " + strings.Join(left, ", ") + "\n")
	}
	for _, p := range passwords {
		out.WriteString(p + " took a password: a run types it as given; a saved secret is safer (browser_fill_secret with its name)\n")
	}
	w.Params = make([]string, 0, len(kept))
	for _, p := range kept {
		w.Params = append(w.Params, p.Name)
	}
	out.WriteString("run it: " + runExample(w) + "\n")
	if packs, err := k.r.packsOn(k.c.WorkspaceID, site); err == nil {
		for _, p := range packs {
			if slices.ContainsFunc(p.Workflows, func(pw PackWorkflow) bool { return strings.EqualFold(pw.Name, w.Name) }) {
				fmt.Fprintf(&out, "it takes precedence over the pack %s's %s\n", p.ID, strconv.Quote(w.Name))
			}
		}
	}
	return &Result{Text: out.String()}, nil
}

func (k *call) storeFlow(w store.Workflow, build func(prev *store.WorkflowVersion) store.WorkflowVersion) (store.Workflow, int, error) {
	for range 2 {
		list, err := k.r.store.Workflows(w.WorkspaceID, w.Site)
		if err != nil {
			return w, 0, err
		}
		i := slices.IndexFunc(list, func(o store.Workflow) bool {
			return o.ProjectID == w.ProjectID && strings.EqualFold(o.Name, w.Name)
		})
		if i < 0 {
			var shadowed *store.WorkflowVersion
			var others []store.Workflow
			for _, o := range list {
				if strings.EqualFold(o.Name, w.Name) && o.ProjectID == "" {
					others = []store.Workflow{o}
					break
				} else if strings.EqualFold(o.Name, w.Name) {
					others = append(others, o)
				}
			}
			if len(others) == 1 {
				if v, err := k.r.store.WorkflowVersionOf(others[0].ID, 0); err == nil {
					shadowed = &v
				}
			}
			made, err := k.r.store.CreateWorkflow(w, build(shadowed))
			if errors.Is(err, store.ErrExists) {
				continue // saved by another meanwhile: a version of it
			}
			return made, 1, err
		}
		prev, err := k.r.store.WorkflowVersionOf(list[i].ID, list[i].Version)
		if err != nil {
			return w, 0, err
		}
		n, err := k.r.store.AddWorkflowVersion(list[i].ID, list[i].Version, build(&prev))
		if errors.Is(err, store.ErrStale) {
			continue
		}
		return list[i], n, err
	}
	return w, 0, errors.New("another caller saved this workflow at the same time: save again")
}

// lastSteps picks the caller's last steps of a replay (steps, in order) for a workflow: back from the newest,
// in its tab, count of them, or without a count back to the newest navigation.
func lastSteps(steps []store.Step, count *int) (picks []WorkflowPick, left, passwords []string) {
	var chosen []store.Step
	skipped := map[string]int{}
	tab, started := "", false
	for i := len(steps) - 1; i >= 0 && len(chosen) < maxWorkflowSteps; i-- {
		st := steps[i]
		if st.Failed {
			continue
		}
		if !started {
			tab, started = st.Tab, true
		} else if st.Tab != tab {
			break
		}
		tool := asFlowTool(st)
		if _, ok := flowTools[tool]; !ok {
			skipped[short(st.Tool)]++
			continue
		}
		if stepArg(st.Args, "x") != "" || stepArg(st.Args, "y") != "" {
			skipped[short(st.Tool)+" at a point"]++
			continue
		}
		chosen = append(chosen, st)
		if (count != nil && len(chosen) == *count) || (count == nil && tool == "browser_navigate") {
			break
		}
	}
	slices.Reverse(chosen)
	for _, name := range slices.Sorted(maps.Keys(skipped)) {
		left = append(left, fmt.Sprintf("%s (%d)", name, skipped[name]))
	}
	used := map[string]bool{}
	for _, st := range chosen {
		var els []page.Element
		if st.Elements != "" {
			_ = json.Unmarshal([]byte(st.Elements), &els)
		}
		field := func(i int) (string, bool) {
			if i < len(els) && els[i].Locator != nil {
				return els[i].Locator.Name, els[i].Password
			}
			return "", false
		}
		param := func(i int, fallback string) string {
			name, password := field(i)
			p := paramFor(name, fallback, used)
			if password {
				passwords = append(passwords, p)
			}
			return p
		}
		switch tool := asFlowTool(st); {
		case tool == "browser_fill" && len(els) > 1:
			for i := range els {
				picks = append(picks, WorkflowPick{Step: st.N, Field: i + 1, Param: param(i, "text")})
			}
		case tool == "browser_type" || tool == "browser_fill":
			picks = append(picks, WorkflowPick{Step: st.N, Param: param(0, "text")})
		case tool == "browser_select":
			picks = append(picks, WorkflowPick{Step: st.N, Param: param(0, "option")})
		case tool == "browser_press" && stepArg(st.Args, "key") == masked:
			picks = append(picks, WorkflowPick{Step: st.N, Param: param(0, "key")})
		case tool == "browser_dialog" && stepArg(st.Args, "text") == masked:
			picks = append(picks, WorkflowPick{Step: st.N, Param: paramFor("", "answer", used)})
		default:
			picks = append(picks, WorkflowPick{Step: st.N})
		}
	}
	return picks, left, passwords
}

func asFlowTool(st store.Step) string {
	if st.Tool == "browser_open" && stepArg(st.Args, "url") != "" {
		return "browser_navigate"
	}
	return st.Tool
}

// asFlowSteps are a replay's steps with each named as a workflow's tool.
func asFlowSteps(steps []store.Step) []store.Step {
	out := slices.Clone(steps)
	for i := range out {
		out[i].Tool = asFlowTool(out[i])
	}
	return out
}

func paramFor(name, fallback string, used map[string]bool) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if gap && b.Len() > 0 {
				b.WriteByte('_')
			}
			gap = false
			b.WriteRune(r)
			continue
		}
		gap = true
	}
	p := b.String()
	switch {
	case p == "":
		p = fallback
	case p[0] < 'a' || p[0] > 'z':
		p = fallback + "_" + p
	}
	p = strings.TrimRight(cut(p, 34), "_")
	stem := p
	for i := 2; used[p]; i++ {
		p = stem + "_" + strconv.Itoa(i)
	}
	used[p] = true
	return p
}

func (k *call) flowLine(site string) string {
	flows, err := k.flowsOn(site)
	if err != nil || len(flows) == 0 {
		return ""
	}
	var names []string
	others, more, saved := 0, 0, false
	for _, w := range flows {
		switch {
		case k.place(w) == otherProject:
			others++
		case len(names) == maxNamed:
			more++
			saved = saved || w.pack == nil
		case w.pack != nil:
			names = append(names, strconv.Quote(w.Name)+" (pack "+w.pack.ID+")")
		default:
			names = append(names, strconv.Quote(w.Name))
			saved = true
		}
	}
	if more > 0 {
		names = append(names, fmt.Sprintf("%d more", more))
	}
	if others > 0 {
		names = append(names, plural(others, "workflow")+" of other projects")
	}
	head := "workflows saved for "
	if !saved && others == 0 {
		head = "workflows for " // the packs' alone
	}
	return head + site + ": " + strings.Join(names, ", ") + `; browser_workflow {"action": "list"} shows them`
}
