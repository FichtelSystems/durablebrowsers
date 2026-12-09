package api

import (
	"errors"
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The browsers a session can run on (#72): the installed Chrome, and the Chrome for Testing builds in the
// data folder that a profile pins.

type browsersJSON struct {
	Installed *installedJSON `json:"installed" doc:"the Chrome the daemon finds, null when it finds none"`
	Builds    []buildJSON    `json:"builds" doc:"the Chrome for Testing builds in the data folder, the newest first"`
	Platform  string         `json:"platform" doc:"Chrome for Testing's name for this system (win64, linux64), empty when it has no build for it"`
}

type installedJSON struct {
	Name    string `json:"name" doc:"Chrome or Chromium"`
	Path    string `json:"path"`
	Version string `json:"version" doc:"as its install folder names it, empty when it does not"`
}

type buildJSON struct {
	Version   string    `json:"version"`
	Path      string    `json:"path"`
	SizeBytes int64     `json:"sizeBytes"`
	Profiles  []pinJSON `json:"profiles" doc:"the profiles that run on it, in the trash too"`
	Live      []string  `json:"live" doc:"the sessions whose browser runs on it now"`
}

type pinJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId"`
	Trashed     bool   `json:"trashed"`
}

type buildIn struct {
	Version string `json:"version" doc:"stable (when empty), beta, dev, canary, a milestone (131) or a version (131.0.6778.85)"`
}

type installedBuildJSON struct {
	Build buildJSON `json:"build"`
	Fresh bool      `json:"fresh" doc:"false when the version was installed already"`
}

func buildOut(b host.Build, size bool) buildJSON {
	out := buildJSON{Version: b.Version, Path: b.Path, Profiles: []pinJSON{}, Live: []string{}}
	if size {
		out.SizeBytes = b.Size()
	}
	for _, p := range b.Pinned {
		out.Profiles = append(out.Profiles, pinJSON{ID: p.ID, Name: p.Name, WorkspaceID: p.WorkspaceID, Trashed: p.TrashedAt != 0})
	}
	if b.Live != nil {
		out.Live = b.Live
	}
	return out
}

func (s *Server) listBrowsers(w http.ResponseWriter, r *http.Request) {
	all, err := s.Host.Builds()
	if err != nil {
		failWith(w, err)
		return
	}
	out := browsersJSON{Builds: make([]buildJSON, 0, len(all)), Platform: host.Platform()}
	if s.Browser != nil {
		if path, version := s.Browser(); path != "" {
			out.Installed = &installedJSON{Name: host.InstalledName(path), Path: path, Version: version}
		}
	}
	for _, b := range all {
		out.Builds = append(out.Builds, buildOut(b, true))
	}
	writeJSON(w, http.StatusOK, out)
}

// installBrowser downloads a build while the request waits: about 200 MB.
func (s *Server) installBrowser(w http.ResponseWriter, r *http.Request) {
	var in buildIn
	if !body(w, r, &in) {
		return
	}
	b, fresh, err := s.Host.InstallBuild(r.Context(), in.Version)
	if err != nil {
		buildFail(w, err)
		return
	}
	if s.Log != nil {
		s.Log.Info("a Chrome for Testing build", "version", b.Version, "downloaded", fresh)
	}
	status := http.StatusOK
	if fresh {
		status = http.StatusCreated
	}
	out := installedBuildJSON{Build: buildOut(host.Build{Build: b}, true), Fresh: fresh}
	if all, err := s.Host.Builds(); err == nil {
		// One that was there already may be pinned and running.
		for _, x := range all {
			if x.Version == b.Version {
				out.Build = buildOut(x, true)
			}
		}
	}
	s.Changed()
	writeJSON(w, status, out)
}

func (s *Server) removeBrowser(w http.ResponseWriter, r *http.Request) {
	if err := s.Host.RemoveBuild(r.PathValue("version")); err != nil {
		buildFail(w, err)
		return
	}
	s.Changed()
	w.WriteHeader(http.StatusNoContent)
}

func buildFail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, host.ErrUnknownWant):
		failField(w, "version", `stable, beta, dev, canary, a milestone ("131") or a version ("131.0.6778.85")`)
	case errors.Is(err, host.ErrNoBuild), errors.Is(err, host.ErrNoVersion):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, host.ErrBuildInUse), errors.Is(err, host.ErrBuildPinned):
		fail(w, http.StatusConflict, "in_use", err.Error())
	case errors.Is(err, host.ErrNoPlatform):
		fail(w, http.StatusNotImplemented, "no_platform", err.Error())
	case errors.Is(err, host.ErrFetch):
		// What Chrome for Testing's servers answered, or did not.
		fail(w, http.StatusBadGateway, "download_failed", err.Error())
	default:
		failWith(w, err)
	}
}

// checkPin refuses a profile's settings and mode that would not run: a pin on a light profile, or a new pin
// on a build that is not installed. was is the version the profile pinned before.
func (s *Server) checkPin(w http.ResponseWriter, p settings.Profile, mode, was string) bool {
	if p.Browser == "" {
		return true
	}
	if mode == store.ModeLight {
		failField(w, "settings.browser", host.ErrPinLight.Error())
		return false
	}
	if p.Browser != was && !s.Host.HasBuild(p.Browser) {
		failField(w, "settings.browser", "Chrome for Testing "+p.Browser+" is not installed: `durablebrowsers browsers install "+p.Browser+"` installs it")
		return false
	}
	return true
}
