package connect

import (
	"context"
	_ "embed"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/keys"
)

//go:embed skill/SKILL.md
var skill []byte

// line is what `claude mcp add` gets after the server's name.
type line struct {
	env     []string // K=V
	command string
	args    []string
}

func (l line) addArgs() []string {
	args := []string{"mcp", "add", "--scope", "user", Server}
	for _, e := range l.env {
		args = append(args, "--env", e)
	}
	return append(append(args, "--", l.command), l.args...)
}

func (l line) entry() *entry {
	e := &entry{Command: l.command, Args: l.args, Env: map[string]string{}}
	for _, kv := range l.env {
		k, v, _ := strings.Cut(kv, "=")
		e.Env[k] = v
	}
	return e
}

func lineOf(e *entry) line {
	l := line{command: e.Command, args: e.Args}
	keys := make([]string, 0, len(e.Env))
	for k := range e.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		l.env = append(l.env, k+"="+e.Env[k])
	}
	return l
}

// lineFor is the line of ours for a target: the daemon's binary as the bridge, the key in a file.
func (c *Connector) lineFor(ctx context.Context, t Target) line {
	l := line{env: []string{keyFileEnv + "=" + c.KeyFile(t)}, command: c.cfg.Exe, args: []string{"mcp"}}
	if !samePath(c.cfg.DataDir, c.cfg.DefaultDataDir) {
		l.args = append(l.args, "--data", c.cfg.DataDir)
	}
	l.args = append(l.args, "--client", t.Label)
	if t.Kind == KindWSL {
		// WSLENV without a flag hands the Windows path of the key file to the bridge as it is.
		l.env = append(l.env, "WSLENV="+keyFileEnv)
		l.command = c.wslPath(ctx, t.Distro, c.cfg.Exe)
	}
	return l
}

// claude is how a target runs Claude Code with these arguments.
func claude(t Target, args ...string) (Cmd, error) {
	if t.Kind == KindWSL {
		return in(t.Distro, t.Claude.Path, args...), nil
	}
	if err := batchSafe(t.Claude.Path, args); err != nil {
		return Cmd{}, err
	}
	return Cmd{Name: t.Claude.Path, Args: args}, nil
}

// batchSafe refuses arguments that cmd.exe would read as its own, for a Claude Code that is a .cmd.
func batchSafe(program string, args []string) error {
	ext := strings.ToLower(filepath.Ext(program))
	if ext != ".cmd" && ext != ".bat" {
		return nil
	}
	for _, a := range args {
		if strings.ContainsAny(a, "&|<>^%!\"()\r\n") {
			return errors.New("Claude Code here is " + filepath.Base(program) + ", which runs through cmd.exe, and an argument holds a character cmd.exe reads as its own: install Claude Code's own installer, or use the line by hand")
		}
	}
	return nil
}

// Result is what a setup or a removal did.
type Result struct {
	OK    bool
	Steps []Step
	// OldKeyID is the key the key file held before, "" for none.
	OldKeyID string
	Check    *Check
}

func (r *Result) step(name string, err error, detail string) bool {
	s := Step{Name: name, OK: err == nil, Detail: detail}
	if err != nil {
		s.Detail = err.Error()
	}
	r.Steps = append(r.Steps, s)
	return err == nil
}

