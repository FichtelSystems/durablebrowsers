// Package connect sets Claude Code up to reach this daemon: on Windows, in each WSL distro, or on the
// daemon's own machine. It finds Claude Code there, writes the key file, runs `claude mcp add`, writes
// the skill and checks the line by speaking MCP to it. It knows no HTTP and no store: its caller makes
// and revokes the keys.
package connect

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

// Server is the name of the MCP server in Claude Code.
const Server = "durablebrowsers"

const (
	keyFileEnv = "DURABLEBROWSERS_KEY_FILE"
	probeWait  = 10 * time.Second
	runWait    = 30 * time.Second
	checkWait  = 30 * time.Second
)

const (
	KindWindows = "windows"
	KindWSL     = "wsl"
	KindLocal   = "local"
)

const (
	StateNone  = "none"
	StateOurs  = "ours"
	StateOther = "other"
)

var ErrNoTarget = errors.New("no such target")

type Target struct {
	ID            string  `json:"id" doc:"windows, local or wsl:<Distro>"`
	Kind          string  `json:"kind" doc:"windows, wsl or local"`
	Name          string  `json:"name"`
	Distro        string  `json:"distro,omitempty"`
	DefaultDistro *bool   `json:"defaultDistro,omitempty" doc:"wsl only: the distro wsl starts by default"`
	Running       *bool   `json:"running,omitempty" doc:"wsl only: the distro runs now; probing a stopped one starts it"`
	Probed        bool    `json:"probed" doc:"false: claude, wsl and setup are not known yet"`
	Claude        *Claude `json:"claude" doc:"null when not probed"`
	WSL           *WSL    `json:"wsl,omitempty"`
	Setup         *Setup  `json:"setup" doc:"null when not probed"`
	Problem       string  `json:"problem" doc:"why the automatic setup cannot run here, with what to do; empty when it can"`
	Label         string  `json:"label" doc:"the client label a setup gives"`

	// What a probe found that the answer does not show.
	entry *entry
	skill string // StateNone, StateOurs or StateOther
	// unread: Claude Code's config could not be read, so whether it has a line is not known.
	unread error
	// clash names another distro whose label, and so key file, is the same.
	clash string
}

// Refusal is the failed step that keeps a setup of a probed target from starting; false when it may
// start. replace allows the removal of an earlier line that a failed setup could not put back.
func Refusal(t Target, replace bool) (Step, bool) {
	switch {
	case t.Problem != "":
		return Step{Name: "claude", Detail: t.Problem}, true
	case t.entry != nil && !t.entry.restorable() && !replace:
		return Step{Name: "remove", Detail: "Claude Code has a line of " + Server + " that a setup would remove and could not put back if a later step failed (" +
			t.entry.display() + "): nothing was changed; set up with replace to replace it"}, true
	}
	return Step{}, false
}

// Clash names the distro that shares a target's key file, "" for none.
func Clash(t Target) string { return t.clash }

type Claude struct {
	Found   bool   `json:"found"`
	Path    string `json:"path"`
	Version string `json:"version"`
}

type WSL struct {
	Networking string `json:"networking" doc:"nat, mirrored, virtioproxy, none or empty"`
	Interop    bool   `json:"interop"`
}

type Setup struct {
	State     string `json:"state" doc:"none: Claude Code has no MCP server durablebrowsers; ours: the line this daemon wrote; other: one it did not write"`
	KeyID     string `json:"keyId"`
	KeyName   string `json:"keyName"`
	Workspace string `json:"workspace"`
	KeyAlive  bool   `json:"keyAlive"`
	KeyFile   string `json:"keyFile"`
	Skill     bool   `json:"skill" doc:"the durablebrowsers skill is in Claude Code's skills folder there"`
	Command   string `json:"command" doc:"the configured line as one display string; never a secret"`
}

