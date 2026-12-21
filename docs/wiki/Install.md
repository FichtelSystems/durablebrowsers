# Install

durablebrowsers installs for one Windows user. It needs no administrator rights and writes
nothing outside your own folders. You need Google Chrome; Microsoft Edge is never used as the
agents' browser.

## Where to get it

Every release is public on GitHub, for anyone to download:
https://github.com/FichtelSystems/durablebrowsers/releases/latest. That repository holds the
releases (the setup, the zip, the Linux daemon and `SHA256SUMS`) and, under the MIT license,
the source of each release. The files are not signed yet, so Windows SmartScreen says "Windows protected your PC" when you run the setup:
choose **More info**, then **Run anyway**. Compare a file with its line in `SHA256SUMS` if you
want to be sure it is the one released (`certutil -hashfile <file> SHA256`).

## Source

The source is at https://github.com/FichtelSystems/durablebrowsers, one commit per release, MIT
license. Its README says how to build it (Go, Node, `npm run build`, `go build`) and how to run the
tests.

## Do it

Double-click the release's `durablebrowsers-setup-X.Y.Z.exe`. It installs the app for you and
opens its window; no console, no question. If something goes wrong it says so in a message box
that names the step that failed and what to do; it never ends with the old version installed and
no word of it.

To upgrade an install that is there, run the new setup the same way, also while the daemon, the
tray or a window run. The setup does what [Update](Update.md) does: it stops the daemon (sessions
with a profile sleep and wake on their next call; the others close), swaps the program files by
renames, starts the new daemon and waits for its answer, points the Start menu and logon entries at
the launcher and opens the window; the tray starts itself again from the new program. This works
from 1.0.0's install, which had no launcher. If the new daemon does not answer, the old program
and its daemon are put back and a message box says "durablebrowsers was NOT upgraded" with the
reason (see `daemon.log` in the data folder); run the setup again after you have read it. The
setup upgrades the daemon on the default data folder and port.

`durablebrowsers-setup-X.Y.Z.exe /S` does the same silently, for a script or an app launcher: it
opens no window and shows no message box. It ends with exit code 0 when it installed or upgraded,
else 1 and the reason on standard error. `durablebrowsersw.exe` started without arguments opens
the window as the Start menu entry does.

From a terminal, or from the release's zip (`durablebrowsers.exe`, `durablebrowsersw.exe` and
`install.cmd`, which runs exactly this), run the downloaded `durablebrowsers.exe` once, from the
folder it is in:

```
durablebrowsers install
```

You will see:

```
installed in C:\Users\<you>\AppData\Local\Programs\durablebrowsers
on your PATH (new terminals), in the Start menu, the tray started at logon.
`durablebrowsers tray` shows the icon and starts the daemon now; `durablebrowsers start` starts only the daemon.
```

What the setup and `install` do: copy the program and its launcher (`durablebrowsersw.exe`) to that
folder (`--dir DIR` chooses another), add the folder to your user PATH, make a Start menu entry
named "durablebrowsers" that opens the app's window, make a logon entry that starts the tray, and
add an entry to Installed apps. Open a new terminal: the old ones do not have the new PATH.
Running `install` again over an install that is there upgrades it as the setup does (the daemon
of `--data` and `--port` stops and starts again from the new program; see [Update](Update.md)).

`durablebrowsers.exe` is a console program: the commands, the daemon and the MCP bridge (`mcp`)
run in a terminal or under an MCP client as always. The launcher `durablebrowsersw.exe` has no
console: the Start menu entry runs `durablebrowsersw window --with-tray` and the logon entry
`durablebrowsersw tray`, and it starts `durablebrowsers.exe` with them without a console window.
The window starts the daemon when none runs and then the tray when none runs; closing the window
leaves both. A start that fails within ten seconds is shown in a message box. If `install` runs
from a folder without `durablebrowsersw.exe` beside it, it says so, and the entries run
`durablebrowsers.exe` itself (the Start menu entry then opens the page in your browser, and a
console shows).

If you give `--data DIR` or `--port N`, they are written into the Start menu and logon entries.
Without them the program uses `~/.durablebrowsers` and port 4330.

The programs carry the app's mark as their icon (Explorer, the Start menu, the tray, the window's
title bar and Installed apps) and their version (Properties, Details).

Next: [First start](First-start.md).

## The daemon and the tray

