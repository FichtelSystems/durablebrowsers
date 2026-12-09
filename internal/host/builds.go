package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// Chrome for Testing builds a profile pins (#72): installed into the data folder, never updated, and a
// session on a profile that pins one runs its own browser on that build.

var (
	ErrBuildInUse  = errors.New("a browser runs on that Chrome for Testing build")
	ErrBuildPinned = errors.New("a profile runs on that Chrome for Testing build")
	// ErrPinLight is a pin on a light profile, which runs in the shared browser on the installed Chrome.
	ErrPinLight = errors.New("only a full profile runs on a Chrome for Testing build of its own: a light profile runs in the shared browser, on the installed Chrome")

	// What chrome says of a build, for callers that do not import it.
	ErrNoBuild     = chrome.ErrNoBuild
	ErrNoVersion   = chrome.ErrNoVersion
	ErrNoPlatform  = chrome.ErrNoPlatform
	ErrUnknownWant = chrome.ErrUnknownWant
	ErrFetch       = chrome.ErrFetch
)

// Platform is Chrome for Testing's name for this system, "" when it has no build for it.
func Platform() string { return chrome.Platform() }

// InstalledName is what the installed browser at a path is called.
func InstalledName(path string) string { return chrome.Name(path) }

// BuildName is what the page calls a Chrome for Testing build.
const BuildName = "Chrome for Testing"

// BrowserInfo is the browser a live session runs on.
type BrowserInfo struct {
	Name string
	// Version is what the browser said at its start, "" when it could not say.
	Version string
	// Pinned tells that it is the Chrome for Testing build its profile pins.
	Pinned bool
}

// BrowserOf is the browser a session runs on; ok is false when the session is not live. It takes the
// session's row, which the caller read within its scope.
func (h *Host) BrowserOf(x store.Session) (b BrowserInfo, ok bool) {
	h.mu.Lock()
	rt := h.live[x.ID]
	h.mu.Unlock()
	if rt == nil || rt.age == nil {
		return BrowserInfo{}, false
	}
	b = BrowserInfo{Name: chrome.Name(rt.age.path), Version: rt.age.running, Pinned: rt.age.pinned != ""}
	if b.Pinned {
		b.Name = BuildName
		if b.Version == "" {
			b.Version = rt.age.pinned
		}
	}
	return b, true
}

// pinOf is the version of the build a profile runs on, "" for the installed Chrome. A light profile runs
// in the shared browser, whatever it says.
func (h *Host) pinOf(profileID string) string {
	if profileID == "" {
		return ""
	}
	p, err := h.cfg.Store.Profile(profileID)
	if err != nil || p.Mode == store.ModeLight {
		return ""
	}
	return settings.EffectiveProfile(p.Settings, settings.Default()).Browser
}

// pinWhy is why a profile's browser is replaced when what it runs on changed, "" when it did not.
func (h *Host) pinWhy(a *aging) string {
	if a.profile == "" {
		return ""
	}
	pin := h.pinOf(a.profile)
	switch {
	case pin == a.pinned:
		return ""
	case pin == "":
		return "the profile runs on the installed Chrome now"
	}
	return "the profile runs on " + BuildName + " " + pin + " now"
}

// launchOn starts a browser on a profile folder: on the build a version names, or on the installed Chrome
// for "".
func (h *Host) launchOn(dir, version string) (Browser, error) {
	if version == "" {
		return h.cfg.Launch(dir)
	}
	if !h.HasBuild(version) {
		return nil, notInstalled(version)
	}
	return h.cfg.LaunchPinned(dir, version)
}

func notInstalled(version string) error {
	return fmt.Errorf("%w: the profile runs on %s %s, which is not installed: run `durablebrowsers browsers install %s`, or pin the profile to another browser", ErrNoBuild, BuildName, version, version)
}

// HasBuild tells whether a version's build is installed whole.
func (h *Host) HasBuild(version string) bool {
	_, err := chrome.FindBuild(h.cfg.BuildsDir, version)
	return err == nil
}

// Build is a build with what runs on it and who pins it.
type Build struct {
	chrome.Build
	// Live are the sessions whose browser runs on it now.
	Live []string
	// Pinned are the profiles that run on it, in the trash too.
	Pinned []store.Profile
}

// Builds are the builds in the data folder, the newest first.
func (h *Host) Builds() ([]Build, error) {
	all, err := chrome.Builds(h.cfg.BuildsDir)
	if err != nil {
		return nil, err
	}
	pins, err := h.pins()
	if err != nil {
		return nil, err
	}
	live := h.liveOnBuilds()
	out := make([]Build, 0, len(all))
	for _, b := range all {
		out = append(out, Build{Build: b, Live: live[b.Version], Pinned: pins[b.Version]})
	}
	return out, nil
}

// pins are the profiles of the workspaces that are not deleted that pin a build, by version.
func (h *Host) pins() (map[string][]store.Profile, error) {
	wss, err := h.cfg.Store.Workspaces()
	if err != nil {
		return nil, err
	}
	out := map[string][]store.Profile{}
	for _, ws := range wss {
		for _, trashed := range []bool{false, true} {
			ps, err := h.cfg.Store.Profiles(ws.ID, trashed)
			if err != nil {
				return nil, err
			}
			for _, p := range ps {
				if v := settings.EffectiveProfile(p.Settings, settings.Default()).Browser; v != "" {
					out[v] = append(out[v], p)
				}
			}
		}
	}
	return out, nil
}

// liveOnBuilds are the live sessions whose browser runs on a build, by version.
func (h *Host) liveOnBuilds() map[string][]string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string][]string{}
	for id, rt := range h.live {
		if rt.age != nil && rt.age.pinned != "" {
			out[rt.age.pinned] = append(out[rt.age.pinned], id)
		}
	}
	for _, ids := range out {
		slices.Sort(ids)
	}
	return out
}

// InstallBuild downloads a build into the data folder, as chrome.InstallBuild does; one at a time.
func (h *Host) InstallBuild(ctx context.Context, want string) (chrome.Build, bool, error) {
	h.buildMu.Lock()
	defer h.buildMu.Unlock()
	return chrome.InstallBuild(ctx, h.cfg.BuildIndex, h.cfg.BuildsDir, want)
}

// RemoveBuild takes a build out of the data folder; refused while a browser runs on it or a profile pins
// it.
func (h *Host) RemoveBuild(version string) error {
	h.buildMu.Lock()
	defer h.buildMu.Unlock()
	if _, err := chrome.FindBuild(h.cfg.BuildsDir, version); err != nil {
		return err
	}
	if live := h.liveOnBuilds()[version]; len(live) > 0 {
		return fmt.Errorf("%w: session %s; close it or put it to sleep first", ErrBuildInUse, strings.Join(live, ", "))
	}
	pins, err := h.pins()
	if err != nil {
		return err
	}
	if ps := pins[version]; len(ps) > 0 {
		names := make([]string, 0, len(ps))
		for _, p := range ps {
			name := fmt.Sprintf("%q", p.Name)
			if ws, err := h.cfg.Store.Workspace(p.WorkspaceID); err == nil {
				name += " of workspace " + ws.Name
			}
			if p.TrashedAt != 0 {
				name += " (in the trash)"
			}
			names = append(names, name)
		}
		return fmt.Errorf("%w: profile %s; pin it to another browser first", ErrBuildPinned, strings.Join(names, ", "))
	}
	return chrome.RemoveBuild(h.cfg.BuildsDir, version)
}
