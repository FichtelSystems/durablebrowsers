package settings

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
)

// An app narrows the address rules of the workspaces it manages and never widens them.

// Widening is an app's change that would make a rule of the owner wider than it is.
type Widening struct {
	Field string // "settings.addresses.allowedHosts"
	Why   string
}

func (e *Widening) Error() string { return e.Field + ": " + e.Why }

type narrowing struct {
	AllowedHosts []string `json:"allowedHosts,omitempty"`
	BlockedHosts []string `json:"blockedHosts,omitempty"`
	AllowPrivate *bool    `json:"allowPrivate,omitempty"`
}

// One that cannot be read is the narrowest there is, never none.
func readNarrowing(raw string) narrowing {
	var n narrowing
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &n) == nil {
		return n
	}
	off := false
	return narrowing{AllowedHosts: []string{neverMatches}, AllowPrivate: &off}
}

func (a Addresses) NarrowedBy(layer string) Addresses {
	n := readNarrowing(layer)
	out := a
	switch {
	case len(n.AllowedHosts) == 0:
	case len(a.AllowedHosts) == 0:
		out.AllowedHosts = slices.Clone(n.AllowedHosts)
	default:
		out.AllowedHosts = bothAllow(a.AllowedHosts, n.AllowedHosts)
	}
	out.BlockedHosts = slices.Clone(a.BlockedHosts)
	for _, b := range n.BlockedHosts {
		if !slices.Contains(out.BlockedHosts, b) {
			out.BlockedHosts = append(out.BlockedHosts, b)
		}
	}
	if n.AllowPrivate != nil && !*n.AllowPrivate {
		out.AllowPrivate = false
	}
	return out
}

func bothAllow(owner, app []string) []string {
	var out []string
	add := func(p HostPattern) {
		if s := p.String(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	for _, s := range app {
		if p, why := ParseHostPattern(s); why == "" && p.withinAny(owner) {
			add(p)
		}
	}
	for _, s := range owner {
		if p, why := ParseHostPattern(s); why == "" && p.withinAny(app) {
			add(p)
		}
	}
	if len(out) == 0 {
		return []string{neverMatches}
	}
	return out
}

func (p HostPattern) Within(sup HostPattern) bool {
	if p.Host == "" || sup.Host == "" {
		return false
	}
	if sup.Port != "" { // a pattern of any port is not within one of a port
		slo, shi, ok := sup.PortRange()
		lo, hi, ok2 := p.PortRange()
		if !ok || !ok2 || lo < slo || hi > shi {
			return false
		}
	}
	_, ipErr := netip.ParseAddr(p.Host)
	switch {
	case !sup.Wildcard:
		return !p.Wildcard && p.Host == sup.Host
	case ipErr == nil:
		return false // the rule's wildcard is for names: never reason about an address under one
	case p.Wildcard:
		return p.Host == sup.Host || strings.HasSuffix(p.Host, "."+sup.Host)
	}
	return strings.HasSuffix(p.Host, "."+sup.Host)
}

func EffectiveFor(stored, layer string) (Workspace, error) {
	w, err := Effective(stored)
	if err != nil {
		return w, err
	}
	w.Addresses = w.Addresses.NarrowedBy(layer)
	return w, nil
}

func PatchByOwner(stored, layer string, patch []byte) (next, nextLayer string, err error) {
	if next, _, err = Patch(stored, patch); err != nil {
		return "", "", err
	}
	nextLayer = layer
	var p map[string]json.RawMessage
	if isNull(patch) {
		return next, "{}", nil
	}
	if json.Unmarshal(patch, &p) != nil {
		return next, layer, nil
	}
	addr, ok := p["addresses"]
	if !ok {
		return next, layer, nil
	}
	if isNull(addr) {
		return next, "{}", nil
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(addr, &members) != nil {
		return next, layer, nil
	}
	n := map[string]json.RawMessage{}
	_ = json.Unmarshal([]byte(layer), &n)
	for member, v := range members {
		if isNull(v) {
			delete(n, member)
		}
	}
	data, _ := json.Marshal(n)
	return next, string(data), nil
}

func PatchByApp(stored, layer string, patch []byte) (next, nextLayer string, err error) {
	rest := json.RawMessage(patch)
	var addr map[string]json.RawMessage
	var p map[string]json.RawMessage
	if !isNull(patch) && json.Unmarshal(patch, &p) == nil {
		if raw, ok := p["addresses"]; ok && json.Unmarshal(raw, &addr) == nil && addr != nil {
			delete(p, "addresses")
			rest, _ = json.Marshal(p)
		} else {
			addr = nil
		}
	}
	if field := OwnerOnlyIn(rest, stored); field != "" {
		return "", "", &Widening{Field: field, Why: "only the owner may change this setting"}
	}
	if next, _, err = Patch(stored, rest); err != nil {
		return "", "", err
	}
	nextLayer = layer
	if addr == nil {
		if isNull(rest) || (p != nil && isNull(p["addresses"])) {
			nextLayer = "{}" // the app's own narrowing goes with the reset
		}
		return next, nextLayer, nil
	}
	_, scratch, err := Patch("{}", mustJSON(map[string]any{"addresses": addr}))
	if err != nil {
		return "", "", err
	}
	owner, err := Effective(stored)
	if err != nil {
		return "", "", err
	}
	n := map[string]any{}
	_ = json.Unmarshal([]byte(layer), &n)
	const field = "settings.addresses."
	for member, v := range addr {
		set := !isNull(v)
		switch member {
		case "allowedHosts":
			list := scratch.Addresses.AllowedHosts
			if !set || len(list) == 0 {
				delete(n, member)
				continue
			}
			if len(owner.Addresses.AllowedHosts) > 0 {
				for _, s := range list {
					p, _ := ParseHostPattern(s)
					if !p.withinAny(owner.Addresses.AllowedHosts) {
						return "", "", &Widening{Field: field + member, Why: "would widen the owner's rule: " + s + " is not within the hosts the owner allows; an app may only narrow"}
					}
				}
			}
			n[member] = list
		case "blockedHosts":
			if !set || len(scratch.Addresses.BlockedHosts) == 0 {
				delete(n, member)
				continue
			}
			n[member] = scratch.Addresses.BlockedHosts
		case "allowPrivate":
			on := scratch.Addresses.AllowPrivate
			switch {
			case !set:
				delete(n, member)
			case on && !owner.Addresses.AllowPrivate:
				return "", "", &Widening{Field: field + member, Why: "would widen the owner's rule: the owner has it off; an app may only turn it off"}
			case on:
				delete(n, member)
			default:
				n[member] = false
			}
		}
	}
	return next, string(mustJSON(n)), nil
}

func (p HostPattern) withinAny(list []string) bool {
	for _, s := range list {
		if q, why := ParseHostPattern(s); why == "" && p.Within(q) {
			return true
		}
	}
	return false
}

func mustJSON(v any) []byte {
	data, _ := json.Marshal(v)
	return data
}