type Step struct {
	Name   string `json:"name" doc:"key, key file, remove, claude, skill, check or old key"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type Check struct {
	OK     bool   `json:"ok"`
	Tools  int    `json:"tools"`
	MS     int64  `json:"ms"`
	Detail string `json:"detail"`
	Skill  string `json:"skill" doc:"none, ours or other: the skill durablebrowsers in Claude Code's skills folder there; empty when there is no line"`
}

type Config struct {
	System System
	// Windows: the targets are Windows and the WSL distros; otherwise this machine alone.
	Windows bool
	// Exe is the daemon's binary, which the line runs as the stdio bridge.
	Exe            string
	DataDir        string
	DefaultDataDir string
}

type Connector struct {
	cfg  Config
	mu   sync.Mutex
	busy map[string]bool
}

func New(cfg Config) *Connector { return &Connector{cfg: cfg, busy: map[string]bool{}} }

// Hold takes a target for one setup or removal; false while another holds it.
func (c *Connector) Hold(id string) (release func(), ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy[id] {
		return nil, false
	}
	c.busy[id] = true
	return func() {
		c.mu.Lock()
		delete(c.busy, id)
		c.mu.Unlock()
	}, true
}

// Targets lists every target and probes all but the WSL distros that are stopped.
func (c *Connector) Targets(ctx context.Context) []Target {
	all := []Target{c.machine()}
	if c.cfg.Windows {
		all = append(all, c.distros(ctx)...)
	}
	var wg sync.WaitGroup
	for i := range all {
		if all[i].Running != nil && !*all[i].Running {
			continue
		}
		wg.Go(func() { all[i] = c.Probe(ctx, all[i]) })
	}
	wg.Wait()
	return all
}

// Find is the target of an id, not probed; a distro only when wsl.exe lists it.
func (c *Connector) Find(ctx context.Context, id string) (Target, error) {
	if m := c.machine(); id == m.ID {
		return m, nil
	}
	distro, ok := strings.CutPrefix(id, "wsl:")
	if !ok || !c.cfg.Windows || distro == "" {
		return Target{}, ErrNoTarget
	}
	for _, t := range c.distros(ctx) {
		if t.Distro == distro {
			return t, nil
		}
	}
	return Target{}, ErrNoTarget
}

func (c *Connector) machine() Target {
	if c.cfg.Windows {
		return Target{ID: KindWindows, Kind: KindWindows, Name: "Windows", Label: "claude-code"}
	}
	return Target{ID: KindLocal, Kind: KindLocal, Name: "This machine", Label: "claude-code"}
}

// Probe finds Claude Code in a target, its line of durablebrowsers and the skill.
func (c *Connector) Probe(ctx context.Context, t Target) Target {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	t.Probed, t.Problem, t.entry, t.skill, t.unread = true, "", nil, StateNone, nil
	if t.Kind == KindWSL {
		c.probeWSL(ctx, &t)
	} else {
		c.probeMachine(ctx, &t)
	}
	switch {
	case t.clash != "":
		t.Problem = t.Distro + " and " + t.clash + " would share the client label " + t.Label + " and its key file: rename one of them (wsl --export and --import), then look again."
	case t.unread != nil && t.Problem == "":
		t.Problem = "Claude Code's config there could not be read, so it is not known whether it has a line of " + Server + ": " + t.unread.Error()
	}
	if t.Running != nil {
		on := true
		t.Running = &on
	}
	return t
}

// KeyFile is where a target's key lives; on Windows also for a distro, whose bridge is the Windows binary.
func (c *Connector) KeyFile(t Target) string {
	return filepath.Join(c.cfg.DataDir, "clients", t.Label+".key")
}

// KeyName is the name of the key a setup makes.
func KeyName(t Target) string {
	switch t.Kind {
	case KindWindows:
		return "Claude Code on Windows"
	case KindWSL:
		return "Claude Code in WSL (" + t.Distro + ")"
	}
	return "Claude Code on this machine"
}

// state fills t.Setup from what the probe read; unread is why the config could not be read.
func (c *Connector) state(t *Target, e *entry, unread error, skill string) {
	t.entry, t.skill, t.unread = e, skill, unread
	s := &Setup{State: StateNone, Skill: skill == StateOurs}
	if e != nil {
		s.State = StateOther
		s.Command = e.display()
		if samePath(e.Env[keyFileEnv], c.KeyFile(*t)) {
			s.State = StateOurs
		}
	}
	if s.State == StateOurs {
		s.KeyFile = c.KeyFile(*t)
		s.KeyID = c.keyIDIn(s.KeyFile)
	}
	t.Setup = s
}

// keyIDIn is the id of the key a key file holds, "" for none.
func (c *Connector) keyIDIn(file string) string {
	data, err := c.cfg.System.ReadFile(file)
	if err != nil {
		return ""
	}
	id, _ := keys.IDOf(string(data))
	return id
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	norm := func(p string) string { return strings.ToLower(strings.ReplaceAll(filepath.Clean(p), `/`, `\`)) }
	return norm(a) == norm(b)
}

// label is a distro's client label: lower case, a dash for whatever is not a letter or a digit.
func label(distro string) string {
	b := []byte(strings.ToLower(distro))
	for i, ch := range b {
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			b[i] = '-'
		}
	}
	return "claude-code-wsl-" + string(b)
}
