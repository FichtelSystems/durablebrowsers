# durablebrowsers

Browsers for your agents, kept alive and in view. A client (Claude Code, any MCP client, an app
over HTTP) asks for a browser and gets one that outlives it, with its logins kept. You watch
every one live in one window and take the mouse when a page needs you.

This wiki is for the person who runs it. It says what to do, what you will see, and what to do when
it goes wrong. Every page describes what the program does today; what is only planned is marked
"not built yet" or "after 1.0".

1. [Install](Install.md): put it on your machine, per user, no administrator rights.
2. [First start](First-start.md): the daemon, Claude Code set up, the check, the window.
3. [Connect Claude Code](Connect.md): one command or button sets Claude Code up on Windows and in each WSL distro.
4. [Profiles and logins](Profiles-and-logins.md): how a browser keeps its logins, and the logins of your own page.
5. [Keys and clients](Keys-and-clients.md): one key and one label per client; roles, tool sets, ends, rotation.
6. [Other machines](Other-machines.md): agents on another machine (a VPN peer, a Linux box) reach the daemon over TLS with a key.
7. [Limits and retention](Limits-and-retention.md): how many browsers at once, and what the janitor deletes and when.
8. [Browsers](Browsers.md): the installed Chrome, Chrome for Testing builds pinned per profile, and what a Chrome update does.
9. [Approval rules](Approval-rules.md): calls that wait under "Needs you" until you approve them.
10. [Replays and workflows](Replays-and-workflows.md): every session records its steps with pictures; played, kept, exported and imported in the page; workflows saved from them and edited in the page; sites with notes for agents and the profile to use there; projects with their sessions; running a workflow comes after 1.0.
11. [Update](Update.md): the installed program replaced by a newer one, with a way back.
12. [Privacy](Privacy.md): what stays on your machine and what is sent nowhere.
13. [Troubleshooting](Troubleshooting.md): what `doctor` checks and what each message means.

The commands, in one place: run `durablebrowsers help`. Every command but `serve` takes
`--data DIR` (default `~/.durablebrowsers`, which says which daemon you mean) and the owner's
commands take `--json`.