// Setup writes the key to the target's key file, gives Claude Code the line, writes the skill when asked
// and checks the line. A step that fails stops the rest and undoes what the others did. t is probed;
// replace allows it to remove an earlier line it could not put back.
func (c *Connector) Setup(ctx context.Context, t Target, secret string, withSkill, replace bool) Result {
	var r Result
	if refused, ok := Refusal(t, replace); ok {
		r.Steps = append(r.Steps, refused)
		return r
	}
	var undo []func() string
	fail := func(name string, err error) Result {
		var done []string
		for i := len(undo) - 1; i >= 0; i-- {
			if d := undo[i](); d != "" {
				done = append(done, d)
			}
		}
		if len(done) > 0 {
			err = errors.New(err.Error() + " (undone: " + strings.Join(done, "; ") + ")")
		}
		r.step(name, err, "")
		return r
	}

	file := c.KeyFile(t)
	old, hadOld := c.cfg.System.ReadFile(file)
	if hadOld == nil {
		r.OldKeyID, _ = keys.IDOf(string(old))
	}
	if err := c.cfg.System.WriteFile(file, []byte(secret+"\n"), true); err != nil {
		return fail("key file", errors.New("the key file "+file+" was not written: "+err.Error()))
	}
	undo = append(undo, func() string {
		if hadOld == nil {
			if c.cfg.System.WriteFile(file, old, true) != nil {
				return "the key file could not be put back"
			}
			return "the key file put back"
		}
		c.cfg.System.Remove(file)
		return "the key file removed"
	})
	r.step("key file", nil, file)

	runCtx, cancel := context.WithTimeout(ctx, runWait)
	defer cancel()
	before := t.entry
	if before != nil {
		cmd, err := claude(t, "mcp", "remove", "--scope", "user", Server)
		if err == nil {
			_, err = c.cfg.System.Run(runCtx, cmd)
		}
		detail := "the earlier line of " + Server + " removed"
		if err != nil {
			detail = "the earlier line was not removed (" + err.Error() + "); adding goes on"
		}
		r.step("remove", nil, detail)
	}
	undo = append(undo, func() string { return c.putBack(ctx, t, before) })
	l := c.lineFor(runCtx, t)
	cmd, err := claude(t, l.addArgs()...)
	if err == nil {
		_, err = c.cfg.System.Run(runCtx, cmd)
	}
	if err != nil {
		return fail("claude", errors.New("claude mcp add failed: "+err.Error()))
	}
	added := c.Probe(ctx, t)
	if added.Setup == nil || added.Setup.State != StateOurs {
		return fail("claude", errors.New("claude mcp add ran, but Claude Code's config there has no line of ours"))
	}
	r.step("claude", nil, l.entry().display())

	if withSkill {
		wrote, err := c.writeSkill(ctx, t)
		if err != nil {
			return fail("skill", errors.New("the skill was not written: "+err.Error()))
		}
		if wrote && t.skill == StateNone {
			undo = append(undo, func() string {
				written := t
				written.skill = StateOurs
				c.removeSkill(ctx, written)
				return "the skill removed"
			})
		}
		detail := "written"
		if !wrote {
			detail = "a skill durablebrowsers of your own is there: it was left as it is"
		} else {
			added.skill = StateOurs
		}
		r.step("skill", nil, detail)
	}

	chk := c.check(ctx, added)
	r.Check = &chk
	if !chk.OK {
		return fail("check", errors.New("the line did not answer: "+chk.Detail))
	}
	r.step("check", nil, chk.Detail)
	r.OK = true
	return r
}

// putBack takes our line out of Claude Code and puts back the one that was there, when it holds nothing
// that may be a secret: it would be on a command line.
func (c *Connector) putBack(ctx context.Context, t Target, before *entry) string {
	ctx, cancel := context.WithTimeout(ctx, runWait)
	defer cancel()
	if cmd, err := claude(t, "mcp", "remove", "--scope", "user", Server); err == nil {
		_, _ = c.cfg.System.Run(ctx, cmd)
	}
	if before == nil {
		return "the line removed"
	}
	if !before.stdio() || !before.plain() {
		return "the earlier line could not be put back: add it again by hand"
	}
	cmd, err := claude(t, lineOf(before).addArgs()...)
	if err == nil {
		_, err = c.cfg.System.Run(ctx, cmd)
	}
	if err != nil {
		return "the earlier line could not be put back: add it again by hand"
	}
	return "the earlier line put back"
}

// writeSkill writes our skill; false when a skill of that name that is not ours is there.
func (c *Connector) writeSkill(ctx context.Context, t Target) (bool, error) {
	if t.Kind == KindWSL {
		ctx, cancel := context.WithTimeout(ctx, runWait)
		defer cancel()
		out, err := c.cfg.System.Run(ctx, script(t.Distro, skillWrite, skill))
		if err != nil {
			return false, err
		}
		switch strings.TrimSpace(text(out)) {
		case "written":
			return true, nil
		case "other":
			return false, nil
		}
		return false, errors.New("the distro did not say it was written")
	}
	if t.skill == StateOther {
		return false, nil
	}
	return true, c.cfg.System.WriteFile(c.skillFile(), skill, false)
}

