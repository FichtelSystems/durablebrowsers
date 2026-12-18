# Troubleshooting

Start with `durablebrowsers doctor`. It checks five things in order and prints one line each: `ok`,
`info` (a state, not a fault) or `FAIL`, and for what is wrong an arrow line (`->`) with what to do. It
changes nothing and starts no browser. It exits with an error only when a line says `FAIL`:
`doctor found a problem: see the lines marked FAIL`. Like every command it takes `--data DIR` and
`--port N` for a daemon that is not the default one.

## What doctor checks

### browser

- `FAIL browser   no Chrome or Chromium found` -> install Google Chrome, or set the variable the line
  names to the path of `chrome.exe`. Microsoft Edge is never used.
- `ok` shows the path and the version. "version not read (the browser is not started to ask)" is fine.

### data

- `info ... does not exist yet: `durablebrowsers serve` makes it (first start)`: not a fault.
- `FAIL ... does not exist and neither does its parent` -> create the parent folder, or pass `--data`
  with a folder that can be made.
- `FAIL ... cannot be written: ...` or `FAIL ...: <error>` -> give the folder to your user, or pass
  another `--data`.
- `FAIL ... is a file, not a folder` -> pass `--data` with a folder.

### port

Doctor first looks for the daemon of the `--data` folder (the way every command does, through
`daemon.addr` and its proof) and checks that daemon's port and `/mcp`, whatever `--port` says:
`ok port  127.0.0.1:N is held by the daemon of this data folder, durablebrowsers X`. Only when none
answers does it look at `--port`:

- `info port  127.0.0.1:4330 is free: no daemon runs` -> start one: the tray, `durablebrowsers start`
  or `durablebrowsers serve`.
- `FAIL port  127.0.0.1:4330 is taken by something that is not durablebrowsers` -> stop that program,
  or use another port: `durablebrowsers serve --port N`, and `--port N` on every command. (The
  commands that talk to a running daemon find it by `daemon.addr` in its data folder; `serve`,
  `start` and `update` need the port.)
- `start` says `the daemon ended before it answered` or `the daemon does not answer after 15s`, with the
  end of `daemon.log`: that is the reason (a port that is taken, a data folder that is locked). Run
  `doctor` with the same `--data` and `--port`.

### mcp

- `info mcp  not checked: no daemon answers on ...` -> start the daemon, then run doctor again.
- `ok mcp  ... answers and asks for a key`: the way a client sees it before it sends its key.
- `FAIL mcp  ... does not answer: ...` -> restart the daemon.
- `FAIL mcp  ... answered 404 Not Found` (or 502, 503) -> a proxy or another program is in the way:
  use the daemon's own address.
- `FAIL mcp ... answered <status> without a key` -> restart the daemon; a daemon never does that.

### claude

Asked of the daemon that answers (nothing when none does), one line for each place Claude Code has a
line of durablebrowsers (Windows, each running WSL distro, or this machine):

- `ok claude  Windows: the line of durablebrowsers and its skill`.
- `info claude  WSL · Ubuntu: Claude Code there has the line but not the durablebrowsers skill: ...` ->
  `durablebrowsers connect claude --wsl Ubuntu` installs it with the line (a new key: give `--tools`
  and `--workspace` as the old one had). Without the skill, agents are not told how the tools work or
  what the full tool set adds. See [Connect](Connect.md).
- `info claude  no Claude Code here has a line of durablebrowsers` -> `durablebrowsers connect claude`
  sets one up, with the skill. A client other than Claude Code is not looked at.

## Messages of the commands

- `no daemon runs on the data folder <folder> (it has no daemon.addr): start `durablebrowsers serve
  --data <folder>``: no daemon runs for that folder, or you named another `--data` than the daemon
  has. Start it (the tray, `start`, `serve`).
- `the daemon of the data folder <folder> does not answer on <address>: start ...`: the daemon ended
  without removing its file, or is stuck: `serve` again.
- `what answers on <address> is not the daemon of the data folder <folder> (stale daemon.addr?):
  nothing was sent`: another program took the address. Your token is never sent to it. Start the
  daemon again.
