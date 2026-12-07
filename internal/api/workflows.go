package api

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// A version is never changed: an edit is a new version on top of the newest.

type workflowJSON struct {
	ID          string   `json:"id"`
	Workspace   string   `json:"workspace"`
	Name        string   `json:"name"`
	Site        string   `json:"site" doc:"the host it starts on: shop.example, or 127.0.0.1:8080"`
	Project     string   `json:"project" doc:"its project's id, \"\" for none"`
	ProjectName string   `json:"projectName" doc:"\"\" for none"`
	Version     int      `json:"version" doc:"the newest version, the one that runs"`
	Steps       int      `json:"steps" doc:"of the newest version"`
	Params      []string `json:"params" doc:"the names of the newest version's parameters"`
	CreatedAt   int64    `json:"createdAt"`
	UpdatedAt   int64    `json:"updatedAt"`
}

type workflowsJSON struct {
	Workflows []workflowJSON `json:"workflows"`
}

type workflowVersionJSON struct {
	Version     int    `json:"version"`
	CreatedAt   int64  `json:"createdAt"`
	Client      string `json:"client" doc:"who saved it: \"owner\", or a key's client label"`
	Key         string `json:"key" doc:"the key that saved it, \"\" for the owner"`
	Note        string `json:"note" doc:"what changed, as its saver said it"`
	FromSession string `json:"fromSession" doc:"the session whose replay it was saved from, \"\" for none"`
	Steps       int    `json:"steps"`
}

type workflowVersionsJSON struct {
	Versions []workflowVersionJSON `json:"versions"`
}

type workflowDetailJSON struct {
	Format   int                   `json:"format" doc:"the version of this form: 1"`
	Workflow workflowJSON          `json:"workflow"`
	Version  workflowVersionJSON   `json:"version"`
	Params   []tools.WorkflowParam `json:"params"`
	Steps    []tools.WorkflowStep  `json:"steps"`
}

type replayPicks struct {
	Session string               `json:"session"`
	Steps   []tools.WorkflowPick `json:"steps"`
}

type workflowIn struct {
	Name    string                `json:"name"`
	Project string                `json:"project" doc:"a project's id, \"\" for none"`
	Site    string                `json:"site" doc:"without from only: the host it starts on; left out, the host of the first navigation. With from it comes from the replay"`
	Note    string                `json:"note"`
	From    *replayPicks          `json:"from" doc:"the steps of a replay it is made of"`
	Params  []tools.WorkflowParam `json:"params" doc:"with from: what to say of the parameters the picks name (about, default); without: every one"`
	Steps   []tools.WorkflowStep  `json:"steps" doc:"without from: the steps"`
}

type workflowVersionIn struct {
	Base   int                   `json:"base" doc:"the version it was edited from: the newest, or 409 stale"`
	Note   string                `json:"note"`
	Params []tools.WorkflowParam `json:"params"`
	Steps  []tools.WorkflowStep  `json:"steps"`
}

type workflowPatch struct {
	Name *string `json:"name"`
}

func (s *Server) workflowOut(w store.Workflow) workflowJSON {
	j := workflowJSON{ID: w.ID, Workspace: w.WorkspaceID, Name: w.Name, Site: w.Site, Project: w.ProjectID, Version: w.Version,
		Steps: w.Steps, Params: w.Params, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt}
	if j.Params == nil {
		j.Params = []string{}
	}
	if w.ProjectID != "" {
		if p, err := s.Store.Project(w.ProjectID); err == nil {
			j.ProjectName = p.Name
		}
	}
	return j
}

func versionOut(v store.WorkflowVersion) workflowVersionJSON {
	return workflowVersionJSON{Version: v.Version, CreatedAt: v.CreatedAt, Client: v.Client, Key: v.KeyID, Note: v.Note, FromSession: v.FromSession, Steps: v.StepCount}
}

// workflowOf is the workflow {id} names, when the caller may see it.
func (s *Server) workflowOf(w http.ResponseWriter, r *http.Request) (store.Workflow, bool) {
	wf, err := s.Store.Workflow(r.PathValue("id"))
	if err == nil {
		// A workspace deleted since is none: its workflows go with it.
		_, err = s.Store.Workspace(wf.WorkspaceID)
	}
	if err != nil || !caller(r).may(wf.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such workflow")
		return store.Workflow{}, false
	}
	return wf, true
}

func (s *Server) mayReplay(c who, sessionID string) bool {
	if c.owner {
		return true
	}
	x, err := s.Store.Session(sessionID)
	return err == nil && x.KeyID != "" && x.KeyID == c.key.ID
}

