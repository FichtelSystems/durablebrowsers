package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type heldJSON struct {
	Session    string `json:"session"`
	Client     string `json:"client"`
	Agent      string `json:"agent"`
	LastUsedAt int64  `json:"lastUsedAt"`
}

type profileJSON struct {
	ID          string           `json:"id"`
	WorkspaceID string           `json:"workspaceId"`
	Name        string           `json:"name"`
	Mode        string           `json:"mode"`
	CreatedAt   int64            `json:"createdAt"`
	LastUsedAt  int64            `json:"lastUsedAt"`
	TrashedAt   int64            `json:"trashedAt"` // 0 unless it is in the trash
	Settings    settings.Profile `json:"settings"`
	HeldBy      *heldJSON        `json:"heldBy"` // null when no session uses it
	SizeBytes   int64            `json:"sizeBytes"`
	Sites       []string         `json:"sites"` // sites that hold cookies, names only
}

func (s *Server) measured(p store.Profile, out profileJSON) profileJSON {
	out.SizeBytes = s.Host.ProfileSize(p)
	out.Sites = s.Host.ProfileSites(out.ID)
	return out
}

func profileOut(p store.Profile, ws settings.Workspace, held map[string]store.Session) profileJSON {
	out := profileJSON{ID: p.ID, WorkspaceID: p.WorkspaceID, Name: p.Name, Mode: p.Mode, CreatedAt: p.CreatedAt, LastUsedAt: p.LastUsedAt,
		TrashedAt: p.TrashedAt, Settings: settings.EffectiveProfile(p.Settings, ws)}
	if x, ok := held[p.ID]; ok {
		out.HeldBy = &heldJSON{Session: x.ID, Client: x.Client, Agent: x.Agent, LastUsedAt: x.LastUsedAt}
	}
	return out
}

// holders maps a workspace's profiles to the open sessions on them.
func (s *Server) holders(workspaceID string) (map[string]store.Session, error) {
	open, err := s.Store.OpenSessions(workspaceID)
	if err != nil {
		return nil, err
	}
	held := map[string]store.Session{}
	for _, x := range open {
		if x.ProfileID != "" {
			held[x.ProfileID] = x
		}
	}
	return held, nil
}

func (s *Server) workspaceSettings(workspaceID string) (settings.Workspace, error) {
	ws, err := s.Store.Workspace(workspaceID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && ws.ID != workspaceID) {
		return settings.Default(), nil
	}
	if err != nil {
		return settings.Workspace{}, err
	}
	return settings.Effective(ws.Settings)
}

// profileReply answers with one profile as it is now.
func (s *Server) profileReply(w http.ResponseWriter, status int, p store.Profile) {
	set, err := s.workspaceSettings(p.WorkspaceID)
	if err != nil {
		failWith(w, err)
		return
	}
	held, err := s.holders(p.WorkspaceID)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, status, s.measured(p, profileOut(p, set, held)))
}

func (s *Server) profile(w http.ResponseWriter, r *http.Request) (store.Profile, bool) {
	p, err := s.Store.Profile(r.PathValue("id"))
	if err != nil || !caller(r).may(p.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such profile")
		return store.Profile{}, false
	}
	return p, true
}

type profilesJSON struct {
	Profiles []profileJSON `json:"profiles"`
}

