package api

import (
	"net/http"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

type packWorkflowJSON struct {
	Name   string                `json:"name"`
	About  string                `json:"about"`
	Params []tools.WorkflowParam `json:"params"`
	Steps  []tools.WorkflowStep  `json:"steps"`
	Saved  bool                  `json:"saved" doc:"the workspace saved a workflow of this name for the site: it runs instead of this one, for every caller when it is every project's, else for its project's callers"`
}

type packJSON struct {
	ID        string             `json:"id" doc:"the pack's name: small letters, digits and '-'"`
	Version   int                `json:"version"`
	Title     string             `json:"title"`
	About     string             `json:"about"`
	Site      string             `json:"site" doc:"the host its workflows act on"`
	On        bool               `json:"on" doc:"its workflows are offered to agents in this workspace; a pack is on until it is turned off"`
	Workflows []packWorkflowJSON `json:"workflows"`
}

type packsJSON struct {
	Packs []packJSON `json:"packs"`
}

type packPatch struct {
	On *bool `json:"on" doc:"true to offer its workflows to agents, false not to"`
}

// packs are the daemon's packs, those of one site when site is not "".
func (s *Server) packs(site string) []tools.Pack {
	if s.Tools == nil {
		return nil
	}
	var out []tools.Pack
	for _, p := range s.Tools.Packs() {
		if site == "" || p.Site == site {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) packsOut(workspaceID string, packs []tools.Pack) ([]packJSON, error) {
	out := []packJSON{}
	if len(packs) == 0 {
		return out, nil
	}
	off, err := s.Store.PacksOff(workspaceID)
	if err != nil {
		return nil, err
	}
	saved := map[string]bool{}
	bySite := map[string]bool{}
	for _, p := range packs {
		if bySite[p.Site] {
			continue
		}
		bySite[p.Site] = true
		wfs, err := s.Store.Workflows(workspaceID, p.Site)
		if err != nil {
			return nil, err
		}
		for _, wf := range wfs {
			saved[wf.Site+"\x00"+strings.ToLower(wf.Name)] = true
		}
	}
	for _, p := range packs {
		j := packJSON{ID: p.ID, Version: p.Version, Title: p.Title, About: p.About, Site: p.Site, On: !off[p.ID], Workflows: []packWorkflowJSON{}}
		for _, w := range p.Workflows {
			params := w.Params
			if params == nil {
				params = []tools.WorkflowParam{}
			}
			j.Workflows = append(j.Workflows, packWorkflowJSON{Name: w.Name, About: w.About, Params: params, Steps: w.Steps,
				Saved: saved[p.Site+"\x00"+strings.ToLower(w.Name)]})
		}
		out = append(out, j)
	}
	return out, nil
}

func (s *Server) listPacks(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	out, err := s.packsOut(ws.ID, s.packs(""))
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, packsJSON{Packs: out})
}

// patchPack turns a pack on or off in a workspace.
func (s *Server) patchPack(w http.ResponseWriter, r *http.Request) {
	var in packPatch
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	var pack tools.Pack
	found := false
	if s.Tools != nil {
		pack, found = s.Tools.Pack(r.PathValue("pack"))
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "no such pack")
		return
	}
	if in.On == nil {
		failField(w, "on", "true or false")
		return
	}
	if err := s.Store.SetPackOn(ws.ID, pack.ID, *in.On); err != nil {
		failWith(w, err)
		return
	}
	out, err := s.packsOut(ws.ID, []tools.Pack{pack})
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out[0])
}

// sitePackCounts are how many packs each site has.
func (s *Server) sitePackCounts() map[string]int {
	out := map[string]int{}
	for _, p := range s.packs("") {
		out[p.Site]++
	}
	return out
}
