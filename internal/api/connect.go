package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

type connectTargetsJSON struct {
	Targets []connect.Target `json:"targets"`
}

type connectIn struct {
	Workspace string          `json:"workspace" doc:"the workspace of the key, its id or name"`
	Tools     json.RawMessage `json:"tools" doc:"core (the default), full or a list of tool names"`
	Skill     *bool           `json:"skill" doc:"write the durablebrowsers skill; true by default"`
	Replace   bool            `json:"replace" doc:"replace an earlier line of durablebrowsers that a failed setup could not put back; false by default"`
}

type connectKeyIn struct {
	Workspace string          `json:"workspace" doc:"the workspace of the key, its id or name"`
	Tools     json.RawMessage `json:"tools" doc:"core (the default), full or a list of tool names"`
}

type connectedJSON struct {
	OK     bool           `json:"ok"`
	Steps  []connect.Step `json:"steps"`
	Target connect.Target `json:"target"`
	Check  *connect.Check `json:"check"`
}

type connectKeyJSON struct {
	KeyID   string         `json:"keyId"`
	KeyFile string         `json:"keyFile"`
	Line    string         `json:"line" doc:"the one command the owner runs in the target; it holds no secret"`
	Steps   []connect.Step `json:"steps"`
}

type disconnectedJSON struct {
	OK     bool           `json:"ok"`
	Steps  []connect.Step `json:"steps"`
	Target connect.Target `json:"target"`
}

func (s *Server) connectTargets(w http.ResponseWriter, r *http.Request) {
	all := s.Connect.Targets(r.Context())
	for i := range all {
		s.keyOfTarget(&all[i])
	}
	writeJSON(w, http.StatusOK, connectTargetsJSON{Targets: all})
}

func (s *Server) connectProbe(w http.ResponseWriter, r *http.Request) {
	t, ok := s.connectTarget(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.probed(r.Context(), t))
}

func (s *Server) connectCheck(w http.ResponseWriter, r *http.Request) {
	t, ok := s.connectTarget(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.Connect.Check(r.Context(), s.Connect.Probe(r.Context(), t)))
}

// connectSetup makes a key for Claude Code in a target and gives Claude Code the line that uses it.
func (s *Server) connectSetup(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in connectIn
	if !body(w, r, &in) {
		return
	}
	ws, set, ok := s.connectKeyArgs(w, r, in.Workspace, in.Tools)
	if !ok {
		return
	}
	t, release, ok := s.holdTarget(w, r)
	if !ok {
		return
	}
	defer release()
	// The owner's page may go away; a setup that is half done must still finish or be undone.
	ctx := context.WithoutCancel(r.Context())
	t = s.Connect.Probe(ctx, t)
	if refused, ok := connect.Refusal(t, in.Replace); ok {
		s.keyOfTarget(&t)
		writeJSON(w, http.StatusOK, connectedJSON{Steps: []connect.Step{refused}, Target: t})
		return
	}
	k, secret, err := keys.MintKey(s.Store, "", store.Key{WorkspaceID: ws.ID, Name: connect.KeyName(t), Tools: set, Role: store.RoleControl})
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	made := connect.Step{Name: "key", OK: true, Detail: k.ID + " in the workspace " + ws.Name}
	res := s.Connect.Setup(ctx, t, secret, in.Skill == nil || *in.Skill, in.Replace)
	steps := append([]connect.Step{made}, res.Steps...)
	if !res.OK {
		if _, err := s.revoke(k.ID); err != nil {
			steps[0].Detail += "; it could not be revoked again: " + err.Error()
		} else {
			steps[0].Detail += "; revoked again, since the setup did not finish"
		}
	} else if step, ok := s.endOld(res.OldKeyID, k.ID); ok {
		steps = append(steps, step)
	}
	writeJSON(w, http.StatusOK, connectedJSON{OK: res.OK, Steps: steps, Target: s.probed(ctx, t), Check: res.Check})
}

