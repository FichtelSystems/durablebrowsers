// Package api is the daemon's HTTP face: one guard in front of every route, the REST routes of
// web/API.md, the state socket, the live socket, MCP and the page.
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/FichtelSystems/durablebrowsers/internal/connect"
	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/keys"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/settings"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

const (
	ticketLife       = 60 * time.Second
	socketTicketLife = 30 * time.Second
	closeSignedOut   = websocket.StatusCode(4401)
	closeGone        = websocket.StatusCode(4404)
	closeNotLive     = websocket.StatusCode(4409)
)

const (
	ticketLogin = "login"
	ticketState = "state"
	ticketLive  = "live"
)

const OpenPage = "open.html"

type ticket struct {
	kind    string
	login   string // the login that asked for a socket ticket, "" for the token
	session string
	madeBy  string
	// addr is the address the ticket was made on: it is redeemed there alone, so that a stranger on the
	// daemon's port cannot use it at the daemon on another one.
	addr  string
	until time.Time
}

// held is one socket that a login opened. ended closes when the login ends.
type held struct {
	ended  chan struct{}
	once   sync.Once
	origin string
	// The rest is under Server.mu. timer ends the socket at the end of what it opened with; nil for none.
	// secret is the stored hash of the key's secret a key's socket opened with (keys.Accepts); viewEnds
	// the end of the view token a view socket opened with.
	timer    host.Timer
	secret   []byte
	viewEnds int64
}

func (h *held) end() { h.once.Do(func() { close(h.ended) }) }

type Server struct {
	Store *store.Store
	Host  *host.Host
	Tools *tools.Registry
	// Secrets are the workspaces' secrets for logins; nil keeps none.
	Secrets      *secrets.Box
	Owner        *keys.Owner
	MCP          http.Handler
	Page         http.Handler
	Version      string
	AllowOrigins []string
	Quit         func()
	DataDir      string
	Browser      func() (path, version string)
	Log          *slog.Logger
	Resolver     Resolver
	Embed        []byte
	// Clock is the time view tokens are made and checked by; nil is the clock on the wall.
	Clock host.Clock
	// Connect sets Claude Code up on this machine; nil answers its routes with 503.
	Connect *connect.Connector
	// Label is the label of the page's origin for this start, http://<Label>.localhost:<port> (#108): set before
	// Handler, or empty for a random one, which Handler makes.
	Label string
	// Remote is the listener beyond loopback (#71), served by RemoteHandler over TLS with keys alone; nil for
	// none.
	Remote *Remote

	handlerOnce sync.Once
	handler     http.Handler
	// startOnce makes the label and daemonKey, the daemon's key of this start (origin.go).
	startOnce sync.Once
	daemonKey *keys.DaemonKey
	signin    signins
	// importing is held while a replay file is read: one at a time, since each is up to 512 MB on disk and
	// every picture of it is decoded.
	importing sync.Mutex
	// keyProofs limits health's key proofs, which read the store for whoever reaches the port, as
	// signin.limit does the page's nonces: a limiter of its own, so that a caller asking key proofs never
	// holds up a sign-in.
	keyProofs rateLimit
	// probes counts writes refused for holding a secret's value (probes.go).
	probes secretProbes
	// keyTimes is held across "read a key, then set the timers of its sockets" (hold, holdView,
	// retimeKey), so that a socket set by a read of a key from before a change cannot overwrite what the
	// change set.
	keyTimes  sync.Mutex
	beforeArm func()
	mu        sync.Mutex
	// warmMu makes storing warmBrowser and handing it to the host one step.
	warmMu sync.Mutex
	// pageMu makes reading, merging and storing the page's settings one step.
	pageMu    sync.Mutex
	tickets   map[[32]byte]ticket
	hub       hub
	sockets   map[string]map[*held]struct{} // by login id, key or view token
	news      news
	streams   map[string]int
	stopped   <-chan struct{}
	times     *timing
	hooks     hookState
	raised    map[string]bool
	hookTLS   *tls.Config
	embedList []string
	embedRead bool
	update    updateState
}

type who struct {
	owner bool
	login string // the owner's login it showed, "" for the token or a key
	ends  int64
	key   store.Key
	// secret is the stored hash of the key's secret it showed: the current one or the one a rotation kept
	// (keys.Checked).
	secret  []byte
	headers tools.Caller
	tools   string
	// manages reports, for an app key, whether it manages a workspace now: read at each look, so that a
	// socket sees what the app makes later and nothing once it is revoked.
	manages func(workspaceID string) bool
	// view is the view token of a live socket that opened with one: it sees that one session's picture and
	// may do nothing else.
	view     store.ViewToken
	embedder string
}

func (w who) sees(x store.Session) bool {
	if w.view.ID != "" {
		return x.ID == w.view.SessionID
	}
	return w.may(x.WorkspaceID)
}

func (w who) caller(workspaceID string) tools.Caller {
	if w.owner {
		return tools.Caller{WorkspaceID: workspaceID, Client: "owner", Tools: tools.SetFull}
	}
	c := w.headers
	c.WorkspaceID, c.KeyID, c.Tools, c.View = w.key.WorkspaceID, w.key.ID, w.tools, w.viewer()
	if w.app() {
		c.WorkspaceID = workspaceID
	}
	return c
}

func (w who) may(workspaceID string) bool {
	switch {
	case w.view.ID != "":
		return false // a view token watches; it works nowhere
	case w.owner:
		return true
	case w.app():
		return workspaceID != "" && w.manages != nil && w.manages(workspaceID)
	default:
		return w.key.WorkspaceID == workspaceID
	}
}

// scope is what the caller may reach of the host: every workspace for the owner, those it manages for
// an app key, its own for a workspace key, none for a view token (its one session is checked where its
// socket opens).
func (w who) scope() host.Scope {
	switch {
	case w.view.ID != "":
		return host.Scope{}
	case w.owner:
		return host.Everywhere()
	case w.app():
		if w.manages == nil {
			return host.Scope{}
		}
		return host.Within(w.manages)
	default:
		return host.InWorkspace(w.key.WorkspaceID)
	}
}

func (w who) app() bool { return !w.owner && w.key.Kind == store.KeyApp }

func (w who) viewer() bool { return !w.owner && w.key.Role == store.RoleView }

type whoKey struct{}

type route struct {
	pattern string
	handler http.Handler
	doc     *doc
}

var (
	pageQuery = []param{
		{"limit", "how many on a page: 50 by default, at most 200"},
		{"cursor", "the next of the page before"},
	}
	sessionsQuery = append(pageQuery[:2:2], param{"state", "starting, live, hibernated or failed: only those"},
		param{"client", "only the sessions of this client label"}, param{"key", "only the sessions this key holds, by its id"})
)