// secretInValues refuses a workflow that holds one of the workspace's secret values as plain text: a step's
// value or a parameter's default.
func (s *Server) secretInValues(w http.ResponseWriter, r *http.Request, workspaceID string, params []tools.WorkflowParam, steps []tools.WorkflowStep) bool {
	if s.Secrets == nil {
		return false
	}
	if s.probeHeld(w, r) {
		return true
	}
	var fields, texts []string
	for i, st := range steps {
		fields, texts = append(fields, fmt.Sprintf("steps.%d.value", i)), append(texts, st.Value)
	}
	for i, p := range params {
		fields, texts = append(fields, fmt.Sprintf("params.%d.default", i)), append(texts, p.Default)
	}
	held, err := s.Secrets.Holds(workspaceID, texts)
	for i := 0; err == nil && held && i < len(texts); i++ {
		var one bool
		if one, err = s.Secrets.Holds(workspaceID, texts[i:i+1]); err == nil && one {
			s.secretRefusal(r, workspaceID, "workflow", fields[i])
			failField(w, fields[i], "this is the value of one of the workspace's secrets: use browser_fill_secret with the secret's name")
			return true
		}
	}
	if err != nil {
		failWith(w, err)
		return true
	}
	return false
}

// savedBy is a version's saver: the owner, or a key and its client.
func savedBy(r *http.Request) (keyID, client string) {
	c := caller(r)
	if c.owner {
		return "", "owner"
	}
	return c.key.ID, c.headers.Client
}

// workflowFailed answers an error of saving a workflow.
func workflowFailed(w http.ResponseWriter, err error) {
	var inv *tools.WorkflowInvalid
	switch {
	case errors.As(err, &inv):
		failField(w, inv.Field, inv.Want)
	case errors.Is(err, store.ErrStale):
		fail(w, http.StatusConflict, "stale", err.Error())
	default:
		failWith(w, err)
	}
}

