package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// Notes and the profile are set by the owner or the app that manages the workspace, never by a workspace key:
// a note reaches every agent on the site, and an agent that could write one could hand what a page told it to
// the next agent as the owner's words.

type siteProfileJSON struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Trashed bool   `json:"trashed" doc:"the profile is in the trash: agents are not pointed to it until it is restored"`
}

type siteJSON struct {
	Site      string           `json:"site" doc:"the host: shop.example, or 127.0.0.1:8080"`
	Profile   *siteProfileJSON `json:"profile" doc:"the profile to use there, null for none"`
	Notes     int              `json:"notes"`
	Workflows int              `json:"workflows"`
	Replays   int              `json:"replays" doc:"saved replays that start there; 0 for a caller other than the owner"`
	Packs     int              `json:"packs" doc:"site packs the daemon ships for it, on or off"`
}

type sitesJSON struct {
	Sites []siteJSON `json:"sites"`
}

type noteJSON struct {
	ID          string `json:"id"`
	Workspace   string `json:"workspace"`
	Site        string `json:"site"`
	Project     string `json:"project" doc:"a project's id: the note reaches that project's callers only; \"\" for every caller"`
	ProjectName string `json:"projectName" doc:"\"\" for none"`
	Text        string `json:"text" doc:"one line, at most 280 characters"`
	Line        string `json:"line" doc:"the line an agent reads with its first answer on the site, exactly"`
	By          string `json:"by" doc:"who wrote it: \"owner\", or the managing app's key id"`
	CreatedAt   int64  `json:"createdAt"`
	UpdatedAt   int64  `json:"updatedAt"`
}

type savedReplayJSON struct {
	Session string `json:"session" doc:"its session, or an imported replay's r_…: GET /api/v1/sessions/{id}/replay reads it, the page plays it at #/replays/{id}"`
	Site    string `json:"site"`
	Project string `json:"project" doc:"its session's project, \"\" for none or a session the store no longer has"`
	Name    string `json:"name" doc:"the owner's name for it, \"\" for none"`
	SavedAt int64  `json:"savedAt"`
	Steps   int    `json:"steps"`
	LastAt  int64  `json:"lastAt"`
}

type siteDetailJSON struct {
	siteJSON
	NoteList     []noteJSON        `json:"noteList" doc:"its notes: those for one project first, then those for every caller; each oldest first"`
	WorkflowList []workflowJSON    `json:"workflowList" doc:"its workflows; a project's before those of none"`
	ReplayList   []savedReplayJSON `json:"replayList" doc:"saved replays that start there, the newest saved first; the owner's alone"`
	PackList     []packJSON        `json:"packList" doc:"the site packs the daemon ships for it, each on or off in this workspace"`
}

type sitePatch struct {
	Profile json.RawMessage `json:"profile" doc:"the name of a profile of the workspace to use there; null or \"\" for none"`
}

type noteIn struct {
	Text    string `json:"text" doc:"one line of 1 to 280 characters; line breaks become spaces"`
	Project string `json:"project" doc:"a project's id for its callers only; \"\" for every caller"`
}

type notePatch struct {
	Text string `json:"text"`
}

type projectSummaryJSON struct {
	projectJSON
	Workspace string `json:"workspace"`
	Open      int    `json:"open" doc:"its sessions that are not closed"`
	Sessions  int    `json:"sessions" doc:"its sessions the daemon still keeps, closed ones too"`
	Workflows int    `json:"workflows"`
	Notes     int    `json:"notes" doc:"notes for this project alone"`
	LastUsed  int64  `json:"lastUsed" doc:"its newest session's last use, 0 for none"`
	CreatedAt int64  `json:"createdAt"`
}

type projectsJSON struct {
	Projects []projectSummaryJSON `json:"projects"`
}

