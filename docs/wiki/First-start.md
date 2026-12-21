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

opens the page in a window of its own, signed in, and starts the daemon when none runs. It first opens
centred on the screen under the mouse, at most of its size; after that size and place are remembered,
unless that place is off every screen or too small for its screen's scale. The page follows the Windows
scaling of the screen it is on and the Windows text size (Settings > Accessibility > Text size).
Ctrl+Plus, Ctrl+Minus and Ctrl+0 zoom it (Ctrl and the mouse wheel too), and the window opens at that
zoom next time. A second `window` on the same data folder brings the first forward. Where
WebView2 is missing it says "WebView2 is not installed: the page opens in the program that opens
http addresses instead." and opens your default browser. `durablebrowsers open` always does that
(`open --print` prints the address, whose one-time ticket works once, within a minute). The page has
an address of its own for each start of the daemon, `http://<32 letters and digits>.localhost:4330`:
a tab of an earlier start says "The daemon started again, and this page belongs to its earlier
start": run `durablebrowsers open` again then. The window signs itself in at the new address.
`http://127.0.0.1:4330` is where clients and commands call the daemon; the page is not there.

The page has a bar on top: **Live** (every running session of every workspace as a tile, the
default), **Needs you** (hand-offs, approvals, failed sessions and limits in every workspace; its amber
count shows on every view), "Search or run…" (Ctrl K, the palette: every command and every tool), the
browsers running against the most allowed (amber from 90 %, or the memory when that is fuller; point at
it for both), a dot that is green while the daemon answers, the switch between the dark and the light
theme, and the menu (the three lines at the right) with two groups:

- **Setup**, what you set up once: **Connect** (see [Connect Claude Code](Connect.md)), **Keys** (the
  keys of a workspace, and the app keys), **Profiles**, **Workspaces** (make, rename (Rename) or delete
  (the bin; it asks first, closes its sessions, revokes its keys and puts its profiles in the trash; the
  last one is kept)), **Browsers** (see [Browsers](Browsers.md)) and **Settings** (a workspace's settings
  and the daemon's).
- **Library**, what your agents build up: **Workflows**, **Sites**, **Replays**, **Projects** and
  **Activity**.

Each opens as a page with the other views of its group as tabs. The views that belong to one workspace
(all but Workspaces and Browsers) show the workspace picked at the right of the tabs when there is more
than one.

Under the bar on Live is a row of your projects with something running: **All** first, then one chip per
project with a two-letter mark (its shape and fill are the project's own and stay the same), its name
and how many of its browsers run. A project is the folder the agent works in; a client that names none
is shown by its label in its workspace, your own sessions as **You**. Two projects of one name show
their workspace, or their parent folder, beside it; an amber dot says one of them waits for you. Click
a chip, or the project on a tile, and the grid shows only that project; its head names the project, its
folder (point at it for the remote), its workspace, what runs, and links to its **Activity** and its
**Details** (Projects in Library). The address keeps it (`#/live/…`), so a link or a reload shows it
again. When its last browser goes to sleep it stays chosen: "No browsers running in …", with its asleep
sessions below and **Show all**. The chips keep their order while the page is open. **New session**
(or N) opens in the chosen project's workspace, or in the only one; otherwise it asks which workspace.

The theme and the workspace you picked are kept by the daemon in its data folder, not in the browser
(whose storage is lost at every start, as the page's address is new each time): after `stop` and
`serve`, or an update, and `durablebrowsers open`, the page shows them again. Addresses of the page from
before (`#/overview`, `#/keys`, `#/sites/…`, `#/settings`) open the same view in its new place;
`#/overview` opens Live.
Then give your client a task: its first `browser_navigate` opens a browser, and
`browser_open {"profile": "gitlab"}` opens one that keeps its logins.

## 6. Working in a session

**Live** shows every session that runs or is starting, those that ran before the page opened too, as
a tile, in the order they were opened. It arranges itself by their count: one fills the view, two sit
side by side (one above the other in a tall, narrow window), three are one large and two small, four a
two by two, five and six two rows; more flow in up to four columns and scroll. A session that starts
comes in with a short movement (none with reduced motion set in your system); one that ends leaves. No
layout is chosen or kept.

A tile's head names the session's project (a click opens it in Projects), its page and the client that
holds it, with its state; under the picture is its last call and how long ago. A tile whose session
waits for you (an approval, a hand-off) is outlined in amber and says what it waits for; one whose last
call failed says so in red. Sessions that sleep are folded under the grid as "N asleep": open it to
see them, and **Wake** starts one again on its page with its logins.

Click a tile (or press its digit, 1 to 9) to enlarge the session: its address bar, its Chrome tabs, who
works in it, Pause, Log, Replay and Close, with the other running sessions in a strip below. Escape or
**Live** at its top left goes back to the grid where you left it. The enlarged session has an address of
its own (`#/s/<id>`), so a link to it opens it. **New session** (or N) opens one for your own hands,
enlarged.

A picture fills its place at the page's own shape. It is as sharp as it is large on your screen; after
you resize the window it sharpens or eases a moment later. A picture out of view costs nothing: its
stream stops until it is scrolled back.

When a session takes a screenshot, its tile and its enlarged view flash briefly in the agent's
colour, with a label counting the pictures of that flash (a screenshot of several devices counts each,
and screenshots in quick succession add up). With reduced motion set in your system the flash is a
still outline.

An enlarged session takes your mouse (click, double and right click, hover, drag, the wheel), your keys,
pastes and what an input method composes, and sends them to the page (Escape there leaves the page's
keys; a second Escape goes back to the grid). Under its address the choice of who works in the page has
three settings:

- **Agent** (the default): only the agents work, and the page takes no input; you watch.
- **Both**: you and the agents work, one act at a time in the order they come.
- **You**: only you work. An agent's call waits for you to give control back, at most
  as long as it said it would wait, then answers that the owner has control.

In a narrow window only their icons show; the pointer on one says what it does.

In an enlarged session you see where an agent is about to act: its cursor, labelled with its client,
glides to the element, which is outlined with its ref and the tool for a moment. Each client has a
cursor of its own. **Show refs** outlines every ref of the agent's last snapshot (up to 300) and
updates after each snapshot. Both are drawn by the app over the picture; nothing is added to the page.

When an agent hands the page to you (`browser_handoff`, it waits in Needs you), a session on Agent
switches to Both, so you can type at once.

Control goes back to Agent when the session closes or the daemon restarts. "Pause" puts the session
to sleep, and it wakes on its next call; a session without a profile cannot sleep and closes instead.
