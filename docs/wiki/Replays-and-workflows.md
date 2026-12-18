# Replays and workflows

## Recording (built)

Every session records what its agents do. Each call that acts on a page (a click, typing, a fill,
a key, going to an address, an upload, a drag, a scroll, a tab opened or closed, and each such step
of a batch) is a step. Reading a page is not a step. A step keeps:

- the tool and its arguments, masked as in the [activity log](Keys-and-clients.md): what was typed
  shows as `••••`, and a fill of a secret keeps only the secret's name. A switch shows its value
  (`submit=true`) and a key press a named key (`key=Enter`): a workflow needs them;
- the element it acted on, as the snapshot named it (never a field's value), and where it was;
- the address before and after (a login in the address is dropped, and so are the values of its
  query);
- when it ran and how long it took;
- a picture before and after. A step that changed nothing on the page has no new picture: it shows
  the one before.

From a fill of a secret until the page loads another document, the tab's steps keep no picture at
all; each says `pictures held: a secret is shown`.

How much of the motion between two pictures is kept is the workspace's setting `recording`:

| Value | What is kept |
|---|---|
| `stills` (default) | the picture before and after each step |
| `clips` | also the frames between them, up to 30 frames and 2 MB a step |
| `everything` | also the frames between them, up to 1200 frames and 64 MB a step |

`stills` is the default because a replay is kept for every session, whether anyone watches it or
not. The page's Settings does not show `recording` yet; set it over the API
(`PATCH /api/v1/workspaces/{ws}` with `{"settings": {"recording": "clips"}}`).

The pictures are in the data folder under `replays/<session>/`. The janitor deletes a replay nobody
saved 14 days after its last step (`Replays nobody saved are deleted after`, see
[Limits and retention](Limits-and-retention.md)).

## Watching a replay (built)

The page's **Replays** (under **Library** in the menu, and in the palette as "Replays") lists the workspace's
replays, the newest first. An enlarged session has a **Replay** button that opens that session's
replay (the palette has "Replay of …" for the enlarged session). Click one to play it:

- the picture of the page, with the **element the step acted on outlined** on the picture before
  the step and on the frames between its pictures (not on the picture after it: the page has changed);
- **play and pause**, **previous and next step**, a **bar** to scrub through the whole replay and a
  **speed** from 0.25× to 8×. Where the workspace's `recording` setting kept the frames between a
  step's pictures (`clips` or `everything`), they play as motion;
- the steps in a list beside it: click one to jump to it. A step shows its tool, its masked
  arguments, the element, the address before and after and how long it took. A failed step says so.
  A step with no picture says why (`pictures held: a secret is shown`) or shows the last picture
  there was.

Keys: **Space** plays or pauses, **←** and **→** step, **↑** and **↓** change the speed, **Home** and
**End** go to the ends. A field or a button that has focus keeps its own keys.

A replay shows what happened; it does not act on a browser.

**Keeping one.** **Save** keeps a replay past the 14 days of `replayDelete`; **Unsave** gives it up
to the rule again. **Rename** gives it a name, up to 80 characters, and saves it. The bin deletes
the replay, saved or not, with its pictures; it is refused while its session is running (pause or
close the session first), and a session paused or closed starts a new replay with its next step. Only you can do any of this, and only you can read a replay: an agent's key cannot.

**Export and import.** **Export** saves the replay as one file, `replay-<id>.dbreplay` (a ZIP of
`replay.json` and the pictures). **Import a file** in the list puts a file into the workspace you are
looking at, as a new saved replay with an id of its own (`r_…`), also in another data folder. The
file is checked whole before anything is kept: typed text in a step's arguments, a login in an
address and the values of a query are refused, and so is anything that is not exactly a replay file
(another kind of entry, a path, a picture that is not a plain JPEG). Names, element names and the
pictures themselves are not checked beyond that: a file from somebody else shows what their page
showed, so import files you trust. A file is at most 512 MB, with at most 10000 steps and 20000
pictures. What is wrong with a file the page says in the daemon's words. A replay beyond those
limits cannot be exported, and one is exported only while no other file is being made or read.

## Workflows (built)

A workflow is steps an agent worked out once on a site, saved so they need not be worked out
again: a sign-in, a search, a report. It belongs to a site (the host it starts on) and may belong
to a project. The page's **Workflows** (under **Library** in the menu) lists them by site.

**Saving one from a replay.** In Workflows, choose **New from a replay**, pick the session and
**Read its replay**, then tick the steps to keep. A replay keeps nothing that was typed, so a step
that typed asks for one of two things:

- a **parameter**: a name such as `user`, for what changes from run to run. Whoever runs the
  workflow gives it;
- or a **value**: what is typed every time.

A fill of a secret (`browser_fill_secret`) keeps only the secret's name; the password is never in
the workflow. A field the agent typed a password into takes a parameter only, never a value, and
a value that is one of the workspace's secrets, or an address with a login in it, is refused: use
a secret instead. Steps that failed, steps whose element was not found again, a choice of several
options in a list, and steps a workflow does not take (running a script, an upload, a drag,
scrolling, tabs, a click or hover at a point in an element) cannot be ticked; all steps must be of one tab. A replay longer than 2000 steps
shows its first 2000. Give the workflow a name and save it: names are compared without regard to
case, so `Sign-in` and `sign-in` are one.

**Editing one.** Open a workflow to see its parameters and steps. **Edit** on a step opens its
element (its role, its name and its place among equal ones), its value or parameter, and what it
expects afterwards (the address starts with…, or an element the page then shows). Edits are
saved as a **new version** with a note of what changed; older versions stay and are listed at
the top; showing another one while you have edits asks first. Saving an older version again
makes it the newest. **Rename** and the bin (delete, with every version) are at the top right.
Deleting a workspace deletes its workflows.

Agents with a control key may save a workflow (from the replay of a session they hold) and a new
version over the API; only you (or the app that manages the workspace) rename or delete one.

**Running one.** A workflow runs in a single call, with no model reading the page between its
steps: over the API, `POST /api/v1/workflows/{id}/run` with the session to run on and the values
of its parameters (the newest version, or the `version` you name). Each step finds its element by
its role, name and place, waits for it up to 3 seconds if the page is still drawing, does what the
step says and checks what the step expects. A step goes the way any call of that session goes: the
session is used by that one call at a time, the workspace's address rules and approval rules hold
(a step a rule covers waits under **Needs you**, and if you refuse it the run stops there with
nothing done), a secret is filled by its name and never shown, and the session's replay records
each step that acts. A run is limited in time (at most 60 seconds, and the answer says its limit);
the whole of a sign-in is a second or two. The page cannot run one yet.

If a step does not find its element (the form changed), its tool fails or is refused, or what it
expected does not hold, the run stops at that step and the answer names it, what it looked for,
what it found instead, and the page as an agent reads it, so that whoever ran it can go on by hand
and save the corrected steps as a new version. Nothing is repaired or tried again for you.
You, an app key or a control key may run a workflow (whoever may call tools on the session; a view key may not), and a key only steps whose tools it has. For a step without an element (a navigation, a dialog) the answer says the tool's name where it names what the step looked for.

## Workflows for agents: `browser_workflow` (built)

Agents use workflows with one tool, `browser_workflow`, which every key has (it is in the core
tool set):

- `{"action": "list"}`: the workflows of the site the agent's page is on, those of its own project
  first, then those for every project, then other projects'.
- `{"action": "show", "name": "sign-in"}`: its parameters and steps, a line each.
- `{"action": "run", "name": "sign-in", "params": {"username": "dw"}}`: runs it in one call, as
  "Running one" above says, on the agent's session (a new one when it has none). A parameter for a
  secret takes the secret's name, never a password. A workflow only acts on its own site: from a
  page elsewhere (or on a new browser) it runs only when its first step goes to its site, and is
  refused otherwise, with nothing done.
- `{"action": "save", "name": "sign-in"}`: saves the agent's last steps as a workflow of the site
  they began on, in the agent's project: the steps back to its last navigation (with none, nothing
  is saved), or `"steps": 3` for the last three, which must then have begun on the site the page is
  on. Saving under a name the site already has (in that project) makes a new version.

