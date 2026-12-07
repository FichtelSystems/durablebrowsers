package api

import (
	"net/http"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

type actJSON struct {
	Rule        string `json:"rule"`
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId"`
	ProfileID   string `json:"profileId"`
	Text        string `json:"text"`
}

type actsJSON struct {
	Acts []actJSON `json:"acts"`
}

func actsOut(acts []host.Act) actsJSON {
	out := make([]actJSON, 0, len(acts))
	for _, a := range acts {
		out = append(out, actJSON{Rule: a.Rule, WorkspaceID: a.WorkspaceID, SessionID: a.SessionID, ProfileID: a.ProfileID, Text: a.Text})
	}
	return actsJSON{Acts: out}
}

func (s *Server) janitorPlan(w http.ResponseWriter, r *http.Request) {
	acts, err := s.Host.PlanJanitor()
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, actsOut(acts))
}

func (s *Server) janitorRun(w http.ResponseWriter, r *http.Request) {
	acts, err := s.Host.RunJanitor()
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, actsOut(acts))
}

func (s *Server) quotas() []quotaJSON {
	out := []quotaJSON{}
	for _, q := range s.Host.Quotas() {
		out = append(out, quotaJSON{ID: "q_disk_" + q.WorkspaceID, WorkspaceID: q.WorkspaceID, Setting: "retention.diskQuota",
			Used: q.UsedText(), Limit: q.LimitText(), Since: q.Since})
	}
	return out
}