// routes is every route, in the order of web/API.md.
func (s *Server) routes() []route {
	api := func(pattern string, h http.HandlerFunc, d doc) route { return route{pattern, s.guarded(d, h), &d} }
	plain := func(pattern string, h http.Handler) route { return route{pattern: pattern, handler: h} }
	return []route{
		api("GET /api/v1/health", s.health, doc{summary: "Whether the daemon runs, its version, the page's origin of this start, and proofs that it holds the owner's token, knows a key, or is this start of the daemon",
			access: public, remote: true, out: healthJSON{}, query: []param{{"challenge", "32 to 128 of [A-Za-z0-9_-]: the answer carries proof and signature"},
				{"key", "with challenge: a key's id (dbk_<id>_<secret>): the answer carries keyProofs"}},
			notes: "On an address beyond loopback (serve --listen) it answers ok and the version alone, and a challenge is 400 local_only: there the certificate proves the daemon."}),
		api("GET /api/v1/openapi.json", s.openapiJSON, doc{summary: "This description, generated from the routes and the tool registry",
			access: anyone, media: "application/json"}),
		api("POST /api/v1/owner/login", s.login, doc{summary: "Trade a ticket of `durablebrowsers open` or the window for a login of the page's public key",
			access: public, in: loginIn{}, out: madeLoginJSON{}, status: http.StatusCreated,
			notes: "No secret in the answer: the page signs for its bearers (owner/challenge, owner/session). daemonKey is the public key of this start of the daemon, which the page checks the daemon's proofs with. A ticket works on the page's origin of the start it was made in alone."}),
		api("POST /api/v1/owner/challenge", s.challenge, doc{summary: "A nonce for the page to sign, of this address, for 60 seconds, once",
			access: public, out: nonceJSON{}}),
		api("POST /api/v1/owner/session", s.ownerSession, doc{summary: "Trade a login's signature of a nonce and this daemon's address for a 15-minute bearer",
			access: public, in: sessionIn{}, out: bearerJSON{},
			notes: "With challenge (the page's), the answer's proof is the daemon's signature on it. 400 stale_nonce for a nonce used, too old or of another address; 401 for a login that ended, is unknown, was registered on another address, or a signature that does not check."}),
		api("POST /api/v1/owner/ticket", s.ticket, doc{summary: "A one-time ticket that becomes a login, on the page's origin of this start, with that origin and the daemon's key", access: tokenOnly, in: ticketIn{}, out: loginTicketJSON{}}),
		api("POST /api/v1/owner/socket-ticket", s.socketTicket, doc{summary: "A one-time ticket that opens the state socket or a live socket",
			access: ownerOnly, in: socketTicketIn{}, out: ticketJSON{}}),
		api("GET /api/v1/owner/logins", s.logins, doc{summary: "The owner's logins that still sign in", access: ownerOnly, out: loginsJSON{}}),
		api("DELETE /api/v1/owner/logins", s.endAllLogins, doc{summary: "End every login", access: tokenOnly, out: endedJSON{}}),
		api("DELETE /api/v1/owner/logins/{id}", s.endLogin, doc{summary: "End one login", access: ownerOnly}),
		api("POST /api/v1/quit", s.quit, doc{summary: "Stop the daemon: sessions with a profile sleep", access: ownerOnly}),
		api("POST /api/v1/hibernate", s.hibernateAll, doc{summary: "Put every live session with a profile to sleep", access: ownerOnly, out: hibernatedJSON{}}),
		api("GET /api/v1/connect", s.connectOn(s.connectTargets), doc{summary: "Where Claude Code can be set up: Windows or this machine, and each WSL distro, with what each has",
			access: ownerOnly, out: connectTargetsJSON{},
			notes: "Probes Windows (or this machine) and every running distro, each within 10 s; a stopped distro is listed with probed false."}),
		api("POST /api/v1/connect/{target}/probe", s.connectOn(s.connectProbe), doc{summary: "Look at one target again; a stopped distro is started",
			access: ownerOnly, out: connect.Target{}, notes: "target: windows, local or wsl:<Distro> (wsl%3AUbuntu), a distro wsl.exe lists."}),
		api("POST /api/v1/connect/{target}", s.connectOn(s.connectSetup), doc{summary: "Set Claude Code up in a target: a key, its key file, the line, the skill, a check",
			access: ownerOnly, in: connectIn{}, out: connectedJSON{},
			notes: "200 also when ok is false: a step that fails stops the rest and undoes the others, the new key revoked. A line durablebrowsers could not put back (not its own) is replaced only with replace: true; without it the setup stops before it makes anything. After a setup that worked, the key the file held before ends in 24 h, so Claude Code sessions running now keep working until they restart. 400 for a workspace that does not exist, 404 for no such target, 409 while another setup of it runs."}),
		api("POST /api/v1/connect/{target}/check", s.connectOn(s.connectCheck), doc{summary: "Run the line Claude Code has in a target and ask it for its tools, within 30 s",
			access: ownerOnly, out: connect.Check{}}),
		api("POST /api/v1/connect/{target}/key", s.connectOn(s.connectKey), doc{summary: "The by-hand setup: a key in the target's key file, and the one line to run there",
			access: ownerOnly, in: connectKeyIn{}, out: connectKeyJSON{}, notes: "Runs nothing in the target. The key the file held before ends in 24 h. 409 while a setup of it runs."}),
		api("DELETE /api/v1/connect/{target}", s.connectOn(s.connectRemove), doc{summary: "Take durablebrowsers out of Claude Code in a target: the line when it is this daemon's, the key, the key file and the skill",
			access: ownerOnly, out: disconnectedJSON{}, notes: "409 while a setup of it runs."}),
		api("GET /api/v1/janitor/plan", s.janitorPlan, doc{summary: "What the janitor's next run would do", access: ownerOnly, out: actsJSON{}}),
		api("POST /api/v1/janitor/run", s.janitorRun, doc{summary: "Run the janitor once now", access: ownerOnly, out: actsJSON{}}),
		api("GET /api/v1/state", s.state, doc{summary: "The first page of sessions, the workspaces, keys, counts, limits and Needs you",
			access: anyone, out: stateJSON{}}),
		api("GET /api/v1/daemon", s.daemon, doc{summary: "The browser in use, the data folder and the daemon's settings", access: ownerOnly, out: daemonJSON{}}),
		api("PATCH /api/v1/daemon", s.patchDaemon, doc{summary: "Change the daemon's settings", access: ownerOnly, in: daemonPatch{}, out: daemonJSON{}}),
		api("GET /api/v1/browsers", s.listBrowsers, doc{summary: "The installed Chrome and the Chrome for Testing builds in the data folder, with the profiles that run on each",
			access: ownerOnly, out: browsersJSON{}}),
		api("POST /api/v1/browsers", s.installBrowser, doc{summary: "Download a Chrome for Testing build into the data folder while the request waits; one that is there already is answered as it is",
			access: ownerOnly, in: buildIn{}, out: installedBuildJSON{}, status: http.StatusCreated,
			notes: "201 with a build it downloaded, 200 with one that was there already; 502 download_failed when Chrome for Testing's lists or archive did not come as they should"}),
		api("DELETE /api/v1/browsers/{version}", s.removeBrowser, doc{summary: "Remove a Chrome for Testing build that no profile runs on", access: ownerOnly,
			notes: "409 in_use while a profile pins it or a browser runs on it"}),
		api("GET /api/v1/state/socket", s.stateSocket, doc{summary: "The state, then what changed", access: anyone, socket: ticketState,
			query: []param{{"ticket", "a socket ticket, for a page that cannot send a header"}, {"challenge", "the page's: the first message is the daemon's proof on it, {\"proof\"}"}}}),
		api("GET /api/v1/workspaces", s.listWorkspaces, doc{summary: "The workspaces the caller may see", access: anyone, out: workspacesJSON{}}),
		api("POST /api/v1/workspaces", s.createWorkspace, doc{summary: "Make a workspace; an app's is managed by it",
			access: managers, in: workspaceIn{}, out: workspaceJSON{}, status: http.StatusCreated}),
		api("GET /api/v1/workspaces/{ws}", s.getWorkspace, doc{summary: "A workspace with its settings", access: anyone, out: workspaceDetail{}}),
		api("PATCH /api/v1/workspaces/{ws}", s.patchWorkspace, doc{summary: "Rename a workspace or change its settings",
			access: managers, in: workspacePatch{}, out: workspaceDetail{}}),
		api("DELETE /api/v1/workspaces/{ws}", s.deleteWorkspace, doc{summary: "Delete a workspace: its sessions close, its keys are revoked", access: managers}),
		api("GET /api/v1/workspaces/{ws}/keys", s.listKeys, doc{summary: "A workspace's keys, never a secret", access: managers, out: keysJSON{}}),
		api("POST /api/v1/workspaces/{ws}/keys", s.createKey, doc{summary: "Make a key of a workspace; its secret is shown once",
			access: managers, in: keyIn{}, out: madeKeyJSON{}, status: http.StatusCreated}),
		api("GET /api/v1/app-keys", s.listAppKeys, doc{summary: "The app keys, never a secret", access: ownerOnly, out: keysJSON{}}),
		api("POST /api/v1/app-keys", s.createAppKey, doc{summary: "Make an app key; its secret is shown once",
			access: ownerOnly, in: appKeyIn{}, out: madeKeyJSON{}, status: http.StatusCreated}),
		api("PATCH /api/v1/app-keys/{id}", s.patchAppKey, doc{summary: "Change an app key's limits", access: ownerOnly, in: appKeyPatch{}, out: keyJSON{}}),
		api("PATCH /api/v1/keys/{id}", s.patchKey, doc{summary: "Change a key's tool set, its end, its CDP door or its default profile", access: managers, in: keyPatch{}, out: keyJSON{}}),
		api("DELETE /api/v1/keys/{id}", s.revokeKey, doc{summary: "Revoke a key, with closeSessions=1 and every session it holds", access: managers,
			query: []param{{"closeSessions", "1: close every session that is not closed and that the key holds, in the same call"}}}),
		api("POST /api/v1/keys/{id}/rotate", s.rotateKey, doc{summary: "A new secret for a key; the old one works for a grace",
			access: managers, in: rotateIn{}, out: madeKeyJSON{}}),
		api("GET /api/v1/workspaces/{ws}/profiles", s.listProfiles, doc{summary: "A workspace's profiles, or its trash", access: anyone, out: profilesJSON{},
			query: []param{{"trashed", "1: the trash instead"}}}),
		api("POST /api/v1/workspaces/{ws}/profiles", s.createProfile, doc{summary: "Make a profile",
			access: controllers, in: profileIn{}, out: profileJSON{}, status: http.StatusCreated}),
		api("PATCH /api/v1/profiles/{id}", s.patchProfile, doc{summary: "Rename a profile, change its settings or its mode", access: managers, in: profilePatch{}, out: profileJSON{}}),
		api("DELETE /api/v1/profiles/{id}", s.deleteProfile, doc{summary: "Put a profile in the trash, or purge one that is there", access: managers,
			query: []param{{"purge", "1: delete a profile in the trash for good"}}}),
		api("POST /api/v1/profiles/{id}/restore", s.restoreProfile, doc{summary: "Take a profile out of the trash", access: managers, out: profileJSON{}}),
		api("POST /api/v1/profiles/{id}/clone", s.cloneProfile, doc{summary: "A new profile with a copy of this one's folder",
			access: managers, in: cloneIn{}, out: profileJSON{}, status: http.StatusCreated}),
		api("POST /api/v1/profiles/{id}/reset", s.resetProfile, doc{summary: "Empty a profile's folder: logins, cookies and site data", access: managers, out: profileJSON{}}),
		api("POST /api/v1/profiles/{id}/export", s.exportProfile, doc{summary: "Save the cookies of a profile's running browser as a file", access: ownerOnly, out: exportedJSON{}}),
		api("GET /api/v1/profiles/{id}/cookies", s.profileCookies, doc{summary: "The cookies of a profile's running browser", access: ownerOnly, out: cookiesJSON{},
			query: []param{{"values", "1: with their values"}}}),
		api("GET /api/v1/sessions", s.listSessions, doc{summary: "A page of the sessions that are not closed", access: anyone, out: sessionPageJSON{}, query: sessionsQuery}),
		api("GET /api/v1/workspaces/{ws}/sessions", s.workspaceSessions, doc{summary: "A page of one workspace's sessions", access: anyone, out: sessionPageJSON{}, query: sessionsQuery}),
		api("POST /api/v1/workspaces/{ws}/sessions", s.openSession, doc{summary: "Open a session, on a profile or ephemeral, and go to an address",
			access: controllers, in: openIn{}, out: sessionJSON{}, status: http.StatusCreated}),
		api("GET /api/v1/sessions/{id}", s.getSession, doc{summary: "One session", access: anyone, out: sessionJSON{}}),
		api("DELETE /api/v1/sessions/{id}", s.closeSession, doc{summary: "Close a session, or with keep=1 put it to sleep (hibernate, Pause)", access: controllers,
			query: []param{{"keep", "1: a session with a profile sleeps instead, and wakes on its next call"}}}),
		api("PATCH /api/v1/sessions/{id}", s.patchSession, doc{summary: "Take over a session's page, or give it back: who may work in it", access: ownerOnly, in: sessionPatch{}, out: sessionJSON{}}),
		api("POST /api/v1/sessions/{id}/wake", s.wakeSession, doc{summary: "Give a session its browser now: one that sleeps wakes", access: controllers, out: sessionJSON{}}),
		api("POST /api/v1/sessions/{id}/handoff/done", s.handoffDone, doc{summary: "Answer a session's hand-off: done", access: managers}),
		api("POST /api/v1/sessions/{id}/handoff/cancel", s.handoffCancel, doc{summary: "Answer a session's hand-off: cancelled", access: managers}),
		api("POST /api/v1/sessions/{id}/approval/approve", s.approvalApprove, doc{summary: "Approve the call that waits for approval on a session", access: ownerOnly, in: decideIn{},
			notes: "Owner only: an app key makes keys and calls tools, so it could lift the rule that holds its own calls."}),
		api("POST /api/v1/sessions/{id}/approval/refuse", s.approvalRefuse, doc{summary: "Refuse the call that waits for approval on a session, with an optional reason", access: managers, in: decideIn{}}),
		api("GET /api/v1/sessions/{id}/picture", s.sessionPicture, doc{summary: "The session's last still, as a JPEG, also while it sleeps", access: anyone, media: "image/jpeg",
			notes: "A live session gives a fresh one; a sleeping one the one taken when its browser ended. 404 when there is none yet."}),
		api("GET /api/v1/pictures/{id}", s.keptPicture, doc{summary: "A picture a tool answered with, by the id its answer gave (picture id s_…-p4)", access: anyone, media: "image/jpeg",
			notes: "A session keeps its last 50 pictures for a day, and they end with it. 404 for one that is gone and for a session outside the caller's scope."}),
		api("GET /api/v1/sessions/{id}/events", s.sessionEvents, doc{summary: "A page of a session's log, newest first", access: anyone, out: eventPageJSON{}, query: pageQuery}),
		api("GET /api/v1/workspaces/{ws}/events", s.workspaceEvents, doc{summary: "A page of a workspace's log, newest first", access: anyone, out: eventPageJSON{}, query: pageQuery}),
		api("GET /api/v1/projects/{id}/events", s.projectEvents, doc{summary: "A page of a project's calls, newest first", access: anyone, out: eventPageJSON{}, query: pageQuery}),
		api("GET /api/v1/events", s.eventStream, doc{summary: "The log as server-sent events, from a cursor, oldest first", access: anyone, media: "text/event-stream",
			query: []param{{"cursor", "the id of the last event read; Last-Event-ID says the same"}, {"types", "a comma-separated list of the catalogue's types"}}}),
		api("GET /api/v1/events/export", s.exportEvents, doc{summary: "The log as a file of JSON lines", access: managers, media: "application/x-ndjson",
			query: []param{{"workspace", "one workspace"}, {"session", "one session"}, {"since", "Unix milliseconds"}, {"until", "Unix milliseconds, not included"}}}),
		api("POST /api/v1/workspaces/{ws}/webhooks", s.createWebhook, doc{summary: "Make a webhook; its secret is shown once",
			access: managers, in: webhookIn{}, out: madeWebhookJSON{}, status: http.StatusCreated}),
		api("GET /api/v1/workspaces/{ws}/webhooks", s.listWebhooks, doc{summary: "A workspace's webhooks", access: managers, out: webhooksJSON{}}),
		api("DELETE /api/v1/webhooks/{id}", s.deleteWebhook, doc{summary: "Delete a webhook", access: managers}),
		api("POST /api/v1/webhooks/{id}/test", s.testWebhook, doc{summary: "Send one test event now", access: managers, out: testedJSON{}}),
		api("GET /api/v1/workspaces/{ws}/secrets", s.listSecrets, doc{summary: "The names and sites of a workspace's secrets, never a value", access: anyone, out: secretsJSON{}}),
		api("PUT /api/v1/workspaces/{ws}/secrets/{name}", s.putSecret, doc{summary: "Make or change a secret", access: ownerOnly, in: secretIn{}, out: madeSecretJSON{},
			notes: "201 when it was made, 200 when it was changed."}),
		api("DELETE /api/v1/workspaces/{ws}/secrets/{name}", s.deleteSecret, doc{summary: "Delete a secret", access: ownerOnly}),
		api("GET /api/v1/tools", s.listTools, doc{summary: "The caller's tools: a key's set, every one for the owner", access: anyone, out: toolsJSON{}}),
		api("POST /api/v1/sessions/{id}/tools/{name}", s.callTool, doc{summary: "Call a tool on a session", access: controllers, out: toolResultJSON{},
			notes: "A tool that fails answers 200 with isError. A tool outside the key's set is 403 not_in_tool_set."}),
		api("GET /api/v1/sessions/{id}/live", s.live, doc{summary: "The session's picture as JPEG messages", access: anyone, socket: ticketLive,
			query: []param{{"width", "160 to 1920"}, {"ticket", "a socket ticket"}, {"view", "a view token of this session"}, {"challenge", "the page's: the first message is the daemon's proof on it, {\"proof\"}"},
				{"tabs", "1: the owner's socket also sends the tabs"}, {"aim", "1: the owner's socket also sends the agent's aims"}, {"refs", "1: and the refs' boxes"}}}),
		api("GET /api/v1/sessions/{id}/cdp", s.cdpDoor, doc{summary: "The CDP door: a DevTools WebSocket scoped to this session, for Playwright and Puppeteer",
			access: controllers, websocket: true, notes: "A key needs the cdp capability (403 no_cdp without it). The protocol is in web/API.md, \"The CDP door\"."}),
		api("POST /api/v1/sessions/{id}/views", s.createView, doc{summary: "Make a view link of a session; its token is shown once",
			access: anyone, in: viewIn{}, out: madeViewJSON{}, status: http.StatusCreated,
			notes: "A view link ends at its time, when it is revoked, when its session closes, when what made it ends, and at the daemon's next start."}),
		api("GET /api/v1/sessions/{id}/views", s.listViews, doc{summary: "A session's view links that still show", access: anyone, out: viewsJSON{}}),
		api("DELETE /api/v1/sessions/{id}/views/{view}", s.revokeView, doc{summary: "End a view link", access: anyone}),
		api("GET /api/v1/sessions/{id}/replay", s.replay, doc{summary: "A page of a session's replay: its steps after a step, in order",
			access: ownerOnly, out: replayPageJSON{}, query: []param{{"after", "the step after which the page starts, 0 by default"}, {"limit", "how many steps, at most 500"}},
			notes: "A saved replay outlives its session's record; a session without one is 404."}),
		api("GET /api/v1/sessions/{id}/replay/pictures/{name}", s.replayPicture, doc{summary: "A picture of a replay's step, as a step names it",
			access: ownerOnly, media: "image/jpeg"}),
		api("PATCH /api/v1/sessions/{id}/replay", s.patchReplay, doc{summary: "Save, unsave or rename a session's replay",
			access: ownerOnly, in: replayPatch{}, out: replayJSON{},
			notes: "saved keeps it past replayDelete; a name is up to 80 printing characters, \"\" for none. Either or both; none is 400."}),
		api("DELETE /api/v1/sessions/{id}/replay", s.deleteReplay, doc{summary: "Delete a session's replay, its steps and its pictures",
			access: ownerOnly, notes: "Saved or not. A session that still runs starts a new replay with its next step."}),
		api("GET /api/v1/sessions/{id}/replay/export", s.exportReplay, doc{summary: "A replay as one file: replay.json and its pictures in a ZIP archive",
			access: ownerOnly, media: "application/zip",
			notes: "The format, version 1, is in web/API.md (\"The replay file\"). A replay beyond its limits (10000 steps, 20000 pictures, 512 MB of file, 6 billion pixels) is 413 too_large, one that cannot be made into a file that imports 422 not_exportable; 429 busy while another file is made or read."}),
		api("GET /api/v1/workspaces/{ws}/replays", s.listReplays, doc{summary: "A workspace's replays, the newest last step first, at most 500: those of sessions that are gone and those imported too",
			access: ownerOnly, out: replaysJSON{}}),
		api("POST /api/v1/workspaces/{ws}/replays/import", s.importReplay, doc{summary: "Import a replay file as a new, saved replay of this workspace",
			access: ownerOnly, inMedia: "application/zip", out: replayJSON{}, status: http.StatusCreated,
			notes: "The body is the file, at most 512 MB. It is checked whole before anything is kept: 400 bad_file says what is wrong, 413 too_large a file beyond the limits, 429 busy while another import runs. The replay gets an id of its own (r_…); nothing of the file's names is used."}),
		api("GET /api/v1/workspaces/{ws}/workflows", s.listWorkflows, doc{summary: "A workspace's workflows, by site; a project's before those of none",
			access: anyone, out: workflowsJSON{}, query: []param{{"site", "only those of this site: shop.example, 127.0.0.1:8080"}}}),
		api("POST /api/v1/workspaces/{ws}/workflows", s.createWorkflow, doc{summary: "Save a workflow: from chosen steps of a replay, or from its steps",
			access: controllers, in: workflowIn{}, out: workflowDetailJSON{}, status: http.StatusCreated,
			notes: "A typed value the replay masked is a parameter or a value given in the pick; a fill of a secret keeps the secret's name. 409 exists for a name taken on the site and project."}),
		api("GET /api/v1/workflows/{id}", s.getWorkflow, doc{summary: "A workflow with one version's parameters and steps: the newest, or ?version",
			access: anyone, out: workflowDetailJSON{}, query: []param{{"version", "a version's number; the newest by default"}}}),
		api("PATCH /api/v1/workflows/{id}", s.patchWorkflow, doc{summary: "Rename a workflow", access: managers, in: workflowPatch{}, out: workflowJSON{}}),
		api("DELETE /api/v1/workflows/{id}", s.deleteWorkflow, doc{summary: "Delete a workflow with every version of it", access: managers}),
		api("GET /api/v1/workflows/{id}/versions", s.workflowVersions, doc{summary: "A workflow's versions, the newest first", access: anyone, out: workflowVersionsJSON{}}),
		api("POST /api/v1/workflows/{id}/versions", s.addWorkflowVersion, doc{summary: "Save edited steps as the workflow's new version",
			access: controllers, in: workflowVersionIn{}, out: workflowDetailJSON{}, status: http.StatusCreated,
			notes: "base is the version the edit started from; 409 stale when it is not the newest any more."}),
		api("POST /api/v1/workflows/{id}/run", s.runWorkflow, doc{summary: "Run a workflow's version on a session: every step finds its element, acts and checks what it expects, in one call",
			access: controllers, in: runIn{}, out: runJSON{},
			notes: "Each step is the tool's own call: the session's turn, its address and approval rules, secrets filled by name, the replay. Stops at the first step that does not find its element or result and answers with it and the page's snapshot, still 200. A run is bounded (limitMillis); an element is waited for a few seconds. 403 view_role, 403 not_in_tool_set for a step whose tool the key lacks, 400 bad_field for a parameter."}),
		api("GET /api/v1/workspaces/{ws}/sites", s.listSites, doc{summary: "A workspace's sites: those with a profile to use, a note, a workflow or a saved replay",
			access: anyone, out: sitesJSON{}}),
		api("GET /api/v1/workspaces/{ws}/sites/{site}", s.getSite, doc{summary: "A site with its notes, workflows, saved replays and the profile to use there",
			access: anyone, out: siteDetailJSON{}, notes: "A site nothing was saved for answers with empty lists. Saved replays are listed for the owner alone."}),
		api("PATCH /api/v1/workspaces/{ws}/sites/{site}", s.patchSite, doc{summary: "Set the profile to use on a site", access: managers, in: sitePatch{}, out: siteDetailJSON{},
			notes: "An agent arriving on the site in a session not on that profile is told its name; nothing switches a session's profile."}),
		api("POST /api/v1/workspaces/{ws}/sites/{site}/notes", s.createNote, doc{summary: "Write a note for agents on a site", access: managers, in: noteIn{}, out: noteJSON{}, status: http.StatusCreated,
			notes: "The note reaches a caller with its first answer on the site, as the owner's words. 409 limit for a site with 5 notes."}),
		api("PATCH /api/v1/site-notes/{id}", s.patchNote, doc{summary: "Change a note's text", access: managers, in: notePatch{}, out: noteJSON{}}),
		api("DELETE /api/v1/site-notes/{id}", s.deleteNote, doc{summary: "Delete a note", access: managers}),
		api("GET /api/v1/workspaces/{ws}/packs", s.listPacks, doc{summary: "The site packs the daemon ships, each on or off in the workspace, with their workflows",
			access: anyone, out: packsJSON{},
			notes: "A pack is data: workflows for a common site in the form of a saved one. A pack is on until it is turned off. A workflow the workspace saves for the pack's site under one of its names takes precedence over the pack's."}),
		api("PATCH /api/v1/workspaces/{ws}/packs/{pack}", s.patchPack, doc{summary: "Turn a site pack on or off in the workspace", access: managers, in: packPatch{}, out: packJSON{},
			notes: "Off, agents in the workspace are not offered its workflows: browser_workflow does not list, show or run them, and arriving on its site does not name them."}),
		api("GET /api/v1/workspaces/{ws}/projects", s.listProjects, doc{summary: "A workspace's projects, the one used last first", access: anyone, out: projectsJSON{}}),
		api("GET /api/v1/projects/{id}", s.getProject, doc{summary: "A project with its sessions, workflows, notes and saved replays", access: anyone, out: projectDetailJSON{}}),
		plain("GET /embed/{id}", s.pageOnly(http.HandlerFunc(s.embed))),
		plain("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fail(w, http.StatusNotFound, "not_found", "no such route")
		})),
		plain("/mcp", s.MCP),
		plain("/mcp/", s.MCP),
		plain("/", s.pageOnly(s.Page)),
	}
}