- `the data folder <folder> has no owner token: start `durablebrowsers serve --data <folder>``.
- `another durablebrowsers runs on the data folder <folder>: stop it, or give this one its own --data`:
  one daemon per data folder. Use `durablebrowsers stop`.
- `127.0.0.1:4330 is taken: is durablebrowsers running already?`: the same for the port; or another
  program has it.
- `the data folder <folder> cannot be closed to other users: ...`: the access list could not be set;
  fix the folder's rights or choose another `--data`.
- `a key needs --name`: `key create --name NAME`.
- `the daemon was asked to stop and still answers after 45 s`: a call is still ending; run `stop` again.
- `no key: set DURABLEBROWSERS_KEY or DURABLEBROWSERS_KEY_FILE (a key is made by `durablebrowsers key
  create`)`: `durablebrowsers mcp` found no key.
- `the daemon on <address> did not take the key: ...`: the key was revoked, has expired, or is wrong:
  `durablebrowsers key ls`, then make or rotate a key.
- `a daemon was started and does not answer for the data folder <folder> after <time>: see
  <folder>\daemon.log`: read that file.
- `a window is open on this data folder already`: `window` brings the open one forward instead.
- `the window could not be signed in: ...` or a window whose page does not load again: the window
  opens its page only while the daemon of its data folder proves it answers on the window's address.
  A daemon that stopped or started on another port, or another program on that port, gets no
  navigation: start the daemon, then `durablebrowsers window` again.
- `WebView2 is not installed: the page opens in the program that opens http addresses instead.`: the
  window needs WebView2; the page opens in your default browser.
