// Package connecttest is a fake connect.System: a machine with files, a Claude Code that keeps its MCP
// servers in memory, WSL distros, and a bridge that lists tools when its key file holds a key.
package connecttest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/connect"
)

type Distro struct {
	Name       string
	Running    bool
	Claude     string // its path, "" for none
	Interop    bool
	Networking string
	Config     []byte // its .claude.json, nil for none
	Unreadable bool   // its .claude.json is there and cannot be read
	Skill      []byte // its skills/durablebrowsers/SKILL.md, nil for none
}

type Fake struct {
	mu      sync.Mutex
	HomeDir string
	Env     map[string]string
	Files   map[string][]byte
	Private map[string]bool
	// Claude is the path of Claude Code on this machine, "" for none.
	Claude  string
	Distros []*Distro
	Default string
	// Tools is how many tools the bridge lists.
	Tools int
	// FailAdd makes `claude mcp add` fail.
	FailAdd bool
	// Ran is every command line run, the bridge's too.
	Ran [][]string
	// LastEnv is the variables the last bridge was started with, besides the daemon's own.
	LastEnv []string
}

// New is a Windows-like machine with Claude Code in its home folder and no distro.
func New(home string) *Fake {
	f := &Fake{HomeDir: home, Env: map[string]string{}, Files: map[string][]byte{}, Private: map[string]bool{}, Tools: 12}
	f.Claude = filepath.Join(home, ".local", "bin", "claude.exe")
	f.Files[f.Claude] = []byte("binary")
	return f
}

func (f *Fake) configFile() string {
	if d := f.Env["CLAUDE_CONFIG_DIR"]; d != "" {
		return filepath.Join(d, ".claude.json")
	}
	return filepath.Join(f.HomeDir, ".claude.json")
}

// Servers are the MCP servers Claude Code of this machine has.
func (f *Fake) Servers() map[string]json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return servers(f.Files[f.configFile()])
}

func servers(config []byte) map[string]json.RawMessage {
	var cfg struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	_ = json.Unmarshal(config, &cfg)
	if cfg.Servers == nil {
		cfg.Servers = map[string]json.RawMessage{}
	}
	return cfg.Servers
}

func (f *Fake) distro(name string) *Distro {
	for _, d := range f.Distros {
		if d.Name == name {
			return d
		}
	}
	return nil
}

func (f *Fake) Run(ctx context.Context, c connect.Cmd) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Ran = append(f.Ran, append([]string{c.Name}, c.Args...))
	switch {
	case c.Name == "wsl.exe":
		return f.wsl(c)
	case c.Name == f.Claude && f.Claude != "":
		config := f.Files[f.configFile()]
		out, err := f.claude(&config, c.Args)
		f.Files[f.configFile()] = config
		return out, err
	}
	return nil, fmt.Errorf("%s: not found", c.Name)
}

