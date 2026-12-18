# Connect Claude Code

One command (or one button) sets up Claude Code to use durablebrowsers: on Windows, and in each WSL
distro, each with a key of its own.

## The app's Connect view

**Connect**, under **Setup** in the app's menu (the button at the top right, beside Keys), has one flow per place a client
runs; only the one you pick is shown:

- **Claude Code on this PC**: a card for Windows and one for each WSL distro, with what was found
  there: Claude Code and its version, for a distro its networking and whether it may start Windows
  programs, whether durablebrowsers is set up and with which key, and what stands in the way. **Set up**
  does what `durablebrowsers connect claude` does below, in the workspace shown, with the Core or Full
  tools (Full adds `browser_render`, cookies, scripts and more) and the skill unless you untick it, and
  lists each step and the check. A card that is set up has **Check**, **Set up again** and **Remove**
  (it asks first). A stopped distro has **Start and look**. **By hand** makes the key file and shows the
  one line to run there yourself.
- **Another machine (SSH)**: the three steps of [Keys and clients](Keys-and-clients.md), "From a Linux
  host over SSH", each a line to copy; the key is made there and shown once.
- **Cursor and HTTP clients**: a key, shown once, and the `.cursor/mcp.json` block that reads it from
  `DURABLEBROWSERS_KEY`.
- **An app**: points to the app keys in the Keys tab.

After making a key in the Keys tab, its card shows the key once and one line for the client you pick
(Claude Code, HTTP, Cursor), and points to Connect.

## From a terminal

```
durablebrowsers connect
```

lists the targets: `windows` (or `local` when the daemon runs on Linux) and `wsl:<Distro>` for each
distro `wsl -l` lists (Docker Desktop's are left out). For each it shows Claude Code's version, the
state of durablebrowsers in it (`none`, `ours`: the line this daemon wrote, `other`: a line it did not
write), the key and what stands in the way. A distro that is stopped is not looked at, so listing
starts none; setting it up starts it.

```
durablebrowsers connect claude                  Claude Code on Windows
durablebrowsers connect claude --wsl Ubuntu     Claude Code in the distro Ubuntu
```

takes these steps and prints each with `ok` or `FAILED`:

1. **key**: a key in the workspace (`--workspace`, `default` unless you say), named "Claude Code on
   Windows" or "Claude Code in WSL (Ubuntu)", with the core tools (`--tools full` or names for others).
2. **key file**: the key goes into `<data folder>\clients\claude-code.key` (for a distro
   `claude-code-wsl-<distro>.key`), readable by you alone. It stays on Windows, also for a distro.
3. **remove**: an earlier line of durablebrowsers in Claude Code is removed. A line the setup could
   not put back if a later step failed (one that is not a program, or that sets a variable other than
   the key file's and `WSLENV`, such as `DURABLEBROWSERS_KEY`) stops the setup here, before anything
   is changed: run it again with `--replace` to replace that line.
4. **claude**: `claude mcp add --scope user durablebrowsers ...` is run there, with the key file's
   path, never the key. Every folder's Claude Code has the browser.
5. **skill**: the skill `durablebrowsers` goes to Claude Code's skills folder (`~/.claude/skills`),
   unless you give `--no-skill`. A skill of that name of your own is left as it is.
6. **check**: the line Claude Code now has is run as Claude Code would run it and asked for its tools.
   It opens no browser.
7. **old key**: the key the key file held before ends in 24 hours (or at its own end, when that is
   sooner). Claude Code sessions running now read it at their start: they keep working until they
   restart.

When a step fails, the rest do not run and what was done is undone: the new key is revoked, the key
file put back, an earlier line put back. Start a new Claude Code session to get the tools.

The line, on Windows:

```
claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<data folder>\clients\claude-code.key -- <durablebrowsers.exe> mcp --client claude-code
```

In a distro, the bridge is the same Windows program, started through WSL:

```
claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<data folder>\clients\claude-code-wsl-ubuntu.key --env WSLENV=DURABLEBROWSERS_KEY_FILE -- /mnt/c/.../durablebrowsers.exe mcp --client claude-code-wsl-ubuntu
```

`WSLENV` without a flag hands the key file's Windows path to the Windows program as it is. Because the
bridge runs on Windows, this works whether the distro's networking is NAT or mirrored. `--data <folder>`
follows `mcp` when the daemon's data folder is not `~/.durablebrowsers`.

## Check and remove

```
durablebrowsers connect check [--wsl Ubuntu]
durablebrowsers connect remove [--wsl Ubuntu]
```

`check` runs the line Claude Code has (whoever wrote it) and says how many tools answered, and how
fast. When the line is there but the skill is not (a line added by hand, or `--no-skill`), it says so:
`Claude Code there has the line but not the durablebrowsers skill: its agents are not told how the
tools work or what the full set adds.`, then how to install it: `durablebrowsers connect claude
[--wsl Ubuntu]` sets the line up again with the skill and a new key (give `--tools` and `--workspace`
as the old key had). `durablebrowsers doctor` says the same for every Claude Code it finds. A line that sets a variable whose name is not letters, digits and `_` is not run. In a distro no
value of the line goes on a command line: `wsl.exe` hands them over from its own environment.
`remove` takes the line out of Claude Code when it is this daemon's (one it did not write stays),
revokes the key at once, deletes the key file and the skill durablebrowsers wrote. When Claude Code's
config there cannot be read, or `claude mcp remove` fails, it removes nothing and the key keeps
working: the line may still be there.

## By hand

```
durablebrowsers connect line [--wsl Ubuntu] [--workspace W]
```

makes the key and its key file and prints the one line to run there yourself; it runs nothing in
Claude Code. The key the file held before ends in 24 hours, as after a setup.

## When it cannot run

- **Claude Code was not found**: install it there, then look again. In a distro durablebrowsers
  looks where a login shell finds `claude`, then in `~/.local/bin` and `~/.claude/local`; a Windows
  `claude` on the distro's PATH does not count.
- **Interop is off** in a distro: it cannot start Windows programs, and the bridge is one. Add to
  `/etc/wsl.conf` in the distro

  ```
  [interop]
  enabled=true
  ```

  then run `wsl --shutdown` in Windows (it stops every distro) and look again.
- **Another setup runs**: one setup of a target at a time; wait for it.
- **Claude Code's config could not be read** (`.claude.json` is not JSON, cannot be read, or the
  distro did not answer): it is not known whether a line is there, so nothing is set up or removed.
  Fix the file, then look again.
- **Two distros share a label**: `Ubuntu.1` and `Ubuntu-1` both become `claude-code-wsl-ubuntu-1`,
  and so one key file. Neither is set up until one is renamed (`wsl --export`, then `wsl --import`
  under another name).
- Claude Code installed with npm on Windows (`claude.cmd`) runs through `cmd.exe`: a line that holds
  a character `cmd.exe` reads as its own is refused; use Claude Code's own installer, or the line by hand.

Another client than Claude Code: [Keys and clients](Keys-and-clients.md).
