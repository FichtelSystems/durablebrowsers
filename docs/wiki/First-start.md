# First start

## 1. Start the daemon

After `install`, log off and on, or run `durablebrowsers tray` (the icon, and the daemon), or
`durablebrowsers start` (the daemon alone). `start` waits until the daemon answers (at most about 15
seconds) and says `durablebrowsers runs on http://127.0.0.1:N`. When the daemon ends first (its port is
held by another program, say) or does not answer in time, `start` exits with an error that holds the last
lines of `daemon.log` and points to `durablebrowsers doctor`. The next step needs a running daemon. `durablebrowsers window` starts it too when none runs.
Without the install, `durablebrowsers serve` runs the daemon in your terminal.

On its first start with an empty data folder the daemon makes the workspace `default`. Run in a terminal (`serve`), it says:

```
First start: the workspace "default" is made in <data folder>.

  1. Set Claude Code up, with one button in the app's Connect view (durablebrowsers open), or here:

     durablebrowsers connect claude                 Claude Code on this machine
     durablebrowsers connect claude --wsl Ubuntu    Claude Code in a WSL distro

     (a key in a file, the line of durablebrowsers in Claude Code, the skill, then a check)
  2. Check it:     durablebrowsers connect check

Another client: durablebrowsers key create --name NAME --key-file <file> prints the lines to paste.
```

The daemon never makes a key itself: a key is shown once, by the command that made it.

## 2. Claude Code

`durablebrowsers connect claude` sets Claude Code on Windows up, `durablebrowsers connect claude --wsl
<Distro>` the one in a WSL distro, each with a key of its own in a file, and checks the line; the app's
Connect view does the same with a button. What each step does, and what to do when one cannot run:
[Connect Claude Code](Connect.md). Then start a new Claude Code session.

## 3. A key for another client

For any other client, or for Claude Code set up by hand, make a key yourself:

```
durablebrowsers key create --name claude --client claude-code --key-file ~/.durablebrowsers.key
```

`--name` is required (what the key is for). `--client` is the label the client goes by in the log
and the app; each client gets its own, and its own path `/mcp/c/<label>`. `--key-file` writes the key
to that new file (mode 0600 where the system has modes; an existing file is refused before any key
is made; a relative path is made absolute) and prints no key. It then prints the lines to paste: the
bridge for Claude Code first, then the HTTP line for a client that cannot run a program, then a
`.mcp.json` (also Cursor's `.cursor/mcp.json`):

```
The key is in <the file> (shown nowhere else). Paste one of these into the client (label claude-code):

Claude Code, every folder (the key stays in a file, never in an argument):

  claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<the file> -- durablebrowsers mcp --client claude-code

A client that cannot run a program, over HTTP (run in the project; Windows cmd does not expand $PWD):

  claude mcp add --transport http durablebrowsers http://127.0.0.1:4330/mcp/c/claude-code --header "Authorization: Bearer $(cat <the file>)" --header "Durable-Project: $PWD"
...
```

Run the first line once, in any folder: it is in user scope, so every Claude Code has the browser. The
bridge sends its folder as the project, so each folder gets its own browser, and starts the daemon
when none runs.

Without `--key-file` the command prints the key once (`dbk_...`), before the same lines with the key in
place of the file, and the stdio line names `<file with the key>`. Copy the key now: it cannot be shown
again (make another, or [rotate](Keys-and-clients.md) it). Do not put a key in a script that others
read. The stdio line takes the key from a file (`DURABLEBROWSERS_KEY_FILE`) or `DURABLEBROWSERS_KEY`,
never from an argument. The page's key view cannot write a file: its Claude Code line keeps a
placeholder for it; save the key into a new file for yourself, or make the key in a terminal.

## 4. Check

```
durablebrowsers doctor
```

```
ok    browser   C:\Program Files\Google\Chrome\Application\chrome.exe, 158.0.8127.108
ok    data      <data folder> can be written
ok    port      127.0.0.1:4330 is held by durablebrowsers 0.1.0
ok    mcp       http://127.0.0.1:4330/mcp answers and asks for a key
```

A line marked `FAIL` has an arrow line saying what to do; see [Troubleshooting](Troubleshooting.md).
`info` is not a fault (for example, no daemon runs yet).

`durablebrowsers connect check [--wsl <Distro>]` runs the line Claude Code has there and says how many
tools answered.

## 5. The window

```
durablebrowsers window
```

opens the page in a window of its own, signed in, and starts the daemon when none runs. Size and
place are remembered. A second `window` on the same data folder brings the first forward. Where
WebView2 is missing it says "WebView2 is not installed: the page opens in the program that opens
http addresses instead." and opens your default browser. `durablebrowsers open` always does that
(`open --print` prints the address, whose one-time ticket works once, within a minute). Each start
of the daemon signs the page in a browser out: run `durablebrowsers open` again then. The window
stays signed in.

The page has a rail on the left. At its top, under "Search or run…" (Ctrl K, the palette: every
command and every tool), the workspace shown: its name, how many sessions it has and a red count of
failed ones; click it to choose another workspace or make a new one. Under it:

- **Workspaces**: every workspace, to make, rename (Rename) or delete (the bin; it asks first, closes
  its sessions, revokes its keys and puts its profiles in the trash; the last one is kept). Its tabs
  **Keys** (the keys of the workspace shown, and the app keys) and **Connect** (see
  [Connect Claude Code](Connect.md)).
- Then the workspace shown, under its name:
  - **Panes**: its sessions, with the tabs Panes (the live panes, the default), Overview (every session
    as a tile; O switches), Activity, Projects, Replays, Profiles and Needs you. Needs you covers every
    workspace; its amber count, when something waits, is on its tab and on Panes in the rail.
  - **Workflows & Sites**: the tabs Workflows and Sites.
  - **Settings**: the workspace's settings and the daemon's.

A rail entry opens the tab you had open there last; clicked again it opens the first. At the rail's
foot are the browsers running and their memory against the budget, the daemon's version and the
switch between the dark and the light theme. Addresses of the page from before (`#/overview`,
`#/keys`, `#/sites/…`) open the same view in its new place.
Then give your client a task: its first `browser_navigate` opens a browser, and
`browser_open {"profile": "gitlab"}` opens one that keeps its logins.

## 6. Working in a session

A session's pane takes your mouse (click, double and right click, hover, drag, the wheel), your keys,
pastes and what an input method composes, and sends them to the page. Under the pane's address the
choice of who works in the page has three settings:

- **Both** (the default): you and the agents work, one act at a time in the order they come.
- **You**: only you work. An agent's call waits for you to give control back, at most
  as long as it said it would wait, then answers that the owner has control.
- **Agent**: only the agents work, and the pane takes no input; you watch.

In a narrow pane only their icons show; the pointer on one says what it does.

In the focused pane you see where an agent is about to act: its cursor, labelled with its client,
glides to the element, which is outlined with its ref and the tool for a moment. Each client has a
cursor of its own. **Show refs** outlines every ref of the agent's last snapshot (up to 300) and
updates after each snapshot. Both are drawn by the app over the picture; nothing is added to the page.

Control goes back to Both when the session closes or the daemon restarts. "Pause" puts the session
to sleep, and it wakes on its next call; a session without a profile cannot sleep and closes instead.