type projectDetailJSON struct {
	Project      projectSummaryJSON `json:"project"`
	SessionList  []sessionJSON      `json:"sessionList" doc:"the newest 100: those not closed first, then by last use"`
	WorkflowList []workflowJSON     `json:"workflowList" doc:"its own workflows, by site"`
	NoteList     []noteJSON         `json:"noteList" doc:"notes for this project alone, by site"`
	ReplayList   []savedReplayJSON  `json:"replayList" doc:"saved replays of its sessions; the owner's alone"`
}

const projectSessionsMax = 100

// siteOf is the site {site} names, as a workflow writes one.
func siteOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	site := r.PathValue("site")
	if tools.ValidSite(site) != nil {
		fail(w, http.StatusBadRequest, "bad_request", "site is a host in small letters, with a port when it is not the scheme's own: shop.example or 127.0.0.1:8080")
		return "", false
	}
	return site, true
}

func siteOut(x store.Site, replays int) siteJSON {
	out := siteJSON{Site: x.Site, Notes: x.Notes, Workflows: x.Workflows, Replays: replays}
	if x.ProfileID != "" {
		out.Profile = &siteProfileJSON{ID: x.ProfileID, Name: x.ProfileName, Trashed: x.ProfileTrashed}
	}
	return out
}

func (s *Server) noteOut(n store.SiteNote, cache *names) noteJSON {
	j := noteJSON{ID: n.ID, Workspace: n.WorkspaceID, Site: n.Site, Project: n.ProjectID, Text: n.Text, By: "owner", CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt}
	if n.KeyID != "" {
		j.By = n.KeyID
	}
	if s.Tools != nil {
		j.Line = s.Tools.NoteLine(n)
	}
	if p := s.project(n.ProjectID, cache); p != nil {
		j.ProjectName = p.Name
	}
	return j
}

func (s *Server) savedReplays(c who, workspaceID string) ([]savedReplayJSON, error) {
	out := []savedReplayJSON{}
	if !c.owner {
		return out, nil
	}
	list, err := s.Store.SavedReplays(workspaceID)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		site := tools.WorkflowSite(x.FirstBefore)
		if site == "" {
			site = tools.WorkflowSite(x.FirstAfter)
		}
		out = append(out, savedReplayJSON{Session: x.SessionID, Site: site, Project: x.ProjectID, Name: x.Name, SavedAt: x.SavedAt, Steps: x.Steps, LastAt: x.LastAt})
	}
	return out, nil
}

