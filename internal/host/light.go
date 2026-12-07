package host

import (
	"context"
	"sort"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A request the rule cannot place (a frame whose tab is not known yet) is let go: a light page is a
// saving, never a refusal.

func (h *Host) lightOf(x *store.Session) settings.Light {
	set := settings.Default()
	if ws, err := h.cfg.Store.Workspace(x.WorkspaceID); err == nil {
		set, _ = settings.Effective(ws.Settings)
	}
	var prof settings.Profile
	if x.ProfileID != "" {
		if p, err := h.cfg.Store.Profile(x.ProfileID); err == nil {
			prof = settings.EffectiveProfile(p.Settings, set)
		}
	}
	return settings.LightOf(settings.ReadLightSet(x.Light), prof.Light, set.Light)
}

func (h *Host) lit(ctx context.Context, x *store.Session, rt *runtime) {
	l := h.lightOf(x)
	h.lights.Store(x.ID, l)
	a := h.rule()
	if a == nil || rt.age == nil {
		return
	}
	h.mu.Lock()
	byID := map[string]bool{x.ID: true}
	for id, other := range h.live {
		if other.browser == rt.browser {
			byID[id] = true
		}
	}
	h.mu.Unlock()
	want := map[page.Pattern]bool{}
	for id := range byID {
		if v, ok := h.lights.Load(id); ok {
			for _, p := range lightPatterns(v.(settings.Light)) {
				want[p] = true
			}
		}
	}
	list := make([]page.Pattern, 0, len(want))
	for p := range want {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Type+list[i].URL < list[j].Type+list[j].URL })
	var key strings.Builder
	for _, p := range list {
		key.WriteString(p.Type + " " + p.URL + "\n")
	}

	h.lightMu.Lock()
	defer h.lightMu.Unlock()
	if rt.age.lightSet && rt.age.lightKey == key.String() {
		return
	}
	if !rt.age.lightSet && len(list) == 0 {
		rt.age.lightSet = true
		return
	}
	all := make([]page.Pattern, 0, len(list))
	for _, p := range a.Patterns() {
		all = append(all, page.Pattern{URL: p})
	}
	all = append(all, list...)
	if err := page.Intercept(ctx, rt.browser.CDP(), all); err != nil {
		if !ended(ctx) {
			h.cfg.Log.Error("give the browser its light setting", "session", x.ID, "err", err)
		}
		return
	}
	rt.age.lightSet, rt.age.lightKey = true, key.String()
}

func lightPatterns(l settings.Light) []page.Pattern {
	var out []page.Pattern
	if l.Images {
		out = append(out, page.Pattern{URL: "*", Type: "Image"})
	}
	if l.Media {
		out = append(out, page.Pattern{URL: "*", Type: "Media"})
	}
	if l.Fonts {
		out = append(out, page.Pattern{URL: "*", Type: "Font"})
	}
	for _, s := range l.Block {
		hp, why := settings.ParseHostPattern(s)
		if why != "" {
			continue
		}
		host := hp.Host
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		if hp.Wildcard {
			host = "*." + host
		}
		out = append(out, page.Pattern{URL: "*://" + host + "*/*"})
	}
	return out
}

const whyLightList = "the session's light page leaves out this host"

func (h *Host) lightRule(of func(ctx context.Context, frameID string) owner) func(ctx context.Context, frameID, url, resourceType string) string {
	return func(ctx context.Context, frameID, url, resourceType string) string {
		o := of(ctx, frameID)
		if o.sessionID == "" {
			return ""
		}
		v, ok := h.lights.Load(o.sessionID)
		if !ok {
			return ""
		}
		l := v.(settings.Light)
		switch l.Kind(url, resourceType) {
		case "":
			return ""
		case "block":
			if o.tell != nil {
				o.tell(whyLightList)
			}
			return whyLightList
		default:
			return "the session's light page leaves out " + l.Kind(url, resourceType)
		}
	}
}

func (h *Host) LightOf(x store.Session) settings.Light { return h.lightOf(&x) }

func (h *Host) SetLight(scope Scope, sessionID string, set settings.LightSet) error {
	if err := h.reach(scope, sessionID); err != nil {
		return err
	}
	return h.cfg.Store.SetLight(sessionID, set.Marshal())
}