func (s *Server) listWorkflows(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	site := r.URL.Query().Get("site")
	if site != "" && tools.ValidSite(site) != nil {
		fail(w, http.StatusBadRequest, "bad_request", "site is a host in small letters, with a port when it is not the scheme's own")
		return
	}
	list, err := s.Store.Workflows(ws.ID, site)
	if err != nil {
		failWith(w, err)
		return
	}
	out := workflowsJSON{Workflows: []workflowJSON{}}
	for _, wf := range list {
		out.Workflows = append(out.Workflows, s.workflowOut(wf))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createWorkflow(w http.ResponseWriter, r *http.Request) {
	var in workflowIn
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	if err := tools.ValidWorkflowName(in.Name); err != nil {
		workflowFailed(w, err)
		return
	}
	if err := tools.CheckVersionNote(in.Note); err != nil {
		workflowFailed(w, err)
		return
	}
	if in.Project != "" {
		if p, err := s.Store.Project(in.Project); err != nil || p.WorkspaceID != ws.ID {
			failField(w, "project", "a project of this workspace, or \"\"")
			return
		}
	}
	var site, from string
	params, steps := in.Params, in.Steps
	if in.From != nil {
		if in.Site != "" || len(in.Steps) > 0 {
			failField(w, "from", "a workflow is made from a replay or from its steps, not both: leave site and steps out")
			return
		}
		rp, err := s.Store.Replay(in.From.Session)
		if err != nil || rp.WorkspaceID != ws.ID || !s.mayReplay(caller(r), rp.SessionID) {
			fail(w, http.StatusNotFound, "not_found", "no such replay: a key saves from a session it holds, the owner from any of the workspace")
			return
		}
		first, last := 0, 0
		for _, pk := range in.From.Steps {
			if first == 0 || pk.Step < first {
				first = pk.Step
			}
			last = max(last, pk.Step)
		}
		var replayed []store.Step
		if first > 0 && last-first < 10_000 {
			if replayed, err = s.Store.Steps(rp.SessionID, first-1, last-first+1); err != nil {
				failWith(w, err)
				return
			}
		}
		var made []tools.WorkflowParam
		if site, steps, made, err = tools.WorkflowFromReplay(replayed, in.From.Steps); err != nil {
			workflowFailed(w, err)
			return
		}
		params = mergeParams(made, in.Params)
		from = rp.SessionID
	} else {
		site = in.Site
		if site == "" {
			for _, st := range steps {
				if st.Tool == "browser_navigate" && st.Value != "" {
					site = tools.WorkflowSite(st.Value)
					break
				}
			}
		}
		if err := tools.ValidSite(site); err != nil {
			workflowFailed(w, err)
			return
		}
	}
	if params == nil {
		params = []tools.WorkflowParam{}
	}
	if err := tools.CheckWorkflow(params, steps); err != nil {
		workflowFailed(w, err)
		return
	}
	if s.secretInValues(w, r, ws.ID, params, steps) {
		return
	}
	ps, ss := tools.WorkflowToStore(params, steps)
	key, client := savedBy(r)
	wf, err := s.Store.CreateWorkflow(store.Workflow{WorkspaceID: ws.ID, Name: in.Name, Site: site, ProjectID: in.Project},
		store.WorkflowVersion{KeyID: key, Client: client, Note: in.Note, FromSession: from, Params: ps, Steps: ss})
	if err != nil {
		workflowFailed(w, err)
		return
	}
	s.workflowDetail(w, wf, 0, http.StatusCreated)
}

// One the caller names that no pick declared is kept, and CheckWorkflow refuses it as used by no step.
func mergeParams(made, said []tools.WorkflowParam) []tools.WorkflowParam {
	out := slices.Clone(made)
	for _, p := range said {
		i := slices.IndexFunc(out, func(m tools.WorkflowParam) bool { return m.Name == p.Name })
		if i < 0 {
			out = append(out, p)
			continue
		}
		out[i].About = p.About
		if p.Default != "" {
			out[i].Default = p.Default
		}
	}
	return out
}

// workflowDetail answers a workflow with one version, 0 for the newest.
func (s *Server) workflowDetail(w http.ResponseWriter, wf store.Workflow, version, status int) {
	v, err := s.Store.WorkflowVersionOf(wf.ID, version)
	if err != nil {
		failWith(w, err)
		return
	}
	params, steps := tools.WorkflowFromStore(v)
	writeJSON(w, status, workflowDetailJSON{Format: tools.WorkflowFormat, Workflow: s.workflowOut(wf), Version: versionOut(v), Params: params, Steps: steps})
}

func (s *Server) getWorkflow(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	version, ok := tools.ParseWorkflowVersion(r.URL.Query().Get("version"))
	if !ok {
		fail(w, http.StatusBadRequest, "bad_request", "version is a whole number from 1")
		return
	}
	s.workflowDetail(w, wf, version, http.StatusOK)
}

func (s *Server) workflowVersions(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	vs, err := s.Store.WorkflowVersions(wf.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	out := workflowVersionsJSON{Versions: []workflowVersionJSON{}}
	for _, v := range vs {
		out.Versions = append(out.Versions, versionOut(v))
	}
	writeJSON(w, http.StatusOK, out)
}

// addWorkflowVersion saves edited steps as the workflow's new newest version.
func (s *Server) addWorkflowVersion(w http.ResponseWriter, r *http.Request) {
	var in workflowVersionIn
	if !body(w, r, &in) {
		return
	}
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	if in.Base < 1 {
		failField(w, "base", "the version it was edited from, from 1")
		return
	}
	if err := tools.CheckVersionNote(in.Note); err != nil {
		workflowFailed(w, err)
		return
	}
	if in.Params == nil {
		in.Params = []tools.WorkflowParam{}
	}
	if err := tools.CheckWorkflow(in.Params, in.Steps); err != nil {
		workflowFailed(w, err)
		return
	}
	if s.secretInValues(w, r, wf.WorkspaceID, in.Params, in.Steps) {
		return
	}
	ps, ss := tools.WorkflowToStore(in.Params, in.Steps)
	key, client := savedBy(r)
	n, err := s.Store.AddWorkflowVersion(wf.ID, in.Base, store.WorkflowVersion{KeyID: key, Client: client, Note: in.Note, Params: ps, Steps: ss})
	if err != nil {
		workflowFailed(w, err)
		return
	}
	if wf, err = s.Store.Workflow(wf.ID); err != nil {
		failWith(w, err)
		return
	}
	s.workflowDetail(w, wf, n, http.StatusCreated)
}

func (s *Server) patchWorkflow(w http.ResponseWriter, r *http.Request) {
	var in workflowPatch
	if !body(w, r, &in) {
		return
	}
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	if in.Name != nil {
		if err := tools.ValidWorkflowName(*in.Name); err != nil {
			workflowFailed(w, err)
			return
		}
		if err := s.Store.RenameWorkflow(wf.ID, *in.Name); err != nil {
			workflowFailed(w, err)
			return
		}
	}
	wf, err := s.Store.Workflow(wf.ID)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.workflowOut(wf))
}

func (s *Server) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteWorkflow(wf.ID); err != nil {
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