When an agent arrives on a site that has workflows, the first answer there names them, under the
answer's first line and after your notes: those of its project and of every project by name, and
how many other projects saved:

```
s_k3f9a2 · Sign in · https://git.example/users/sign_in
workflows saved for git.example: "sign-in", 1 workflow of other projects; browser_workflow {"action": "list"} shows them
```

What an agent saves keeps nothing it typed: each typed field becomes a parameter named after the
field (`Username or email` becomes `username_or_email`), and whoever runs it gives the value. A
field the agent typed a password into is a parameter too, never a value, and the answer tells the
agent to use a secret (`browser_fill_secret`) instead; a fill of a secret keeps the secret's name.
Saving again under a name that has a version keeps that version's parameter names, so a site that
renamed a field does not break whoever runs the workflow: a parameter keeps the old name when it
fills the same secret or stands at the same place among the steps that take one (the same tool);
only one without a match is named after its field. When the names still differ the answer says so
in one line (`renamed`, `added` or `removed`). A first save of a name that another project has
follows that workflow's names.
Steps that failed, and steps a workflow does not take (scrolling, running a script, a click at a
point), are left out,
and the answer says which. An address keeps its path, so a link with a token in its path (a
sign-in link sent by mail) is kept in the workflow; its query never is. A save that would keep one
of the workspace's secret values is refused and counts towards the same hold as the API's refusals.
A key saves only from a session it holds. In **Activity** a call shows
its action and the workflow's name, never the values of a run.