// Handler is the daemon's handler for its loopback listeners, made once: RemoteHandler serves the same routes.
func (s *Server) Handler() http.Handler {
	s.handlerOnce.Do(func() {
		s.ready()
		mux := http.NewServeMux()
		for _, r := range s.routes() {
			mux.Handle(r.pattern, r.handler)
		}
		s.handler = drained(s.guard(mux))
	})
	return s.handler
}

const (
	maxDrain  = 1 << 20
	drainWait = 2 * time.Second
)

// On Windows a socket closed with unread bytes in it is reset, and the client then loses the answer it
// was already sent: a refused request (a wrong key, an owner's route) read as "connection reset"
// instead of its 401 or 403, for a client that asked for `Connection: close`.
func drained(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Body != nil {
			if onRemote(r) {
				// Beyond loopback a client may trickle its body: what is left is read for a moment at most.
				_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(drainWait))
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxDrain))
		}
	})
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := s.hostKind(r)
		if kind == hostForeign {
			fail(w, http.StatusForbidden, "forbidden_host", "this daemon answers on this machine only")
			return
		}
		if kind == hostRemote {
			if s.remoteGate(w, r, kind) {
				next.ServeHTTP(w, r)
			}
			return
		}
		if r.Header.Get("Service-Worker") == "script" {
			serviceWorkerGone(w)
			return
		}
		if kind == hostStale {
			notHere(w, r)
			return
		}
		// A browser's request comes from the page's origin of this start: not from 127.0.0.1 or localhost, where
		// no page of the daemon's runs (pageOnly) and a stranger on the port may have left one, and not from an
		// earlier start's. The one exception is a view link: a page of an origin the owner allows to embed may
		// open the live socket of one session with a view token and nothing else, and that socket then takes
		// that token alone (socketAuth).
		o := r.Header.Get("Origin")
		foreign := o != "" && o != s.ownOrigin(r) && !ownClient(r, kind, o)
		if foreign && upgrade(r) {
			if !viewSocket(r) || !s.embeds(o) {
				fail(w, http.StatusForbidden, "forbidden_origin", "this origin may not open a socket of the daemon")
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), embedderKey{}, o))
		} else if foreign && !slices.Contains(s.AllowOrigins, o) {
			fail(w, http.StatusForbidden, "forbidden_origin", "this origin may not call the daemon")
			return
		}
		if report(r) {
			fail(w, http.StatusForbidden, "forbidden_report", "the daemon takes no reports")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), pageHostKey{}, kind == hostPage)))
	})
}