- `WebView2 failed in step "<step>": <text> (HRESULT 0x<code>)`, then `User data folder: <folder>` and
  `Details: <data folder>\window.log`: WebView2, which draws the window, refused a step: `environment`
  (its browser process and the user data folder), `controller` (the view in the window), `start`,
  `settings`, `handlers`, `navigation` (the first page) or `page`. The code is Windows' own: `0x80070057`
  is "wrong parameter". The window opens the page in your default browser instead when it fails before
  it shows the page; after that the window ends with this message. What to do: read `window.log`
  (it also holds what WebView2's processes wrote, which a message box does not show), then try
  `durablebrowsers window` again from a terminal. When it repeats, update the WebView2 runtime (Microsoft's
  Evergreen runtime, via Windows Update or Edge's update), and stop the window's
  process (`msedgewebview2.exe` of the user data folder) if one stays. Deleting the user data folder
  signs the window out only (it signs in again by itself) and rules out a damaged
  folder. When it still fails, send the message and `window.log` with the issue.
  A refusal of the window's size or keyboard focus does not end the window: it is a line in
  `window.log` only.
- `a tray for the data folder <folder> runs already`: one tray per data folder.
- `no profile "x" in workspace default: `durablebrowsers profile ls` lists them` and
  `no workspace "x": `durablebrowsers workspace ls` lists them`: check the name.
- `no such login`: `durablebrowsers logins` lists the IDs.
- `"x" is no time: write 30d, 12h, 2027-01-31, "2027-01-31 18:00" or an RFC 3339 time`: for `--expires`
  and `--since`.
- `the janitor's run did not end within 2m0s: ...`: see [Limits and retention](Limits-and-retention.md).
- `usage: ...`: the command did not take what you typed; the line shows the forms.
- Messages of `update`: see [Update](Update.md).

## A client cannot use a browser

- The page says "This page opens signed in from a terminal: durablebrowsers open": its login ended.
  Every start of the daemon ends every login (also `update`, a reboot, `stop` and `serve`), and so do
  `logins end`, 30 days and a new `owner.token`. Run it. The window signs itself in again.
- The page says "The daemon started again, and this page belongs to its earlier start": every start
  of the daemon gives the page a new address (`http://<label>.localhost:<port>`). Run
  `durablebrowsers open`; close the old tab.
- `http://127.0.0.1:4330` or `http://localhost:4330` in a browser says "The page is not at this
  address": the page is only at the address `open` opens, which is new at every start of the daemon.
  Clients and commands keep calling `127.0.0.1`.
- An embedded view link stops after the daemon started again: the frame says "this view link has
  ended" (the embed page that stayed open), "This view link has ended" (the old token under the new
  address) or "The page is not at this address" (the frame reloaded on the old address). Every start
  ends every view link, whoever made it, since a program that held the port while the daemon was away
  may have been sent its token. Make a new one (`POST /api/v1/sessions/{id}/views`, with the key that
  made the old one) and frame its `embed`. Have `health` prove the daemon with `keyProofs` before the
  key goes out (`web/API.md`, `health`): right after a restart another program may hold the port.
- `[::1]:4330 is taken by another program: a browser would reach it at the page's address ...`: the
  daemon holds its port on `127.0.0.1` and on `[::1]`, since a browser reaches a name under `localhost`
  on `[::1]` first. Stop the program that holds `[::1]:4330`, or start the daemon with another `--port`.
- The page says "The daemon did not answer: Something else answers on the daemon's port ... nothing
  was signed or sent": a program that is not the daemon answered. The page checks the daemon's
  signature (its key of this start) at every sign-in, on every socket and before every change it sends,
  so what you type goes to the daemon alone. Stop that program, or start the daemon and open the page
  anew with `durablebrowsers open`.
- 401 or "key" errors in the client: the key is wrong, revoked or expired (`durablebrowsers key ls`
  shows the end), or the line was pasted without its label. Make a key per client.
- The client says a tool is not in its set and names the set that has it: `durablebrowsers key tools ID
  full`.
- `busy`: every browser is in use and the call waited its time. See
  [Limits and retention](Limits-and-retention.md).
- A page asks for a login again after a sleep: the session had no profile, or the site's cookie does not
  survive a restart. Open the profile in the page ("Open to log in") and sign in by hand.
- Chrome itself starts but a profile comes back signed out, or nothing starts: another process of a
  browser that was killed may still hold the profile folder for up to a minute. Wait and call again;
  the daemon never starts a second browser on one profile.
- Your own Chrome is never touched: the daemon starts browsers of its own on its own profile folders.
- A dev server on this machine: the browsers take a certificate on `localhost`, `*.localhost`,
  `127.0.0.1` and `[::1]` that is self-signed or otherwise untrusted, so `https://localhost:8443` opens;
  every other site keeps its certificate checks. An address given without a scheme opens as `http://`
  when its host is this machine, an IP address or a private name (one word, `.local`, `.internal`,
  `.lan`, `.home.arpa`), as Chrome's address bar does, and as `https://` otherwise: `localhost:3000` is
  `http://localhost:3000`. The workspace's address rules still decide whether such a host opens at all.

## How fast this machine is

```bash
durablebrowsers bench --sessions 30
```

measures the numbers the work is held to on a daemon of its own: a temporary data folder and a port
the system picks, so your daemon, your data and port 4330 are not touched, and real Chrome with
temporary profiles. It opens ephemeral sessions (warm, then cold with the warm browser off), snapshots a page with 3000 elements, holds
`--sessions` sessions with a profile (ten of them in use), puts them to sleep and wakes them, and
watches the idle daemon. A run takes a few minutes and starts up to `--sessions` browsers.

It prints one row for each line of the budget table: what, the budget, what was measured and a verdict
(`ok`, `OVER`, `n/a` or `not measured`). Times are the median of the runs; the longest is printed too.
The two rows about memory of 30 sessions and of five live browsers are judged only with 30 sessions
(five for the second); on another number the row says `n/a`. The cold open has no budget: it says
`n/a: no budget` and only states the time Chrome takes to start. The two rows of the page (30 tiles, the
focused pane) are not measured. The command exits with an error when a row is `OVER`.

## Where the log is

A daemon started by `serve` writes its log to its terminal. One started by `start`, the tray, `window`
or `mcp` writes `daemon.log` in the data folder, without keys or tokens. The activity of sessions is
in the page's Activity view and `durablebrowsers log export`.
