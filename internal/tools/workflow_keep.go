package tools

import (
	"strconv"
	"strings"
)

// keepParams gives a new version of a workflow the parameter names its previous version had for the values it
// fills, so its callers still work: a site that renamed a field must not rename the parameter.
func keepParams(prevParams []WorkflowParam, prevSteps []WorkflowStep, params []WorkflowParam, steps []WorkflowStep) string {
	taken := map[string]bool{} // old names given to a new parameter
	rename := map[string]string{}
	match := func(p WorkflowParam, ok func(o WorkflowParam) bool) {
		if _, done := rename[p.Name]; done {
			return
		}
		for _, o := range prevParams {
			if !taken[o.Name] && o.Kind == p.Kind && ok(o) {
				taken[o.Name] = true
				rename[p.Name] = o.Name
				return
			}
		}
	}
	for _, p := range params {
		if p.Default != "" {
			match(p, func(o WorkflowParam) bool { return o.Default == p.Default })
		}
	}
	at := func(steps []WorkflowStep) map[string]string {
		m := map[string]string{}
		n := 0
		for _, st := range steps {
			if st.Param == "" {
				continue
			}
			n++
			if _, ok := m[st.Param]; !ok {
				m[st.Param] = strconv.Itoa(n) + " " + st.Tool
			}
		}
		return m
	}
	was, now := at(prevSteps), at(steps)
	for _, p := range params {
		match(p, func(o WorkflowParam) bool { return was[o.Name] != "" && was[o.Name] == now[p.Name] })
	}
	used := map[string]bool{}
	for _, n := range rename {
		used[n] = true
	}
	for _, p := range params {
		if _, ok := rename[p.Name]; ok {
			continue
		}
		n := p.Name
		for i := 2; used[n]; i++ {
			n = p.Name + "_" + strconv.Itoa(i)
		}
		used[n] = true
		rename[p.Name] = n
	}
	for i := range params {
		params[i].Name = rename[params[i].Name]
	}
	for i := range steps {
		if to, ok := rename[steps[i].Param]; ok {
			steps[i].Param = to
		}
	}
	return diffParams(prevParams, params)
}

// As many names gone as new is said as renamed, in order: a caller must change them either way.
func diffParams(prev, now []WorkflowParam) string {
	diff := func(a, b []WorkflowParam) (out []string) {
		for _, p := range a {
			if !hasParam(b, p.Name) {
				out = append(out, p.Name)
			}
		}
		return out
	}
	gone, added := diff(prev, now), diff(now, prev)
	var parts []string
	if len(gone) > 0 && len(gone) == len(added) {
		for i := range gone {
			parts = append(parts, "renamed "+gone[i]+" → "+added[i])
		}
	} else {
		if len(added) > 0 {
			parts = append(parts, "added "+strings.Join(added, ", "))
		}
		if len(gone) > 0 {
			parts = append(parts, "removed "+strings.Join(gone, ", "))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "params changed since the previous version (callers change): " + strings.Join(parts, "; ")
}

func hasParam(list []WorkflowParam, name string) bool {
	for _, p := range list {
		if p.Name == name {
			return true
		}
	}
	return false
}
