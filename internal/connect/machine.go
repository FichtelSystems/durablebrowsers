package connect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The daemon's own machine: Windows or the local one. Claude Code keeps its config in
// ${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json and its skills in ${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills.

func (c *Connector) configFile() string {
	if dir := c.cfg.System.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, ".claude.json")
	}
	return filepath.Join(c.cfg.System.Home(), ".claude.json")
}

func (c *Connector) skillFile() string {
	dir := c.cfg.System.Getenv("CLAUDE_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(c.cfg.System.Home(), ".claude")
	}
	return filepath.Join(dir, "skills", Server, "SKILL.md")
}

func (c *Connector) probeMachine(ctx context.Context, t *Target) {
	sys := c.cfg.System
	t.Claude = &Claude{}
	if path := c.findClaude(); path != "" {
		t.Claude.Found, t.Claude.Path = true, path
		if out, err := sys.Run(ctx, Cmd{Name: path, Args: []string{"--version"}}); err == nil {
			t.Claude.Version = version(out)
		}
	} else {
		t.Problem = "Claude Code was not found here: install it (https://claude.com/claude-code), then look again."
	}
	var e *entry
	data, unread := sys.ReadFile(c.configFile())
	switch {
	case errors.Is(unread, os.ErrNotExist):
		unread = nil
	case unread == nil:
		e, unread = entryOf(data)
	}
	skill := StateNone
	if data, err := sys.ReadFile(c.skillFile()); err == nil {
		skill = StateOther
		if bytes.Contains(data, []byte(skillMark)) {
			skill = StateOurs
		}
	}
	c.state(t, e, unread, skill)
}

// findClaude looks in the places the installers use before the PATH: the daemon's PATH is the one of
// its start, which may be older than Claude Code.
func (c *Connector) findClaude() string {
	sys := c.cfg.System
	home := sys.Home()
	var places []string
	if c.cfg.Windows {
		places = append(places, filepath.Join(home, ".local", "bin", "claude.exe"))
	} else {
		places = append(places, filepath.Join(home, ".local", "bin", "claude"), filepath.Join(home, ".claude", "local", "claude"))
	}
	for _, p := range places {
		if sys.Exists(p) {
			return p
		}
	}
	if p, err := sys.LookPath("claude"); err == nil {
		return p
	}
	if appData := sys.Getenv("APPDATA"); c.cfg.Windows && appData != "" {
		if p := filepath.Join(appData, "npm", "claude.cmd"); sys.Exists(p) {
			return p
		}
	}
	return ""
}

// version is the first word of `claude --version`: "2.1.337 (Claude Code)".
func version(out []byte) string {
	f := strings.Fields(text(out))
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// entry is the line of durablebrowsers in Claude Code's config.
type entry struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
}

// entryOf reads the line of durablebrowsers out of Claude Code's config; nil for none, an error when
// the config is not JSON. An empty file is a config without lines.
func entryOf(config []byte) (*entry, error) {
	if len(bytes.TrimSpace(config)) == 0 {
		return nil, nil
	}
	var cfg struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, errors.New(".claude.json is not JSON: " + err.Error())
	}
	raw, ok := cfg.Servers[Server]
	if !ok {
		return nil, nil
	}
	var e entry
	if json.Unmarshal(raw, &e) != nil {
		return &entry{Type: "unknown"}, nil
	}
	return &e, nil
}

func (e *entry) stdio() bool { return e.Command != "" && (e.Type == "" || e.Type == "stdio") }

// restorable says whether a failed setup can put the line back: a program whose line holds nothing that
// may be a secret, which would go on a command line.
func (e *entry) restorable() bool { return e.stdio() && e.plain() }

// plain says whether a line holds nothing that may be a secret: only the variables a line of ours sets.
func (e *entry) plain() bool {
	for k := range e.Env {
		if k != keyFileEnv && k != "WSLENV" {
			return false
		}
	}
	return !slices.ContainsFunc(e.Args, secretLike)
}

func secretLike(s string) bool {
	return strings.Contains(s, "dbk_") || strings.Contains(strings.ToLower(s), "bearer")
}

// display is the line as one string, with the value of any variable but ours hidden.
func (e *entry) display() string {
	if !e.stdio() {
		if e.URL != "" {
			return e.URL
		}
		return "(" + e.Type + ")"
	}
	var words []string
	keys := make([]string, 0, len(e.Env))
	for k := range e.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v := e.Env[k]
		if k != keyFileEnv && k != "WSLENV" || secretLike(v) {
			v = "***"
		}
		words = append(words, k+"="+v)
	}
	words = append(words, e.Command)
	for _, a := range e.Args {
		if secretLike(a) {
			a = "***"
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}
