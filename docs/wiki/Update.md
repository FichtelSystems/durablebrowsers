# Update

You update by hand. The daemon can tell you that a newer release is out, but never downloads or
installs one: see "Knowing that a release is out" at the end. Download the new
`durablebrowsers.exe` (a release's files come with `SHA256SUMS`: compare the checksum), put it
anywhere, and run, from the installed program:

```
durablebrowsers update C:\path\to\the\new\durablebrowsers.exe
```

Or run the new release's setup, or `durablebrowsers install` from the new program: over an install
that is there both do this update, then point the Start menu and logon entries at the launcher and
(the setup) open the window. A failure is a message box (the setup) or the command's error, naming
the step; the old program is back as below. See [Install](Install.md).

## What happens

1. It checks that the new program answers `version` (within 60 s: the first run of a new file can wait
   for the virus scanner). If it does not, nothing is changed.
2. It stops the daemon the way `stop` does and says how many sessions sleep and how many closed:
   sessions with a profile sleep and wake on their next call; sessions without one close, as they have
   nothing to wake to. Say so to the people (or agents) who use it before you do this.
3. It copies the database to `durablebrowsers.db.pre-update` (keep it as you keep your keys: see
   [Privacy](Privacy.md)), swaps the program files (the old one
   becomes `durablebrowsers.old.exe`) and starts the new daemon on the same data folder and port.
4. When the new daemon answers with the new version, it says
   `the daemon <version> answers on 127.0.0.1:<port>; sessions wake on their next call.` Your logins,
   profiles and session ids are kept. Every start of the daemon, an update's
   too, gives the page a new address, signs it out and ends every view link: run
   `durablebrowsers open` again, and an app that embeds a view link makes a new one. The window
   signs itself in at the new address. The tray starts itself again from the new program within a few
   seconds.

## When the new one does not work

If the new daemon does not answer within `--wait` (60 s by default), ends at its start, or you press
Ctrl+C, the update rolls back: the old program is put back, so is the database, and the old daemon
starts again. The command then fails with `the new daemon <version> did not come up (...; see
<data folder>\daemon.log). Rolled back: <old version> is back and its daemon answers on
127.0.0.1:<port>`. Read `daemon.log` for why. If a message says the database or the daemon could not
be put back, it names the file `durablebrowsers.db.pre-update`: that is your data from before.

An old program that something still runs from (a window, an MCP bridge) stays beside the new one
until the next update or tray start removes it.

## The launcher

When `durablebrowsersw.exe` lies beside the new `durablebrowsers.exe` (as in the release's zip), the
update puts it in place too, once the new daemon answers; a rolled back update keeps the launcher it
had. An install from before the launcher gets it this way, and the update says
``durablebrowsersw.exe is installed beside it: `durablebrowsers install` (or the setup) points the
Start menu and the logon entry at it, which start without a console.`` Without a launcher beside the
new program, the installed one stays.

## Other messages

- `no installed durablebrowsers was found (neither in Installed apps nor in <folder>): run
  `durablebrowsers install`, or give --target PATH for a copy that is not installed`: run
  [install](Install.md) first.
- `another update runs on the data folder <folder>`: wait for it.
- `the new binary does not run, nothing was changed: ...`: the file is not a working
  `durablebrowsers.exe` for this machine.
- `the daemon did not stop, nothing was changed`: stop it by hand (`durablebrowsers stop`) and try again.
- `usage: durablebrowsers update [--data DIR] [--port N] [--target PATH] [--wait 60s] NEW-BINARY`: the
  command takes the new file as its one argument. `--data` and `--port` must name the daemon you
  mean if it is not the default one.

## Knowing that a release is out

Settings in the page has an "Updates" card with a switch: "Ask once a day whether one is out". It is
**off by default** and only you, the owner, can turn it on; no app or key can. While it is on, the
daemon asks GitHub (`api.github.com`, the newest release of the public `FichtelSystems/durablebrowsers`
repository) about 30 seconds after it starts, when you turn it on, and then every 24 hours. The
request is anonymous: GitHub sees this computer's address, and the request says only the program's
name and version (`User-Agent: durablebrowsers/<version>`) and that it wants JSON. A failure (no
network, an answer that makes no sense) is one line in `daemon.log` and no more asks until the next
day.

When the newest release is above the running version, the card says "durablebrowsers X.Y.Z is out" and
shows the release's address as text to select or copy (it is not a link: the window does not open
links). A release is only taken from a tag `vX.Y.Z`; drafts and prereleases are ignored. A build from
source says it is version 0.1.0 unless it was built with another (`-ldflags -X main.Version=...`, as
`scripts/release.sh` does), so it shows any release as newer. Nothing is downloaded or installed: update
as above, with `durablebrowsers update` or the new release's setup.