func (s *Server) listProfiles(w http.ResponseWriter, r *http.Request) {
	trashed := r.URL.Query().Get("trashed") == "1"
	ws, err := s.Store.Workspace(r.PathValue("ws"))
	set := settings.Default()
	if err == nil && strings.HasPrefix(r.PathValue("ws"), "ws_") && ws.ID != r.PathValue("ws") {
		// An id finds its workspace or none, never one of that name.
		err = store.ErrNotFound
	}
	switch {
	case err == nil && caller(r).may(ws.ID):
		if set, err = settings.Effective(ws.Settings); err != nil {
			failWith(w, err)
			return
		}
	case errors.Is(err, store.ErrNotFound) && trashed && caller(r).owner:
		ws.ID = r.PathValue("ws")
	default:
		fail(w, http.StatusNotFound, "not_found", "no such workspace")
		return
	}
	list, err := s.Store.Profiles(ws.ID, trashed)
	if err != nil {
		failWith(w, err)
		return
	}
	held, err := s.holders(ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	out := make([]profileJSON, 0, len(list))
	for _, p := range list {
		out = append(out, s.measured(p, profileOut(p, set, held)))
	}
	writeJSON(w, http.StatusOK, profilesJSON{Profiles: out})
}

func settingsFail(w http.ResponseWriter, err error) bool {
	var bad *settings.Error
	if !errors.As(err, &bad) {
		return false
	}
	field := "settings"
	if bad.Field != "settings" {
		field += "." + bad.Field
	}
	failField(w, field, bad.Want)
	return true
}

type profileIn struct {
	Name     string          `json:"name"`
	Settings json.RawMessage `json:"settings"`
	Mode     string          `json:"mode" doc:"full (the default: a Chrome profile folder, a browser of its own) or light (cookies, localStorage and IndexedDB in a sealed file, a context of a shared browser)"`
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	var in profileIn
	if !body(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !nameOK(name) {
		failField(w, "name", "a name of 1 to 60 characters")
		return
	}
	if in.Mode != "" && !store.ValidMode(in.Mode) {
		failField(w, "mode", "full or light")
		return
	}
	set, err := settings.Effective(ws.Settings)
	if err != nil {
		failWith(w, err)
		return
	}
	stored := ""
	if len(in.Settings) > 0 {
		var prof settings.Profile
		if stored, prof, err = settings.PatchProfile("", in.Settings, set); err != nil {
			if !settingsFail(w, err) {
				failWith(w, err)
			}
			return
		}
		if !s.checkPin(w, prof, in.Mode, "") {
			return
		}
	}
	// Above the workspace's disk quota no new profile is made.
	if err := s.Host.QuotaReached(ws.ID); err != nil {
		failWith(w, err)
		return
	}
	p, err := s.Store.CreateProfileMode(ws.ID, name, stored, in.Mode)
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	s.profileReply(w, http.StatusCreated, p)
}

type profilePatch struct {
	Name     string          `json:"name"`
	Settings json.RawMessage `json:"settings" doc:"a merge patch: device, motion, light, browser (a Chrome for Testing build that is installed, full profiles only); null puts the workspace's back, or for browser the installed Chrome"`
	Mode     string          `json:"mode" doc:"full or light: a live session on the profile is put to sleep and wakes in the new kind of runtime; the cookies are carried"`
}

func (s *Server) patchProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	var in map[string]json.RawMessage
	if !body(w, r, &in) {
		return
	}
	members := make([]string, 0, len(in))
	for member := range in {
		members = append(members, member)
	}
	slices.Sort(members)
	for _, member := range members {
		if member != "name" && member != "settings" && member != "mode" {
			failField(w, member, `no such member: a change takes "name", "settings" and "mode"`)
			return
		}
	}
	mode := ""
	if raw, ok := in["mode"]; ok {
		if json.Unmarshal(raw, &mode) != nil || !store.ValidMode(mode) {
			failField(w, "mode", "full or light")
			return
		}
	}
	name := ""
	if raw, ok := in["name"]; ok {
		var given *string
		if json.Unmarshal(raw, &given) != nil || given == nil || !nameOK(*given) {
			failField(w, "name", "a name of 1 to 60 characters")
			return
		}
		name = strings.TrimSpace(*given)
	}
	set, err := s.workspaceSettings(p.WorkspaceID)
	if err != nil {
		failWith(w, err)
		return
	}
	// What the profile runs on after the change is checked before anything changes: a mode is changed first.
	was := settings.EffectiveProfile(p.Settings, set)
	next := was
	if raw, ok := in["settings"]; ok {
		if _, next, err = settings.PatchProfile(p.Settings, raw, set); err != nil {
			if !settingsFail(w, err) {
				failWith(w, err)
			}
			return
		}
	}
	nextMode := p.Mode
	if mode != "" {
		nextMode = mode
	}
	if !s.checkPin(w, next, nextMode, was.Browser) {
		return
	}
	if mode != "" && mode != p.Mode {
		// A name that is taken is refused before the mode changes: the whole change is refused, not half of it.
		if name != "" {
			if other, err := s.Store.ProfileByName(p.WorkspaceID, name); err == nil && other.ID != p.ID {
				fail(w, http.StatusConflict, "exists", "profile \""+name+"\": "+store.ErrExists.Error())
				return
			}
		}
		// The mode first: it takes a while and may be refused (a profile cloned or reset meanwhile), and then
		// nothing else changed.
		c := caller(r).caller(p.WorkspaceID)
		by, err := s.Tools.Actor(c)
		if err != nil {
			failWith(w, err)
			return
		}
		if _, _, err := s.Host.SetProfileMode(r.Context(), p.ID, mode, by); err != nil {
			failWith(w, err)
			return
		}
	}
	fresh, err := s.Store.UpdateProfile(p.ID, name, func(stored string) (string, error) {
		raw, ok := in["settings"]
		if !ok {
			return stored, nil
		}
		next, _, err := settings.PatchProfile(stored, raw, set)
		return next, err
	})
	if err != nil {
		if !settingsFail(w, err) {
			failWith(w, err)
		}
		return
	}
	s.Changed()
	s.profileReply(w, http.StatusOK, fresh)
}

func (s *Server) deleteProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("purge") == "1" {
		if err := s.Host.PurgeProfile(r.Context(), p.ID); err != nil {
			failWith(w, err)
			return
		}
		s.Changed()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.Host.TrashProfile(p.ID, "its profile was deleted by "+caller(r).caller(p.WorkspaceID).String()); err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) restoreProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.profile(w, r)
	if !ok {
		return
	}
	p, err := s.Host.RestoreProfile(p.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	s.profileReply(w, http.StatusOK, p)
}
