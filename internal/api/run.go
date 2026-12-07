package api

import (
	"errors"
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type runIn struct {
	Session string            `json:"session" doc:"the session to run on, of the workflow's workspace"`
	Version int               `json:"version" doc:"the version to run; left out or 0, the newest"`
	Params  map[string]string `json:"params" doc:"the parameters' values by name; a parameter left out takes its default; a parameter of kind secret takes a secret's name"`
}

type runJSON struct {
	OK       bool           `json:"ok" doc:"every step ran and what it expected held"`
	Text     string         `json:"text" doc:"the answer as a tool's: the head line and, for a run that stopped, the step, what it looked for and the page's snapshot"`
	Session  string         `json:"session"`
	Workflow string         `json:"workflow" doc:"the workflow's id"`
	Version  int            `json:"version" doc:"the version that ran"`
	Steps    int            `json:"steps" doc:"how many steps the version has"`
	Ran      int            `json:"ran" doc:"how many were done before the run ended"`
	Stopped  *tools.RunStop `json:"stopped" doc:"where it stopped: the step, what it looked for and what it found; null when it did not"`
	Millis   int64          `json:"millis" doc:"how long it took"`
	Limit    int64          `json:"limitMillis" doc:"the time its steps were given: at most 60 s, or the caller's limit; not the wait for a browser nor the snapshot of a stop"`
}

func (s *Server) runWorkflow(w http.ResponseWriter, r *http.Request) {
	var in runIn
	if !body(w, r, &in) {
		return
	}
	wf, ok := s.workflowOf(w, r)
	if !ok {
		return
	}
	if in.Session == "" {
		failField(w, "session", "the session to run on")
		return
	}
	if in.Version < 0 {
		failField(w, "version", "a version's number from 1, or left out for the newest")
		return
	}
	x, err := s.Host.Session(caller(r).scope(), in.Session)
	if errors.Is(err, host.ErrNoSession) || (err == nil && x.WorkspaceID != wf.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such session in the workflow's workspace")
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	v, err := s.Store.WorkflowVersionOf(wf.ID, in.Version)
	if err != nil {
		failWith(w, err)
		return
	}
	params, steps := tools.WorkflowFromStore(v)
	out, err := s.Tools.RunWorkflow(r.Context(), caller(r).caller(x.WorkspaceID), tools.WorkflowRun{
		Session: x.ID, Name: wf.Name, Version: v.Version, Params: params, Steps: steps, Values: in.Params,
	})
	var bad *tools.RunValueError
	var inv *tools.WorkflowInvalid
	switch {
	case errors.Is(err, tools.ErrNotInSet):
		fail(w, http.StatusForbidden, "not_in_tool_set", err.Error())
	case errors.Is(err, tools.ErrViewRole):
		fail(w, http.StatusForbidden, "view_role", err.Error())
	case errors.As(err, &bad):
		failField(w, bad.Field, bad.Want)
	case errors.As(err, &inv):
		workflowFailed(w, err)
	case err != nil:
		failWith(w, err)
	default:
		writeJSON(w, http.StatusOK, runJSON{
			OK: out.OK, Text: out.Text, Session: out.Session, Workflow: wf.ID, Version: v.Version, Steps: out.Steps, Ran: out.Ran,
			Stopped: out.Stopped, Millis: out.Took.Milliseconds(), Limit: out.Limit.Milliseconds(),
		})
	}
}
