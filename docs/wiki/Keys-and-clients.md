# Keys and clients

A key lets a client use a workspace's browsers. Keys are stored as hashes: the secret is shown once,
by the command (or the page's "Create a key") that made it.

## One key and one label per client

```
durablebrowsers key create --name NAME [--workspace default] [--client LABEL]
                           [--tools core|full|NAME,NAME] [--role control|view] [--expires 30d|DATE] [--cdp]
                           [--default-profile NAME]
```

- `--default-profile NAME`: a session the key opens without naming a profile gets that profile (so it has no ephemeral sessions).
- `--name` is required: `durablebrowsers: a key needs --name`.
- `--client` is the label (default `claude-code`). The client goes to `/mcp/c/<label>`, so the log and
  the page say which client called. A browser belongs to the key, the label and the folder the client
  works in: `durablebrowsers mcp` sends its folder, so Claude Code sessions in two folders (two
  repositories, or two worktrees of one) on one line get a browser each, and a session started again
  in the same folder gets its browser back (within the workspace's `currentFor`, 30 minutes by
  default, of its last call). Two clients on one label that send no folder (an HTTP
  client) share one browser: give each its own label.
- `--tools` is the set of tools the client sees: `core` (the default), `full`, or names separated by
  commas. `core` is what most agents need, a UI review included: open, navigate, snapshot, read, find,
  click, type, press, fill, hover, scroll, viewport (any size), screenshot, tabs, wait, workflow and
  close. `full` adds the rest: select, drag, upload, batch, evaluate, console, network, cookies, state,
  dialogs, downloads, hand-off, secrets, render, animation, watch and transcript. A tool outside the set
  is refused, and the answer names the set that has it. An agent on a key short of `full` is told,
  when it connects, which tools `full` adds and that you can widen the key (`key tools` below).
- `--role view` makes a key that reads the state, the log and the pictures over REST and calls no tool;
  it has no MCP line to paste.
- `--expires` is when it stops working: `30d`, `12h`, a date or an RFC 3339 time.
- `--key-file PATH` writes the key to that new file (0600, its missing folders made; refused when it exists, before a key is made)
  and prints no key: the lines to paste then name the file. See [First start](First-start.md).
- `--cdp` lets the key open the CDP door of its sessions, so that Playwright or Puppeteer drives one
  (see below). Off by default; a view key never has it.

## Showing files without a server (browser_render)

An agent that wrote a page (HTML, its CSS, a picture) can see it with `browser_render` instead of
starting a development server: it gives the files, and gets back a picture of the page, its title, the
first console errors and the requests that failed (a file it did not give, a host the address rules
refuse). The files are shown in a new tab of its session and served by the browser from memory, at an
address of their own (`https://r-….render.invalid/`) that only that session's tabs can open and that
goes nowhere on the network. The tab closes after the picture, unless the agent asks to `keep` it;
the files are forgotten when the tab closes or the session ends or sleeps. At most 200 files and
10 MB a call.

- It is in the `full` set, not `core`: give the key `--tools full`, or a list of tool names that
  includes `browser_render` (a list names every tool the key has).
- Through `durablebrowsers mcp` the agent may give `dir`, a folder on its own machine, instead of the
  files: the bridge reads it (dot files and folders and `node_modules` are left out, and the answer
  says which) and sends its files. The daemon itself never reads a folder for it.

## Pictures, PDFs and first frames

- `browser_screenshot` takes the view, the whole page, one element (`ref`, scrolled into view) or a
  part of the view (`clip`, CSS pixels). Every picture a tool answers with has an id, like
  `s_7fk2mq-p4`: `browser_screenshot {"id": …}` gives it back to any key of the same workspace, and
  `GET /api/v1/pictures/<id>` to anyone who may see the session. A session keeps its last 50
  pictures (8 MB each, 64 MB in all) for a day in its folder (`sessions/<id>/pictures`); they go
  with the session, and stay while it sleeps.
- `browser_navigate` with `frames` (`[0, 100, 300, 1000]`, at most 8, up to 10 000 ms) takes
  pictures at those times after the navigation began, for what a page shows before its scripts
  ran; the answer gives their ids, one sheet of them and when the page was shown and loaded.
- `browser_pdf` (full set) reads a PDF as text, the one the tab shows, an address or a download,
  paged, and with `pictures` up to 4 pages as pictures. Chrome gives the file and draws the pages;
  the daemon reads their text itself. An encrypted PDF, or one whose fonts carry no map of their
  letters (many scans and CJK files), has no text there: its pictures still show it.
- Only Chrome runs here: no Firefox or Safari engine (not planned for this release).

## From WSL

Set up a Claude Code in WSL with `durablebrowsers connect claude --wsl <Distro>` (in a Windows
terminal) or the app's Connect view: see [Connect Claude Code](Connect.md). It uses the Windows
binary's own bridge: WSL starts Windows programs, and the bridge reaches the daemon on Windows'
loopback as for a Windows client (it starts the daemon when none runs), so the distro's networking,
NAT or mirrored, does not matter. The key file stays on Windows, in `<data folder>\clients`.

By hand, `durablebrowsers connect line --wsl <Distro>` makes the key and its file and prints the line
to run in the distro:

```
claude mcp add --scope user durablebrowsers --env 'DURABLEBROWSERS_KEY_FILE=C:\Users\<you>\.durablebrowsers\clients\claude-code-wsl-ubuntu.key' --env WSLENV=DURABLEBROWSERS_KEY_FILE -- /mnt/c/Users/<you>/AppData/Local/Programs/durablebrowsers/durablebrowsers.exe mcp --client claude-code-wsl-ubuntu
```

`WSLENV` without a flag hands the key file's Windows path to the Windows program as it is; the key
itself never goes on a command line. A distro with interop off cannot start the bridge: add
`[interop]` and `enabled=true` to its `/etc/wsl.conf`, then `wsl --shutdown`. The project of the
browser is the WSL folder Claude Code runs in, and its origin remote is read by the distro's own git.

## From a Linux host over SSH

A Claude Code on a Linux host has no `daemon.addr` and no Windows binary: it reaches the daemon
through a port that SSH forwards to the host's loopback. Use the release's Linux `durablebrowsers`
(the same binary as the daemon's Linux build) as the bridge:

1. Forward the daemon's port from the machine that runs the daemon, to the host:
   `ssh -R 127.0.0.1:4330:127.0.0.1:4330 HOST` (the daemon is on 4330 unless `serve --port` says
   otherwise; use another port on the host's side if 4330 is taken there).
2. Put the key in a file on the host, `chmod 600`. Make the key with `key create --name NAME
   --client LABEL` and copy the secret over a channel of your own; the key is never an argument.
3. On the host:

```
claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=$HOME/.durablebrowsers.key -- durablebrowsers mcp --url http://127.0.0.1:4330 --client worker-7
```

(or `--key-file PATH` on the line; the key itself is only in a file or `DURABLEBROWSERS_KEY`.)

- `--url` must be `http://` with a loopback IP address (`127.0.0.1`, `::1`) and a port, nothing
  else; a name such as `localhost`, another host or another scheme is refused before anything is
  sent. The bridge starts no daemon: with the forward down it says no daemon answers there.
- What is proved, and when: on every connection the bridge opens to the address (at its start, and
  again whenever the forward dropped and a call connects anew), it first asks `health` over that
  connection with a fresh random challenge and the key's id, and the daemon answers with a proof
  made from what it stores of the key. The bridge makes the same from the key in its file and sends
  the key on that connection only when they match. So a program that took the forwarded port on
  the host, at the start or after the forward went down, does not know the key and gets nothing:
  the call fails and the bridge says that what answers does not know this key. The same comes from
  your own daemon when the key was revoked or ended, or after a rotation's grace for the old
  secret: put the new key in the file. What the proof cannot stop is a program that passes every
  byte on to the daemon itself; on the host that needs the forwarded port, so forward to a port
  only you use. `health` says nothing of which keys exist to whoever asks. `--data` names a folder whose
  `owner.token` proves the daemon instead (a bridge on the daemon's own machine): a bridge given it
  checks that proof, on every connection as well, and refuses a daemon that does not match. Without `--data` the default folder
  is not read for this.
- `--client` is the label of the session: give each session or worker its own, and the log and the
  page say which called. The bridge sends its working folder and the folder's `origin` remote as
  on Windows, so two folders on one label still get a browser each.
- The address rules of the workspace apply to what the pages reach on the daemon's machine, not on
  the host: `localhost:3000` in a page is the daemon machine's. Allow a worker's dev servers on
  the daemon's machine by a range, for example `allowedHosts: ["localhost:4300-4399"]`, and block
  an app's own services the same way (`blockedHosts`: `["127.0.0.1:5000-5099"]`).

## The CDP door: Playwright and Puppeteer

A key with `--cdp` connects a DevTools client to one session at
`ws://127.0.0.1:PORT/api/v1/sessions/SESSION/cdp`, with the key in the `Authorization: Bearer` header,
never in the address; for Playwright, `chromium.connectOverCDP(url, {headers: {Authorization: ...}})`.
It sees that session's tabs and nothing else of the browser, the daemon's address rules still hold,
and it opens only `http`, `https` and `about:blank`. While the door is open, the session's tool calls
are refused ("its CDP door is open"), the session does not sleep for being idle, and when you take
control of the session in the app the door only watches until you give control back. A session that
was given a secret opens no door until it sleeps or closes, and one that had a door takes no secret
until then. The log has a
line when a door opens and one when it closes. `durablebrowsers key cdp ID on|off` gives the door or
takes it away; taking it away closes the key's open doors.

The paste lines it prints are described in [First start](First-start.md).

## Look after them

```
durablebrowsers key ls                    ID NAME WORKSPACE ROLE TOOLS EXPIRES CREATED LAST USED
durablebrowsers key tools ID core|full|NAME,NAME
durablebrowsers key expires ID 30d|DATE|never
durablebrowsers key cdp ID on|off
durablebrowsers key rotate ID [--grace 1h]
durablebrowsers key revoke ID
```

`key ls` never shows a secret. `rotate` prints a new secret once and says how long the old one keeps
working (the grace: 1 hour by default, 0s to 7 days); paste the new one into the client before then.
`revoke` stops a key at once ("ID revoked"). The page's Keys (under Setup in the menu) does the same.
A key's role never changes: make a new key.

## Keys for an app

```
durablebrowsers app-key create --name NAME [--max-workspaces N --max-sessions N --max-live N] [--cdp] [--key-file PATH]
durablebrowsers app-key ls
durablebrowsers app-key revoke ID
```

An app's key makes and manages workspaces of its own over REST (`web/API.md`), within those limits. It
has no MCP; the workspaces it makes get their own keys. Revoking it leaves its workspaces with you.
Workspaces: `durablebrowsers workspace ls | create NAME | rm NAME` (`rm` closes its sessions, revokes
its keys and trashes its profiles).

## For an app that starts agents

An app (softpipe, say) that starts one agent per task provisions it like this:

1. **One app key**, by the owner: `durablebrowsers app-key create --name softpipe --key-file
   softpipe.key`. The secret goes into a new file that only you can read and is printed nowhere (an
   existing file is refused, and no key is made).
2. **A workspace per project**, by the app over REST with that key: `POST /api/v1/workspaces`
   (`web/API.md`). Its profiles, logins and limits are the project's.
3. **A key per agent session**, by the app: `POST /api/v1/workspaces/{ws}/keys` with a `name`, and a
   `defaultProfile` when the agent's browser should keep its logins (the owner does the same by hand
   with `durablebrowsers key create --default-profile NAME`). The agent's client label is its own:
   start its bridge with `--client LABEL` (or use `/mcp/c/LABEL`), one label per session, so the log,
   the page and `GET /api/v1/sessions?client=LABEL` tell the sessions apart. A session the key opens
   without naming a profile gets the default profile; a key with a default has no ephemeral sessions
   and serves one client at a time (a profile holds one session: a second client on the same key
   gets `in_use` for it), so give each concurrent agent its own key.
4. **Hand the key to the agent in a file**, never in an argument or the environment's value:
   `DURABLEBROWSERS_KEY_FILE=/path/key durablebrowsers mcp --client LABEL`. `durablebrowsers key create
   --key-file` writes it that way; over REST the app writes the `secret` of the answer into its own
   file, once.
5. **Look at what it does**: `GET /api/v1/sessions?key=KEY_ID` lists what one key holds, and
   `GET /api/v1/sessions/{id}/picture` is the session's last still as a JPEG, also while it sleeps
   (404 before it had a page).
6. **When the agent ends**: `DELETE /api/v1/keys/{id}?closeSessions=1` revokes its key and closes
   every session it holds in one call; the profiles stay, so the next key with the same
   `defaultProfile` finds the logins.

`durablebrowsers app-info --json` says what the app needs to find us: the binary's path, its version,
the data folder, the daemon's address (or `"running": false` and `"daemon": null` when none runs; it
starts none) and the form of the MCP address, `http://<address>/mcp/c/<label>`. It needs no key, sends
no token and prints no secret.

## The log

`durablebrowsers log export [--workspace W] [--session ID] [--since 7d] [--until DATE] [--out FILE]`
writes the activity log as JSON lines, oldest first. Text typed into password fields is masked there.