func report(r *http.Request) bool {
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mt == "application/reports+json" || mt == "application/csp-report" || mt == "application/expect-ct-report+json"
}

func upgrade(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" {
		return true
	}
	for _, v := range r.Header.Values("Connection") {
		for _, token := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

// It is not a caller that was refused, and must not look like one: the page drops its login on a 401.
var errCheck = errors.New("the daemon could not check the caller")

// A cookie is nothing: a browser sends a cookie of 127.0.0.1 to every port of this machine.
func (s *Server) auth(ownerOnly bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := s.identify(r)
		if errors.Is(err, errCheck) {
			fail(w, http.StatusInternalServerError, "failed", err.Error())
			return
		}
		if err != nil && onRemote(r) {
			fail(w, http.StatusUnauthorized, "unauthorized", "show a key: this address takes keys alone")
			return
		}
		if err != nil {
			fail(w, http.StatusUnauthorized, "unauthorized", "show a key, or open the page with `durablebrowsers open`")
			return
		}
		if ownerOnly && !id.owner {
			fail(w, http.StatusForbidden, "forbidden", "only the owner may do this")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, id)))
	}
}

func (s *Server) controller(next http.HandlerFunc) http.HandlerFunc {
	return s.auth(false, func(w http.ResponseWriter, r *http.Request) {
		if caller(r).viewer() {
			fail(w, http.StatusForbidden, "view_role", "a view key reads the state, the log and the pictures and changes nothing: it opens, closes and calls nothing; use a control key")
			return
		}
		next(w, r)
	})
}

// tokenOnly lets through the owner's token alone, as the command line shows it.
func (s *Server) tokenOnly(next http.HandlerFunc) http.HandlerFunc {
	return s.auth(true, func(w http.ResponseWriter, r *http.Request) {
		if caller(r).login != "" {
			fail(w, http.StatusForbidden, "forbidden", "only the owner's token may do this: run it from the command line")
			return
		}
		next(w, r)
	})
}

// socketAuth lets a socket open with a socket ticket in its address, as a page must: a browser's
// socket cannot send a header.
func (s *Server) socketAuth(kind string, next http.HandlerFunc) http.HandlerFunc {
	withHeader := s.auth(false, next)
	withView := s.viewSocketAuth(next)
	return func(w http.ResponseWriter, r *http.Request) {
		// A socket ticket is the owner's, a view token the page's embed and a challenge the page's proof of the
		// daemon: beyond loopback a socket opens with a key in its header alone (the certificate proves the daemon).
		if q := r.URL.Query(); onRemote(r) && (q.Has("ticket") || q.Has(viewToken) || q.Has("challenge")) {
			fail(w, http.StatusForbidden, "local_only", localOnlyMessage)
			return
		}
		if kind == ticketLive && r.URL.Query().Has(viewToken) {
			withView(w, r)
			return
		}
		if r.Context().Value(embedderKey{}) != nil {
			// The guard lets another origin through for a view token alone.
			fail(w, http.StatusForbidden, "forbidden_origin", "this origin may not open a socket of the daemon")
			return
		}
		if !r.URL.Query().Has("ticket") {
			withHeader(w, r)
			return
		}
		t, ok := s.redeem(r.URL.Query().Get("ticket"), kind, s.addrOf(r))
		if !ok || (kind == ticketLive && t.session != r.PathValue("id")) {
			fail(w, http.StatusUnauthorized, "unauthorized", "this socket ticket is used up, too old or of another socket: ask for a new one")
			return
		}
		id := who{owner: true, login: t.login}
		if t.login != "" {
			l, err := s.Store.Login(t.login)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.logError("check a login", err)
				fail(w, http.StatusInternalServerError, "failed", errCheck.Error())
				return
			}
			if err != nil || !l.Valid(store.Now()) {
				fail(w, http.StatusUnauthorized, "unauthorized", "the login that asked for this ticket has ended")
				return
			}
			id.ends = l.EndsAt
		}
		next(w, r.WithContext(context.WithValue(r.Context(), whoKey{}, id)))
	}
}

func (s *Server) identify(r *http.Request) (who, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return who{}, keys.ErrInvalid
	}
	// Beyond loopback a key is the one caller: the owner's token and the page's bearers are not even compared.
	remote := onRemote(r)
	if !remote && s.Owner.IsToken(token) {
		return who{owner: true}, nil
	}
	checked := func(err error) error {
		if errors.Is(err, keys.ErrInvalid) {
			return err
		}
		s.logError("check a caller", err)
		return errCheck
	}
	if strings.HasPrefix(token, BearerPrefix) {
		if remote {
			return who{}, keys.ErrInvalid
		}
		return s.fromBearer(r, token)
	}
	got, err := keys.CheckAt(s.Store, token, s.clock().Now())
	if err != nil {
		return who{}, checked(err)
	}
	k := got.Key
	s.Changed()

	set, err := s.Tools.KeySet(k)
	if err != nil {
		return who{}, checked(err)
	}
	id := who{key: k, secret: got.Secret, tools: set}
	if k.Kind == store.KeyApp {
		id.manages = s.manages(k.ID)
	}
	id.headers.FromHeaders(r.Header, "")
	return id, nil
}

// It names no secret: the store's errors are about its database.
func (s *Server) logError(what string, err error) {
	if s.Log != nil {
		s.Log.Error(what, "err", err)
	}
}

func (s *Server) mint(t ticket, life time.Duration) (string, error) {
	if t.addr == "" {
		return "", errNoListener
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	value := hex.EncodeToString(raw)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tickets == nil {
		s.tickets = map[[32]byte]ticket{}
	}
	for h, old := range s.tickets {
		if now.After(old.until) {
			delete(s.tickets, h)
		}
	}
	t.until = now.Add(life)
	s.tickets[sha256.Sum256([]byte(value))] = t
	return value, nil
}

func (s *Server) redeem(value, kind, addr string) (ticket, bool) {
	h := sha256.Sum256([]byte(value))
	s.mu.Lock()
	t, ok := s.tickets[h]
	delete(s.tickets, h)
	s.mu.Unlock()
	if !ok || t.kind != kind || t.addr != addr || time.Now().After(t.until) {
		return ticket{}, false
	}
	return t, true
}

// keyHolder is what the sockets of a key are counted under: its workspace and its id, so that a
// deleted workspace ends the sockets of all its keys.
func keyHolder(workspaceID, keyID string) string { return "key:" + workspaceID + ":" + keyID }

// hold counts a socket as one of its login's, or its key's, until release is called: ended closes when
// the login is revoked or reaches its end, or the key is revoked (alone or with its workspace),
// reaches its end, or no longer takes the secret the socket opened with (a rotation's grace is over).
func (s *Server) hold(id who) (ended <-chan struct{}, release func(), err error) {
	if id.view.ID != "" {
		return s.holdView(id.view, id.embedder)
	}
	holder := id.login
	if holder == "" && !id.owner {
		holder = keyHolder(id.key.WorkspaceID, id.key.ID)
	}
	if holder == "" {
		return nil, func() {}, nil
	}
	h := &held{ended: make(chan struct{}), secret: id.secret}
	release = s.count(holder, h)
	if id.login == "" {
		s.keyTimes.Lock()
		defer s.keyTimes.Unlock()
		k, err := s.Store.Key(id.key.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			release()
			return nil, nil, err
		}
		until, ok := keys.Accepts(k, h.secret, s.clock().Now())
		if err != nil || !ok {
			release()
			return nil, nil, errLoginEnded
		}
		if s.beforeArm != nil {
			s.beforeArm()
		}
		s.mu.Lock()
		s.arm(h, until)
		s.mu.Unlock()
		return h.ended, release, nil
	}
	s.mu.Lock()
	h.timer = time.AfterFunc(time.Until(time.UnixMilli(id.ends)), h.end)
	s.mu.Unlock()
	l, err := s.Store.Login(id.login)
	switch {
	case err != nil && !errors.Is(err, store.ErrNotFound):
		release()
		return nil, nil, err
	case err != nil || !l.Valid(store.Now()):
		release()
		return nil, nil, errLoginEnded
	}
	return h.ended, release, nil
}

// endSockets ends every socket a login opened, and every socket of a view token that login made.
func (s *Server) endSockets(login string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, hs := range s.sockets {
		if holder == login || strings.HasPrefix(holder, "view:"+login+":") {
			for h := range hs {
				h.end()
			}
		}
	}
}

func (s *Server) endKeySockets(workspaceID, keyID string) {
	prefix := keyHolder(workspaceID, keyID)
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, hs := range s.sockets {
		if holder == prefix || (keyID == "" && strings.HasPrefix(holder, prefix)) ||
			(keyID != "" && strings.HasPrefix(holder, "view:"+keyID+":")) {
			for h := range hs {
				h.end()
			}
		}
	}
}

func (s *Server) count(holder string, h *held) (release func()) {
	s.mu.Lock()
	if s.sockets == nil {
		s.sockets = map[string]map[*held]struct{}{}
	}
	if s.sockets[holder] == nil {
		s.sockets[holder] = map[*held]struct{}{}
	}
	s.sockets[holder][h] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		if h.timer != nil {
			h.timer.Stop()
		}
		delete(s.sockets[holder], h)
		if len(s.sockets[holder]) == 0 {
			delete(s.sockets, holder)
		}
		s.mu.Unlock()
	}
}

func (s *Server) arm(h *held, until int64) {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	if until == 0 {
		return
	}
	c := s.clock()
	d := time.UnixMilli(until).Sub(c.Now())
	if d <= 0 {
		h.end()
		return
	}
	h.timer = c.AfterFunc(d, h.end)
}

// retimeKey holds the open sockets of a key to the key as it is stored now, after its end changed or
// it was rotated: a socket whose secret the key no longer takes ends at once, the others end at the
// key's new end (or, opened with the secret a rotation kept, at that secret's end), and so do the
// sockets of the view tokens it made.
func (s *Server) retimeKey(id string) {
	s.keyTimes.Lock()
	defer s.keyTimes.Unlock()
	k, err := s.Store.Key(id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.logError("read a key for its sockets", err)
		return
	}
	now := s.clock().Now()
	views := "view:" + id + ":"
	s.mu.Lock()
	defer s.mu.Unlock()
	for holder, hs := range s.sockets {
		switch {
		case strings.HasPrefix(holder, "key:") && strings.HasSuffix(holder, ":"+id):
			for h := range hs {
				if until, ok := keys.Accepts(k, h.secret, now); ok && err == nil {
					s.arm(h, until)
				} else {
					h.end()
				}
			}
		case strings.HasPrefix(holder, views):
			for h := range hs {
				if err != nil || !k.Valid(now.UnixMilli()) {
					h.end()
					continue
				}
				s.arm(h, earliest(h.viewEnds, k.ExpiresAt))
			}
		}
	}
}

func earliest(a, b int64) int64 {
	if a == 0 || b != 0 && b < a {
		return b
	}
	return a
}

func caller(r *http.Request) who { return r.Context().Value(whoKey{}).(who) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func failWith(w http.ResponseWriter, err error) {
	var inUse *host.InUseError
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, host.ErrNoProfileToFork):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, secrets.ErrStateOpen), errors.Is(err, secrets.ErrStateDamaged), errors.Is(err, secrets.ErrStateNewer):
		fail(w, http.StatusConflict, "profile_unreadable", err.Error())
	case errors.Is(err, host.ErrForkArgs), errors.Is(err, store.ErrBadMode):
		fail(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, store.ErrExists):
		fail(w, http.StatusConflict, "exists", err.Error())
	case errors.Is(err, store.ErrTrashed):
		fail(w, http.StatusConflict, "trashed", err.Error())
	case errors.Is(err, store.ErrOpenSession):
		fail(w, http.StatusConflict, "in_use", err.Error())
	case errors.Is(err, host.ErrNotTrashed):
		fail(w, http.StatusConflict, "not_trashed", err.Error())
	case errors.Is(err, host.ErrProfileBusy):
		fail(w, http.StatusConflict, "profile_busy", err.Error())
	case errors.Is(err, host.ErrPurging):
		fail(w, http.StatusConflict, "purging", err.Error())
	case errors.Is(err, store.ErrLastWorkspace):
		fail(w, http.StatusConflict, "last_workspace", err.Error())
	case errors.As(err, &inUse):
		fail(w, http.StatusConflict, "in_use", err.Error())
	case errors.Is(err, host.ErrBusy):
		fail(w, http.StatusServiceUnavailable, "busy", err.Error())
	case errors.Is(err, host.ErrOwnerControl):
		fail(w, http.StatusLocked, "owner_control", err.Error())
	case errors.Is(err, host.ErrClosed):
		fail(w, http.StatusGone, "closed", err.Error())
	case errors.Is(err, host.ErrQuota):
		fail(w, http.StatusInsufficientStorage, "quota", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "failed", err.Error())
	}
}