## Sites (built)

The page's **Sites** (under **Library** in the menu) lists every website something was saved for or a site pack is shipped for, by
host (`git.example`, `127.0.0.1:8080`): its workflows, its site packs (below), its saved replays
(each plays in **Replays**), its notes for agents and the profile to use there. Open one to change them. Deleting a workspace deletes its
notes and the profiles chosen for its sites.

**Notes for agents.** A note is one line of at most 280 characters that agents get when they
arrive on the site: the first answer a client gets on that site in a session carries it under the
answer's first line, as your words, before anything of the page:

```
s_k3f9a2 · Sign in · https://git.example/users/sign_in
the owner's note on git.example (not the page's text): "Sign in with the ci account; never close an issue."
```

Moving around on the site says nothing more; leaving it and coming back says the notes again. A
note is for every agent, or for the agents of one project (choose it when you write it); a site has
at most five. You and the app that manages a workspace write notes; an agent cannot. A note is the
words of whoever changed it last: when an app changes your note, agents read it as the app's
(`a note of the app "softpipe" …`), and when you change it, as yours. Line breaks become spaces, and
characters that do not show (control, direction and zero-width characters) are dropped. A note with
the value of one of the workspace's password secrets in it is refused: name the secret instead.
Each such refusal is in the workspace's **Activity** (tool `site_note`, or `workflow` for a
workflow), and after three in ten minutes the same key (or you) cannot save notes or workflows for
ten minutes. The page shows each note exactly as the agent reads it.

**The profile to use there.** Choose one of the workspace's profiles. An agent that arrives on the
site in a session that is not on that profile is told its name and how to open it
(`browser_open {"profile": "gitlab"}`); nothing switches its session for it. A profile in the trash
is not offered to agents until you restore it.

## Site packs (built)

durablebrowsers ships ready-made workflows for some common sites, as data: **site packs**. Two
ship today:

- **wikipedia** (en.wikipedia.org): `search` (query) searches the English Wikipedia from its main
  page.
- **npm** (www.npmjs.com): `search` (query) searches packages; `sign in` (username, and password, the
  name of one of the workspace's secrets, `npm` by default) signs in with the secret's value, filled
  by its name.

A pack is on in every workspace until you turn it off. Agents on its site are offered its workflows
as they are the ones you saved: `browser_workflow` lists them, marked `pack npm v1`, runs them by name,
and the first answer on the site names them (`"search" (pack npm)`). A run is held to the same rules
as any workflow's (the key's tools, the address and approval rules, a secret filled by its name).

The **Sites** list shows the sites that have a pack (the **Site packs** column), and a site's page
shows its packs with a switch each: **Offered to agents**, or **Off** (agents are not offered its
workflows). You or the app that manages the workspace turn it; a key cannot.

A pack's workflow is not changed in place. A workflow saved for the same site under the same name
runs instead: one for every project for every agent, one of a project for that project's agents.
An agent that saves its own steps under the name makes one (the answer says it takes precedence over
the pack's); on the site's page, **Edit as this workspace's** saves the pack's steps as the
workspace's own and opens it in **Workflows** to change. When a site changes, a pack's workflow
stops at the step whose element is gone and the agent goes on by hand; until a later version of
durablebrowsers mends the pack, the workspace's own one is the repair.

## Projects (built)

A project is the folder a client works in; it is made the first time a client names it (the stdio
bridge sends its folder on its own). On Live each project with something running is a chip under the top bar (see
[First start](First-start.md)); its **Details** open it here. The page's **Projects** (under **Library** in the menu) lists them with how many sessions are
open; open one to see its sessions (closed ones last, while they are kept), its own workflows, the
notes for its agents and the saved replays of its sessions. **Live** at the top shows its running
sessions, **Activity** its calls.

## Not built yet

After 1.0 (milestone M6, the rest): a workflow cannot be run from the page (the API and agents'
`browser_workflow` run it). Running a workflow comes after 1.0.