// removeSkill deletes our skill; one that is not ours stays.
func (c *Connector) removeSkill(ctx context.Context, t Target) (string, error) {
	if t.Kind == KindWSL {
		ctx, cancel := context.WithTimeout(ctx, runWait)
		defer cancel()
		out, err := c.cfg.System.Run(ctx, script(t.Distro, skillRemove, nil))
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(text(out)), nil
	}
	switch t.skill {
	case StateNone:
		return "none", nil
	case StateOther:
		return "other", nil
	}
	if err := c.cfg.System.Remove(c.skillFile()); err != nil {
		return "", err
	}
	_ = c.cfg.System.Remove(filepath.Dir(c.skillFile()))
	return "removed", nil
}

// WriteKey puts a new key in the target's key file and runs nothing in the target: the by-hand flow.
// It answers the key the file held before.
func (c *Connector) WriteKey(t Target, secret string) (oldKeyID string, err error) {
	file := c.KeyFile(t)
	if old, err := c.cfg.System.ReadFile(file); err == nil {
		oldKeyID, _ = keys.IDOf(string(old))
	}
	if err := c.cfg.System.WriteFile(file, []byte(secret+"\n"), true); err != nil {
		return "", errors.New("the key file " + file + " was not written: " + err.Error())
	}
	return oldKeyID, nil
}

// Line is the one command the owner runs in the target to add the line by hand.
func (c *Connector) Line(ctx context.Context, t Target) string {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	words := append([]string{"claude"}, c.lineFor(ctx, t).addArgs()...)
	posix := t.Kind != KindWindows
	for i, w := range words {
		words[i] = quote(w, posix)
	}
	return strings.Join(words, " ")
}

// quote makes a word safe to paste: in single quotes for a POSIX shell, in double quotes for Windows
// when it holds a space.
func quote(w string, posix bool) string {
	if !posix {
		if strings.ContainsAny(w, " \t") {
			return `"` + w + `"`
		}
		return w
	}
	if w != "" && strings.Trim(w, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:,+@") == "" {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
}

// Remove takes the line of ours out of Claude Code, deletes our skill and the key file. It answers the
// key the file held, for the caller to revoke. t is probed.
func (c *Connector) Remove(ctx context.Context, t Target) Result {
	var r Result
	if t.unread != nil || t.Setup == nil {
		why := "the target did not answer"
		if t.unread != nil {
			why = t.unread.Error()
		}
		r.step("claude", errors.New("Claude Code's config could not be read, so whether it has a line of "+Server+" is not known ("+
			why+"): nothing was removed, the key file and its key stay"), "")
		return r
	}
	ok := true
	switch {
	case t.Setup.State == StateNone:
		r.step("claude", nil, "Claude Code has no line of "+Server+" here")
	case t.Setup.State == StateOther:
		r.step("claude", nil, "the line of "+Server+" in Claude Code is not this daemon's: it was left as it is")
	default:
		runCtx, cancel := context.WithTimeout(ctx, runWait)
		cmd, err := claude(t, "mcp", "remove", "--scope", "user", Server)
		if err == nil {
			_, err = c.cfg.System.Run(runCtx, cmd)
		}
		cancel()
		if err != nil {
			r.step("claude", errors.New("the line was not removed from Claude Code ("+err.Error()+"): the key file and its key stay"), "")
			return r
		}
		r.step("claude", nil, "the line removed from Claude Code")
	}
	{
		what, err := c.removeSkill(ctx, t)
		detail := map[string]string{"none": "there was none", "other": "the skill durablebrowsers there is not ours: it was left as it is", "removed": "removed"}[what]
		ok = r.step("skill", err, detail) && ok
	}
	file := c.KeyFile(t)
	if old, err := c.cfg.System.ReadFile(file); err == nil {
		r.OldKeyID, _ = keys.IDOf(string(old))
		ok = r.step("key file", c.cfg.System.Remove(file), file+" removed") && ok
	} else {
		r.step("key file", nil, "there was none")
	}
	r.OK = ok
	return r
}