func failField(w http.ResponseWriter, field, want string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "bad_field", "message": field + ": " + want, "field": field}})
}

func body(w http.ResponseWriter, r *http.Request, into any) bool { return bodyOf(w, r, into, 1<<20) }

func sizeOf(limit int64) string {
	if limit >= 2<<20 {
		return fmt.Sprintf("at most %d MB (browser_upload takes %d MB of files in one call, browser_render %d MB)", limit>>20, tools.MaxUpload>>20, tools.MaxRender>>20)
	}
	return fmt.Sprintf("at most %d KB", limit>>10)
}

func bodyOf(w http.ResponseWriter, r *http.Request, into any, limit int64) bool {
	data := http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(data).Decode(into); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", fmt.Sprintf("the body is larger than this route takes: %s", sizeOf(limit)))
			return false
		}
		fail(w, http.StatusBadRequest, "bad_request", "the body is not the JSON this route takes")
		return false
	}
	return true
}

type healthJSON struct {
	OK      bool   `json:"ok"`
	Version string `json:"version"`
	Origin  string `json:"origin,omitempty" doc:"the page's origin of this start of the daemon, http://<label>.localhost:<port>: a new one at every start"`
	Proof   string `json:"proof,omitempty" doc:"with ?challenge=: the HMAC that proves this daemon holds the owner's token"`
	// Signature proves to the page that this is the daemon whose key it was handed with its login (#108).
	Signature string `json:"signature,omitempty" doc:"with ?challenge=: the daemon's signature of this start on the challenge, which the page checks with owner/login's daemonKey"`
	// KeyProofs prove to a key's holder that this daemon knows the key: one under its current secret's
	// hash, one under the hash of the secret its last rotation kept.
	KeyProofs []string `json:"keyProofs,omitempty" doc:"with ?challenge= and ?key=: two HMACs under the key's hashes that prove this daemon knows the key"`
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	if onRemote(r) {
		// The proofs are for a command or a page on the daemon's machine; a client beyond it has the certificate.
		if q := r.URL.Query(); q.Has("challenge") || q.Has("key") {
			fail(w, http.StatusBadRequest, "local_only", "proofs are made on the daemon's machine alone: over TLS the certificate proves the daemon")
			return
		}
		writeJSON(w, http.StatusOK, healthJSON{OK: true, Version: s.Version})
		return
	}
	out := healthJSON{OK: true, Version: s.Version, Origin: s.ownOrigin(r)}
	// A command that is about to send the owner's token asks who answers: the proof says this daemon holds
	// the token of the data folder the command read, without the token being sent.
	if q := r.URL.Query(); q.Has("challenge") {
		c := q.Get("challenge")
		if !keys.ValidChallenge(c) {
			fail(w, http.StatusBadRequest, "bad_request", "a challenge is 32 to 128 characters of A-Z, a-z, 0-9, _ and -")
			return
		}
		if s.Owner != nil {
			out.Proof = s.Owner.Prove(c)
		}
		sig, err := s.proof(r, c)
		if err != nil {
			failWith(w, err)
			return
		}
		out.Signature = sig
		// A key's holder that has no owner's token (a bridge on an SSH host) asks with the key's id: the
		// proofs are keyed by what the store keeps of the key, which the holder makes from its secret.
		if q.Has("key") {
			id := q.Get("key")
			if !keys.ValidKeyID(id) {
				fail(w, http.StatusBadRequest, "bad_request", "a key's id is 1 to 64 characters of A-Z, a-z and 0-9")
				return
			}
			if !s.keyProofs.allow(s.signin.now()) {
				w.Header().Set("Retry-After", "1")
				fail(w, http.StatusTooManyRequests, "rate_limited", "too many key proofs asked for: try again in a second")
				return
			}
			if s.Owner != nil && s.Store != nil {
				proofs, err := s.Owner.ProveKey(s.Store, id, c, time.Now())
				if err != nil {
					fail(w, http.StatusInternalServerError, "failed", "the key's proof could not be made")
					return
				}
				out.KeyProofs = proofs[:]
			}
		}
	} else if q.Has("key") {
		fail(w, http.StatusBadRequest, "bad_request", "a key's id goes with a challenge")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) quit(w http.ResponseWriter, r *http.Request) {
	if s.Quit == nil {
		fail(w, http.StatusNotImplemented, "failed", "this daemon cannot be stopped over the API")
		return
	}
	w.WriteHeader(http.StatusNoContent)
	go s.Quit()
}

type hibernatedJSON struct {
	Hibernated int `json:"hibernated"`
	Left       int `json:"left" doc:"the live sessions without a profile, which stay live"`
}

// An ephemeral session has nothing to wake to and stays live: a pause must not throw work away.
func (s *Server) hibernateAll(w http.ResponseWriter, r *http.Request) {
	open, err := s.Store.OpenSessions("")
	if err != nil {
		failWith(w, err)
		return
	}
	var sleep []string
	left := 0
	for _, x := range open {
		if x.State != store.StateLive {
			continue
		}
		if x.ProfileID == "" {
			left++
			continue
		}
		sleep = append(sleep, x.ID)
	}
	errs := make([]error, len(sleep))
	var wg sync.WaitGroup
	for i, id := range sleep {
		wg.Go(func() { errs[i] = s.Host.Close(host.Everywhere(), id, true, "paused by the owner") })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hibernatedJSON{Hibernated: len(sleep), Left: left})
}

type ticketJSON struct {
	Ticket string `json:"ticket"`
}

// noStore keeps an answer that holds a secret out of every cache.
func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

type socketTicketIn struct {
	Socket  string `json:"socket"`
	Session string `json:"session"`
}

func (s *Server) socketTicket(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in socketTicketIn
	if !body(w, r, &in) {
		return
	}
	t := ticket{kind: in.Socket, login: caller(r).login, addr: s.addrOf(r)}
	switch {
	case in.Socket == ticketState && in.Session == "":
	case in.Socket == ticketLive && in.Session != "":
		t.session = in.Session
	default:
		fail(w, http.StatusBadRequest, "bad_request", `socket is "state", or "live" with the session`)
		return
	}
	value, err := s.mint(t, socketTicketLife)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ticketJSON{Ticket: value})
}

type loginJSON struct {
	ID         string `json:"id"`
	MadeBy     string `json:"madeBy"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
	EndsAt     int64  `json:"endsAt"`
	Current    bool   `json:"current"`
}

func loginOut(l store.Login, current string) loginJSON {
	return loginJSON{ID: l.ID, MadeBy: l.MadeBy, CreatedAt: l.CreatedAt, LastUsedAt: l.LastUsedAt, EndsAt: l.EndsAt, Current: l.ID == current}
}

type loginsJSON struct {
	Logins []loginJSON `json:"logins"`
}

func (s *Server) logins(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.Logins(store.Now())
	if err != nil {
		failWith(w, err)
		return
	}
	out := []loginJSON{}
	for _, l := range all {
		out = append(out, loginOut(l, caller(r).login))
	}
	writeJSON(w, http.StatusOK, loginsJSON{Logins: out})
}

func (s *Server) endLogin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.Store.RevokeLogin(id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "no such login")
			return
		}
		failWith(w, err)
		return
	}
	s.endSockets(id)
	s.signin.forget(id)
	w.WriteHeader(http.StatusNoContent)
}

type endedJSON struct {
	Ended int `json:"ended"`
}

func (s *Server) endAllLogins(w http.ResponseWriter, r *http.Request) {
	ids, err := s.Store.RevokeAllLogins()
	if err != nil {
		failWith(w, err)
		return
	}
	for _, id := range ids {
		s.endSockets(id)
		s.signin.forget(id)
	}
	writeJSON(w, http.StatusOK, endedJSON{Ended: len(ids)})
}

func (s *Server) removeOpenPage(ticket string) {
	if s.DataDir == "" {
		return
	}
	path := filepath.Join(s.DataDir, OpenPage)
	data, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(data), "#ticket="+ticket+`"`) {
		_ = os.Remove(path)
	}
}

type workspaceJSON struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	CreatedAt int64        `json:"createdAt"`
	ManagedBy *managerJSON `json:"managedBy"`
}

type workspaceDetail struct {
	workspaceJSON
	Settings settings.Workspace `json:"settings"`
	Set      json.RawMessage    `json:"set"`
	Defaults settings.Workspace `json:"defaults"`
}

type keyJSON struct {
	ID          string        `json:"id"`
	Kind        string        `json:"kind"`
	WorkspaceID string        `json:"workspaceId"`
	Name        string        `json:"name"`
	CreatedAt   int64         `json:"createdAt"`
	LastUsedAt  int64         `json:"lastUsedAt"`
	Limits      *settings.App `json:"limits"`
	Tools       any           `json:"tools"`
	// Role is "control" or "view"; ExpiresAt its end, 0 for none; OldSecretUntil the end of the secret its
	// last rotation kept (in the past once it is over), 0 when there is none.
	Role           string `json:"role"`
	ExpiresAt      int64  `json:"expiresAt"`
	CDP            bool   `json:"cdp"`
	OldSecretUntil int64  `json:"oldSecretUntil"`
	DefaultProfile string `json:"defaultProfile"`
}

type sessionJSON struct {
	ID          string       `json:"id"`
	WorkspaceID string       `json:"workspaceId"`
	Name        string       `json:"name"`
	Profile     string       `json:"profile"`
	ForkOf      string       `json:"forkOf"`
	Kind        string       `json:"kind"`
	State       string       `json:"state"`
	Reason      string       `json:"reason"`
	Client      string       `json:"client"`
	KeyID       string       `json:"keyId"`
	Project     *projectJSON `json:"project"`
	Agent       string       `json:"agent"`
	URL         string       `json:"url"`
	Title       string       `json:"title"`
	CreatedAt   int64        `json:"createdAt"`
	LastUsedAt  int64        `json:"lastUsedAt"`
	LastAction  string       `json:"lastAction"`
	Control     string       `json:"control"`
	Memory      uint64       `json:"memory"`
	LastEvent   *eventJSON   `json:"lastEvent"`
	Light       *lightJSON   `json:"light"`
	Browser     *browserJSON `json:"browser" doc:"the browser it runs on, null when it is not live"`
}

type browserJSON struct {
	Name    string `json:"name" doc:"Chrome, Chromium or Chrome for Testing"`
	Version string `json:"version" doc:"as the browser said at its start"`
	Pinned  bool   `json:"pinned" doc:"the Chrome for Testing build its profile pins"`
}

type lightJSON struct {
	Images bool     `json:"images"`
	Media  bool     `json:"media"`
	Fonts  bool     `json:"fonts"`
	Block  []string `json:"block" doc:"host patterns whose requests are refused"`
}

type eventJSON struct {
	ID          string       `json:"id"`
	At          int64        `json:"at"`
	WorkspaceID string       `json:"workspaceId"`
	SessionID   string       `json:"sessionId"`
	Kind        string       `json:"kind"`
	Actor       string       `json:"actor"`
	Client      string       `json:"client"`
	KeyID       string       `json:"keyId"`
	Project     *projectJSON `json:"project"`
	Agent       string       `json:"agent"`
	Tool        string       `json:"tool"`
	Args        string       `json:"args"`
	Text        string       `json:"text"`
	Size        int64        `json:"size"`
	Millis      int64        `json:"millis"`
	Failed      bool         `json:"failed"`
	Rule        string       `json:"rule"`
	Type        string       `json:"type"`
	State       string       `json:"state"`
	Item        string       `json:"item"`
}

