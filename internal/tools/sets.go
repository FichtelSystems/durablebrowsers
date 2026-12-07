package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

const (
	SetCore = "core"
	SetFull = "full"
)

var ErrNotInSet = errors.New("not in this key's tool set")

var ErrViewRole = errors.New("a view key calls no tool: it reads the state, the log and the pictures; use a control key to act")

func (t Tool) In(set string) bool {
	switch set {
	case SetFull:
		return true
	case SetCore, "":
		return !t.Full
	}
	return slices.Contains(strings.Split(set, ","), t.Name)
}

// Of lists the tools of a set, in the order they are shown.
func (r *Registry) Of(set string) []Tool { return of(r.tools, set) }

// Of lists a set's tools of the base, in the order they are shown, for what needs no registry: counting what
// a list costs.
func Of(set string) []Tool { return of(base, set) }

// Names lists the names of a set's tools, in the order they are shown.
func Names(set string) []string {
	var out []string
	for _, t := range of(base, set) {
		out = append(out, t.Name)
	}
	return out
}

func of(all []Tool, set string) []Tool {
	var out []Tool
	for _, t := range all {
		if t.In(set) {
			out = append(out, t)
		}
	}
	return out
}

func ParseSet(raw json.RawMessage) (string, error) {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		if name == SetCore || name == SetFull {
			return name, nil
		}
		return "", fmt.Errorf(`%q is no tool set: "core", "full" or a list of tool names`, cut(name, 80))
	}
	var names []string
	if err := json.Unmarshal(raw, &names); err != nil {
		return "", errors.New(`a tool set is "core", "full" or a list of tool names`)
	}
	return SetOf(names)
}

func SetOf(names []string) (string, error) {
	if len(names) == 0 {
		return "", errors.New("a list of tools needs at least one name")
	}
	for _, n := range names {
		if !slices.ContainsFunc(base, func(t Tool) bool { return t.Name == n }) {
			return "", fmt.Errorf("%q is no tool", cut(n, 80))
		}
	}
	var kept []string
	for _, t := range base {
		if slices.Contains(names, t.Name) {
			kept = append(kept, t.Name)
		}
	}
	return strings.Join(kept, ","), nil
}

func SetJSON(set string) any {
	switch set {
	case "", SetCore:
		return SetCore
	case SetFull:
		return SetFull
	}
	return strings.Split(set, ",")
}

const none = "-"

// shared is what set and within share, as a set.
func shared(set, within string) string {
	switch {
	case within == SetFull:
		return set
	case set == SetFull:
		return within
	case set == within:
		return set
	}
	var names []string
	for _, t := range of(base, set) {
		if t.In(within) {
			names = append(names, t.Name)
		}
	}
	if len(names) == 0 {
		return none
	}
	return strings.Join(names, ",")
}

func (r *Registry) KeySet(k store.Key) (string, error) {
	if k.Role == store.RoleView {
		return none, nil // a view key calls no tool, whatever it stores
	}
	set := k.Tools
	if set == "" {
		set = SetCore
	}
	if k.Kind != store.KeyWorkspace || r == nil || r.store == nil {
		return set, nil
	}
	ws, err := r.store.Workspace(k.WorkspaceID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return none, nil
	case err != nil:
		return "", err
	case ws.ManagedBy == "":
		return set, nil
	}
	app, err := r.store.Key(ws.ManagedBy)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return none, nil
	case err != nil:
		return "", err
	}
	return shared(set, app.Tools), nil
}

func Beyond(set, within string) []string {
	var out []string
	for _, t := range of(base, set) {
		if !t.In(within) {
			out = append(out, t.Name)
		}
	}
	return out
}