func (s *Server) listSites(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Sites(ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	replays, err := s.savedReplays(caller(r), ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	counts := map[string]int{}
	for _, rp := range replays {
		if rp.Site != "" {
			counts[rp.Site]++
		}
	}
	packs := s.sitePackCounts()
	out := sitesJSON{Sites: []siteJSON{}}
	for _, x := range list {
		j := siteOut(x, counts[x.Site])
		j.Packs = packs[x.Site]
		out.Sites = append(out.Sites, j)
		delete(counts, x.Site)
		delete(packs, x.Site)
	}
	// A site known only by a saved replay, or by a pack.
	for site, n := range counts {
		out.Sites = append(out.Sites, siteJSON{Site: site, Replays: n, Packs: packs[site]})
		delete(packs, site)
	}
	for site, n := range packs {
		out.Sites = append(out.Sites, siteJSON{Site: site, Packs: n})
	}
	slices.SortFunc(out.Sites, func(a, b siteJSON) int { return strings.Compare(a.Site, b.Site) })
	writeJSON(w, http.StatusOK, out)
}

// siteDetail answers one site of a workspace with everything it has.
func (s *Server) siteDetail(w http.ResponseWriter, r *http.Request, ws store.Workspace, site string) {
	x, err := s.Store.Site(ws.ID, site)
	if err != nil {
		failWith(w, err)
		return
	}
	notes, err := s.Store.SiteNotes(ws.ID, site, "", true)
	if err != nil {
		failWith(w, err)
		return
	}
	wfs, err := s.Store.Workflows(ws.ID, site)
	if err != nil {
		failWith(w, err)
		return
	}
	all, err := s.savedReplays(caller(r), ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	replays := []savedReplayJSON{}
	for _, rp := range all {
		if rp.Site == site {
			replays = append(replays, rp)
		}
	}
	packs, err := s.packsOut(ws.ID, s.packs(site))
	if err != nil {
		failWith(w, err)
		return
	}
	cache := newNames()
	out := siteDetailJSON{siteJSON: siteOut(x, len(replays)), NoteList: []noteJSON{}, WorkflowList: []workflowJSON{}, ReplayList: replays, PackList: packs}
	out.Packs = len(packs)
	for _, n := range notes {
		out.NoteList = append(out.NoteList, s.noteOut(n, cache))
	}
	for _, wf := range wfs {
		out.WorkflowList = append(out.WorkflowList, s.workflowOut(wf))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getSite(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if site, ok := siteOf(w, r); ok {
		s.siteDetail(w, r, ws, site)
	}
}

func (s *Server) patchSite(w http.ResponseWriter, r *http.Request) {
	var in sitePatch
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	site, ok := siteOf(w, r)
	if !ok {
		return
	}
	if in.Profile == nil {
		failField(w, "profile", "a profile's name, or null for none")
		return
	}
	var name *string
	if json.Unmarshal(in.Profile, &name) != nil {
		failField(w, "profile", "a profile's name, or null for none")
		return
	}
	id := ""
	if name != nil && *name != "" {
		p, err := s.Store.ProfileByName(ws.ID, *name)
		if err != nil {
			failField(w, "profile", "a profile of this workspace that is not in the trash")
			return
		}
		id = p.ID
	}
	if err := s.Store.SetSiteProfile(ws.ID, site, id); err != nil {
		failWith(w, err)
		return
	}
	s.siteDetail(w, r, ws, site)
}

// cleanNote makes a note's text one line, bounded (tools.CleanNote).
func cleanNote(w http.ResponseWriter, text string) (string, bool) {
	clean, err := tools.CleanNote(text)
	if err != nil {
		workflowFailed(w, err)
		return "", false
	}
	return clean, true
}

// secretInNote refuses a note that holds the value of one of the workspace's password secrets: a note reaches
// every agent on the site.
func (s *Server) secretInNote(w http.ResponseWriter, r *http.Request, workspaceID, text string) bool {
	if s.Secrets == nil {
		return false
	}
	if s.probeHeld(w, r) {
		return true
	}
	held, err := s.Secrets.Mentions(workspaceID, text)
	if err != nil {
		failWith(w, err)
		return true
	}
	if held {
		s.secretRefusal(r, workspaceID, "site_note", "text")
		failField(w, "text", "this holds the value of one of the workspace's secrets: a note reaches every agent on the site")
		return true
	}
	return false
}

// noteFull answers 409 for a site that has as many notes as a site has.
func (s *Server) noteFull(w http.ResponseWriter, workspaceID, site string) bool {
	full, err := s.Store.SiteFull(workspaceID, site)
	if err != nil {
		failWith(w, err)
		return true
	}
	if full {
		fail(w, http.StatusConflict, "limit", fmt.Sprintf("a site has at most %d notes: delete one first", store.MaxSiteNotes))
	}
	return full
}

func (s *Server) createNote(w http.ResponseWriter, r *http.Request) {
	var in noteIn
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	site, ok := siteOf(w, r)
	if !ok {
		return
	}
	if in.Project != "" {
		if p, err := s.Store.Project(in.Project); err != nil || p.WorkspaceID != ws.ID {
			failField(w, "project", "a project of this workspace, or \"\"")
			return
		}
	}
	text, ok := cleanNote(w, in.Text)
	if !ok || s.noteFull(w, ws.ID, site) || s.secretInNote(w, r, ws.ID, text) {
		return
	}
	keyID, _ := savedBy(r)
	n, err := s.Store.AddSiteNote(store.SiteNote{WorkspaceID: ws.ID, Site: site, ProjectID: in.Project, Text: text, KeyID: keyID})
	if errors.Is(err, store.ErrLimit) {
		// Another note came in since the look.
		fail(w, http.StatusConflict, "limit", fmt.Sprintf("a site has at most %d notes: delete one first", store.MaxSiteNotes))
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.noteOut(n, newNames()))
}

// noteOf is the note {id} names, when the caller may see it.
func (s *Server) noteOf(w http.ResponseWriter, r *http.Request) (store.SiteNote, bool) {
	n, err := s.Store.SiteNote(r.PathValue("id"))
	if err == nil {
		_, err = s.Store.Workspace(n.WorkspaceID)
	}
	if err != nil || !caller(r).may(n.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such note")
		return store.SiteNote{}, false
	}
	return n, true
}

func (s *Server) patchNote(w http.ResponseWriter, r *http.Request) {
	var in notePatch
	if !body(w, r, &in) {
		return
	}
	n, ok := s.noteOf(w, r)
	if !ok {
		return
	}
	text, ok := cleanNote(w, in.Text)
	if !ok || s.secretInNote(w, r, n.WorkspaceID, text) {
		return
	}
	keyID, _ := savedBy(r)
	if err := s.Store.EditSiteNote(n.ID, text, keyID); err != nil {
		failWith(w, err)
		return
	}
	n, err := s.Store.SiteNote(n.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.noteOut(n, newNames()))
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request) {
	n, ok := s.noteOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteSiteNote(n.ID); err != nil {
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func projectSummaryOut(p store.ProjectSummary) projectSummaryJSON {
	return projectSummaryJSON{
		projectJSON: projectJSON{ID: p.ID, Name: p.Name, Path: p.Path, Remote: p.Remote}, Workspace: p.WorkspaceID,
		Open: p.Open, Sessions: p.Sessions, Workflows: p.Workflows, Notes: p.Notes, LastUsed: p.LastUsed, CreatedAt: p.CreatedAt,
	}
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	list, err := s.Store.Projects(ws.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	out := projectsJSON{Projects: []projectSummaryJSON{}}
	for _, p := range list {
		out.Projects = append(out.Projects, projectSummaryOut(p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.Project(r.PathValue("id"))
	if err == nil {
		_, err = s.Store.Workspace(p.WorkspaceID)
	}
	if err != nil || !caller(r).may(p.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such project")
		return
	}
	all, err := s.Store.Projects(p.WorkspaceID)
	if err != nil {
		failWith(w, err)
		return
	}
	i := slices.IndexFunc(all, func(x store.ProjectSummary) bool { return x.ID == p.ID })
	if i < 0 {
		fail(w, http.StatusNotFound, "not_found", "no such project")
		return
	}
	out := projectDetailJSON{Project: projectSummaryOut(all[i]), SessionList: []sessionJSON{}, WorkflowList: []workflowJSON{}, NoteList: []noteJSON{}, ReplayList: []savedReplayJSON{}}
	xs, err := s.Store.ProjectSessions(p.ID, projectSessionsMax)
	if err != nil {
		failWith(w, err)
		return
	}
	cache := newNames()
	for _, x := range xs {
		out.SessionList = append(out.SessionList, s.sessionOut(x, cache))
	}
	wfs, err := s.Store.ProjectWorkflows(p.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	for _, wf := range wfs {
		out.WorkflowList = append(out.WorkflowList, s.workflowOut(wf))
	}
	notes, err := s.Store.ProjectNotes(p.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	for _, n := range notes {
		out.NoteList = append(out.NoteList, s.noteOut(n, cache))
	}
	replays, err := s.savedReplays(caller(r), p.WorkspaceID)
	if err != nil {
		failWith(w, err)
		return
	}
	for _, rp := range replays {
		if rp.Project == p.ID {
			out.ReplayList = append(out.ReplayList, rp)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