The daemon is the program that holds the browsers; one runs per data folder. After a logon the tray
(an icon in the notification area) starts it and shows "2 of 8 live, 3 asleep". Its menu: Open (the
window), Pause all (every session with a profile sleeps and wakes on its next call), Start the
daemon (when none answers), Quit (stops the daemon, then the tray). `durablebrowsers start` starts
only the daemon, `durablebrowsers stop` stops it; sessions with a profile sleep and wake later.

## Remove it

```
durablebrowsers uninstall
```

removes the folder (the program and its launcher), the PATH entry, the Start menu entry, the logon entry and the Installed apps
entry. It stops no daemon or tray (use the tray's Quit, or `durablebrowsers stop`); a file still in
use is named ("could not remove ... (in use)") and can be deleted afterwards. It keeps your data
folder, with your profiles and keys, and says so. `durablebrowsers uninstall --remove-data`
deletes it too: the profiles, the keys and the database.

## Linux

`durablebrowsers install` makes the daemon a systemd user unit. It first asks your systemd
(`systemctl --user show-environment`); when that does not answer it stops and writes nothing. Then it:

- copies the running program to `~/.local/bin/durablebrowsers` (`--dir` names another folder), by
  writing a temporary file and renaming it over the old one, so a program that runs is replaced safely;
- writes `~/.config/systemd/user/durablebrowsers.service` (under `$XDG_CONFIG_HOME` when it is set). The
  unit runs `durablebrowsers serve` with the `--data`, `--port`, `--listen`, `--tls-cert` and
  `--tls-key` you gave `install` and nothing else, so a default is not written into it
  (`--listen` lets agents on other machines in: [Other machines](Other-machines.md));
  The same line is in the unit as a comment, `# durablebrowsers-args: [...]`. Running `install` again (the
  way to update) keeps those arguments unless you give `--data`, `--port`, `--listen`, `--tls-cert` or
  `--tls-key` anew, and says so; given any of them, the ones you give are the whole set. A unit from
  before that comment, or one whose line does not read, is written afresh from the flags you give, and
  `install` says it could not read the old arguments;
- runs `daemon-reload` and `enable`, so the daemon starts when you log in;
- starts the unit and waits until the daemon answers. When the unit already runs (an install over
  an install) it restarts it instead, so the new program runs; sessions with a profile sleep and wake on
  their next call. When a daemon that the unit did not start already answers on the data folder, it is
  left running and `install` says how to hand it to the unit:
  `durablebrowsers stop && systemctl --user start durablebrowsers`.

The unit stops the daemon with SIGTERM alone (`KillMode=mixed`): the daemon closes its browsers itself,
which writes their cookies to the profiles, and systemd ends what is left only after that. A daemon
that cannot start (its port or data folder is taken) is tried five times in two minutes and then left
alone. `systemctl --user status durablebrowsers` shows how it is.

`install` also says when `~/.local/bin` is not on your PATH, with the line to add.

A user's services run while the user is logged in. `loginctl enable-linger $USER` keeps the daemon
running without a login.

WSL needs systemd switched on: put `[boot]` and `systemd=true` into `/etc/wsl.conf`, then run
`wsl --shutdown` from Windows. Without it `install` fails and writes nothing; run
`durablebrowsers serve` yourself.

To update, run `install` again from the new program: it replaces the installed one and restarts the unit
on it.

`durablebrowsers uninstall` runs `disable --now` (the daemon stops as `durablebrowsers stop` does: sessions
with a profile sleep), removes the unit file and the installed program, and reloads systemd. It does
each step it can and names each that failed. Without a unit file it says no unit was installed and still
removes the program. The data folder is kept, with your profiles and keys; `--remove-data` deletes it
too (not after a step failed: a daemon may still use it).

The daemon on Linux runs headless browsers: no window and no tray. `durablebrowsers open` opens the page
in your own browser. `tray` and the window are Windows only; `serve`, `open`, `key`, `doctor` and the rest
work as on Windows. Elsewhere (macOS and the rest) `install` and `uninstall` say they are for Windows
and Linux.

## Not built yet

A winget package waits for a public download address (after 1.0). The setup and the programs are
signed only when the person who made the release had the certificate; an unsigned setup makes
Windows (SmartScreen) ask once. You update by hand ([Update](Update.md)); an
optional check, off until you turn it on in Settings, says when a newer release is out.
