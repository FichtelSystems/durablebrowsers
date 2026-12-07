package api

import "github.com/FichtelSystems/durablebrowsers/internal/host"

type waitingJSON struct {
	SessionID   string `json:"sessionId"`
	WorkspaceID string `json:"workspaceId"`
	KeyID       string `json:"keyId"`  // who called, "" for the owner
	Client      string `json:"client"` // its client label
	Since       int64  `json:"since"`
	Until       int64  `json:"until"`
	Place       int    `json:"place"`
}

// lineOf is the host's line as the state shows it.
func lineOf(line []host.Waiting) []waitingJSON {
	out := make([]waitingJSON, len(line))
	for i, w := range line {
		out[i] = waitingJSON{SessionID: w.SessionID, WorkspaceID: w.WorkspaceID, KeyID: w.By.KeyID, Client: w.By.Client,
			Since: w.Since, Until: w.Until, Place: w.Place}
	}
	return out
}

func (w *world) lineFor(c scope) []waitingJSON {
	out := []waitingJSON{}
	for _, x := range w.line {
		if c.sees(x.WorkspaceID) {
			out = append(out, x)
		}
	}
	return out
}
