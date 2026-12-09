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
(`open --print` prints the address, whose one-time ticket works once, within a minute). The page has
an address of its own for each start of the daemon, `http://<32 letters and digits>.localhost:4330`:
a tab of an earlier start says "The daemon started again, and this page belongs to its earlier
start": run `durablebrowsers open` again then. The window signs itself in at the new address.
`http://127.0.0.1:4330` is where clients and commands call the daemon; the page is not there.

The page has a rail on the left. At its top, under "Search or run…" (Ctrl K, the palette: every
command and every tool), the workspace shown: its name, how many sessions it has and a red count of
failed ones; click it to choose another workspace, **All workspaces**, or make a new one. Under it:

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

**All workspaces**, the switcher's choice under the workspaces, shows the sessions of every workspace
together: the strip, Panes and Overview hold them all, each with a small chip that names its workspace.
Its panes have a layout of their own, kept apart from each workspace's. A new session (the strip's +,
a pane's New session, or N) asks which workspace it opens in, the last one you chose first; Overview's
"Open a session" has the same choice beside it. The views that belong to one workspace (Activity,
Projects, Replays, Profiles, Workflows, Sites, Settings, Keys, Connect) show the last workspace you chose,
with a line on top that says so and lets you pick another without leaving All workspaces.

A rail entry opens the tab you had open there last; clicked again it opens the first. At the rail's
foot are the browsers running and their memory against the budget, the daemon's version and the
switch between the dark and the light theme. The theme, the workspace you chose (All workspaces too) and
the layout of each workspace's panes and of All workspaces' are kept by the daemon in its data folder, not in the browser (whose storage is lost
at every start, as the page's address is new each time): after `stop` and `serve`, or an update, and
`durablebrowsers open`, the page shows them again. Addresses of the page from before (`#/overview`,
`#/keys`, `#/sites/…`) open the same view in its new place.
Then give your client a task: its first `browser_navigate` opens a browser, and
`browser_open {"profile": "gitlab"}` opens one that keeps its logins.

## 6. Working in a session

The layout choice at the right of the session strip splits Panes into 1, 2, 3, 4, 6 or 9 panes, or
**Auto** (the first choice, and where a workspace starts): a pane per session, the grid growing and
shrinking through 1, 2, 3, 4, 6 and 9 as sessions start and end. A session that starts goes into the
first free pane on its own (on Auto into a new one, up to nine); in a fixed layout without a free pane
nothing moves, and the strip shows it. Emptying a pane on Auto closes the gap.

A pane's picture fills the pane at the page's own shape, whether the pane is focused or not: focusing
a pane only marks its border and number. The picture is as sharp as the pane is large on your screen;
after you resize the window it sharpens or eases a moment later. Every live pane shows the session's
tabs.

When a session takes a screenshot, its pane and its tile in Overview flash briefly in the agent's
colour, with a label counting the pictures of that flash (a screenshot of several devices counts each,
and screenshots in quick succession add up). With reduced motion set in your system the flash is a
still outline.

A session's pane takes your mouse (click, double and right click, hover, drag, the wheel), your keys,
pastes and what an input method composes, and sends them to the page. Under the pane's address the
choice of who works in the page has three settings:

- **Agent** (the default): only the agents work, and the pane takes no input; you watch.
- **Both**: you and the agents work, one act at a time in the order they come.
- **You**: only you work. An agent's call waits for you to give control back, at most
  as long as it said it would wait, then answers that the owner has control.

In a narrow pane only their icons show; the pointer on one says what it does.

In every pane you see where an agent is about to act: its cursor, labelled with its client,
glides to the element, which is outlined with its ref and the tool for a moment. Each client has a
cursor of its own. **Show refs** outlines every ref of the agent's last snapshot (up to 300) and
updates after each snapshot. Both are drawn by the app over the picture; nothing is added to the page.

When an agent hands the page to you (`browser_handoff`, it waits in Needs you), a pane on Agent
switches to Both, so you can type at once.

Control goes back to Agent when the session closes or the daemon restarts. "Pause" puts the session
to sleep, and it wakes on its next call; a session without a profile cannot sleep and closes instead.