type projectJSON struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Remote string `json:"remote"`
}

type needsYouJSON struct {
	Handoffs  []handoffJSON  `json:"handoffs"`
	Approvals []approvalJSON `json:"approvals"`
	Quotas    []quotaJSON    `json:"quotas"`
	Webhooks  []pausedJSON   `json:"webhooks"`
}

type handoffJSON struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	SessionID   string `json:"sessionId"`
	Client      string `json:"client"`
	Ask         string `json:"ask"`
	CreatedAt   int64  `json:"createdAt"`
	WaitEndsAt  int64  `json:"waitEndsAt"`
}

type quotaJSON struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Setting     string `json:"setting"`
	Used        string `json:"used"`
	Limit       string `json:"limit"`
	Since       int64  `json:"since"`
}

func keyOut(k store.Key) keyJSON {
	out := keyJSON{ID: k.ID, Kind: k.Kind, WorkspaceID: k.WorkspaceID, Name: k.Name, CreatedAt: k.CreatedAt, LastUsedAt: k.LastUsedAt, Tools: tools.SetJSON(k.Tools),
		Role: k.Role, ExpiresAt: k.ExpiresAt, CDP: k.CDP, DefaultProfile: k.DefaultProfile}
	if k.PrevHash != nil {
		out.OldSecretUntil = k.PrevUntil
	}
	if k.Kind == store.KeyApp {
		limits := settings.EffectiveApp(k.Limits)
		out.Limits = &limits
	}
	return out
}

type names struct {
	profiles map[string]string
	projects map[string]*projectJSON
	// last is each session's newest event, read in one query for a list; a session it does not hold is
	// looked up alone unless loaded is set.
	last   map[string]store.Event
	loaded bool
	lights map[string]settings.Light
}

func newNames() *names {
	return &names{profiles: map[string]string{}, projects: map[string]*projectJSON{}, lights: map[string]settings.Light{}}
}

func (s *Server) project(id string, cache *names) *projectJSON {
	if id == "" {
		return nil
	}
	if p, ok := cache.projects[id]; ok {
		return p
	}
	var out *projectJSON
	if p, err := s.Store.Project(id); err == nil {
		out = &projectJSON{ID: p.ID, Name: p.Name, Path: p.Path, Remote: p.Remote}
	}
	cache.projects[id] = out
	return out
}

func (s *Server) eventOut(e store.Event, cache *names) *eventJSON {
	typ, state := eventType(e)
	return &eventJSON{
		ID: strconv.FormatInt(e.ID, 10), At: e.At, WorkspaceID: e.WorkspaceID, SessionID: e.SessionID, Kind: e.Kind, Actor: e.Actor,
		Client: e.Client, KeyID: e.KeyID, Project: s.project(e.ProjectID, cache), Agent: e.Agent, Tool: e.Tool, Args: e.Args,
		Text: e.Text, Size: e.Size, Millis: e.Millis, Failed: e.Failed, Rule: e.Rule,
		Type: typ, State: state, Item: e.Item,
	}
}

func (s *Server) lastEvent(id string, cache *names) *eventJSON {
	e, ok := cache.last[id]
	if !ok && !cache.loaded {
		if got, err := s.Store.LastEvents([]string{id}); err == nil {
			e, ok = got[id]
		}
	}
	if !ok {
		return nil
	}
	return s.eventOut(e, cache)
}

type eventPageJSON struct {
	Events []*eventJSON `json:"events"`
	Next   string       `json:"next" doc:"the cursor of the page after this one, \"\" on the last"`
}

func (s *Server) eventsPage(w http.ResponseWriter, r *http.Request, q store.EventQuery) {
	if c := r.URL.Query().Get("cursor"); c != "" {
		n, err := strconv.ParseInt(c, 10, 64)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "bad_request", "cursor is a whole number above 0, as an earlier page gave it")
			return
		}
		q.Before = n
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n <= 0 {
			fail(w, http.StatusBadRequest, "bad_request", "limit is a whole number above 0")
			return
		}
		q.Limit = n
	}
	events, next, err := s.Store.EventPage(q)
	if err != nil {
		failWith(w, err)
		return
	}
	cache := newNames()
	out := eventPageJSON{Events: []*eventJSON{}}
	for _, e := range events {
		out.Events = append(out.Events, s.eventOut(e, cache))
	}
	if next > 0 {
		out.Next = strconv.FormatInt(next, 10)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) sessionEvents(w http.ResponseWriter, r *http.Request) {
	if x, ok := s.session(w, r); ok {
		s.eventsPage(w, r, store.EventQuery{WorkspaceID: x.WorkspaceID, SessionID: x.ID})
	}
}

func (s *Server) workspaceEvents(w http.ResponseWriter, r *http.Request) {
	if ws, ok := s.workspace(w, r); ok {
		s.eventsPage(w, r, store.EventQuery{WorkspaceID: ws.ID})
	}
}

func (s *Server) projectEvents(w http.ResponseWriter, r *http.Request) {
	p, err := s.Store.Project(r.PathValue("id"))
	if err != nil || !caller(r).may(p.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such project")
		return
	}
	s.eventsPage(w, r, store.EventQuery{WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
}

func (s *Server) sessionOut(x store.Session, cache *names) sessionJSON {
	profiles := cache.profiles
	nameOf := func(id string) string {
		if id == "" {
			return ""
		}
		if cached, ok := profiles[id]; ok {
			return cached
		}
		p, err := s.Store.Profile(id)
		if err != nil {
			return ""
		}
		profiles[id] = p.Name
		return p.Name
	}
	return sessionJSON{
		Memory: s.Host.Memory().Sessions[x.ID],
		ID:     x.ID, WorkspaceID: x.WorkspaceID, Name: x.Name, Profile: nameOf(x.ProfileID), ForkOf: nameOf(x.ForkOf), Kind: x.Kind, State: x.State, Reason: x.Reason,
		Client: x.Client, KeyID: x.KeyID, Project: s.project(x.ProjectID, cache), Agent: x.Agent,
		URL: cut(x.URL, urlMax), Title: cut(x.Title, titleMax), CreatedAt: x.CreatedAt, LastUsedAt: x.LastUsedAt, LastAction: x.LastAction,
		Control:   s.Host.Control(x.ID),
		LastEvent: s.lastEvent(x.ID, cache),
		Light:     s.lightOut(x, cache),
		Browser:   s.browserOut(x),
	}
}

func (s *Server) browserOut(x store.Session) *browserJSON {
	b, ok := s.Host.BrowserOf(x)
	if !ok {
		return nil
	}
	return &browserJSON{Name: b.Name, Version: b.Version, Pinned: b.Pinned}
}

func (s *Server) lightOut(x store.Session, cache *names) *lightJSON {
	if x.State == store.StateClosed {
		return nil
	}
	key := x.WorkspaceID + "|" + x.ProfileID + "|" + x.Light
	l, ok := cache.lights[key]
	if !ok {
		l = s.Host.LightOf(x)
		cache.lights[key] = l
	}
	if !l.Is() {
		return nil
	}
	block := l.Block
	if block == nil {
		block = []string{}
	}
	return &lightJSON{Images: l.Images, Media: l.Media, Fonts: l.Fonts, Block: block}
}

// A session's address and title are the page's: they are cut to these many bytes, so that a state and
// a change stay as small as web/API.md says.
const (
	urlMax   = 2048
	titleMax = 300
)

func cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const more = "…"
	end := max - len(more)
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + more
}

type daemonJSON struct {
	Version string `json:"version"`
	DataDir string `json:"dataDir"`
	Browser struct {
		Path    string `json:"path"`
		Version string `json:"version"`
	} `json:"browser"`
	EmbedOrigins []string      `json:"embedOrigins"`
	UpdateCheck  bool          `json:"updateCheck"`
	Latest       *latestJSON   `json:"latest,omitempty"`
	WarmBrowser  bool          `json:"warmBrowser"`
	Page         settings.Page `json:"page" doc:"what the owner's page remembers: its theme, the chosen workspace and each workspace's panes (kept here, since the page's origin is new at every start)"`
}

func (s *Server) daemon(w http.ResponseWriter, r *http.Request) {
	var out daemonJSON
	origins, err := s.embedOrigins()
	if err != nil {
		failWith(w, err)
		return
	}
	raw, set, err := s.Store.DaemonSetting(settings.WarmBrowserName)
	if err != nil {
		failWith(w, err)
		return
	}
	out.WarmBrowser = settings.WarmBrowser(raw, set)
	pageRaw, pageSet, err := s.Store.DaemonSetting(settings.PageName)
	if err != nil {
		failWith(w, err)
		return
	}
	out.Page = settings.ReadPage(pageRaw, pageSet)
	out.EmbedOrigins = append([]string{}, origins...)
	if out.UpdateCheck, err = s.updateOn(); err != nil {
		failWith(w, err)
		return
	}
	if out.UpdateCheck {
		out.Latest = s.newerRelease()
	}
	out.Version = s.Version
	out.DataDir = s.DataDir
	if abs, err := filepath.Abs(s.DataDir); err == nil && s.DataDir != "" {
		out.DataDir = abs
	}
	if s.Browser != nil {
		out.Browser.Path, out.Browser.Version = s.Browser()
	}
	writeJSON(w, http.StatusOK, out)
}

var errLoginEnded = errors.New("the login has ended")

// failHold answers a socket that could not be held: 401 for a login that ended, 500 when the store
// could not say.
func failHold(w http.ResponseWriter, err error) {
	if errors.Is(err, errLoginEnded) {
		fail(w, http.StatusUnauthorized, "unauthorized", err.Error())
		return
	}
	fail(w, http.StatusInternalServerError, "failed", "the logins could not be read")
}

type workspaceIn struct {
	Name string `json:"name"`
}

func (s *Server) createWorkspace(w http.ResponseWriter, r *http.Request) {
	var in workspaceIn
	if !body(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !nameOK(name) {
		fail(w, http.StatusBadRequest, "bad_request", "a workspace needs a name of at most 60 characters")
		return
	}
	if !workspaceNameFree(w, caller(r), name) {
		return
	}
	app := ""
	if caller(r).app() {
		app = caller(r).key.ID
	}
	ws, err := s.Host.CreateWorkspace(name, app)
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	writeJSON(w, http.StatusCreated, s.workspaceOf(ws, map[string]*managerJSON{}))
}

func (s *Server) workspace(w http.ResponseWriter, r *http.Request) (store.Workspace, bool) {
	ws, err := s.Store.Workspace(r.PathValue("ws"))
	if err != nil || !caller(r).may(ws.ID) {
		fail(w, http.StatusNotFound, "not_found", "no such workspace")
		return store.Workspace{}, false
	}
	return ws, true
}

func (s *Server) workspaceOut(w http.ResponseWriter, ws store.Workspace) {
	set, err := settings.EffectiveFor(ws.Settings, ws.Narrowing)
	if err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspaceDetail{
		workspaceJSON: s.workspaceOf(ws, map[string]*managerJSON{}),
		Settings:      set,
		Set:           stored(ws.Settings), Defaults: settings.Default(),
	})
}

func stored(raw string) json.RawMessage {
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &obj) != nil || obj == nil {
		return json.RawMessage(`{}`)
	}
	return json.RawMessage(raw)
}

func (s *Server) getWorkspace(w http.ResponseWriter, r *http.Request) {
	if ws, ok := s.workspace(w, r); ok {
		s.workspaceOut(w, ws)
	}
}

type workspacePatch struct {
	Name     string          `json:"name"`
	Settings json.RawMessage `json:"settings" doc:"a JSON merge patch of Settings: a member sets, null puts the default back"`
}