// connectKey is the by-hand flow: a key and its key file, and the line for the owner to run.
func (s *Server) connectKey(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in connectKeyIn
	if !body(w, r, &in) {
		return
	}
	ws, set, ok := s.connectKeyArgs(w, r, in.Workspace, in.Tools)
	if !ok {
		return
	}
	t, release, ok := s.holdTarget(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := context.WithoutCancel(r.Context())
	if other := connect.Clash(t); other != "" {
		writeJSON(w, http.StatusOK, connectKeyJSON{Steps: []connect.Step{{Name: "key file",
			Detail: t.Distro + " and " + other + " would share the client label " + t.Label + " and its key file: rename one of them first"}}})
		return
	}
	k, secret, err := keys.MintKey(s.Store, "", store.Key{WorkspaceID: ws.ID, Name: connect.KeyName(t), Tools: set, Role: store.RoleControl})
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	out := connectKeyJSON{KeyID: k.ID, KeyFile: s.Connect.KeyFile(t), Steps: []connect.Step{{Name: "key", OK: true, Detail: k.ID + " in the workspace " + ws.Name}}}
	old, err := s.Connect.WriteKey(t, secret)
	if err != nil {
		s.revoke(k.ID)
		out.Steps[0].Detail += "; revoked again, since its file was not written"
		out.Steps = append(out.Steps, connect.Step{Name: "key file", Detail: err.Error()})
		out.KeyID = ""
		writeJSON(w, http.StatusOK, out)
		return
	}
	out.Steps = append(out.Steps, connect.Step{Name: "key file", OK: true, Detail: out.KeyFile})
	if step, ok := s.endOld(old, k.ID); ok {
		out.Steps = append(out.Steps, step)
	}
	out.Line = s.Connect.Line(ctx, t)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) connectRemove(w http.ResponseWriter, r *http.Request) {
	t, release, ok := s.holdTarget(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := context.WithoutCancel(r.Context())
	res := s.Connect.Remove(ctx, s.Connect.Probe(ctx, t))
	if len(res.Steps) > 0 && !res.Steps[0].OK {
		// The line may still be there: its key stays with it.
		writeJSON(w, http.StatusOK, disconnectedJSON{Steps: res.Steps, Target: s.probed(ctx, t)})
		return
	}
	step := connect.Step{Name: "key", OK: true, Detail: "the key file held no key"}
	if res.OldKeyID != "" {
		step.Detail = res.OldKeyID + " was not this daemon's, or was revoked already"
		if k, err := s.Store.Key(res.OldKeyID); err == nil && k.RevokedAt == 0 {
			if _, err := s.revoke(k.ID); err != nil {
				step.OK, step.Detail = false, k.ID+" could not be revoked: "+err.Error()
			} else {
				step.Detail = k.ID + " revoked"
			}
		}
	}
	steps := append(res.Steps, step)
	writeJSON(w, http.StatusOK, disconnectedJSON{OK: res.OK && step.OK, Steps: steps, Target: s.probed(ctx, t)})
}

func (s *Server) connectKeyArgs(w http.ResponseWriter, r *http.Request, workspace string, raw json.RawMessage) (store.Workspace, string, bool) {
	if strings.TrimSpace(workspace) == "" {
		failField(w, "workspace", "the workspace of the key, its id or name")
		return store.Workspace{}, "", false
	}
	ws, err := s.Store.Workspace(workspace)
	if err != nil {
		failField(w, "workspace", "no such workspace")
		return store.Workspace{}, "", false
	}
	set, ok := toolSet(w, caller(r), raw)
	return ws, set, ok
}

func (s *Server) connectTarget(w http.ResponseWriter, r *http.Request) (connect.Target, bool) {
	t, err := s.Connect.Find(r.Context(), r.PathValue("target"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "no such target: windows, local or wsl:<a distro wsl.exe lists>")
		return connect.Target{}, false
	}
	return t, true
}

func (s *Server) holdTarget(w http.ResponseWriter, r *http.Request) (connect.Target, func(), bool) {
	t, ok := s.connectTarget(w, r)
	if !ok {
		return t, nil, false
	}
	release, ok := s.Connect.Hold(t.ID)
	if !ok {
		fail(w, http.StatusConflict, "busy", "another setup of "+t.Name+" runs: wait for it")
		return t, nil, false
	}
	return t, release, true
}

func (s *Server) probed(ctx context.Context, t connect.Target) connect.Target {
	t = s.Connect.Probe(ctx, t)
	s.keyOfTarget(&t)
	return t
}

// keyOfTarget fills in what the store knows of the key a target's key file holds.
func (s *Server) keyOfTarget(t *connect.Target) {
	if t.Setup == nil || t.Setup.KeyID == "" {
		return
	}
	k, err := s.Store.Key(t.Setup.KeyID)
	if err != nil {
		return
	}
	t.Setup.KeyName, t.Setup.Workspace = k.Name, k.WorkspaceID
	t.Setup.KeyAlive = k.Valid(s.clock().Now().UnixMilli())
}

// oldKeyGrace is how long the key a key file held before keeps working: a running Claude Code's bridge
// read it once, at its start.
const oldKeyGrace = 24 * time.Hour

// endOld ends the key a key file held before a new one in oldKeyGrace, never later than its own end,
// when it is this daemon's and still works.
func (s *Server) endOld(old, made string) (connect.Step, bool) {
	now := s.clock().Now()
	if old == "" || old == made {
		return connect.Step{}, false
	}
	if k, err := s.Store.Key(old); err != nil || !k.Valid(now.UnixMilli()) {
		return connect.Step{}, false
	}
	ends := now.Add(oldKeyGrace).UnixMilli()
	k, err := s.Store.UpdateKey(old, func(k *store.Key) error {
		if k.ExpiresAt == 0 || k.ExpiresAt > ends {
			k.ExpiresAt = ends
		}
		return nil
	})
	if err != nil {
		return connect.Step{Name: "old key", Detail: old + " could not be given its end: " + err.Error()}, true
	}
	s.retimeKey(k.ID)
	s.Changed()
	detail := old + " ends in 24 h: Claude Code sessions running now keep working until they restart"
	if k.ExpiresAt < ends {
		detail = old + " ends at its own end, " + time.UnixMilli(k.ExpiresAt).Format(time.RFC3339) + ": Claude Code sessions running now keep working until then or until they restart"
	}
	return connect.Step{Name: "old key", OK: true, Detail: detail}, true
}

// revoke ends a key and the sockets it opened.
func (s *Server) revoke(id string) (store.Key, error) {
	k, err := s.Store.Key(id)
	if err == nil {
		err = s.Store.RevokeKey(id)
	}
	if err != nil {
		return k, err
	}
	s.endKeySockets(k.WorkspaceID, k.ID)
	s.Changed()
	return k, nil
}

// connectOn answers 503 on a daemon without Connect.
func (s *Server) connectOn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Connect == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "this daemon does not set up clients")
			return
		}
		h(w, r)
	}
}
