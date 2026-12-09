# Profiles and logins

Two different things are called a login here. A profile keeps a site's login for a browser; a
login of your page keeps your page signed in. This page is about both.

## Profiles: how a browser keeps its logins

A session without a profile is a throwaway: when it ends, it is gone. A session on a named profile
keeps its cookies and site data in a folder of the data folder (`profiles/`), sleeps when nobody
uses it, and wakes on the next call with the logins still there. The client names it:
`browser_open {"profile": "gitlab"}`; a new name makes a new profile. One browser runs on a profile
at a time.

Sleeping saves each tab's address, title, scroll position and `sessionStorage`. What was typed into a
form and not sent is lost, and the page is loaded again (the answer says so). A session with no
profile cannot sleep: it closes instead.

Chrome encrypts cookies for your Windows account, so a profile folder only works for you on this
machine. Do not copy it to another one.

A full profile runs on the installed Chrome, or on a Chrome for Testing build it is pinned to (the
**Runs on** column of Profiles, or `durablebrowsers browsers pin`): see [Browsers](Browsers.md).

### Full and light profiles

A profile has a mode, shown in the Mode column of Profiles:

- **full** (what a new profile is): a whole Chrome profile folder, and its session is a browser of
  its own. Everything a site stores is kept.
- **light**: only the logins. Its cookies, and the localStorage and IndexedDB of the sites its
  session had open, are kept in one file of its folder (`light.state`), sealed for your Windows
  account as the secrets are; its session runs as a tab of a shared browser, in a context of its
  own that no other tab sees. It starts as fast as a throwaway session and takes a fraction of the
  memory. The file is saved when the session sleeps, when it closes and every 5 minutes while it
  runs. **Not kept**: service workers, the cache, permissions a site was given, history, and the
  storage of a site the session left before its last save (what was saved of it earlier stays).

"Make light" and "Make full" in Profiles change the mode (or `PATCH /api/v1/profiles/{id}` with
`{"mode": "light"}`; a new profile can be made light with `"mode": "light"`). If a session runs on
the profile, it is put to sleep first and wakes in the new kind on its next call. The cookies are
carried over: from the folder into the file, or back. localStorage and IndexedDB stay where they
were made: the folder's stay on disk, unused, while the profile is light, and the file's stay in it
while the profile is full. A light file that cannot be opened (made by another Windows user,
damaged, or written by a newer version) stops its session from starting rather than run it signed
out; Reset empties the profile. The file from before the last save is kept beside it and used when
the file is damaged. A save that fails (the file would be over 64 MB with its cookies alone, the
disk refuses it) leaves the file as it was and says so in the session's activity:
`its light profile was not saved: …`. Above 64 MB a save leaves out the sites used longest ago.

### Forks: several agents on one login

One session runs on a profile at a time. When a profile is in use, another client is told so, and
that it can take the session over or ask for a fork: `browser_open {"profile": "gitlab", "fork":
true}` (or `"fork": true` on `POST /api/v1/workspaces/{ws}/sessions`). A fork is a throwaway
session that starts with a copy of the profile's logins: a light profile's file, or a full
profile's cookies (read from its running browser, or from a browser started for a moment on its
folder while it sleeps; a full profile's localStorage and IndexedDB are not copied). Any number of
forks run at once, each in a context of its own: signing one out leaves the others and the profile
signed in, and nothing a fork does goes back to the profile. A fork closes when it is idle or
closed, as any throwaway session does, and when its profile is deleted or reset (a fork asked for
while that happens is refused: ask again); the sessions list
shows it with `forkOf` set to the profile's name. Asking for a fork again from the same client
gives back its fork.

Forks share the profile's tokens, not logins of their own. Some sites (those that rotate refresh
tokens and revoke them all when an old one is used again) notice two browsers using one login: one
fork's refresh can then sign the others, and the profile itself, out. Use forks on sites with
ordinary session cookies; for such a site give each agent a profile of its own.

### Signing in once, by hand

In the page, open Profiles: each profile has "Open to log in", which starts a session for you on
that profile with control on Both (a session starts on Agent, view only), so your keys reach the
page. Sign in by hand, then close it; the agent's next session on the profile is signed in.
The page also has Export (its cookies as a file in the data folder), Clone, Reset and Delete. While a
browser runs on a profile, the buttons that would change it are greyed out: close or hibernate its
session first; "Open to log in" then reads "Show" and shows the session that holds it.

### On the command line

```
durablebrowsers profile ls [--trashed] [--workspace default]
durablebrowsers profile rm NAME            # to the trash
durablebrowsers profile restore NAME       # out of the trash
durablebrowsers profile rename OLD NEW
durablebrowsers profile rm NAME --purge    # delete one in the trash for good
```

`profile ls` prints a table with ID, NAME, HELD BY (the session that has it, `-` for none), LAST USED
and TRASHED. A name that does not exist is answered with
``no profile "x" in workspace default: `durablebrowsers profile ls` lists them``. In the trash a
profile can be restored until the janitor empties the trash (7 days by default, see
[Limits and retention](Limits-and-retention.md)); a purge deletes its folder for good. A name is free
while its profile is in the trash, so a restore can be refused until the other is renamed. There is no
export or import command.

Sessions: `durablebrowsers session ls` lists them (STATE, CLIENT, URL, LAST USED);
`session close ID` and `session hibernate ID` end one or put it to sleep.

## Logins of your page

`durablebrowsers window` and the page that `open` shows are signed in with a login the daemon stores.
`durablebrowsers logins` lists them (ID, MADE BY, MADE, LAST USED, ENDS), or says
`No login: no page is signed in.` End one with `durablebrowsers logins end ID`, or all with
`durablebrowsers logins end --all`, which says "N logins ended: every page is signed out.
`durablebrowsers open` signs one in again." The window's own login ends when the window closes. If the
daemon finds no `owner.token` in the data folder when it starts, it makes a new one and every login
ends: deleting that file (with the daemon stopped) signs every page out.
