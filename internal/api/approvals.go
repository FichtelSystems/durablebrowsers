package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
)

type approvalJSON struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId"`
	Client      string `json:"client"`
	Tool        string `json:"tool"`
	Address     string `json:"address"`
	Rule        string `json:"rule"`
	What        string `json:"what"`
	CreatedAt   int64  `json:"createdAt"`
	WaitEndsAt  int64  `json:"waitEndsAt"`
}

func approvalOut(a host.Approval) approvalJSON {
	return approvalJSON{ID: a.ID, WorkspaceID: a.WorkspaceID, SessionID: a.SessionID, Client: a.Client, Tool: a.Tool, Address: a.Address,
		Rule: a.Rule, What: a.What, CreatedAt: a.CreatedAt, WaitEndsAt: a.WaitEndsAt}
}

// knownApprovalTools refuses a change of the approval rules that names a tool the registry does not have
// ("browser_clik"): it would be stored and hold nothing.
func (s *Server) knownApprovalTools(patch json.RawMessage) error {
	var members map[string]json.RawMessage
	if json.Unmarshal(patch, &members) != nil {
		return nil
	}
	if _, ok := members["approvals"]; !ok {
		return nil
	}
	var sent []settings.ApprovalRule
	if json.Unmarshal(members["approvals"], &sent) != nil {
		return nil
	}
	known := map[string]bool{settings.ApprovalAny: true}
	for _, t := range s.Tools.Tools() {
		known[t.Name] = true
	}
	for i, rule := range sent {
		for _, name := range rule.Tools {
			if !known[name] {
				return &settings.Error{Field: fmt.Sprintf("approvals[%d].tools", i), Want: "names of tools this daemon has, such as \"browser_click\", or \"*\"; there is no tool \"" + name + "\""}
			}
		}
	}
	return nil
}

// decideIn is the body of an answer: the approval it is for, as the state showed it, and for a refusal a
// reason.
type decideIn struct {
	ID     string `json:"id" doc:"the approval's id, a_…: the answer is for that call, and 409 when another waits"`
	Reason string `json:"reason" doc:"refuse only: why, at most 200 characters; the caller's answer says it"`
}

func (s *Server) approvalApprove(w http.ResponseWriter, r *http.Request) { s.decide(w, r, true) }
func (s *Server) approvalRefuse(w http.ResponseWriter, r *http.Request)  { s.decide(w, r, false) }

func (s *Server) decide(w http.ResponseWriter, r *http.Request, approve bool) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	var in decideIn
	if !body(w, r, &in) {
		return
	}
	if in.ID == "" {
		failField(w, "id", "the id of the approval the answer is for, as the state shows it")
		return
	}
	by := "the owner"
	if c := caller(r); !c.owner {
		by = "app " + c.key.ID
	}
	if err := s.Host.DecideApproval(caller(r).scope(), x.ID, in.ID, approve, in.Reason, by); err != nil {
		switch {
		case errors.Is(err, host.ErrNoApproval):
			fail(w, http.StatusNotFound, "not_found", "no call waits for approval on this session")
		case errors.Is(err, host.ErrStaleApproval):
			fail(w, http.StatusConflict, "conflict", "another call waits on this session now: read the state again")
		default:
			failWith(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