func (s *Server) patchWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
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
		if member != "name" && member != "settings" {
			failField(w, member, `no such member: a change takes "name" and "settings"`)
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
		if !workspaceNameFree(w, caller(r), name) {
			return
		}
	}
	fresh, err := s.Store.UpdateWorkspaceLayers(ws.ID, name, func(stored, narrowing string) (string, string, error) {
		raw, ok := in["settings"]
		if !ok {
			return stored, narrowing, nil
		}
		// An app's patch of the address rules narrows the owner's and never widens them.
		if caller(r).app() {
			return settings.PatchByApp(stored, narrowing, raw)
		}
		next, narrowed, err := settings.PatchByOwner(stored, narrowing, raw)
		if err == nil {
			err = s.knownApprovalTools(raw)
		}
		return next, narrowed, err
	})
	var bad *settings.Error
	var widening *settings.Widening
	switch {
	case errors.As(err, &widening):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
		return
	case errors.As(err, &bad):
		field := "settings"
		if bad.Field != "settings" {
			field += "." + bad.Field
		}
		failField(w, field, bad.Want)
		return
	case err != nil:
		failWith(w, err)
		return
	}
	s.Host.LimitsChanged()
	s.Changed()
	s.workspaceOut(w, fresh)
}

func nameOK(name string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(name))
	return n > 0 && n <= 60
}

func (s *Server) deleteWorkspace(w http.ResponseWriter, r *http.Request) {
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	reason := "its workspace was deleted by " + caller(r).caller(ws.ID).String()
	var err error
	if caller(r).app() {
		_, err = s.Host.DeleteManagedWorkspace(ws.ID, reason)
	} else {
		err = s.Host.DeleteWorkspace(ws.ID, reason)
	}
	if err != nil {
		failWith(w, err)
		return
	}
	s.endKeySockets(ws.ID, "")
	s.Changed()
	w.WriteHeader(http.StatusNoContent)
}

// madeKeyJSON is a key with its secret, shown this once.
type madeKeyJSON struct {
	Key    keyJSON `json:"key"`
	Secret string  `json:"secret"`
}

type keyIn struct {
	Name           string          `json:"name"`
	Tools          json.RawMessage `json:"tools"`
	Role           json.RawMessage `json:"role"`
	ExpiresAt      json.RawMessage `json:"expiresAt"`
	CDP            json.RawMessage `json:"cdp"`
	DefaultProfile json.RawMessage `json:"defaultProfile" doc:"the name of the profile a session of the key gets when it names none; null or nothing for none"`
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in keyIn
	if !body(w, r, &in) {
		return
	}
	ws, ok := s.workspace(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(in.Name)
	if !nameOK(name) {
		fail(w, http.StatusBadRequest, "bad_request", "a key needs a name of at most 60 characters")
		return
	}
	role, ok := roleOf(w, in.Role)
	if !ok {
		return
	}
	id := caller(r)
	set := tools.SetCore
	if role == store.RoleView {
		// A view key calls no tool: a set would say otherwise.
		if len(in.Tools) > 0 && string(in.Tools) != "null" {
			failField(w, "tools", "a view key calls no tool: give it no tool set")
			return
		}
	} else if set, ok = toolSet(w, id, in.Tools); !ok {
		return
	}
	ends, ok := s.expiry(w, in.ExpiresAt)
	if !ok {
		return
	}
	door, ok := cdpOf(w, id, role, in.CDP)
	if !ok {
		return
	}
	app := ""
	if id.app() {
		app = id.key.ID
	}
	profile, ok := defaultProfileOf(w, role, in.DefaultProfile)
	if !ok {
		return
	}
	k, secret, err := keys.MintKey(s.Store, app, store.Key{WorkspaceID: ws.ID, Name: name, Tools: set, Role: role, ExpiresAt: ends, CDP: door, DefaultProfile: profile})
	if err != nil {
		failWith(w, err)
		return
	}
	s.Changed()
	writeJSON(w, http.StatusCreated, madeKeyJSON{Key: keyOut(k), Secret: secret})
}

func defaultProfileOf(w http.ResponseWriter, role string, raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", true
	}
	var name string
	if json.Unmarshal(raw, &name) != nil {
		failField(w, "defaultProfile", "a profile name, or null for none")
		return "", false
	}
	if name = strings.TrimSpace(name); name == "" {
		return "", true
	}
	switch {
	case !nameOK(name):
		failField(w, "defaultProfile", "a profile name of at most 60 characters")
		return "", false
	case role == store.RoleView:
		failField(w, "defaultProfile", "a view key opens no session: it has no default profile")
		return "", false
	}
	return name, true
}

// cdpOf reads the cdp capability a caller gives a key, and answers one it may not give with 400: only
// the owner grants it, and never to a view key. null or nothing is off.
func cdpOf(w http.ResponseWriter, id who, role string, raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, true
	}
	var on bool
	if json.Unmarshal(raw, &on) != nil {
		failField(w, "cdp", "true or false")
		return false, false
	}
	switch {
	case !on:
		return false, true
	case !id.owner:
		failField(w, "cdp", "only the owner grants the CDP door")
		return false, false
	case role == store.RoleView:
		failField(w, "cdp", "a view key never opens the CDP door: it changes nothing")
		return false, false
	}
	return true, true
}

func toolSet(w http.ResponseWriter, id who, raw json.RawMessage) (string, bool) {
	set := tools.SetCore
	if len(raw) > 0 && string(raw) != "null" {
		var err error
		if set, err = tools.ParseSet(raw); err != nil {
			failField(w, "tools", err.Error())
			return "", false
		}
	} else if id.app() && len(tools.Beyond(tools.SetCore, id.key.Tools)) > 0 {
		return id.key.Tools, true
	}
	if id.app() {
		if beyond := tools.Beyond(set, id.key.Tools); len(beyond) > 0 {
			failField(w, "tools", "the app key does not have "+strings.Join(beyond, ", ")+": it gives its keys only tools of its own set")
			return "", false
		}
	}
	return set, true
}

type keyPatch struct {
	Tools          json.RawMessage `json:"tools" doc:"a tool set: core, full or a list of names; null puts the default back"`
	ExpiresAt      *int64          `json:"expiresAt" doc:"its end in Unix milliseconds; 0 or null: none"`
	CDP            *bool           `json:"cdp" doc:"grants or takes away the CDP door; the owner only"`
	DefaultProfile json.RawMessage `json:"defaultProfile" doc:"the name of the profile a session of the key gets when it names none; null or an empty name takes it away"`
}

// Its clients get the new set with their next request; its sockets are held to the new end at once.
func (s *Server) patchKey(w http.ResponseWriter, r *http.Request) {
	var in map[string]json.RawMessage
	if !body(w, r, &in) {
		return
	}
	for member := range in {
		if member != "tools" && member != "expiresAt" && member != "cdp" && member != "defaultProfile" {
			failField(w, member, `no such member: a change takes "tools", "expiresAt", "cdp" and "defaultProfile"`)
			return
		}
	}
	id := caller(r)
	if _, ok := s.keyFor(w, id, r.PathValue("id")); !ok {
		return
	}
	rawEnd, changesEnd := in["expiresAt"]
	ends, ok := s.expiry(w, rawEnd)
	if !ok {
		return
	}
	var refused bool
	k, err := s.Store.UpdateKey(r.PathValue("id"), func(k *store.Key) error {
		if changesEnd {
			k.ExpiresAt = ends
		}
		if raw, ok := in["cdp"]; ok {
			door, ok := cdpOf(w, id, k.Role, raw)
			if !ok {
				refused = true
				return errors.New("refused")
			}
			k.CDP = door
		}
		if raw, ok := in["defaultProfile"]; ok {
			if k.Kind == store.KeyApp {
				failField(w, "defaultProfile", "an app key opens no session: it has no default profile")
				refused = true
				return errors.New("refused")
			}
			name, ok := defaultProfileOf(w, k.Role, raw)
			if !ok {
				refused = true
				return errors.New("refused")
			}
			k.DefaultProfile = name
		}
		raw, ok := in["tools"]
		switch {
		case !ok:
			return nil
		case k.Role == store.RoleView:
			failField(w, "tools", "a view key calls no tool: it has no tool set to change")
			refused = true
			return errors.New("refused")
		case k.Kind == store.KeyApp && string(raw) == "null":
			k.Tools = tools.SetFull
			return nil
		}
		set, ok := toolSet(w, id, raw)
		if !ok {
			refused = true
			return errors.New("refused")
		}
		k.Tools = set
		return nil
	})
	switch {
	case refused:
		return
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "no such key")
		return
	case err != nil:
		failWith(w, err)
		return
	}
	if changesEnd {
		s.retimeKey(k.ID)
	}
	if !k.CDP {
		s.endDoors(k.ID)
	}
	s.Changed()
	writeJSON(w, http.StatusOK, keyOut(k))
}

// A key's kind and workspace never change, so this may be read before the change, outside its
// transaction (the store has one connection).
func (s *Server) keyFor(w http.ResponseWriter, id who, keyID string) (store.Key, bool) {
	if !id.app() {
		return store.Key{}, true
	}
	k, err := s.Store.Key(keyID)
	if err != nil || k.Kind != store.KeyWorkspace || !id.may(k.WorkspaceID) {
		fail(w, http.StatusNotFound, "not_found", "no such key")
		return store.Key{}, false
	}
	return k, true
}

type rotateIn struct {
	Grace json.RawMessage `json:"grace"`
}

// rotateKey gives a key a new secret, shown once; the one it had works for a grace (keys.RotateGrace
// unless the body asks, at most keys.RotateMaxGrace, "0s" for none).
func (s *Server) rotateKey(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var in rotateIn
	if r.ContentLength != 0 && !body(w, r, &in) {
		return
	}
	grace := keys.RotateGrace
	if len(in.Grace) > 0 && string(in.Grace) != "null" {
		var ok bool
		if grace, ok = graceOf(in.Grace); !ok {
			failField(w, "grace", "a time from 0s to "+settings.Duration(keys.RotateMaxGrace).String()+", as \"1h\"")
			return
		}
	}
	id := caller(r)
	if _, ok := s.keyFor(w, id, r.PathValue("id")); !ok {
		return
	}
	k, secret, err := keys.Rotate(s.Store, r.PathValue("id"), grace, s.clock().Now())
	if errors.Is(err, store.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "no such key")
		return
	}
	if err != nil {
		failWith(w, err)
		return
	}
	s.retimeKey(k.ID)
	s.Changed()
	writeJSON(w, http.StatusOK, madeKeyJSON{Key: keyOut(k), Secret: secret})
}

var zeroSpan = regexp.MustCompile(`^0+(s|m|h|d)$`)

// graceOf reads a rotation's grace: a whole number with s, m, h or d, from none (any zero, "0s" or
// "0h") to keys.RotateMaxGrace. "never" is no grace of a rotation, and refused.
func graceOf(raw json.RawMessage) (time.Duration, bool) {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return 0, false
	}
	if zeroSpan.MatchString(text) {
		return 0, true
	}
	var d settings.Duration
	if json.Unmarshal(raw, &d) != nil || d <= 0 || time.Duration(d) > keys.RotateMaxGrace {
		return 0, false
	}
	return time.Duration(d), true
}

func roleOf(w http.ResponseWriter, raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return store.RoleControl, true
	}
	var role string
	if json.Unmarshal(raw, &role) != nil || role != store.RoleControl && role != store.RoleView {
		failField(w, "role", `"control" or "view"`)
		return "", false
	}
	return role, true
}