func (f *Fake) wsl(c connect.Cmd) ([]byte, error) {
	a := c.Args
	var names []string
	switch strings.Join(a, " ") {
	case "-l -q":
		for _, d := range f.Distros {
			names = append(names, d.Name)
		}
		return []byte(strings.Join(names, "\n") + "\n"), nil
	case "-l --running -q":
		for _, d := range f.Distros {
			if d.Running {
				names = append(names, d.Name)
			}
		}
		return []byte(strings.Join(names, "\n") + "\n"), nil
	case "-l -v":
		out := "  NAME      STATE           VERSION\n"
		for _, d := range f.Distros {
			mark := " "
			if d.Name == f.Default {
				mark = "*"
			}
			out += mark + " " + d.Name + "    Running    2\n"
		}
		return []byte(out), nil
	}
	if len(a) < 6 || a[0] != "-d" || a[2] != "--cd" || a[4] != "--exec" {
		return nil, errors.New("wsl.exe: not a call the fake knows: " + strings.Join(a, " "))
	}
	d := f.distro(a[1])
	if d == nil {
		return nil, errors.New("wsl.exe: there is no distribution with the supplied name")
	}
	d.Running = true
	prog, rest := a[5], a[6:]
	switch {
	case prog == "sh" && len(rest) == 2 && rest[0] == "-c":
		return f.script(d, rest[1], c.Stdin)
	case prog == "wslpath":
		p := rest[len(rest)-1]
		return []byte("/mnt/" + strings.ToLower(p[:1]) + strings.ReplaceAll(p[2:], `\`, "/") + "\n"), nil
	case prog == d.Claude && d.Claude != "":
		return f.claude(&d.Config, rest)
	}
	return nil, errors.New(prog + ": not found")
}

func (f *Fake) script(d *Distro, body string, stdin []byte) ([]byte, error) {
	ours := func() bool { return d.Skill != nil && strings.Contains(string(d.Skill), "durablebrowsers-skill: ours") }
	first, _, _ := strings.Cut(body, "\n")
	switch first {
	case "# probe":
		var b strings.Builder
		fmt.Fprintf(&b, "motd from a login shell\n@@claude=%s\n", d.Claude)
		if d.Claude != "" {
			b.WriteString("@@version=2.1.337 (Claude Code)\n")
		}
		interop := "0"
		if d.Interop {
			interop = "1"
		}
		fmt.Fprintf(&b, "@@networking=%s\n@@interop=%s\n", d.Networking, interop)
		switch {
		case d.Skill == nil:
			b.WriteString("@@skill=none\n")
		case ours():
			b.WriteString("@@skill=ours\n")
		default:
			b.WriteString("@@skill=other\n")
		}
		switch {
		case d.Unreadable:
			b.WriteString("@@config=unreadable\n")
		case d.Config == nil:
			b.WriteString("@@config=none\n")
		default:
			b.WriteString("@@config\n")
			b.Write(d.Config)
		}
		return []byte(b.String()), nil
	case "# skill write":
		if d.Skill != nil && !ours() {
			return []byte("other\n"), nil
		}
		d.Skill = slices.Clone(stdin)
		return []byte("written\n"), nil
	case "# skill remove":
		switch {
		case d.Skill == nil:
			return []byte("none\n"), nil
		case !ours():
			return []byte("other\n"), nil
		}
		d.Skill = nil
		return []byte("removed\n"), nil
	}
	return nil, errors.New("sh: a script the fake does not know")
}

// claude is `claude` on a config file's bytes.
func (f *Fake) claude(config *[]byte, args []string) ([]byte, error) {
	all := servers(*config)
	save := func() {
		var cfg map[string]any
		_ = json.Unmarshal(*config, &cfg)
		if cfg == nil {
			cfg = map[string]any{"numStartups": 3}
		}
		cfg["mcpServers"] = all
		*config, _ = json.Marshal(cfg)
	}
	switch {
	case len(args) == 1 && args[0] == "--version":
		return []byte("2.1.337 (Claude Code)\n"), nil
	case len(args) == 5 && strings.Join(args[:4], " ") == "mcp remove --scope user":
		if _, ok := all[args[4]]; !ok {
			return nil, errors.New("claude: exit status 1: No MCP server found with name: " + args[4])
		}
		delete(all, args[4])
		save()
		return []byte("Removed\n"), nil
	case len(args) > 5 && strings.Join(args[:4], " ") == "mcp add --scope user":
		if f.FailAdd {
			return nil, errors.New("claude: exit status 1: it failed as asked")
		}
		name := args[4]
		if _, ok := all[name]; ok {
			return nil, errors.New("claude: exit status 1: MCP server " + name + " already exists in user config")
		}
		env := map[string]string{}
		rest := args[5:]
		for len(rest) >= 2 && rest[0] == "--env" {
			k, v, _ := strings.Cut(rest[1], "=")
			env[k] = v
			rest = rest[2:]
		}
		if len(rest) < 2 || rest[0] != "--" {
			return nil, errors.New("claude: exit status 1: no command")
		}
		entry, _ := json.Marshal(map[string]any{"type": "stdio", "command": rest[1], "args": rest[2:], "env": env})
		all[name] = entry
		save()
		return []byte("Added stdio MCP server " + name + "\n"), nil
	}
	return nil, errors.New("claude: a call the fake does not know: " + strings.Join(args, " "))
}

// Transport is the bridge: it answers with Tools tools when the key file it is given holds a key.
func (f *Fake) Transport(ctx context.Context, c connect.Cmd) (mcp.Transport, func() string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Ran = append(f.Ran, append([]string{c.Name}, c.Args...))
	f.LastEnv = slices.Clone(c.Env)
	env := map[string]string{}
	for _, kv := range c.Env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	file := env["DURABLEBROWSERS_KEY_FILE"]
	// wsl.exe hands a variable to the distro only when the Windows side's WSLENV names it.
	if c.Name == "wsl.exe" && !slices.Contains(strings.Split(env["WSLENV"], ":"), "DURABLEBROWSERS_KEY_FILE") {
		file = ""
	}
	if !strings.HasPrefix(string(f.Files[file]), "dbk_") {
		return nil, nil, errors.New("exit status 1: the key file: not found")
	}
	srv := mcp.NewServer(&mcp.Implementation{Name: "durablebrowsers", Version: "test"}, nil)
	for i := range f.Tools {
		srv.AddTool(&mcp.Tool{Name: fmt.Sprintf("browser_%d", i), InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			})
	}
	client, server := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.WithoutCancel(ctx), server, nil); err != nil {
		return nil, nil, err
	}
	return client, func() string { return "" }, nil
}

func (f *Fake) ReadFile(path string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, ok := f.Files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return slices.Clone(data), nil
}

func (f *Fake) WriteFile(path string, data []byte, private bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Files[path] = slices.Clone(data)
	f.Private[path] = private
	return nil
}

func (f *Fake) Remove(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.Files, path)
	return nil
}

func (f *Fake) Exists(path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.Files[path]
	return ok
}

func (f *Fake) LookPath(name string) (string, error) {
	return "", errors.New(name + ": not on the PATH")
}

func (f *Fake) Getenv(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Env[name]
}

func (f *Fake) Home() string   { return f.HomeDir }
func (f *Fake) Now() time.Time { return time.Now() }

// CommandLines is every command line run, as one text, for a test that looks for a secret in it.
func (f *Fake) CommandLines() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, r := range f.Ran {
		b.WriteString(strings.Join(r, " ") + "\n")
	}
	return b.String()
}
