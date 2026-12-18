package connect

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Check runs the line Claude Code has in a target the way Claude Code would, and asks it for its tools.
// It opens no browser. t is probed.
func (c *Connector) Check(ctx context.Context, t Target) Check {
	if t.Problem != "" && t.entry == nil {
		return Check{Detail: t.Problem}
	}
	return c.check(ctx, t)
}

func (c *Connector) check(ctx context.Context, t Target) Check {
	chk := c.runLine(ctx, t)
	if t.entry != nil {
		chk.Skill = t.skill
	}
	return chk
}

func (c *Connector) runLine(ctx context.Context, t Target) Check {
	e := t.entry
	switch {
	case e == nil:
		return Check{Detail: "Claude Code has no line of " + Server + " here"}
	case !e.stdio():
		return Check{Detail: "the line of " + Server + " is not a program Claude Code starts (" + e.display() + "): only such a line is checked"}
	}
	names := make([]string, 0, len(e.Env))
	for k := range e.Env {
		if !envName.MatchString(k) {
			return Check{Detail: fmt.Sprintf("the line sets a variable named %q, which is not a name of letters, digits and _: it is not run", k)}
		}
		names = append(names, k)
	}
	slices.Sort(names)
	var cmd Cmd
	if t.Kind == KindWSL {
		var err error
		if cmd, err = c.wslCheck(t, e, names); err != nil {
			return Check{Detail: err.Error()}
		}
	} else {
		if err := batchSafe(e.Command, e.Args); err != nil {
			return Check{Detail: err.Error()}
		}
		cmd = Cmd{Name: e.Command, Args: e.Args, Dir: c.cfg.System.Home()}
		for _, k := range names {
			cmd.Env = append(cmd.Env, k+"="+e.Env[k])
		}
	}

	ctx, cancel := context.WithTimeout(ctx, checkWait)
	defer cancel()
	start := c.cfg.System.Now()
	tr, errOut, err := c.cfg.System.Transport(ctx, cmd)
	if err != nil {
		return Check{Detail: "it did not start: " + err.Error()}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "durablebrowsers-check", Version: "1"}, nil)
	session, err := client.Connect(ctx, tr, nil)
	if err != nil {
		return Check{MS: c.since(start), Detail: failed("it did not answer MCP", err, ctx, errOut)}
	}
	defer session.Close()
	n := 0
	for _, err := range session.Tools(ctx, nil) {
		if err != nil {
			return Check{MS: c.since(start), Detail: failed("it did not list its tools", err, ctx, errOut)}
		}
		n++
	}
	ms := c.since(start)
	if n == 0 {
		return Check{MS: ms, Detail: "it answered, with no tools"}
	}
	return Check{OK: true, Tools: n, MS: ms, Detail: fmt.Sprintf("%d tools in %d ms", n, ms)}
}

var (
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	wslenvList = regexp.MustCompile(`^[A-Za-z0-9_/:]*$`)
)

// wslCheck runs a line in a distro as Claude Code there would. The line's values never go on a command
// line: wsl.exe gets them in its own environment, named in the Windows side's WSLENV without a flag, so
// they reach the distro as they are. In the distro the line's own WSLENV (or none) decides what goes on
// to the Windows bridge, as it does when Claude Code starts it.
func (c *Connector) wslCheck(t Target, e *entry, names []string) (Cmd, error) {
	linux := e.Env["WSLENV"]
	if !wslenvList.MatchString(linux) {
		return Cmd{}, fmt.Errorf("the line's WSLENV %q is not a list of names and flags: it is not run", linux)
	}
	var pass []string
	cmd := wsl("-d", t.Distro, "--cd", "~", "--exec", "env", "WSLENV="+linux, e.Command)
	cmd.Args = append(cmd.Args, e.Args...)
	cmd.Env = slices.Clone(cmd.Env)
	for _, k := range names {
		if k == "WSLENV" {
			continue
		}
		cmd.Env = append(cmd.Env, k+"="+e.Env[k])
		pass = append(pass, k)
	}
	windows := strings.Trim(c.cfg.System.Getenv("WSLENV"), ":")
	if len(pass) > 0 {
		if windows != "" {
			windows += ":"
		}
		windows += strings.Join(pass, ":")
	}
	cmd.Env = append(cmd.Env, "WSLENV="+windows)
	return cmd, nil
}

func (c *Connector) since(start time.Time) int64 { return c.cfg.System.Now().Sub(start).Milliseconds() }

func failed(what string, err error, ctx context.Context, errOut func() string) string {
	if ctx.Err() != nil {
		what += " within " + checkWait.String()
	} else {
		what += ": " + err.Error()
	}
	if line := strings.TrimPrefix(errOut(), ": "); line != "" {
		what += " (it said: " + line + ")"
	}
	return what
}