func (s *Server) expiry(w http.ResponseWriter, raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, true
	}
	var at int64
	if json.Unmarshal(raw, &at) != nil || at < 0 || at > 0 && at <= s.clock().Now().UnixMilli() {
		failField(w, "expiresAt", "a time after now in Unix milliseconds, or 0 or null for none")
		return 0, false
	}
	return at, true
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.keyFor(w, caller(r), id); !ok {
		return
	}
	closing := r.URL.Query().Get("closeSessions") == "1"
	k, err := s.revoke(id)
	if err != nil {
		failWith(w, err)
		return
	}
	var closeErr error
	if closing {
		closeErr = s.closeKeySessions(r, k)
	}
	s.Changed()
	if closeErr != nil {
		failWith(w, fmt.Errorf("key %s is revoked, but not every session it held could be closed: %w", k.ID, closeErr))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// It lists twice: a call already past the guard may open a session after the first list.
func (s *Server) closeKeySessions(r *http.Request, k store.Key) error {
	id := caller(r)
	var first error
	for range 2 {
		open, err := s.Store.OpenSessions(k.WorkspaceID)
		if err != nil {
			return err
		}
		for _, x := range open {
			if x.KeyID != k.ID {
				continue
			}
			c := id.caller(x.WorkspaceID)
			by, err := s.Tools.Actor(c)
			if err == nil {
				s.Host.Release(x.WorkspaceID, by, x.ID)
				err = s.Host.CloseBy(id.scope(), x.ID, false, "its key "+k.ID+" was revoked by "+c.String(), by)
			}
			if err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

type openIn struct {
	Profile string          `json:"profile"`
	Name    string          `json:"name"`
	URL     string          `json:"url"`
	Light   json.RawMessage `json:"light" doc:"the session's own light setting: {images, media, fonts, block}, each optional"`
	Fork    bool            `json:"fork" doc:"with profile: a new ephemeral session with a copy of that profile's logins; never written back"`
}

func (s *Server) openSession(w http.ResponseWriter, r *http.Request) {
	var in openIn
	if !body(w, r, &in) {
		return
	}
	id := caller(r)
	ws, err := s.Store.Workspace(r.PathValue("ws"))
	if err != nil || !id.may(ws.ID) {
		fail(w, http.StatusNotFound, "not_found", "no such workspace")
		return
	}
	var light settings.LightSet
	if len(in.Light) > 0 && string(in.Light) != "null" {
		if light, err = settings.ParseLightSet(in.Light); err != nil {
			var bad *settings.Error
			if errors.As(err, &bad) {
				failField(w, bad.Field, bad.Want)
				return
			}
			fail(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
	}
	c := id.caller(ws.ID)
	by, err := s.Tools.Actor(c)
	if err != nil {
		failWith(w, err)
		return
	}
	o, err := s.Host.Open(r.Context(), host.OpenRequest{
		WorkspaceID: ws.ID, KeyID: c.KeyID, Client: c.Client, Agent: by.Agent, ProjectID: by.ProjectID,
		Profile: strings.TrimSpace(in.Profile), Name: strings.TrimSpace(in.Name), New: true, Fork: in.Fork,
	})
	x := o.Session
	if err != nil {
		failWith(w, err)
		return
	}
	if light.Set() {
		if err := s.Host.SetLight(host.InWorkspace(ws.ID), x.ID, light); err != nil {
			failWith(w, err)
			return
		}
		x.Light = light.Marshal()
	}
	if in.URL != "" {
		args, _ := json.Marshal(map[string]string{"url": in.URL, "session": x.ID})
		nav := c
		nav.Tools = tools.SetFull
		res, err := s.Tools.Call(r.Context(), nav, "browser_navigate", args)
		if err == nil && res.IsError {
			by, _ := s.Tools.Actor(c)
			_ = s.Host.CloseBy(host.InWorkspace(ws.ID), x.ID, false, "its first address did not open", by)
			fail(w, http.StatusUnprocessableEntity, "navigate_failed", res.Text)
			return
		}
		if fresh, err := s.Store.Session(x.ID); err == nil {
			x = fresh
		}
	}
	writeJSON(w, http.StatusCreated, s.sessionOut(x, newNames()))
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) (store.Session, bool) {
	x, err := s.Host.Session(caller(r).scope(), r.PathValue("id"))
	if errors.Is(err, host.ErrNoSession) {
		fail(w, http.StatusNotFound, "not_found", "no such session")
		return store.Session{}, false
	}
	if err != nil {
		failWith(w, err)
		return store.Session{}, false
	}
	return x, true
}

func (s *Server) closeSession(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	keep := r.URL.Query().Get("keep") == "1"
	c := caller(r).caller(x.WorkspaceID)
	by, err := s.Tools.Actor(c)
	if err != nil {
		failWith(w, err)
		return
	}
	s.Host.Release(x.WorkspaceID, by, x.ID)
	if err := s.Host.CloseBy(caller(r).scope(), x.ID, keep, "closed by "+c.String(), by); err != nil {
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type sessionPatch struct {
	Control string `json:"control" doc:"both, you or agent"`
}

func (s *Server) patchSession(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	var in map[string]json.RawMessage
	if !body(w, r, &in) {
		return
	}
	for member := range in {
		if member != "control" {
			failField(w, member, `no such member: a change takes "control"`)
			return
		}
	}
	raw, ok := in["control"]
	if !ok {
		failField(w, "control", `"both", "you" or "agent"`)
		return
	}
	var mode string
	if json.Unmarshal(raw, &mode) != nil || !host.ValidControl(mode) {
		failField(w, "control", `"both", "you" or "agent"`)
		return
	}
	if err := s.Host.SetControl(caller(r).scope(), x.ID, mode); err != nil {
		failWith(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.sessionOut(x, newNames()))
}

func (s *Server) handoffDone(w http.ResponseWriter, r *http.Request) {
	s.endHandoff(w, r, host.HandoffDone)
}

func (s *Server) handoffCancel(w http.ResponseWriter, r *http.Request) {
	s.endHandoff(w, r, host.HandoffCancelled)
}

func (s *Server) endHandoff(w http.ResponseWriter, r *http.Request, how string) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	if err := s.Host.EndHandoff(caller(r).scope(), x.ID, how); err != nil {
		if errors.Is(err, host.ErrNoHandoff) {
			fail(w, http.StatusNotFound, "not_found", "no hand-off is open on this session")
			return
		}
		failWith(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type toolJSON struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"`
	ReadOnly    bool            `json:"readOnly"`
}

type toolsJSON struct {
	Tools []toolJSON `json:"tools"`
}

func (s *Server) listTools(w http.ResponseWriter, r *http.Request) {
	out := []toolJSON{}
	for _, t := range s.Tools.Of(caller(r).caller("").Tools) {
		out = append(out, toolJSON{Name: t.Name, Title: t.Title, Description: t.Description, Schema: t.Schema, ReadOnly: t.ReadOnly})
	}
	writeJSON(w, http.StatusOK, toolsJSON{Tools: out})
}

func (s *Server) callTool(w http.ResponseWriter, r *http.Request) {
	x, ok := s.session(w, r)
	if !ok {
		return
	}
	args := map[string]any{}
	limit := int64(1 << 20)
	if tools.LargeBody(r.PathValue("name")) {
		limit = tools.MaxBody
	}
	if r.ContentLength != 0 && !bodyOf(w, r, &args, limit) {
		return
	}
	args["session"] = x.ID
	raw, _ := json.Marshal(args)
	res, err := s.Tools.Call(r.Context(), caller(r).caller(x.WorkspaceID), r.PathValue("name"), raw)
	switch {
	case errors.Is(err, tools.ErrUnknown):
		fail(w, http.StatusNotFound, "not_found", err.Error())
		return
	case errors.Is(err, tools.ErrNotInSet):
		fail(w, http.StatusForbidden, "not_in_tool_set", err.Error())
		return
	case errors.Is(err, tools.ErrViewRole):
		fail(w, http.StatusForbidden, "view_role", err.Error())
		return
	case res == nil:
		failWith(w, err)
		return
	}
	out := toolResultJSON{Text: res.Text, IsError: res.IsError}
	if res.Image != nil {
		out.Image = &imageJSON{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString(res.Image)}
	}
	for _, img := range res.Images {
		out.Images = append(out.Images, imageJSON{Mime: "image/jpeg", Data: base64.StdEncoding.EncodeToString(img)})
	}
	w.Header().Set("Server-Timing", serverTiming(res.Total, res.Browser))
	writeJSON(w, http.StatusOK, out)
}

func serverTiming(total, browser time.Duration) string {
	browser = min(max(browser, 0), total)
	ms := func(d time.Duration) string {
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 2, 64)
	}
	return "daemon;dur=" + ms(total-browser) + ", browser;dur=" + ms(browser)
}

const goneWait = 15 * time.Second

func (s *Server) closedAfterGone(ctx context.Context, id string) bool {
	deadline := time.Now().Add(goneWait)
	for {
		x, err := s.Store.Session(id)
		if err != nil {
			return errors.Is(err, store.ErrNotFound)
		}
		if x.State != store.StateLive && x.State != store.StateStarting {
			return x.State == store.StateClosed
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// It keeps only the newest frame: a viewer that is slow gets fewer pictures, never old ones.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	id := caller(r)
	ended, release, err := s.hold(id)
	if err != nil {
		failHold(w, err)
		return
	}
	defer release()
	// A view token is of this one session: viewSocketAuth checked it.
	sc := id.scope()
	if id.view.ID != "" {
		sc = host.Everywhere()
	}
	x, err := s.Host.Session(sc, r.PathValue("id"))
	ok := err == nil && id.sees(x)
	challenge, valid := socketChallenge(w, r)
	if !valid {
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	// Before anything else on the socket: the page sends the owner's input on it only after the proof.
	if !s.proveOnSocket(r.Context(), conn, r, challenge) {
		return
	}
	if !ok || x.State == store.StateClosed {
		conn.Close(closeGone, "no such session")
		return
	}
	width, _ := strconv.Atoi(r.URL.Query().Get("width"))
	width = min(max(width, 160), 1920)

	var mu sync.Mutex
	var latest []byte
	var latestTab string
	var latestTaken func()
	var shown shownTab
	wake := make(chan struct{}, 1)
	// A view key watches the same way: a board of view keys must not keep sessions live and fill maxLive.
	// The socket sets the pace: the browser is told a frame was taken when it is written here, or when a
	// newer one took its place (the viewer was too slow for it).
	stop, gone, err := s.Host.WatchTabFrames(sc, x.ID, width, id.view.ID == "" && !id.viewer(), func(tab string, jpeg []byte, taken func()) {
		mu.Lock()
		dropped := latestTaken
		latest, latestTab, latestTaken = jpeg, tab, taken
		mu.Unlock()
		if dropped != nil {
			dropped()
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	if err != nil {
		conn.Close(closeNotLive, "the session is not live")
		return
	}
	defer stop()
	// They are queued where the act does not wait, and written before any picture.
	var aims *aimOut
	if r.URL.Query().Get("aim") == "1" && id.owner && id.view.ID == "" {
		aims = newAimOut()
	}
	ctx := s.readLive(conn, r, id, x.ID, ended, &shown, aims)
	if r.URL.Query().Get("tabs") == "1" && id.owner && id.view.ID == "" {
		go s.sendTabs(ctx, conn, x.ID)
	}
	if aims != nil {
		stopAims, err1 := s.Host.WatchAims(sc, x.ID, aims.aim)
		stopRefs, err2 := s.Host.WatchRefs(sc, x.ID, aims.snapshotted)
		if err1 != nil || err2 != nil {
			conn.Close(closeNotLive, "the session is not live")
			return
		}
		defer stopAims()
		defer stopRefs()
		go aims.run(ctx, conn)
		go aims.readRefs(ctx)
		if r.URL.Query().Get("refs") == "1" {
			aims.setRefs(true, func() *page.Page {
				p, _ := s.Host.SelectedPage(sc, x.ID)
				return p
			})
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-gone:
			// A session that closed says so, so that a page shows it ended and does not wait for it to wake.
			if s.closedAfterGone(ctx, x.ID) {
				conn.Close(closeGone, "the session is closed")
				return
			}
			conn.Close(closeNotLive, "the session is not live any more")
			return
		case <-ended:
			conn.Close(closeSignedOut, "signed out")
			return
		case <-wake:
		}
		mu.Lock()
		frame, tab, taken := latest, latestTab, latestTaken
		latest, latestTaken = nil, nil
		mu.Unlock()
		if frame == nil {
			continue
		}
		if aims != nil && !aims.flush(ctx, conn) {
			taken()
			return
		}
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := conn.Write(wctx, websocket.MessageBinary, frame)
		cancel()
		taken()
		if err != nil {
			return
		}
		shown.set(tab)
	}
}
