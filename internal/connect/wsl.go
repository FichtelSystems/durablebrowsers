package connect

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// WSL_UTF8 makes wsl.exe write its own messages in UTF-8 rather than UTF-16.
var wslEnv = []string{"WSL_UTF8=1"}

func wsl(args ...string) Cmd { return Cmd{Name: "wsl.exe", Args: args, Env: wslEnv} }

// in runs a program in a distro, in the home folder, without a shell.
func in(distro string, name string, args ...string) Cmd {
	return wsl(append([]string{"-d", distro, "--cd", "~", "--exec", name}, args...)...)
}

// script runs one of the constant scripts below in a distro, with sh.
func script(distro, body string, stdin []byte) Cmd {
	c := in(distro, "sh", "-c", body)
	c.Stdin = stdin
	return c
}

// distros are the WSL distros, from wsl.exe's own lists; Docker Desktop's are left out.
func (c *Connector) distros(ctx context.Context) []Target {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	sys := c.cfg.System
	out, err := sys.Run(ctx, wsl("-l", "-q"))
	if err != nil {
		return nil
	}
	names := lines(out)
	running := []string{}
	if out, err := sys.Run(ctx, wsl("-l", "--running", "-q")); err == nil {
		running = lines(out)
	}
	def := ""
	if out, err := sys.Run(ctx, wsl("-l", "-v")); err == nil {
		for _, l := range strings.Split(text(out), "\n") {
			if f := strings.Fields(l); len(f) >= 2 && f[0] == "*" {
				def = f[1]
			}
		}
	}
	var all []Target
	for _, n := range names {
		if strings.HasPrefix(strings.ToLower(n), "docker-desktop") {
			continue
		}
		isDefault, on := n == def, slices.Contains(running, n)
		all = append(all, Target{ID: "wsl:" + n, Kind: KindWSL, Name: "WSL · " + n, Distro: n,
			DefaultDistro: &isDefault, Running: &on, Label: label(n)})
	}
	for i := range all {
		for j := range all {
			if i != j && all[i].Label == all[j].Label && all[i].clash == "" {
				all[i].clash = all[j].Distro
			}
		}
	}
	return all
}

func lines(out []byte) []string {
	var all []string
	for _, l := range strings.Split(text(out), "\n") {
		if l = strings.TrimSpace(strings.Trim(l, "\x00")); l != "" {
			all = append(all, l)
		}
	}
	return all
}

const skillMark = "durablebrowsers-skill: ours"

// probeScript prints what a probe needs as @@name=value lines, then Claude Code's config. Claude Code of
// the distro is the one a login shell finds, or one where its installers put it; never one of Windows
// (/mnt/..., .exe), which the PATH of WSL also holds.
const probeScript = `# probe
c=$(bash -lc 'command -v claude' </dev/null 2>/dev/null | tail -n 1)
case "$c" in /mnt/*|*.exe|*.cmd) c= ;; esac
if [ -z "$c" ]; then
  for f in "$HOME/.local/bin/claude" "$HOME/.claude/local/claude"; do
    if [ -x "$f" ]; then c=$f; break; fi
  done
fi
echo "@@claude=$c"
if [ -n "$c" ]; then echo "@@version=$("$c" --version 2>/dev/null </dev/null | head -n 1)"; fi
echo "@@networking=$(wslinfo --networking-mode 2>/dev/null)"
if [ -e /proc/sys/fs/binfmt_misc/WSLInterop ] || [ -e /proc/sys/fs/binfmt_misc/WSLInterop-late ]; then echo "@@interop=1"; else echo "@@interop=0"; fi
s="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers/SKILL.md"
if [ -e "$s" ]; then if grep -q 'durablebrowsers-skill: ours' "$s"; then echo "@@skill=ours"; else echo "@@skill=other"; fi; else echo "@@skill=none"; fi
f="${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json"
if [ ! -e "$f" ]; then echo "@@config=none"
elif [ ! -r "$f" ]; then echo "@@config=unreadable"
else echo "@@config"; cat "$f" || echo "@@unreadable"
fi
true
`

// skillWrite writes the skill from its standard input, unless a skill that is not ours is there.
const skillWrite = `# skill write
d="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers"
f="$d/SKILL.md"
if [ -e "$f" ] && ! grep -q 'durablebrowsers-skill: ours' "$f"; then cat >/dev/null; echo other; exit 0; fi
mkdir -p "$d" && cat >"$f.tmp" && mv "$f.tmp" "$f" && echo written
`

// skillRemove deletes the skill when it is ours, and its folder when that is then empty.
const skillRemove = `# skill remove
d="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers"
f="$d/SKILL.md"
if [ ! -e "$f" ]; then echo none; exit 0; fi
if ! grep -q 'durablebrowsers-skill: ours' "$f"; then echo other; exit 0; fi
rm -f "$f" && echo removed
rmdir "$d" 2>/dev/null
true
`

func (c *Connector) probeWSL(ctx context.Context, t *Target) {
	out, err := c.cfg.System.Run(ctx, script(t.Distro, probeScript, nil))
	if err != nil {
		t.Problem = "WSL did not answer for " + t.Distro + ": " + err.Error()
		t.unread = err
		return
	}
	head, config, read := strings.Cut(text(out), "@@config\n")
	var e *entry
	var unread error
	switch {
	case read && strings.HasSuffix(strings.TrimSpace(config), "@@unreadable"):
		unread = errors.New(".claude.json could not be read in " + t.Distro)
	case read:
		e, unread = entryOf([]byte(config))
	case strings.Contains(head, "@@config=unreadable"):
		unread = errors.New(".claude.json cannot be read in " + t.Distro)
	case !strings.Contains(head, "@@config=none"):
		unread = errors.New("the probe of " + t.Distro + " did not finish")
	}
	v := map[string]string{}
	for _, l := range strings.Split(head, "\n") {
		if k, val, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.HasPrefix(k, "@@") {
			v[k[2:]] = strings.TrimSpace(val)
		}
	}
	t.Claude = &Claude{Found: v["claude"] != "", Path: v["claude"], Version: version([]byte(v["version"]))}
	t.WSL = &WSL{Networking: v["networking"], Interop: v["interop"] == "1"}
	switch {
	case !t.WSL.Interop:
		t.Problem = "Interop is off in " + t.Distro + ", so it cannot start the bridge, a Windows program. Add the lines \"[interop]\" and \"enabled=true\" to /etc/wsl.conf there, run `wsl --shutdown` in Windows, then look again."
	case !t.Claude.Found:
		t.Problem = "Claude Code was not found in " + t.Distro + ": install it there (curl -fsSL https://claude.ai/install.sh | bash), then look again."
	}
	skill := v["skill"]
	if skill == "" {
		skill = StateNone
	}
	c.state(t, e, unread, skill)
}

// wslPath is the daemon's binary as the distro names it; /mnt/<drive>/... when wslpath does not answer.
func (c *Connector) wslPath(ctx context.Context, distro, win string) string {
	if out, err := c.cfg.System.Run(ctx, in(distro, "wslpath", "-u", win)); err == nil {
		if p := strings.TrimSpace(text(out)); strings.HasPrefix(p, "/") {
			return p
		}
	}
	vol := filepath.VolumeName(win)
	if len(vol) == 2 && vol[1] == ':' {
		return "/mnt/" + strings.ToLower(vol[:1]) + strings.ReplaceAll(win[2:], `\`, "/")
	}
	return strings.ReplaceAll(win, `\`, "/")
}
