# The daemon's API, as the page uses it

This is the contract of the base. what later milestones add is not here; a route changes
here in the merge request that changes it.

Same origin as the page. Bodies are JSON. Times are Unix milliseconds, `0` means never.
An error is an HTTP status and `{"error": {"code": "not_found", "message": "…"}}`. A body
with a wrong member answers `400` with `"code": "bad_field"` and the member's path in
`"field"` (`"settings.limits.maxLive"`).

## Who may call

Every route except `health` and the page's sign-in (`owner/login`, `owner/challenge`,
`owner/session`) needs one of, as `Authorization: Bearer …`:

- the owner's token (what the command line shows): everything;
- a bearer of one of the owner's logins (`dbs_…`), which the page signs for (see "How the page
  signs in"): everything but
  `POST /api/v1/owner/ticket` and `DELETE /api/v1/owner/logins`, which are the token's
  alone (`403`): a login that could make a ticket would make itself a new login, which
  would never end;
- a workspace key (`dbk_…`): the routes of its own workspace (sessions, tools, the live
  socket), nothing about keys, logins or other workspaces;
- an app key (`dbk_…` as well, `kind: "app"` in its `Key`), which only the owner makes: it
  belongs to no workspace. It makes workspaces, which are managed by it, and in those it
  does what the owner does: reads, changes (but two settings, below) and deletes them,
  makes and revokes their keys,
  opens and closes sessions, calls tools, lists, changes, trashes, restores and purges
  their profiles, reads their logs and their state. Every other workspace, its sessions,
  profiles, projects, keys and logs are `404` to it, as another workspace's are to a
  workspace key. The owner's routes (logins, tickets, `quit`, `hibernate`, `daemon`, app
  keys) are `403`. It has no MCP: `/mcp` answers `401` to it, and its clients get keys of
  its workspaces.

The routes marked "owner or app" let a workspace key through to none of them (`403`).

A key past its end (`expiresAt`) is refused everywhere, as a revoked one is: `401`, and
`/mcp` the same.

### Roles

A workspace key has a role: `control` (the default, and every key made before roles) or
`view`. An app key is always `control`; `"role": "view"` for an app key is `400`. A view
key reads its workspace and changes nothing in it:

| What | control key | view key |
|---|---|---|
| `GET /state`, the state socket, `GET` of its workspace, its sessions, its profiles | yes | yes |
| the log: `GET …/events`, the events stream `GET /events` | yes | yes |
| the live socket of a session of its workspace | yes, keeps the session awake | yes, keeps no session awake (as a view link) |
| view links: make, list (`…/views`) | yes | yes |
| view links: end one (`DELETE …/views/{view}`) | any of the session | only the ones it made (another is `404`) |
| `GET /tools` | its set | `[]` |
| a tool (`POST …/tools/{name}`) | its set | `403` `view_role` |
| open or close a session, make a profile | yes | `403` `view_role` |
| workflows: list and read | yes | yes |
| workflows: save one, save a new version | yes | `403` `view_role` |
| sites and projects: list and read | yes | yes |
| MCP (`/mcp`) | its set | `403` with why, before any tool |
| keys, webhooks, workspace changes, the log's export, renaming or deleting a workflow, a site's notes and profile ("owner or app") | `403` | `403` |

A view key is refused before any of the route runs: nothing reaches the log. It has no tool
set: a set at its making or a change of it is `400` `bad_field` (`"field": "tools"`); its
`tools` says what is stored and means nothing. A role is given at the key's making and never
changes: make a new key. An app makes view keys of its workspaces as the owner does.

### Ends and rotation

A key may have an end (`expiresAt`, Unix milliseconds; `0` none), given at its making or
changed later with `PATCH /api/v1/keys/{id}` by the owner, or by the app for the keys of its
workspaces; an app key's end only by the owner. An end is not a revoke: a key past its end
comes back when it is given a later one or `null`. An app key past its end keeps its
workspaces, and the keys it made keep working; revoke it to hand them to the owner.

`POST /api/v1/keys/{id}/rotate` gives a key a new secret for the same id, shown once. The
secret it had works on for a grace: `1h` unless the body says `{"grace": "30m"}`, at most
`7d`, any zero (`"0s"`, `"0m"`) for none; `"never"` is `400`. After the grace only the new secret works. A key holds two secrets at
most: a rotation during another's grace ends the oldest secret at once. Both are kept as
SHA-256 hashes. A view link a key made belongs to the key, not to a secret: a rotation leaves
it.

A view token (`dbv_…`, see "View links") is none of these: it opens the live socket of its
one session, as `?view=…`, and the embed page of that session, as `?t=…`, and nothing else.
As a bearer, or on any other route, it is `401`.

### Apps and their limits

An app key has limits over all the workspaces it manages together, beside the daemon's own
cap: `maxWorkspaces` (workspaces that are not deleted, 20 by default), `maxSessions`
(sessions that are not closed, `failed` ones too; 30 by default) and `maxLive` (sessions
with a browser, starting ones too; 4 by default), small enough that a new app cannot fill
the daemon; the owner raises them on the key (`PATCH /api/v1/app-keys/{id}`). `0` is no
cap of the app's own. They hold for every session in its
workspaces, whoever opens it, the owner too. A workspace, a session or a browser more is
refused with `503` `busy`, and the message names the limit:
`app "softpipe" has 2 of its 2 live browsers (its limit maxLive, over all its workspaces)`.
A call that needs a browser over `maxLive` makes room or waits in line ("Caps, making room and the line") and then answers the same way. An app key's
`State.limits` is its own: `live` counts its live browsers over all its workspaces and
`maxLive` is its own (the daemon's cap when it has none of its own).

When the owner revokes an app key (`DELETE /api/v1/keys/{id}`), its workspaces are the
owner's from then on: they stay with their keys, sessions and profiles, nobody manages them
(`managedBy: null`), and no limit of the app holds for them. Deleting a workspace is a
step of its own.

What an app may not do in its own workspaces:

- change `settings.approvals` (it lifts the rule that holds its calls), `settings.allowSchemes` (it widens what a page reaches: `file:` would read the data
  folder, `owner.token` with it), `settings.retention.diskQuota` (it protects the owner's
  disk), `settings.webhooks.allowPrivate` (it lets a webhook reach the owner's machine and
  network) or widen `settings.addresses` (below): a patch that names one of the first three, also as `null`, is `403` `forbidden` with the setting
  named in the message (`settings.allowSchemes: only the owner may change this setting`),
  and so is a `null` of `settings` or `retention` that would reset one the owner set. The
  owner sets them on an app's workspace as on any other.
- take the workspace name `default` (`400` `bad_field`, `"field": "name"`).

When an app deletes one of its workspaces, the profiles of it are not put in the trash,
where nobody would see them: once its sessions are closed they are purged in the background,
each folder first (with the retry of a purge) and then its record. A profile whose folder
stays held stays in the trash, for the owner.

No cookie signs in, and no route sets one: a browser sends a cookie of `127.0.0.1` to
every port of this machine, so every local server would receive it.

A socket opened by a page cannot send a header: it opens with `?ticket=…`, a socket
ticket from `POST /api/v1/owner/socket-ticket`. A socket ticket opens one socket, within
30 seconds, on the address it was made on, as the login that asked for it, and only the socket
it was asked for: the
state socket, or the live socket of the one session it names. A client that can send a
header (an app, a test) may open a socket with the bearer instead. A socket that comes
with an `Origin` opens only from the page's origin of this start of the daemon, whatever `--allow` adds
(`403` `forbidden_origin`), with one exception: from an origin on the owner's
`embedOrigins` (`PATCH /api/v1/daemon`), the live socket of one session
(`GET` of exactly `/api/v1/sessions/s_<id>/live`, no encoded byte, no other case) opens with one view token in `?view=` and with nothing
else: no `Authorization`, no `?ticket=`; any other socket, or that one with anything
else, is `403` `forbidden_origin` from such an origin too, and a call that is no socket
is refused as from any other origin. A request with a report's content type
(`application/reports+json`, `application/csp-report`) is refused on every route
(`403` `forbidden_report`).

A caller that the daemon could not check, because its database failed, gets `500`, never
`401`: the page forgets its login on a `401`.

The answers of `owner/login`, `owner/challenge`, `owner/session`, `owner/ticket` and `owner/socket-ticket` carry
`Cache-Control: no-store`. The page itself is served with a Content-Security-Policy that
lets only its own files run and connect to the daemon alone:
`default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:;
connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none';
frame-ancestors 'none'`.

A request from a browser must carry the page's own origin, the one of this start of the daemon
(`http://<label>.localhost:<port>`, see "How the page signs in"). The `Host` header must name
the daemon: `127.0.0.1`, `[::1]` or `localhost` on any port (`403` `forbidden_host` for any other
name), or the page's origin; another name under `localhost` is `421` `stale_origin`. A connection
that is not of loopback is refused there (`403` `forbidden_host`), whatever it names.

### An address beyond loopback

`serve --listen IP:PORT` (#71) serves the API and MCP on one more address of the machine (WSL's
adapter, a VPN address) to clients on other machines: over TLS alone, to keys alone. What
differs there from loopback:

- **TLS**: the certificate is the owner's (`--tls-cert`, `--tls-key`, which must name the IP
  address) or one the daemon made for the address in `<data>/tls/cert.pem`, self-signed, which a
  client trusts as a file (its SHA-256 is in the daemon's log). TLS 1.2 or later, HTTP/1.1. A
  request without TLS is `403` `tls_required`. The certificate is looked at once a minute while the
  daemon runs: the owner's files are taken again when they change and still fit, the daemon's own is
  made again 30 days before its end. At most 256 connections at once; one that idles ends after 2
  minutes; headers up to 64 KB.
- **`Host`** names that listener: its IP address, or a DNS name of its certificate (a wildcard
  `*.example.net` for one label more; never `localhost` or a name under it), with its port (on 443
  without one). Any other name, `localhost` and the page's origin too, is `403` `forbidden_host`.
- **Keys alone**: a workspace key or an app key, in `Authorization`, as on loopback. The owner's
  token and the page's bearers are not taken (`401`, as no key), and neither are a socket ticket, a
  view token or a socket's `challenge` (`403` `local_only`): a socket opens with a key in its header.
  A view link made there (`POST /api/v1/sessions/{id}/views`) has its token and no `embed`: the
  embed page is on loopback. The routes of the
  owner (`x-callers` `owner` or `token`) and the page's sign-in (`owner/login`, `owner/challenge`,
  `owner/session`) are `403` `local_only` to everyone: `openapi.json` marks them `x-local-only`.
- **The API and MCP alone**: only `/api/…` and `/mcp…` answer; the page, the embed page and any
  other path are `404` `not_here`.
- **No origin**: a request with an `Origin` is `403` `forbidden_origin`, unless it is the
  listener's own address in `https` (`https://<Host>`) and carries `Authorization`, as some socket
  libraries send it. An origin is compared in the scheme the daemon served: `http://…` is refused
  there. `--allow-origin` and `embedOrigins` are the page's, and hold on loopback alone.
- **`health`** answers `ok` and `version` alone; a `challenge` or a `key` is `400` `local_only`
  (the proofs are for a command or a page on the daemon's machine; there the certificate proves
  the daemon).

A session's browser opens neither of the daemon's addresses.

### Caps, making room and the line

A browser more must fit under three caps at once: the daemon's (`--max-live`, 20 by
default), its app's `maxLive` and its workspace's `settings.limits.maxLive` (`0`: no cap of
its own). A session more must fit under its app's `maxSessions`, its workspace's
`settings.limits.maxSessions` and the daemon's 500 sessions that are not closed; these
refuse at once with `503` `busy`, and the message names the cap:
`workspace "shop" has 3 of its 3 sessions that are not closed (its setting limits.maxSessions)`.
The daemon's cap gives no count, which is over every workspace:
`the daemon's cap on sessions that are not closed is reached: close one, or ask the owner`.
A session asleep is not closed: sleep makes no room under them.

When a call needs a browser and a live cap is full, the daemon puts to sleep the session
used longest ago that can wake and whose place would do (of the workspace or app whose cap
is full): one with a profile, nobody watching it on the live socket, not held by the owner,
and idle for its workspace's `settings.limits.evictAfterIdle` (`2m`; `never`: none of its
sessions sleeps for room). Its reason says so: `put to sleep to make room for another
session after 2m unused`. A session without a profile is never closed for room.

When none can sleep, the call waits in line for its `wait`: the tool argument in seconds,
20 by default, at most 45 (more is 45, less than 0 is 0). The wait and the call's own work
should stay under the client's request timeout, often 60 s. `browser_open` and
`browser_navigate` show it in their schema; every tool that reaches a page takes it. A
`POST /api/v1/workspaces/{ws}/sessions` does not wait. No progress notification is sent
while a call waits: the MCP endpoint answers each call with one JSON response. A place that
comes free goes to the line before anyone else. The line takes turns by app, an app over all
its workspaces together and a workspace without an app on its own: one place each, starting
with the one that got a place longest ago, and within an app the call that came first goes
first. A call held back by a cap of its own (its workspace's, its app's) does not hold back
those behind it. A call's caps are read again while it waits: a raised setting lets it in.
After its wait the call answers busy with its place:
`every browser is in use: …; waited 20s, place 2 of 3 in line: call again, with a longer wait`,
and with a `wait` of 0 as soon as nothing can sleep for it:
`…; place 1 in line: pass a wait to wait for a browser`. The line holds 128 calls, 32 of one
app over all its workspaces; a call more answers busy at once:
`…; the line is full (128 calls wait): try again later`. A close of the session, and the stop
of the daemon, end its wait at once. `State.limits.line` shows the line.

### Memory

`Session.memory` and `State.limits.memory` are bytes of private working set (Windows; `RssAnon` on
Linux, the figure Task Manager calls "Memory"), read by the daemon every 5 seconds and never on a
request. A session with a profile has a browser of its own and costs all of its processes. A managed
tab (`kind: "tab"`) costs the renderer of its first tab plus an equal share of what its shared browser
holds that no session owns: the browser's own process, the GPU, network and storage processes, and
the renderers that were not placed (a spare, a pop-up, a tab the session opened later). So a shared
browser's sessions add up to the whole browser, and the sessions of the state add up to
`limits.memory`, less the browsers that have no session (a shared browser just started or drained).
`limits.memory` of an app key or a workspace key is the sum of the sessions it sees. A session that is
not live, or was started since the last reading, has `0`. The state is sent again for a change in
memory only when a session moved by more than a tenth and 16 MB, so the figure may be a few seconds
and a few percent behind.

`State.limits.memoryBudget` is the daemon's memory budget in bytes (half of the machine's physical
memory unless `serve --memory-budget` says otherwise; `0` is none), the same for every caller. After each
reading above a budget (the daemon's, or a workspace's `settings.limits.memoryBudget`) the daemon puts
the idle sessions used longest ago to sleep, one at a time, until the use is at nine tenths of it: a
session with a profile, idle for `settings.limits.evictAfterIdle`, not watched, not in a hand-off, not
in control `you`, not `keep`, and not held by an open door. A session without a profile is skipped. Each
is a lifecycle event, `hibernated: memory over the budget of the daemon (4.0GB): used 5.1GB before, about
3.9GB after; this session held 1.2GB`, with the session's `reason` `put to sleep for memory: …`, and the
next call wakes it. A session above `settings.limits.maxSessionMemory` has its browser replaced before its
next call, which says `recycled` as `recycleAfter` does (`memory: it held 1.3GB, over its limit of 1.0GB`).

### Who is calling

A key's request, on REST and on MCP alike, may say who calls under the key:

| Header | Says |
|---|---|
| `Durable-Client` | the client's label. On MCP the path `/mcp/c/<label>` says the same and wins. Without one the key itself is the client |
| `Durable-Project` | the path the client works in. Its project is made the first time the path is seen in the workspace |
| `Durable-Project-Remote` | the remote of the project's repository; a user and password in it are dropped |
| `Durable-Agent` | the program (`claude-code`, `softpipe`). On MCP the client's own name stands in for it |

Key, label and project (`Durable-Project`, none when it is not sent) are one client, with
one current session: two clients on one key and label in two projects have one each. The
current session is the one it opened last
(`browser_open`, or a call that opened a new browser), as long as it holds it and its last
call is no older than the workspace's `limits.currentFor`. `browser_close` and
`DELETE /api/v1/sessions/{id}` let go of it. A call without a session from a client that
has none opens a new ephemeral browser; it never wakes a session that is not the
client's current one.

### How a command finds its daemon

`serve` writes its address (`127.0.0.1:port`) into `daemon.addr` in its data folder when it
serves, and removes it when it stops. Every other command reads that file, never trusts
`--port`, and asks `health` with a random challenge: only the daemon that holds the data
folder's `owner.token` can answer with the matching `proof`. Without a matching proof
nothing is sent to that address.

### How the page signs in

The page keeps no secret that a script of its origin could read and send on, and it sends nothing
the owner typed to anything but the daemon. Whatever holds the daemon's port serves the origins of
that port: a program that takes the port while the daemon is away (down, restarting, or started on
another port) serves its own page there, after a reload or when a browser restores its tabs, and
that page's script reads the origin's storage, uses what it finds, and may leave a service worker or
cached files behind. So:

- **A fresh origin for each start of the daemon (#108).** The page is served at
  `http://<label>.localhost:<port>`, the label 32 random lowercase hex digits made at the daemon's
  start (`health` names it as `origin`). A browser takes every name under `localhost` for this
  machine's loopback, `[::1]` first, then `127.0.0.1`: the daemon listens on both, on the same port,
  and does not start when another program holds `[::1]` on it. No cache, service worker or storage
  that a program left in an origin while it held the port is ever the page's again: the next start
  serves an origin nothing else has served, and the old ones serve nothing (below). The label is
  no secret: whoever learns it could serve its origin only while it holds the port, which the daemon
  that has the label holds.
- **The page's login** is a signing key that no script can read, bound to the page's origin of the
  start it was made in, and everything the page is handed works there only and only in the daemon's
  memory. Every start of the daemon ends every login.
- **The daemon proves itself** with a key of its own for each start (ECDSA P-256, in memory only,
  never written): the page is handed its public half with the ticket and with its login, and checks
  the daemon's signature on a challenge of its own at each bearer, on each socket and before every
  call that changes something.

Where the page is, and where it is not:

- At `http://<label>.localhost:<port>` of this start: the page (`/`, `/index.html`, every path of
  its own routes, its files) and the embed page of view links (`/embed/s_…`).
- At `127.0.0.1`, `[::1]` and `localhost` on the port: every route of the API (commands, clients
  and apps call there) but not the page: its paths answer `421` with a short page that says where the
  page is (`Content-Security-Policy: default-src 'none'`, `no-store`), which runs nothing.
- At any other name under `localhost` (an origin of an earlier start, or none of this daemon's):
  `/api/…` and `/mcp` answer `421` `stale_origin`, every other path the same short page, before any
  route; a request for a service worker's script is still answered with one that removes itself.
- A request with an `Origin` comes from the page's origin of this start, an origin `--allow-origin`
  names, or (a live socket with a view token alone) one on `embedOrigins`; else `403`
  `forbidden_origin`. A browser's request from `http://127.0.0.1:<port>` is refused too: no page of
  the daemon's runs there. A client that is no browser and sends the address it calls as its `Origin`
  (some socket libraries do: `Origin: http://127.0.0.1:4330` to `127.0.0.1:4330`) is taken when it
  shows `Authorization`: a page in that origin holds nothing the daemon gave it to show.

`durablebrowsers open` writes a page into the data folder (`open.html`) that leads to
`http://<label>.localhost:4330/?v=<16 random hex>#ticket=<ticket>&key=<daemonKey>` and opens that
file with the program that opens `http` addresses, so the ticket is on no command line. It takes the
origin and the key from the answer of `POST /api/v1/owner/ticket`, which it asks of the daemon it
proved through `health`, and opens nothing at an origin that is not one name under `localhost` on
the daemon's own port. The query is new each time, so the browser fetches the page itself from the
daemon. The daemon serves the page with `Cache-Control: no-store` and `Clear-Site-Data: "cache"`. The
page's files themselves, named by their content, may be cached. The daemon removes `open.html` when the ticket
in it is used, and at its start. `durablebrowsers window` opens its page the same way with a
ticket of its own (`"madeBy": "window"`). The page:

1. removes `#ticket=…` from the address, when it is there, and unregisters every service worker
   of its origin (it registers none). A ticket without `&key=` is no ticket;
2. when it keeps a login (in IndexedDB, database `durablebrowsers`, store `login`: the login's
   id, its key, the daemon's key and who made it; per origin and so per start), signs for a bearer
   (below) and calls `GET /api/v1/state` with it;
3. when the daemon does not take its login (`401` from `owner/session`), it forgets the login;
   when the address had a ticket, it makes a new key and signs in with it (below), then calls
   `state` again;
4. without a login and without a ticket: shows "Run `durablebrowsers open`".

**Signing in.** The page makes an ECDSA P-256 key pair with Web Crypto, the private half not
extractable (`generateKey(…, false, …)`: no script, the page's own neither, can read it, only
sign with it), and calls `POST /api/v1/owner/login` with `{"ticket", "madeBy": "page",
"publicKey"}`, the public half as SPKI in base64url. The daemon takes a ticket only on the
page's origin of the start it was made in (from the listener and the daemon's label, never from
`Host`). It stores the public key and that origin's host as the login, and answers
`{"login": Login, "daemonKey": "<SPKI in base64url>"}`, nothing secret. The page takes the login
only when `daemonKey` is the `key` of its address; else nothing is stored and it says that
something else answers. What the login is made by is the ticket's: a ticket of the owner's
`{"madeBy": "window"}` makes the window's, every other one a page's, whatever the page sends. The
page keeps the login's id, its key, the daemon's key and who made it in IndexedDB; a `CryptoKey` is
stored as it is.

**The daemon's proof.** The page makes a challenge of its own (32 random bytes in hex, new for each
proof) and checks, with the daemon's key it keeps, an ECDSA signature over SHA-256 (r and s of 32
bytes each, base64url) of the text `"durablebrowsers daemon v1\x00"` (with a NUL byte at its end),
the challenge, a NUL byte, and the daemon's address as the page's origin names it
(`<label>.localhost:4330`). The daemon signs only with its address, never one the request names. It
gives that proof:

- at each bearer: `owner/session` with `"challenge"` answers `"proof"`;
- before every call of the page that changes something (every method but `GET`, the sign-in's own
  calls and `owner/socket-ticket` aside): `GET /api/v1/health?challenge=…` answers `"signature"`,
  and the call is sent only when it checks: what the owner typed (a secret's value, a name, a tool's
  arguments, a file) goes to the daemon alone. `owner/socket-ticket` carries nothing typed: what it
  could hand a stranger is the bearer, which works at no daemon, and the socket it opens proves itself
  first;
- when the state socket is lost (the daemon went away), the page drops the bearer it holds: its next
  call, a read too, signs for a new bearer and so takes the daemon's proof first;
- on a socket: the page puts `&challenge=…` in the address of the state socket and of each live
  socket, and the daemon's first message on it is the text `{"proof": "…"}`. The page handles
  nothing of the socket before the proof checked, and sends no input on a live socket before it.

A proof that does not check, or an answer without one: the page sends nothing more, keeps no
bearer, and shows that something else answers on the daemon's port (it keeps its login: the answer
was not the daemon's).

**A bearer.** The page calls `POST /api/v1/owner/challenge` (no body) for a nonce: 64 hex
characters, made on and for the page's origin of this start, for 60 seconds, once. It signs,
with ECDSA over SHA-256, the text `"durablebrowsers session v1\x00"` (with a NUL byte at its
end), the login's id, a NUL byte, the nonce, a NUL byte, and the daemon's address as the page's
origin names it (`<label>.localhost:4330`), and calls `POST
/api/v1/owner/session` with `{"login", "nonce", "signature", "challenge"}`: the signature as Web
Crypto makes it (r and s of 32 bytes each) in base64url. The daemon checks the signature with its
own address, and takes it only when that is the address the login was registered on. It answers
`{"bearer": "dbs_…", "expiresAt": <ms>, "login": "l_…", "proof": "…"}`: a bearer for 15 minutes
(at most to the login's end), kept in the daemon's memory as a hash, that works on that address
alone. The page uses it only when the proof checks, keeps it in memory only and asks for a new one a
minute before it ends. A call that is refused `401` with a bearer is signed for again once (a bearer
that ended earlier than the page thought). Every request of the page follows no redirect (a
redirect to a file's name could plant an answer in the cache), uses no cache and sends no cookie.

What the sign-in answers, and what the page does:

- an answer that is not the daemon's JSON, or a proof that does not check: the page signs and
  sends nothing more and shows that something else answers on the daemon's port;
- `429` or `5xx` with a JSON `error`: the daemon is busy, the page shows its words and asks
  again after `Retry-After`;
- `owner/session` `400` `stale_nonce` (used, too old, or of another address): one new nonce; a
  second in a row is "busy";
- `owner/session` `401`: the login ended or is not this daemon's; the page forgets it, in its
  store only while the store still holds that login (another tab may have signed in anew);
- `421` `stale_origin` (the page is of an earlier start): the state socket's watch ends and the
  page says the daemon started again and this page belongs to its earlier start; in the window it
  reloads, which the window turns into a sign-in at the new origin. A page in a browser never
  reloads on it: anything could send it;
- any other JSON `error`: the page shows the daemon's message, as "the daemon says: …".

A request for a service worker's script (`Service-Worker: script`), on any path and any name the
daemon answers, is answered with a worker that unregisters itself, with `Clear-Site-Data: "cache"`
and `Service-Worker-Allowed: /`.

**Every start of the daemon ends every login and every view link, and moves the page.** After a
restart (an update, a reboot, `stop` and `serve`) a tab of the earlier start says the daemon started
again: run `durablebrowsers open`. The window signs itself in at the new origin. Whoever made a view
link makes a new one (see "View links"). A new `owner.token` ends every login as well.

What this closes:

- **Code a stranger left in an origin** (a service worker, a cached page or script, storage): it
  stays in an origin the page never uses again, and no request from there is taken: a call or a
  socket with that origin is refused, and the earlier origin's name reaches no route. The ticket of
  the next `open` goes to an origin the stranger never served.
- **A stranger that answers while the daemon is down**: an open page gets no proof from it, so it
  takes no bearer, opens no socket it handles, and sends nothing the owner typed; what it still
  sends to such a program is a bearer and a socket ticket, which work at no daemon (they are of
  this start's memory and origin), and the ids in the addresses of its reads.
- **Replay of anything kept, at another address or after the daemon starts again**: a login signs
  in only on the origin it was registered on, which is of one start; a nonce, a bearer, a socket
  ticket or a login ticket works only in the memory of the daemon that made it, on its origin.
- **The window** (below): it loads no page of a stranger's.
- **A view token a stranger was sent (#141)**: the embed page's address carries its token, so a
  reload of the frame sends it to whatever answers on the port, and the embed page tries its socket
  there with it. Every start ends every view link, so what a stranger heard while the daemon was
  away shows nothing at the daemon that comes back.
- A page from before the keys kept its login's value in `localStorage`
  (`durablebrowsers.login`): such a value signs in no more (migration 23 ended them, and a
  `dbl_…` bearer is refused), and the page removes it.

What it does not close:

- A page the browser loads from a stranger that holds the port is the stranger's page: it can show
  anything and ask for anything. The page's checks protect the daemon's own page; they cannot make a
  page of the stranger's honest. A tab of an earlier start that reloads while a stranger holds the
  port shows the stranger's page: close the tabs of the daemon before it starts again.
- The moment between the proof and the call it guards: a call goes on a connection of its own,
  so a stranger that takes the port in the milliseconds between them would get that call.
- Between `open`'s proof of the daemon and the page's load: a stranger that takes the port then
  serves the page's new origin first.
- A stranger that can read the data folder (the owner's token) or the browser's profile, or that
  answers `401` and so signs the page out.
- Nothing: the page's own settings (the theme, the chosen workspace, the panes' layout) are not kept
  in the browser, whose storage is per origin and so per start, but by the daemon (`page` of
  `GET /api/v1/daemon`, "The page's settings"). They are no secret; only the owner's page or token
  reads and writes them.

**The window.** The window checks, before it lets a navigation of its origin go on, that the
daemon of its data folder answers there and proves it holds the folder's `owner.token` (`health`
with a challenge, as every command does), and that the page's origin it signed in at is still the
daemon's (`health`'s `origin`). Its first navigation is to the page's origin of the start with a
window ticket and the daemon's key in the fragment, made only after that proof; it writes nothing
into the page. A navigation to the page's origin of an earlier start (the page reloads after the
daemon started again) is cancelled, and the window signs in at the new origin with a new ticket. A
stranger on the port gets no navigation of the window, so no page of its own runs there.

A ticket works once, for 60 seconds, on the page's origin of the start it was made in. A login
signs in for 30 days from when it was made, until the owner ends it, and until the daemon starts
again: `durablebrowsers logins` lists them,
`logins end ID` ends one (`DELETE /api/v1/owner/logins/{id}`), `logins end --all` every one
(`DELETE /api/v1/owner/logins`). A daemon that has to make a new `owner.token`, because it was
deleted, ends every login: deleting the token signs every page out. When a login ends, its
sockets close at once with code 4401, its bearers stop working and its next calls answer `401`;
a call it started before, which is still running, runs to its end. The row of a login that
ended more than 30 days ago is deleted when the next login is made.

## Routes

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/v1/health` | | `{"ok": true, "version": "0.1.0", "origin": "http://<label>.localhost:4330"}`: `origin` is the page's origin of this start (a new one at every start). With a challenge also `"signature"`: the daemon's proof of this start on it (see "How the page signs in"), which the page checks with `owner/login`'s `daemonKey`. With `?challenge=<32 to 128 characters of [A-Za-z0-9_-]>` also `"proof"`: the hex HMAC-SHA256 under the owner's token of `"durablebrowsers health proof v1\x00"` (the text, with a NUL byte at its end) followed by the challenge, never of the bare challenge: anyone who reaches the port may ask for a proof of a text of their choice, so this HMAC must be usable for nothing else keyed by the token. Any other challenge: `400`, no proof. A command checks the proof before it sends the token anywhere. With the challenge and `&key=<id>` (the id of a key `dbk_<id>_<secret>`, 1 to 64 of [A-Za-z0-9]) also `"keyProofs"`: two hex HMAC-SHA256 of `"durablebrowsers key proof v1\x00"`, the id, a NUL byte and the challenge, the first under the key's stored hash (SHA-256 of the secret, the text after the second `_`), the second under the hash of the secret its last rotation kept while its grace lasts. The key's holder makes the same from its secret and sends the key only when one matches (`mcp --url` without `--data`): the bridge asks on each connection it opens, over that connection, before the first request that carries the key. Whoever holds the stored hash (a copy of the database: a backup, `*.pre-update`) can make these proofs and so pass for the daemon to the key's holder: such a copy is kept as the keys are. One who knows a key's id (ids are random but not secret) can see when the key's state changes (revoked, rotated) by asking with one challenge again; nothing else. At most 200 key proofs a second, on a limit of their own: over it `429` `rate_limited` with `Retry-After: 1`. A slot with no working secret behind it (an id with no key, a revoked or ended key, no kept secret) holds a decoy: the same HMAC under a key derived from the owner's token, as long and as stable, so the answer says nothing of which ids exist. A `key` that is not of that form, or without a challenge: `400`. On an address beyond loopback (`serve --listen`): `{"ok": true, "version": …}` alone, and a challenge or a key is `400` `local_only` |
| POST | `/api/v1/owner/login` | `{"ticket": "…", "madeBy": "page", "publicKey": "<SPKI of an ECDSA P-256 key, base64url>"}`; `madeBy` is `page` (the default) or `window` and is not what decides: a window's ticket makes a login of the window's, every other ticket a page's | `201` `{"login": Login, "daemonKey": "<SPKI in base64url>"}`, nothing secret: `daemonKey` is the public key of this start of the daemon. No key, or not one of P-256: `400` (a page older than the daemon: reload it). A ticket used up, too old, or made on another address: `401`. See "How the page signs in" |
| POST | `/api/v1/owner/challenge` | none; no login or key needed | `{"nonce": "<64 hex>"}`: may be signed once, within 60 seconds, on this address. More than 200 challenges and sessions in one second, for everyone together, or 12000 nonces waiting: `429` with `Retry-After: 1` |
| POST | `/api/v1/owner/session` | `{"login": "l_…", "nonce": "…", "signature": "<base64url>", "challenge": "…"}` (`challenge`, the page's own, optional: 32 to 128 of [A-Za-z0-9_-]); no login or key needed | `{"bearer": "dbs_…", "expiresAt": 0, "login": "l_…", "proof": "…"}`, `proof` (with a challenge) the daemon's signature on it: works for 15 minutes (at most to the login's end), on this address, until the daemon stops. A nonce used up, too old or made on another address: `400` `stale_nonce`; a malformed body: `400`; a login that ended, is unknown, was registered on another address, or a signature that does not check: `401`. The same limit as `challenge`. Nothing of the request is logged |
| POST | `/api/v1/owner/ticket` | optional `{"madeBy": "window"}` | `{"ticket": "…", "origin": "http://<label>.localhost:4330", "daemonKey": "<SPKI in base64url>"}`: works once, within 60 seconds, on the page's origin of this start, `origin`, where `open` opens the page with the ticket and `daemonKey` in the fragment; the owner's token only, for `durablebrowsers open` and `window` |
| POST | `/api/v1/owner/socket-ticket` | `{"socket": "state"}` or `{"socket": "live", "session": "s_…"}` | `{"ticket": "…"}`; owner only: opens that one socket within 30 seconds |
| GET | `/api/v1/owner/logins` | | `{"logins": [Login]}`: the logins that still sign in, newest first; owner only |
| DELETE | `/api/v1/owner/logins` | | `{"ended": 3}`; every login stops working and their sockets close with 4401; the owner's token only |
| DELETE | `/api/v1/owner/logins/{id}` | | `204`; the login stops working and its sockets close with 4401; owner only |
| POST | `/api/v1/quit` | | `204`, then the daemon stops as on a signal: sessions with a profile sleep, the others close; owner only, for `durablebrowsers stop` |
| POST | `/api/v1/hibernate` | | `{"hibernated": 2, "left": 1}`; every live session with a profile sleeps and wakes on its next call, a call that runs on it is ended; `left` counts the live ephemeral sessions, which stay live. The daemon keeps running; owner only, for the tray's "Pause all" (not the pause of a pane, which holds one session without taking it) |
| GET | `/api/v1/janitor/plan` | | `{"acts": [JanitorAct]}`: what the janitor's next run would do now, in its order; changes nothing. Owner only, for `durablebrowsers gc --dry-run` |
| POST | `/api/v1/janitor/run` | | `{"acts": [JanitorAct]}`: runs the janitor once now, as its minute does, and answers what it did; each act is also an event of kind `janitor` with its `rule`. Owner only, for `durablebrowsers gc` |
| GET | `/api/v1/state` | | `State`: the first page of sessions and the counts |
| GET | `/api/v1/state/socket?ticket=…` | WebSocket | a whole `State` after connecting, then what changed, at most ten messages a second: see "The state socket". With `&challenge=…` (the page's) the first message is `{"proof": "…"}`, the daemon's signature on it; a challenge that is not 32 to 128 of [A-Za-z0-9_-] is `400` |
| GET | `/api/v1/daemon` | | `DaemonInfo`: the browser in use, the data folder and the daemon's settings, and `latest` when the check for a newer release found one; owner only, a key gets `403` (see "Needs you and the daemon" and "The check for a newer release") |
| PATCH | `/api/v1/daemon` | `{"embedOrigins": ["https://board.example"], "updateCheck": true, "warmBrowser": false, "page": {"theme": "light"}}`, each optional ("The page's settings" for `page`); `null` puts a default back (none; off; `true`) | `DaemonInfo`; owner only (a key or an app key gets `403`). Anything wrong changes nothing. `warmBrowser` is `true` or `false` (else `400` `bad_field`) and holds at once: off ends every shared browser no session uses. Each origin is `http` or `https`, a host and a port, nothing else (no path, user, wildcard, `*` or keyword), at most 20. The host is a name or an IPv4 address as a browser writes it (`127.0.0.1`, not `127.1`); an IPv6 address is refused, since CSP `frame-ancestors` has no form for one and a browser ignores it; it is kept as a browser sends it (lowercase, without the scheme's own port). A wrong one is `400` `bad_field` with `"field": "embedOrigins.0"`; another member is `400` `bad_field`. `{"updateCheck": true}` turns the check for a newer release on, `false` or `null` off (a non-boolean is `400` `bad_field`): see "The check for a newer release" |
| GET | `/api/v1/browsers` | | `Browsers`: the installed Chrome and the Chrome for Testing builds in the data folder, with the profiles that pin each and the sessions that run on it; owner only (see "Browsers") |
| POST | `/api/v1/browsers` | `{"version": "stable"}`: `stable` (also when empty), `beta`, `dev`, `canary`, a milestone (`"157"`) or a version (`"157.0.8103.78"`) | `201` `{"build": BrowserBuild, "fresh": true}` with a build it downloaded into the data folder, `200` with `"fresh": false` for one that was there already; the request waits for the download (about 200 MB). Owner only. Another word: `400` `bad_field` at `version`; a version Chrome for Testing does not have: `404`; a system it has no build for: `501` `no_platform`; its lists or the archive did not come as they should (an answer that is not 200, a length or MD5 that does not match): `502` `download_failed`, and nothing is left behind |
| DELETE | `/api/v1/browsers/{version}` | | `204`: the build's folder is deleted; owner only. `409` `in_use` while a profile pins it (in the trash too) or a browser runs on it; `404` when it is not installed |
| GET | `/api/v1/openapi.json` | | the description of every route and tool as OpenAPI 3.1, generated by the daemon from its route table and its tool registry (see "The description"). Any caller: the owner, any key, a view key too; without one `401` |
| GET | `/api/v1/workspaces` | | `{"workspaces": [Workspace]}`, oldest first: every one for the owner, those it manages for an app key, its own for a key |
| POST | `/api/v1/workspaces` | `{"name": "dev"}` | `201` `Workspace`; owner or app. An app's is managed by it, within its `maxWorkspaces` (`503` `busy`). Names are one set for everyone, apps and owner: a name in use is `409` `exists`, whoever holds it. No name starts with `ws_`, how ids look (`400` `bad_field`, `"field": "name"`): a `{ws}` that starts with `ws_` is looked up as an id only. An app may not take `default` |
| GET | `/api/v1/workspaces/{ws}` | | `WorkspaceDetail`, with `set` and `defaults`; a key reads only its own |
| PATCH | `/api/v1/workspaces/{ws}` | `{"name": "shop", "settings": {"limits": {"maxLive": 3}, "motion": null}}`, both optional | `WorkspaceDetail`; owner or app. `settings` is a JSON merge patch: a member sets, `null` puts the default back, `"settings": null` puts every one back. Anything wrong changes nothing. A name follows the rules of a new one. An app may not change `allowSchemes` or `retention.diskQuota` (`403`, "Apps and their limits") |
| DELETE | `/api/v1/workspaces/{ws}` | | `204`; owner or app. Closes every session of it (a call that runs is ended), revokes its keys, puts its profiles in the trash; an app's delete purges them instead, in the background. Its name is free again. The last workspace is kept: `409` `last_workspace` |
| GET | `/api/v1/workspaces/{ws}/keys` | | `{"keys": [Key]}`: the workspace's keys that are not revoked, oldest first, never a secret; owner or app (a workspace key is `403`) |
| POST | `/api/v1/workspaces/{ws}/keys` | `{"name": "claude", "tools": ToolSet, "role": "control", "expiresAt": 0, "cdp": false, "defaultProfile": "main"}`, all but `name` optional | `201` `{"key": Key, "secret": "dbk_…"}`, a workspace key; the secret is never shown again; owner or app. Without `tools` the key has `core`; an app's key without `tools` has `core` when the app has every core tool, else the app's own set. A set that is not one is `400` `bad_field` with `"field": "tools"`, and so is a set with a tool the app lacks (the message names them). `role` is `control` (the default) or `view` ("Roles"); a view key takes no `tools`. `expiresAt` is its end in Unix milliseconds after now, `0`, `null` or nothing for none; else `400` `bad_field`. `"cdp": true` grants the CDP door: the owner only (an app's is `400` `bad_field`, `"field": "cdp"`), never with `"role": "view"`. `defaultProfile` is a profile name (at most 60 characters; the profile is made on first use, as when a call names it): a session the key opens without naming a profile (`browser_open`, the first `browser_navigate`, `POST .../sessions` with no `profile`) gets it, so a key with one has no ephemeral sessions (make another key for those). A profile holds one session, so a key with a default serves one client (label) at a time: a second client on the same key gets `in_use` for the profile. A call that names a profile or a session wins. `null`, `""` or nothing is none; on a view key it is `400` `bad_field` |
| PATCH | `/api/v1/keys/{id}` | `{"tools": ToolSet, "expiresAt": 1767225600000, "cdp": true, "defaultProfile": "main"}`, each optional | `Key`; owner or app. `expiresAt` sets the key's end (after now, else `400`), `0` or `null` takes it away; tools and end change in one step; the key's open sockets hold to the new end at once ("Ends and rotation"). A view key's `tools` is `400`. The owner changes any key's set, an app key's too; an app changes the keys of its workspaces within its own set, and any other key, its own too, is `404` to it. A revoked key is `404`. `"tools": null` puts the default back, as at the key's making: `full` for an app key, `core` for a workspace key (when an app resets one and lacks a core tool: the app's set). The key's calls hold to the new set from their next request. MCP is stateless and sends no `list_changed`: a client sees the new list only when it lists again, which most do when they reconnect (the stdio bridge when it starts); until then a call of a tool taken away is refused, on MCP as an unknown tool. `cdp` grants or takes away the CDP door, the owner only and on any control key, an app key too (else `400` `bad_field`, `"field": "cdp"`); taking it away closes the key's open doors with `4401`. `defaultProfile` sets or (`null`, `""`) takes away the key's default profile (see `POST .../keys`); a view key's or an app key's is `400`, and a session the key has open keeps the profile it has |
| GET | `/api/v1/app-keys` | | `{"keys": [Key]}`: the app keys that are not revoked, oldest first, never a secret; owner only |
| POST | `/api/v1/app-keys` | `{"name": "softpipe", "limits": {"maxWorkspaces": 10, "maxSessions": 50, "maxLive": 8}, "tools": ToolSet, "expiresAt": 0, "cdp": false}`, `limits`, `tools`, `expiresAt` and `cdp` optional; without `tools` the key has `full`. An app key is `control`: `"role": "view"` is `400` | `201` `{"key": Key, "secret": "dbk_…"}`, an app key (see "Apps and their limits"); owner only, so an app makes no app key. `limits` is what is set, over the defaults; a wrong member is `400` `bad_field` with `"field": "limits.maxLive"`. The secret is never shown again |
| PATCH | `/api/v1/app-keys/{id}` | `{"limits": {"maxLive": 4, "maxSessions": null}}` | `Key`; owner only. `limits` is a merge patch as a workspace's settings: `null` puts the default back. `404` for a workspace key or a revoked one |
| DELETE | `/api/v1/keys/{id}` | `?closeSessions=1`, optional | `204`; the key stops working. With `closeSessions=1` every session that is not closed and that the key holds (its `keyId`) is closed in the same call, as `DELETE /api/v1/sessions/{id}` closes it: a profile's browser ends and the profile stays for the next key; without it the sessions stay as they are. A session that cannot be closed makes the answer an error that says the key is revoked, after the others were closed. A call that was already past the guard when the key was revoked may open a session after the close pass (the daemon lists twice to narrow that); clean such a leftover with `GET /api/v1/sessions?key=KEY_ID` and `DELETE /api/v1/sessions/{id}`. Owner or app: an app revokes the keys of its workspaces, any other key is `404` to it. An app key's workspaces go to the owner ("Apps and their limits"). Its open sockets close at once ("The live socket") |
| POST | `/api/v1/keys/{id}/rotate` | `{"grace": "1h"}`, optional: `0s` (any zero) to `7d`, `1h` without it | `200` `{"key": Key, "secret": "dbk_…"}`, `Cache-Control: no-store`: a new secret for the same id, never shown again; the old one works until `key.oldSecretUntil` ("Ends and rotation"). Owner or app: an app rotates the keys of its workspaces, any other key, its own too, is `404` to it. A revoked key is `404`; a wrong grace `400` `bad_field` with `"field": "grace"` |
| GET | `/api/v1/workspaces/{ws}/profiles` | `?trashed=1` lists the trash instead; the owner may list the trash of a deleted workspace by its id | `{"profiles": [Profile]}` by name; a key reads its own workspace's |
| POST | `/api/v1/workspaces/{ws}/profiles` | `{"name": "shop", "settings": {"device": "iphone 15"}, "mode": "light"}`, `settings` and `mode` optional | `201` `Profile`; a key of the workspace may. `mode` is `full` (the default) or `light` ("Light profiles and forks"); another is `400` `bad_field` at `mode`. A name in use among the profiles outside the trash: `409` `exists`. A workspace above its `diskQuota`: `507` `quota` (also for a session that names a profile that does not exist yet) |
| PATCH | `/api/v1/profiles/{id}` | `{"name": "store", "settings": {"device": null}, "mode": "light"}`, each optional | `Profile`; owner or app. `settings` is a merge patch as a workspace's: `null` puts the workspace's device, motion or light back (`"light"` is set as a whole: the members given are the profile's, the others the workspace's). `"browser": "157.0.8103.78"` pins a full profile to an installed Chrome for Testing build, `null` puts the installed Chrome back ("Browsers"): a build that is not installed, a word that is no version, or a pin on a light profile (also a change to `light` while it is pinned) is `400` `bad_field` at `settings.browser`; a live session on it gets a browser of the new one at its next call (`recycled: the profile runs on Chrome for Testing 157.0.8103.78 now`). `mode` (`full` or `light`, another is `400` `bad_field` at `mode`) changes what the profile keeps and so its session's kind: a session that is live on it is put to sleep first (a call that runs on it ends; the step says `its profile became light`) and wakes in the new kind on its next call, and the cookies are carried (full to light: read from a browser started for the moment on the folder into the sealed file; light to full: from the file into the folder). localStorage and IndexedDB stay where they were made: the folder's while it is light, the file's while it is full. The mode is changed first, then the rest; `409` `profile_busy` while a clone, a reset or another change of mode runs. `409` `exists` for a taken name, `409` `trashed` for a profile in the trash |
| DELETE | `/api/v1/profiles/{id}` | | `204`; owner or app. Puts it in the trash, then closes its session (a call that runs is ended; a session that is left is closed at its next wake); its name is free again, its folder stays. `?purge=1` deletes a profile that is in the trash for good, folder first (retried while a browser that just ended holds it, for up to 30 s): `409` `not_trashed` for one that is not, `409` `in_use` while a session that is not closed has it, `409` `purging` while another purge of it runs; `500` `failed` when the folder stays held, and the profile stays in the trash, possibly half deleted: purge it again rather than restore it |
| POST | `/api/v1/profiles/{id}/restore` | | `Profile`; owner or app. `409` `exists` when its name was taken meanwhile (rename the other first), `404` when its workspace was deleted, `409` `purging` during a purge |
| POST | `/api/v1/profiles/{id}/clone` | `{"name": "shop copy"}` | `201` `Profile`; owner or app. A new profile of the same workspace with a copy of the folder (settings too; Chrome's lock files are left out), so a session on it is signed in where the source is. `409` `in_use` while a browser runs on the source (a session that is live or starting; one that sleeps does not), `409` `trashed`, `409` `exists`, `409` `profile_busy` (another clone or reset of it runs), `507` `quota`. While it copies, a call on a session that sleeps on the source waits for the copy and then wakes it as it always does, and an open of the profile is `409` `profile_busy`: try again |
| POST | `/api/v1/profiles/{id}/reset` | | `Profile`; owner or app. Empties the folder: logins, cookies and site data are gone, name and settings stay. `409` `in_use` while a browser runs on it; a session that sleeps on it is closed (it would wake on nothing it saved). A folder that stays held (retried like a purge) is `500` `failed`; `409` `profile_busy` while another clone or reset of it runs |
| POST | `/api/v1/profiles/{id}/export` | | `{"file": "state-xxxxxxxxxx.json", "workspaceId": "ws_…"}`; owner only. The profile's cookies as `browser_state` exports them, a file in `states/<workspace>/` of the data folder (0600, kept 7 days, counted in the `diskQuota`). The answer holds the name and never the cookies, and no log does. `409` `not_running` when no browser runs on the profile: cookies are encrypted in the folder, so they are read from a running browser, and this route never starts one. It runs on the browser as the owner's hands do (no wake, no record of the session) |
| GET | `/api/v1/profiles/{id}/cookies` | `?values=1`, optional | `{"cookies": [ProfileCookie], "total": 12}`; owner only, `Cache-Control: no-store`. The cookies of the browser that runs on the profile by site and name; a `value` only with `values=1` (the owner asks, one profile at a time; it is in no log or event). At most 500 are listed, `total` counts all. `409` `not_running` as for the export |
| GET | `/api/v1/sessions` | `?limit=50&cursor=…&state=failed&client=worker-1&key=k_…`, every one optional | `SessionPage`: the sessions that are not closed, of every workspace the caller may see (a workspace key: its own, an app key: those it manages), newest use first. `client` keeps the sessions of that client label and `key` those that key holds (its id); they combine with each other and with `state`, and the cursor pages the filtered list as before. Neither widens what the caller sees |
| GET | `/api/v1/workspaces/{ws}/sessions` | the same | `SessionPage`: the same of one workspace; a key reads its own only, another is `404` |
| POST | `/api/v1/workspaces/{ws}/sessions` | `{"profile": "gitlab", "name": "", "url": "https://…", "light": {"images": true, "block": ["*.ads.example"]}, "fork": false}`, every field optional; `light` is the session's own light setting (a wrong member is `400` `bad_field` at `light.<member>`); `fork: true` with `profile` makes a fork ("Light profiles and forks") | `201` `Session`. A fork is a new ephemeral session with a copy of the profile's logins, beside the profile's own session and any number of other forks; `404` `not_found` for a profile that is not there, `400` `bad_request` for a fork without `profile`, `409` `profile_busy` while the profile is cloned, reset or changes mode, or its session is starting or ending. A session on a light profile whose file cannot be read is `409` `profile_unreadable`. `url` opens the address whatever the key's tool set, also for a list without `browser_navigate` (as `browser_open`'s `url` does), and this step is in the log as that key's `browser_navigate` call |
| GET | `/api/v1/sessions/{id}` | | `Session`, a closed one too; a key reads its own workspace's, another is `404` |
| POST | `/api/v1/sessions/{id}/wake` | | `200` `Session`: the session has its browser now; one that sleeps wakes, one that is live stays so. It is a call of the caller's as a tool's is (it waits for room, `503` `busy`, and while the owner has control; `410` `closed`), without a tool and without a step in the log; `lastAction` is `wake`. Owner, app, or a control key (a view key is `403` `view_role`) |
| DELETE | `/api/v1/sessions/{id}` | | `204`; closes it. `?keep=1` hibernates a profile session instead (this is Pause: "Control"). It is no longer the caller's current session |
| PATCH | `/api/v1/sessions/{id}` | `{"control": "you"}` | `200` `Session`; owner only (a key is `403`). `control` is `both`, `you` or `agent`, nothing else is taken (`400` `bad_field`, a closed session `410`). See "Control" |
| GET | `/api/v1/sessions/{id}/picture` | | `image/jpeg`: the session's last still. A live session gives a fresh one of its selected tab (at most the page's own size), a sleeping one the one taken when its browser ended; `Cache-Control: private, no-store`. While a secret may be on the page (after a fill, until another document loads) no new still is taken and the one before is given, or `404` when there is none; `404` `not_found` also when there is none yet (a session that never had a page) and for a session outside the caller's scope. Owner, a workspace key of its workspace (a view key too), an app key that manages it. The daemon keeps one file per session (`sessions/<id>/last.jpg`, at most 2 MB) and deletes it with the session |
| GET | `/api/v1/pictures/{id}` | | `image/jpeg`: a picture a tool answered with (`browser_screenshot`, the frames of `browser_navigate`, the pages of `browser_pdf`), by the id its answer gave (`picture id s_7fk2mq-p4`: the session's id and the picture's number in it, never given twice); `browser_screenshot {"id": …}` gives the same. `Cache-Control: private, max-age=86400, immutable`. A session keeps its last 50 pictures (at most 8 MB each, 64 MB in all) for a day in `sessions/<id>/pictures/` and deletes them with the session; they stay while it sleeps. `404` `not_found` for one that is gone and for a session outside the caller's scope. Owner, a workspace key of its workspace (a view key too), an app key that manages it |
| GET | `/api/v1/sessions/{id}/events` | `?limit=50&cursor=…` | `EventPage`: that session's log, newest first |
| GET | `/api/v1/workspaces/{ws}/events` | `?limit=50&cursor=…` | `EventPage`: the whole workspace's log, newest first |
| GET | `/api/v1/projects/{id}/events` | `?limit=50&cursor=…` | `EventPage`: the calls and steps of one project, newest first |
| GET | `/api/v1/events` | `?cursor=…&types=…`, both optional; `Last-Event-ID` | Server-sent events: every event of the log the caller may see, from a cursor, oldest first. See "Events out" |
| GET | `/api/v1/events/export` | `?workspace=…&session=…&since=…&until=…`, each optional; times in Unix milliseconds, `until` not included | the log as a file of JSON lines (`application/x-ndjson`, an attachment): one `Event` a line, oldest first. Owner or app: the owner's holds every workspace, an app's the ones it manages; another workspace or session is `404`. See "The log's export" |
| POST | `/api/v1/workspaces/{ws}/webhooks` | `{"url": "https://…", "types": ["action.done"]}`, `types` optional | `201` `{"webhook": Webhook, "secret": "dbw_…"}`; owner or app (its own workspaces). The secret is never shown again. A refused address is `400` `bad_field`, `"field": "url"`; an eleventh webhook of a workspace `409` `limit`. See "Webhooks" |
| GET | `/api/v1/workspaces/{ws}/webhooks` | | `{"webhooks": [Webhook]}`, oldest first; owner or app |
| DELETE | `/api/v1/webhooks/{id}` | | `204`; owner or app. Its secret goes with it |
| POST | `/api/v1/webhooks/{id}/test` | | `{"ok": true, "error": ""}`: one event of type `webhook.test` sent now, signed as every send; `error` is why it failed. A paused webhook whose test is taken is no longer paused and sends what it missed. `409` `busy` while a send runs or a retry waits. Owner or app |
| GET | `/api/v1/workspaces/{ws}/secrets` | | `{"secrets": [Secret], "sealing": "dpapi"}`, by name; anyone who may work in the workspace (an agent needs the names). Never a value or a seed. See "Secrets" |
| PUT | `/api/v1/workspaces/{ws}/secrets/{name}` | `{"sites": ["example.com"], "value": "…", "code": "BASE32…", "kind": "text"}`, each optional; `""` takes a value or a code away | `201` (made) or `200` (changed) `{"secret": Secret, "created": bool}`; owner only. A new secret needs `sites` and a value or a code; a wrong field is `400` `bad_field` in words that never repeat it; a 201st secret `409` `limit`. See "Secrets" |
| DELETE | `/api/v1/workspaces/{ws}/secrets/{name}` | | `204`; owner only; `404` for none |
| GET | `/api/v1/tools` | | `{"tools": [Tool]}`: the caller's tools, a key's set or every one for the owner |
| POST | `/api/v1/sessions/{id}/tools/{name}` | the tool's arguments, at most 1 MiB, and for `browser_upload` and `browser_render` 28 MB (the bytes of their files); a larger body is `413` `too_large` | `ToolResult`; a tool that is not in the key's set is `403` `not_in_tool_set`, one that does not exist `404`; any tool of a view key `403` `view_role`. The answer has a `Server-Timing` header, `daemon;dur=3.20, browser;dur=41.50` in milliseconds: the daemon's own share of the call and the time it waited for the browser (`durablebrowsers bench` reads it) |
| GET | `/api/v1/sessions/{id}/live?width=640&ticket=…` | WebSocket | binary messages, each one whole JPEG picture of the session's page. `?view=dbv_…` instead opens it with a view token of this session (see "View links"). With `&challenge=…` (the page's) the first message is `{"proof": "…"}`, before any other: the page sends no input before it checked |
| GET | `/api/v1/sessions/{id}/cdp` | WebSocket, the key as a bearer header | the DevTools Protocol, scoped to this session (see "The CDP door"). A key without `cdp` is `403` `no_cdp`, a view key `403` `view_role`, a session the caller may not work on `404`, a closed one `410` `closed`, one whose door is open already `409` `busy`, one that was given a secret `409` `secret_filled`, a request that is no WebSocket upgrade `426` `upgrade_required` |
| POST | `/api/v1/sessions/{id}/views` | `{"for": "30m"}`, optional | `201` `{"view": View, "token": "dbv_…", "embed": "http://<label>.localhost:4330/embed/s_…?t=dbv_…"}`, `embed` the embed page's address on the page's origin of this start (the link ends at the daemon's next start, as that address does: make a new one then), `Cache-Control: no-store`; the token is never shown again. Whoever may work on the session: the owner, a key of its workspace, the app that manages it. `for` is from `1m` to `24h`, `1h` without it (else `400` `bad_field`, `"field": "for"`). A closed session is `410` `closed` |
| GET | `/api/v1/sessions/{id}/views` | | `{"views": [View]}`: the session's view tokens that still show, newest first |
| DELETE | `/api/v1/sessions/{id}/views/{view}` | | `204`; the token stops working and its sockets close with 4401. `404` for one that ended already or is of another session |
| GET | `/api/v1/sessions/{id}/replay` | `?after=0&limit=100`, both optional; `limit` at most 500 | `ReplayPage`: the session's replay and its steps after step `after`, in order; `next` is the `after` of the next page, `""` at the end. Owner only (a key is `403`). A session without a replay is `404`, also once replayDelete deleted it; a saved replay outlives its session's record. See "Replays" |
| GET | `/api/v1/sessions/{id}/replay/pictures/{name}` | | the picture, `image/jpeg`, as a step's `before`, `after` or `clip` names it; owner only. Any other name, or one that is not there, is `404` |
| PATCH | `/api/v1/sessions/{id}/replay` | `{"name": "buy a thing", "saved": true}`, either or both | `200` `Replay`. `saved: true` keeps the replay past replayDelete (`savedAt` is when), `false` gives it up to the rule again; a name is up to 80 printing characters with no space at either end, `""` for none (`400` `bad_field` `name`). Neither member is `400`. Owner only; `404` for a session without a replay |
| DELETE | `/api/v1/sessions/{id}/replay` | | `204`: the replay's rows, then its folder, saved or not. A session that is starting or live is `409` `in_use` (its recorder writes into the folder): pause or close it first; a paused or closed one starts a new replay with its next step. Owner only; `404` for none |
| GET | `/api/v1/sessions/{id}/replay/export` | | the replay as one file, `application/zip`, `Content-Disposition: attachment; filename="replay-<id>.dbreplay"`; owner only. See "The replay file". A replay beyond the file's limits is `413` `too_large`, one that cannot be made into a file that imports `422` `not_exportable`, and while another file is made or read `429` `busy` |
| GET | `/api/v1/workspaces/{ws}/replays` | | `{"replays": [Replay]}`: the workspace's replays, the newest last step first, at most 500; those of sessions that are gone and imported ones too. Owner only |
| POST | `/api/v1/workspaces/{ws}/replays/import` | the file as the body (`application/zip`), at most 512 MB | `201` `Replay`: a new replay of this workspace, saved, with an id of its own (`r_…`). The whole file is checked before anything is kept (see "The replay file"): `400` `bad_file` says what is wrong, `413` `too_large` a file beyond the limits, `429` `busy` while another import runs. Owner only; `404` for no such workspace |
| GET | `/api/v1/workspaces/{ws}/workflows` | `?site=shop.example`, optional | `{"workflows": [Workflow]}`: by site, a project's before those of none, then by name; with `site` only that site's. Any caller of the workspace, a view key too. A `site` that is not a host as `Workflow.site` writes it: `400`. See "Workflows" |
| POST | `/api/v1/workspaces/{ws}/workflows` | `{"name": "sign-in", "project": "", "note": "", "from": {"session": "s_…", "steps": [WorkflowPick]}, "params": [WorkflowParam]}`, or without `from`: `{"name", "site", "params", "steps": [WorkflowStep]}` | `201` `WorkflowDetail`, version 1; the owner, an app or a control key. With `from` the steps are made from the session's replay: the owner names any session of this workspace with a replay, a key or an app only one it holds (anything else is `404`); `params` says only `about` and `default` of the parameters the picks name; `site` is left out (it is made from the replay: see "Workflows"). Without, `site` is the host it starts on, by default the host of the first navigation. Anything wrong is `400` `bad_field` with the member (`from.steps.1.value`: the second pick; `steps.2.locator`); a name taken on the same site and project, whatever its case, is `409` `exists` |
| GET | `/api/v1/workflows/{id}` | `?version=2`, optional | `WorkflowDetail`: the newest version, or that one; any caller of its workspace |
| GET | `/api/v1/workflows/{id}/versions` | | `{"versions": [WorkflowVersion]}`, the newest first, without their steps |
| POST | `/api/v1/workflows/{id}/versions` | `{"base": 2, "note": "the button is Log in now", "params": [WorkflowParam], "steps": [WorkflowStep]}` | `201` `WorkflowDetail` of the new version, `base + 1`; the owner, an app or a control key. `base` is the version the edit started from and must be the newest: else `409` `stale`, nothing is saved. Every step is checked as on making one |
| POST | `/api/v1/workflows/{id}/run` | `{"session": "s_…", "version": 2, "params": {"user": "dw"}}`; `version` optional (the newest) | `WorkflowRun`: every step of that version run on the session in one call (#62); the owner, an app key or a control key, whoever may call tools on the session (a view key: `403` `view_role`; a key that lacks the tool of a step: `403` `not_in_tool_set`, naming the step, before anything runs). The session must be one of the workflow's workspace and one the caller may use (else `404`). A parameter that is missing without a default, that the workflow does not have, or that is a secret's name in nothing like one: `400` `bad_field` (`params.user`). A run that stopped at a step is still `200` with `ok: false`. See "Workflows" |
| PATCH | `/api/v1/workflows/{id}` | `{"name": "log in"}` | `Workflow`; owner or app (a key: `403`). A name taken on its site and project: `409` `exists` |
| DELETE | `/api/v1/workflows/{id}` | | `204`; every version goes with it; owner or app |
| GET | `/api/v1/workspaces/{ws}/sites` | | `{"sites": [Site]}` by host: every site with a profile to use, a note, a workflow, a site pack or (for the owner) a saved replay. Any caller of the workspace, a view key too. See "Sites and projects" |
| GET | `/api/v1/workspaces/{ws}/packs` | | `{"packs": [Pack]}` by id: the site packs the daemon ships, each with its workflows and whether it is on in the workspace. Any caller of the workspace, a view key too. See "Site packs" |
| PATCH | `/api/v1/workspaces/{ws}/packs/{pack}` | `{"on": false}` | `Pack`; owner or app. Turns the pack on or off in the workspace. A pack the daemon does not ship: `404`; a body without `on`: `400` `bad_field` |
| GET | `/api/v1/workspaces/{ws}/sites/{site}` | | `SiteDetail`; a site nothing was saved for answers with empty lists. `{site}` is a host as `Workflow.site` writes it (else `400`). Saved replays are listed for the owner alone |
| PATCH | `/api/v1/workspaces/{ws}/sites/{site}` | `{"profile": "gitlab"}`, `null` or `""` for none | `SiteDetail`; owner or app. A body without `profile`, or a name that is no profile of this workspace outside the trash: `400` `bad_field` |
| POST | `/api/v1/workspaces/{ws}/sites/{site}/notes` | `{"text": "Sign in with the ci account.", "project": ""}` | `201` `SiteNote`; owner or app. `project` is a project of this workspace (its callers alone get the note) or `""` (every caller). The text becomes one line of single spaces with every rune that is not printable dropped (controls, bidi controls, zero-width and format characters, private use), 1 to 280 characters (else `400` `bad_field`). A site with 5 notes: `409` `limit`. Then, last: a text holding the value of a password secret of the workspace is `400` `bad_field`; such a refusal is in the workspace's log, and after 3 within 10 minutes the caller's notes and workflows are refused for 10 minutes with `429` `too_many_refusals`, unchecked |
| PATCH | `/api/v1/site-notes/{id}` | `{"text": "…"}` | `SiteNote`; owner or app; checked as on making one. The note is the editor's now: `by` becomes `owner` or the app's key id, and agents are told whose it is |
| DELETE | `/api/v1/site-notes/{id}` | | `204`; owner or app |
| GET | `/api/v1/workspaces/{ws}/projects` | | `{"projects": [ProjectSummary]}`, the one used last first; any caller of the workspace |
| GET | `/api/v1/projects/{id}` | | `ProjectDetail`: the project with its newest 100 sessions (those not closed first), its workflows, its notes and (for the owner) the saved replays of its sessions |
| GET | `/embed/{id}?t=dbv_…` | | the embed page: the session's live picture alone, for a frame of another app's page (see "View links"), on the page's origin of this start only (`421` elsewhere). `401` and a line of text when the token does not show this session |
| POST | `/mcp` | MCP | not for the page |

A page of events never repeats an event and never skips one, also while new ones are
written: the cursor is the id of the last event of the page before it. A `limit` that is
not a whole number above 0, or a `cursor` that is not a whole number above 0, is `400`. A key reads
the log of its own workspace only; another workspace's is `404`.

A page of sessions holds `limit` sessions, 50 by default; a larger `limit` than 200 is taken as 200. `state` is
`starting`, `live`, `hibernated` or `failed` and keeps only those. The cursor is the `next`
of the page before (`"<lastUsedAt>.<id>"` of its last session; take it as it is). The order is
the last use, newest first, then the id, so a session that is used while a client pages moves
in front of the cursor and is not in a later page: the state socket brings it as a change. A
`limit` that is not a whole number above 0, a `cursor` that is not `<number>.<id>` (a whole
number of 0 or more, a dot, an id that is not empty), or another `state` is `400`. A cursor of
that shape that no page gave is not refused: the page holds the sessions after it.

**Owner input.** The owner's login may also send on the live socket: text messages of at most
16 KB, one JSON object each, taken in the order they arrive:

- `{"kind": "click", "x": 0.5, "y": 0.3, "button": "left", "double": false}`: x and y are
  fractions of the picture, 0 to 1, scaled by the size the page was given, so the width the
  picture is shown at does not matter (the coordinates are the page's). `button` is `left`
  (the default), `right` or `middle`. `double: true` sends only the press with a count of 2 (the
  first click was a click of its own).
- `{"kind": "move", "x", "y", "button"}`: the pointer moves. Without `button` it is a hover (menus
  that open on hover work); with the button held it is a drag's step.
- `{"kind": "down", "x", "y", "button", "double"}` and `{"kind": "up", ...}`: the button is pressed
  or released, `double` for a click count of 2. A drag is a `down`, `move`s with the button, an `up`;
  `down` first moves the pointer to its place. The page sends them from the mouse's own events, so
  a plain click arrives as a `down` and an `up` (`click` stays for a client that wants it in one).
- `click`, `move`, `down`, `up` and `wheel` take `"modifiers": ["Control", "Shift"]` (`Alt`, `Control`,
  `Meta`, `Shift`, at most four), held for that act.
- `{"kind": "key", "key": "Enter"}`: a key or chord as `browser_press` reads it (`a`, `Control+a`,
  `Shift+Tab`); a character typed with AltGr, which a browser reports as Ctrl+Alt, is sent as text.
- `{"kind": "text", "text": "…"}`: typed or pasted text, at most 2000 characters. What an input
  method composed (IME) is sent as text when the composition ends, never as keys. The page sends a
  paste from the paste event the owner made, and never reads the clipboard on its own.
- `{"kind": "wheel", "x", "y", "dx", "dy"}`: CSS pixels, at most 5000.

An act is for the tab of the last picture written to that socket: it is dropped when another tab is
selected by then, and before the first picture. It is not a call: it runs on the session's running
browser under the session's turn, in the same line as the agents' calls (the turn is taken in the
order the acts and the calls arrive), and never wakes, restarts or recycles it (a session that is
not live loses the act), writes no record of the session and sends no change. The daemon reads
the socket and acts on two loops, so that an act that waits for the turn does not stop the reading;
the acts wait in a queue of at most 512 in the order they came, in which a move that comes while
another move is the newest replaces it, and a move that comes less than 15 ms after the last is
dropped (`down` and `up` carry their own place). An act that waits more than 5 seconds for the turn
(a call runs) is dropped. A message that is not one of these, or has a value out of range (also a
number that is not finite), is dropped without an answer, and so is every message once the login
has ended. With control `agent` ("Control") the acts are dropped. A key's socket and a view
token's take no input.

**Control.** `control` of a session says who may work in its page: `agent` (the default), `both`
or `you` (the owner). The owner sets it with `PATCH /api/v1/sessions/{id}`; the state and the
session show it as `control`, and the state socket pushes a change like any other.

- `both`: the owner's acts and the agents' calls take the session's turn in the order they arrive.
- `you`: an agent's call (a key's, over MCP or the tools route) waits before it takes the turn, so
  the owner's acts get it. It waits at most its `wait` (20 s without one, at most 45 s, the
  admission wait of "Caps, making room and the line"; `0` is no wait). When control comes back
  inside that time the call runs and its head line says `waited 4.2s for the owner to give control
  back`. When it does not, the call answers an error whose text starts `the owner has control of
  this session: waited 20s and the owner did not give it back; call again with a longer wait, or ask
  the owner to give control back` (`423` `owner_control` where a route answers a refusal itself; the
  tools route answers `200` with `isError`, as for every tool). The daemon's own work and the owner's
  calls are not agents' calls and do not wait. A close ends the wait.
- `agent`: the pane is view-only: the page shows it ("view only") and sends no input, and the
  daemon drops what still arrives.
- Control belongs to the session, not to its browser: a sleep and a wake keep it. A close forgets it,
  and so does a stop or restart of the daemon, which starts every session on `agent` again (it is held
  in memory, in no table: a session never comes back from a restart locked against the agents).
- **Pause** is the host's own pause: the browser of a session with a profile ends and the session
  sleeps (`DELETE /api/v1/sessions/{id}?keep=1`; "Pause all" in the tray is `POST /api/v1/hibernate`
  for every live session with a profile). It holds the session without taking it; the next call wakes
  it. A session without a profile has nothing to wake to and stays live.

**Size and pace.** `width` (160 to 1920) is the width of the pictures: the page asks for the width
the picture is shown at in device pixels, in steps (320, 480, 640, 960, 1280, 1600, 1920; a tile at
most 640), never by the focus, and a pane that is not on screen opens no socket at all. A new width is a new socket. The daemon runs one screencast of the session
at the widest width asked for, while any socket is open, and stops it when the last one
closes. Chrome sends the next frame only after the daemon acknowledged the last
(`Page.screencastFrameAck`), and the daemon does that when the frame is written to a socket,
not on a timer: the pace is the viewer's. A socket that is slower than the page keeps only
the newest picture and drops the ones it could not take. With several sockets on one session
the fastest sets the pace and each socket drops what it cannot take; a socket that does not
answer for 2 seconds does not hold the others back. A small cast (widest socket 640 or less)
is the exception to "not on a timer": a frame is not acknowledged sooner than 200 ms after
it came, so a tile costs a few frames a second however fast its socket is.

**Tabs on the live socket.** `?tabs=1` on the owner's live socket (not a key's, not a view
token's: both are `tabs` ignored) makes the daemon also send text messages
`{"tabs": [{"id": "t1", "title": "…", "url": "…", "selected": true}]}`, the session's tabs in
the order they were opened, once after connecting and again whenever the list, a tab's title
or address or the selected tab is not what the last message said (the daemon looks once a
second, only for sockets that asked, so a pane asks and a tile does not). Titles
are cut at 300 bytes and addresses at 2048. The tab list does not travel in the state: it
changes with every page load and nobody but the panes reads it. To select a tab the
owner calls the tools route as it does for any call: `POST /api/v1/sessions/{id}/tools/browser_tabs`
with `{"action": "select", "tab": "t2"}`; the next message of the socket shows it selected,
and the picture follows the selected tab. No route of its own.

**The agent's aim on the live socket.** `?aim=1` on the owner's live socket (a key's and a view
token's ignore it) makes the daemon send, as text messages, where an agent's step is about to
act. Before a step that acts on an element (`browser_click`, `browser_type`, `browser_fill`,
`browser_select`, `browser_hover`, `browser_drag`, `browser_upload`, `browser_press` with a ref;
also as a step of `browser_batch`) the daemon sends

```json
{"aim": {"tab": "t1", "ref": "e5", "tool": "browser_click", "client": "claude-code",
         "box": [0.31, 0.42, 0.12, 0.05], "point": [0.37, 0.445]}}
```

`box` is the element's first box, `[x, y, width, height]`, and `point` the place the step acts, both
as fractions of the viewport (0 to 1, cut to the picture, four places), like the owner's input.
`ref` is the ref as the agent names it, `tab` the tab it is in (the app draws an aim only over
that tab's picture), `tool` the tool and `client` the label of the calling key's client: only a
label (empty without one), never a key or a value a person typed. `browser_drag` sends two: the
source, then the target. A scroll, a snapshot and a step that finds no box send none. The
message is queued before the step acts and is written before the next picture the socket
writes, so the cursor is at the element before the picture changes; the step never waits for the
socket (at most 256 wait, the oldest is lost). Reading the box is a read of the page's layout
(`DOM.getContentQuads`): nothing is added to the page, and without an `aim=1` socket on the
session nothing is read at all. Several clients may act in one session: the app keeps a cursor
for each label.

**Show refs.** The owner's socket may also ask for the boxes of the refs of the last snapshot,
with `?refs=1` when it opens or by a text message `{"refs": true}` (`{"refs": false}` ends it; a
socket that did not send `aim=1`, a key's and a view token's ignore both). The daemon then sends

```json
{"refs": {"tab": "t1", "boxes": [{"ref": "e5", "box": [0.31, 0.42, 0.12, 0.05]}]}}
```

once when it is switched on (for the selected tab) and again after each snapshot of a tab
(`browser_snapshot`, and any call that reads the page whole): the refs that have a box in the
viewport, in the order of the snapshot, at most 300, as fractions like `box` above. The boxes
are where the elements were when read: a scroll or a page that moves leaves them stale until
the next snapshot. The page draws them as outlines over the picture and draws nothing when the
switch is off.

The live socket sends a picture when the page changed, none while it is still, and the
current picture right after connecting. It never wakes a session: only a call does. It
closes with code 4404 when the session is closed or unknown, and with 4409 when the
session is not live, or stops being live. The page opens it only for a session whose
state is `live`. Both sockets close with 4401 when the login they opened with ends, and when
the key they opened with is revoked, alone or with its workspace, reaches its end, or no
longer takes the secret it opened with: a rotation's grace is over, or a rotation without
one ("Ends and rotation"). A change of the end holds at once: a socket open now ends at the
new end. The live socket of a view link ends the same way with the key that made it (its
revoke or end, not a rotation), and the events stream ends with its key as well. A socket
ticket that is refused, or a key that was revoked or ended meanwhile, answers `401` before
the upgrade.

### A session's life over REST

What the plan names for a session, and its route:

- open: `POST /api/v1/workspaces/{ws}/sessions`; read: `GET /api/v1/sessions/{id}`, or a page
  of them;
- close: `DELETE /api/v1/sessions/{id}`;
- hibernate and keep (the same: the session sleeps and keeps its profile and its tab):
  `DELETE /api/v1/sessions/{id}?keep=1`;
- wake: `POST /api/v1/sessions/{id}/wake`, or any tool call on it;
- take over another client's session: the tools route with `browser_open`,
  `POST /api/v1/sessions/{id}/tools/browser_open`, as an agent does over MCP; the owner takes the
  page itself over with `PATCH /api/v1/sessions/{id}` `{"control": "you"}`.

A session of a workspace the caller does not reach is `404` on every route, as one that does
not exist: the daemon checks it once, where every route reaches a session (the host takes the
caller's workspaces with the session's id), not in each route.

### Light profiles and forks

A profile's `mode` says what it keeps and how its session runs:

- `full` (the default): a whole Chrome profile folder; its session is a browser of its own
  (`kind: browser`). Everything a site stores survives.
- `light`: the profile's cookies (every site's), and the localStorage and IndexedDB of the sites
  its session had open when it saved, in one file of its folder, `light.state`, sealed for the
  user the daemon runs as as the secrets are (DPAPI on Windows, the data folder's key file
  elsewhere): another user or machine cannot open it. Its session is a context of its own in a
  shared browser (`kind: tab`): it starts in about the time an ephemeral one does, and no other
  tab of that browser sees its cookies or storage. The file is written when the session sleeps,
  when it closes and every 5 minutes while it is live (between calls), and read when it starts:
  the cookies before any page loads, and each site's storage before the session has a tab, into
  an empty document of that site that the daemon's own guard answers at
  `/.well-known/durablebrowsers-blank`, in the restore's own tab only (no server sees it; a site's
  data never reaches another site's frame; the same path in a session's own tab goes to the site).
  The whole restore takes at most 15 s, newest sites first; a site it could not put back is kept
  as saved and not saved again until the next wake, and the session's log says
  `storage not put back for N sites: …`. Not kept: service workers, the HTTP cache and Cache
  Storage, permissions a site was given, history, and the storage of a site the session left
  before its last save (its earlier save stays). Over 64 MB a save leaves out the sites read
  longest ago (`its light profile was saved without the N sites used longest ago: …` in the log);
  the cookies always stay. A save that fails leaves the file as it was and puts
  `its light profile was not saved: …` in the session's log. The file before the last save is kept beside it (`light.state.prev`) and read
  when the file is damaged. A file that cannot be read fails the start rather than run signed out
  and save over it: `409` `profile_unreadable` (sealed by another user or machine, damaged, or
  written by a newer daemon); reset the profile to start empty.
- A session's `kind` follows its profile's `mode` each time it starts; a change of mode puts a
  live session to sleep (see `PATCH /api/v1/profiles/{id}`).

A fork (`fork: true` with `profile` on the sessions route, or `browser_open`) is a new ephemeral
session that starts with a copy of the profile's logins: a light profile's file (its cookies as
its live session holds them now, and its sites' storage too when that session is between two
calls), or a full profile's cookies (from its browser while it is live, else from a browser started
for a moment on its folder, one read shared by the forks asked for within 10 s; meanwhile an open
of the profile itself is `409` `profile_busy`; localStorage and IndexedDB of a full profile are not
copied). Any number of forks run at once, beside the profile's own session; each is a context of
its own, so signing one out leaves the others and the profile. A fork never writes back, has no
profile (`profile: ""`, `forkOf: "<name>"`), and closes as any ephemeral session does; trashing or
resetting the profile closes its forks, and a fork asked for while the profile is reset, trashed
or changes mode is refused (`409` `profile_busy`). `browser_open` with `fork` again gives the caller its
current fork of that profile; the sessions route always makes a new one. Who may fork is who may
open the profile: a key of its workspace. Forks share the profile's tokens: on a site that revokes
a whole family of refresh tokens when an old one is used again, one fork's refresh can sign the
others and the profile out.

## The description

`GET /api/v1/openapi.json` is OpenAPI 3.1, made at each request from the daemon's route table
and its tool registry, so it says what the daemon that answers does. Each route under
`/api/v1` describes itself in the table (a route without a description fails a test): its
summary, who may call it, its query, its body and its answer, whose schemas come from the Go
types the route reads and writes.

- `x-callers` on each operation: `owner` (the token or a login), `token` (the owner's token
  alone), `app`, `key` (a control key), `view` (a view key). It is the guard of the route, not
  a copy of it: the route's guard is made from it. Anyone else is `401` without a caller and
  `403` with one; a thing of a workspace the caller does not reach is `404`. `security: []`
  marks the routes that need no caller.
- `x-local-only` marks a route that answers on the daemon's machine alone: on an address beyond
  loopback (`serve --listen`) it is `403` `local_only` (see "An address beyond loopback"). It
  follows from `x-callers`: the owner's routes and the page's sign-in.
- Every tool is a path of its own, `POST /api/v1/sessions/{id}/tools/<name>`, with the tool's
  input schema from the registry, `x-tool`, `x-tool-set` (`core` or `full`) and `x-read-only`.
  A key calls the tools of its set; the description lists them all. An argument the schema does
  not name (other than `wait`, which every tool takes) is refused before the call runs: `200` with
  `isError` and the names the tool takes.
- The sockets (`x-websocket`) and the stream (`text/event-stream`) are described by their
  address; what they send is in this file.
- It is read with a caller, any one (a view key too), not without: it lists every route, and a
  page of another origin that can reach the port has no business reading it.

## Changing v1

`/api/v1` changes only by adding. A client written against it keeps working:

- **May be added:** a route; a member of an answer (a client ignores members it does not know);
  an optional member of a body, or an optional query parameter, whose absence means what it
  meant before; a value of an open list (a `kind` of an event, a `type` of the catalogue, a
  `state` a client shows as it is, an error `code`); a tool, or an optional argument of one.
- **Never changes:** a route's method and path; a member's name, type or meaning; what a
  missing optional member means; an error code's meaning and its status; a status a route
  answers when it succeeds; who may call a route, made narrower (a route may be opened to more
  callers; closing one to a caller it let through, or ending sooner what a route handed out, is
  done only to close a hole, and says so).
  A member is never taken away while `v1` lives.
- A change that is not an addition is a new route, or `/api/v2` beside `v1`.

The closed lists (a session's `state`, a key's `role`, `control`) are documented as closed:
a new value of one is a change of `v1`, not an addition.

## Types

```ts
interface State {
  version: string
  workspaces: Workspace[]      // an app key's: those it manages
  sessions: Session[]          // the first page: the `firstPage` sessions used last, newest use first
  firstPage: number            // 50: how many sessions `sessions` holds at most
  counts: Counts               // every session counted; the rest is read by pages (GET /api/v1/sessions)
  keys: Key[]                  // never a secret; an app key's: the keys of its workspaces, a workspace key's: none
  limits: Limits
  needsYou: NeedsYou           // hand-offs and quotas, see "Needs you and the daemon"
}

interface Limits {             // an app key's are its own ("Apps and their limits")
  maxLive: number
  live: number
  memory: number               // bytes of private working set held by the browsers ("Memory"); a key that does not see all sessions: the sum of its sessions'
  memoryBudget: number         // the daemon's memory budget in bytes, 0: none; above it idle sessions sleep ("Memory")
  line: Waiting[]              // the calls that wait for a browser, in the order they get one; only those of the caller's workspaces
}

interface Waiting {            // "Caps, making room and the line"
  sessionId: string            // the session the call wants a browser for
  workspaceId: string
  keyId: string                // who called; "" for the owner
  client: string               // its client label, "" when none
  since: number                // when it came into line
  until: number                // when its wait ends: it answers busy then
  place: number                // 1: the next; its place in the whole line, also when the caller sees only part of it
}

interface Counts {             // the sessions that are not closed, of what the caller may see
  sessions: number
  starting: number
  live: number
  hibernated: number
  failed: number
  workspaces: { [id: string]: { sessions: number; failed: number } }   // every workspace of the state, with 0s
}

interface SessionPage {
  sessions: Session[]          // at most `limit`
  next: string                 // the `cursor` of the page after this one, "" on the last page
}

interface Workspace {
  id: string
  name: string
  createdAt: number
  managedBy: { id: string; name: string } | null   // the app key that made it; null for the owner's, also after that key was revoked
}

interface WorkspaceDetail extends Workspace {
  settings: Settings           // every setting with the value in force
  set: Partial<Settings>       // only what was set (merge-patch shape), {} when none
  defaults: Settings           // what a setting that is not set runs by
}

// A time is "90s", "10m", "12h", "7d" or "never"; a size is "500MB", "2GB" or "none".
interface Settings {
  limits: {
    maxSessions: number        // sessions that are not closed; 0: no cap of its own
    maxLive: number            // sessions with a browser; 0: no cap of its own
    evictAfterIdle: string     // "2m": idle this long, a session may sleep to make room or for memory
    memoryBudget: string       // "none": what its sessions may hold in all; above it idle ones sleep ("Memory")
    maxSessionMemory: string   // "none": what one session may hold; above it its browser is replaced between calls
    currentFor: string         // "30m": a client's current session lasts this long without a call
  }
  retention: {                 // the janitor's rules
    idleHibernate: string      // "10m"
    hibernatedClose: string    // "7d"
    closedDelete: string       // "30d"
    profileUnusedTrash: string // "never"
    trashPurge: string         // "7d"
    downloadsDelete: string    // "7d"
    replayDelete: string       // "14d"
    profileCacheTrim: string   // "500MB"
    diskQuota: string          // "none"
  }
  recycleAfter: string         // "12h"
  device: string               // "desktop": the device a new session starts at, of the catalogue or of devices
  motion: 'page' | 'reduced' | 'off'
  light: Light                 // what a session's pages leave out, none by default ("Light pages")
  recording: 'stills' | 'clips' | 'everything'   // "stills": what a replay keeps between a step's two pictures; clips: up to 30 frames and 2 MB a step; everything: up to 1200 frames and 64 MB a step
  allowSchemes: string[]       // of "file", "chrome", "devtools": what a session may open besides http and https: ["file"]
  devices: Array<{             // the workspace's own devices, searched with the catalogue
    name: string; width: number; height: number   // the page's size in CSS pixels
    scale?: number; touch?: boolean; userAgent?: string
  }>
  uploadFolders: string[]      // absolute folders of this machine whose files browser_upload may take by path; [] by default (bytes only); owner only; never the data folder
  permissions: string[]        // of "camera", "microphone", "geolocation", "notifications", "clipboard", "midi", "sensors": the permission prompts of a page that are granted; [] by default (every prompt is denied); owner only
  webhooks: {
    allowPrivate: boolean      // false: a webhook may send to loopback and private networks; owner only, "Webhooks"
  }
  addresses: {                 // all three owner only; "Address rules"
    allowedHosts: string[]     // host patterns; [] allows any host, else only these
    blockedHosts: string[]     // host patterns that are never reached, also when allowed
    allowPrivate: boolean      // true by default; false: requests to this machine and the private networks are refused, as far as the rules see them ("Address rules", the limits)
  }
  approvals: ApprovalRule[]    // [] by default; owner only; "Approval rules"
}

interface ApprovalRule {
  pattern: string              // a host pattern as below, then an optional path prefix: "shop.example/checkout", "localhost:4300-4399/pay"
  tools: string[]              // tool names ("browser_click"), or "*" for every tool that acts on a page
}

### Address rules

A session's browser reaches the web by the rules of its workspace: for the address a call
names, the address a session wakes on, and every request a page makes (documents, frames,
scripts, images, fetch and XHR, redirects, workers), stopped in the browser and failed as
`ERR_BLOCKED_BY_CLIENT`. A change holds for the next request of a running session. A request
is refused when, in this order:

1. it is the daemon's own address (always, in every form; `settings` cannot allow it);
2. it is a cloud's instance metadata address (`169.254.169.254`, `fd00:ec2::254`, also
   written inside IPv6; always);
3. it is a private address and the owner turned `addresses.allowPrivate` off: loopback (`127/8`, `::1`),
   `localhost` and the names under it, `10/8`, `172.16/12`, `192.168/16`, link-local
   (`169.254/16`, `fe80::/10`), `100.64/10`, `0/8`, `198.18/15`, `fc00::/7`, `fec0::/10`,
   multicast, and an IPv4 address inside IPv6 (`::ffff:10.0.0.1`, NAT64, 6to4) by its IPv4
   kind. IP addresses are read as a browser reads them (`127.1`, `0x7f000001`,
   `2130706433` are loopback);
4. its host matches a pattern of `addresses.blockedHosts`;
5. `addresses.allowedHosts` is not empty and no pattern of it matches the host.

So an allowed host that is private is still refused while `allowPrivate` is off, and a blocked
host stays blocked when allowed. By default private addresses open, so a local dev server
(`http://localhost:3000`) works as before; the owner narrows a workspace with `allowedHosts`
or turns `allowPrivate` off. The metadata addresses are refused whatever is set.

A pattern is one of (letters of either case; at most 100 per list, 260 characters each):

| Pattern | Matches |
|---|---|
| `example.com` | that host, on any port |
| `*.example.com` | any host under it, at any depth; not `example.com` itself |
| `example.com:8080` | that host on that port only; a request with no port is on 80, or 443 for `https` and `wss` |
| `localhost:4300-4399` | that host on any port of the range, both ends in (low first, each 1 to 65535); an IP pattern with a range (`127.0.0.1:5173-5199`) covers every written form of the IP on those ports |
| `10.1.2.3`, `[2001:db8::1]:443` | an IP address (IPv6 in brackets), exact; the same address written another way matches |

No scheme, path, login or regular expression; a `*` stands only as `*.` before a name; a
name with other letters than ASCII is written in punycode (`xn--…`). A wrong pattern is
`400` `bad_field` with its place (`addresses.allowedHosts[2]`).

### Approval rules

`settings.approvals` is a list of at most 50 rules. A call of a tool a rule names, on a page
whose address the rule's `pattern` covers, waits until the owner approves it (owner only to
set: an app could otherwise lift the rule that holds its own calls; a patch of an app key that
touches it is `403`). The pattern is a host pattern as above (port and port range included)
followed by an optional path prefix: `shop.example/checkout` covers `/checkout` and
everything under it, not `/checkout-2`; the path is read with `.`, `..` and doubled slashes
resolved, and its case counts; a `;parameter` on a segment (`/checkout;jsessionid=1`) is not
part of the path; no scheme, query or login. A pattern is ASCII only (a host with other
letters is written in punycode, `xn--…`; a patch with another pattern is `400` `bad_field`
with its place, `settings.approvals[1].pattern`). The daemon cannot map a host as Chrome does
(full-width letters, other dots, soft hyphens, normal forms), so while a workspace has rules a
call that names a host with a letter outside ASCII is refused: "write the host in ASCII
(punycode, xn--…) … nothing was done". A call is held by a rule on the
address of the page it acts on, and for `browser_navigate`, `browser_open` and
`browser_tabs open` by a rule on the address it goes to, made as the tool makes it (trimmed,
a scheme added), not as it was typed. `browser_cookies` `set` and `clear` with a `site`, and
`browser_state` `import`, are held by a rule on every place they write: a cookie's domain and
path (a domain with a leading dot also as a subdomain, for `*.host` rules; a cookie of a
parent domain is read by the pages below it, so a rule on a page the cookie reaches holds it),
the cookies' parents and subdomains of a `clear` site, and the origins of an imported state.
A `clear` with `all` or only a name has no site: it is held by the page's rule alone. `"*"`
stands for every tool that acts: the replay's steps, `browser_cookies` `set` and `clear`, and
`browser_state` `import`; not those that read. The first rule that covers wins. A rule is read each call. A tool name that the daemon
does not have (`browser_clik`) is `400` `bad_field` (`settings.approvals[0].tools`).

The call waits holding its session's turn. It waits 20 s, or its `timeout` when that is
longer (a tool's own `timeout` never makes it shorter), at most 40 s, counted from the start of
the call; a step of a batch waits no longer than the batch's budget, and `waitEndsAt` says
when. After an approval the page's address is read again: a page that moved meanwhile ends
the call. A call answers as an error: refused (with the owner's reason, or "no reason
given"), not answered in time (the approval is withdrawn: the card goes, and calling again
asks again), the page changed, or the session ended; in each nothing was done. When rules
exist and the page's address or the rules cannot be read, the call is held back the same
way (it fails closed). The decisions are in the session's log (a `needsyou` line whose text
starts `approval decided:`, with who decided and the reason).

What a rule does not see: only the top page's address is matched, not a cross-origin
iframe's; a navigation that the server redirects is held by the address that was asked for,
not the one it ended on; the CDP door (`/api/v1/sessions/{id}/cdp`) is not held by rules; and
`browser_press`, `browser_fill`, `browser_select` and `browser_evaluate` can do what a rule that names only
`browser_click` holds (Enter in a field submits a form). For a site you want held, name
`"*"`.

An app narrows these rules in its own workspaces and never widens them. What it sets is a layer
of its own beside the owner's, and the rule a workspace runs by (`settings` in `WorkspaceDetail`)
is the owner's narrowed by the app's: `allowedHosts` of both is the hosts both let through (one
list set: that one; none: any host; no host in common: none), `blockedHosts` is both together,
`allowPrivate` is on only when both leave it on. An app may set `allowedHosts` only to patterns
within what the owner allows (`a.example.com` is within `*.example.com`, which does not cover
`example.com`; a pattern with no port is not within one with a port; when unsure it is refused),
or any list when the owner allows any host; add to `blockedHosts`; turn `allowPrivate` off, never
on when the owner has it off. A `null` or an empty list takes the app's own narrowing back. A change
that would widen, or a `null` of `settings` or `addresses` that would reset what the owner set,
is `403` `forbidden` naming the member (`settings.addresses.allowedHosts: would widen the owner's
rule: ...`), and nothing changes. A workspace key never changes settings. The owner's changes and
the app's compose: the owner widens its own rule and the app's narrowing still holds on top; the
owner's `null` of a member (or of `addresses`, or of all settings) takes the app's narrowing of it
away. `set` shows the owner's layer only.

The limit: the browser asks about URLs, and the daemon resolves no name a page gave. A name
that resolves to a private address (an internal DNS name, `localtest.me`, a rebinding
server) is not seen as private; only a name that is itself private (`localhost`) is. A
workspace that must not reach a private network by name sets `allowedHosts`. Single-label
names and `.local`, `.internal`, `.lan` and `.home.arpa` count as private, and `metadata` and
`metadata.google.internal` as metadata addresses (with `169.254.169.254`, `169.254.170.2`,
`100.100.100.200`, `fd00:ec2::254`).

**WebSockets are not checked by any of these rules**: the browser's request interception does
not see a socket's handshake, so neither lists nor the private switch stop one. Nor are
`preconnect` and DNS prefetch, which open a connection or a lookup and send no request. Rules
that cannot be read (the store fails, the workspace is gone) refuse every request with their own
reason; a request the daemon cannot place in a session is held to every workspace in its browser,
the strictest rule deciding. An IP pattern covers every form of its address (`::ffff:a.b.c.d`,
NAT64, 6to4). Written to the log: at most 20 `request.stopped` lines for a session in 30 s, then
one line that says so.

A request that is stopped is a line of the log of type `request.stopped` (see "Events out"),
and the next answer of the session's page says how many were stopped and why.

interface Login {
  id: string                   // "l_…", also the visible part of the value
  madeBy: 'page' | 'window'
  createdAt: number
  lastUsedAt: number           // written at most once a minute
  endsAt: number
  current: boolean             // the login of the caller
}

interface Key {
  id: string                   // "k_…", also the visible part of the secret
  kind: 'workspace' | 'app'
  workspaceId: string          // "" for an app key
  name: string
  createdAt: number
  lastUsedAt: number
  limits: AppLimits | null     // an app key's limits in force, null for a workspace key
  tools: ToolSet               // the tools the key may call and its MCP client is offered
  role: 'control' | 'view'      // a view key reads and calls no tool ("Roles"); an app key is control
  expiresAt: number            // when it stops working, 0 for never
  oldSecretUntil: number       // the end of the secret its last rotation kept, 0 for none; past once it is over
  cdp: boolean                 // it may open the CDP door of its sessions ("The CDP door"); false unless the owner granted it, never on a view key
  defaultProfile: string       // the profile a session of the key gets when it names none; "" for none
}

type ToolSet = 'core' | 'full' | string[]
// core: the core set a new workspace key's unless it says
// otherwise. full: every tool, an app key's by default. A list: those tools, kept in the
// registry's order. Keys made before tool sets existed have full.
// A key of a workspace an app manages calls only the tools both it and its app have: the
// owner narrowing an app's set narrows the keys it made with their next request.
// The owner and the owner's logins have every tool.

interface AppLimits {          // over all the app's workspaces together; 0: no cap of the app's own
  maxWorkspaces: number        // workspaces that are not deleted; 20 by default
  maxSessions: number          // sessions that are not closed; 30 by default
  maxLive: number              // sessions with a browser; 4 by default
}

interface Profile {
  id: string                   // "p_…"
  workspaceId: string
  name: string                 // unique among the workspace's profiles outside the trash
  mode: 'full' | 'light'       // full: a Chrome profile folder, a browser of its own; light: cookies, localStorage and
                               // IndexedDB in a sealed file, a context of a shared browser ("Light profiles and forks")
  createdAt: number
  lastUsedAt: number
  trashedAt: number            // 0 unless it is in the trash
  settings: { device: string; motion: '' | 'page' | 'reduced' | 'off'; light: { images?: boolean; media?: boolean; fonts?: boolean; block?: string[] }; browser: string }
                               // device: the device a session on it starts at, a name of the catalogue or of the workspace's devices;
                               // motion: how its sessions' pages move, below a session's own (browser_open motion); "" is the workspace's for either;
                               // light: the members it sets, over the workspace's light and below a session's own; a member it does not set is the workspace's;
                               // browser: the version of the Chrome for Testing build a full profile runs on ("Browsers"), "" for the installed Chrome
  heldBy: { session: string; client: string; agent: string; lastUsedAt: number } | null
                               // who holds it now; another client passes `session` to the sessions route to take it over
  sizeBytes: number            // what its folder takes on disk, walked at each read
  sites: string[]              // the sites that hold cookies (host names, no leading dot, sorted, at most 100), read from
                               // the folder's cookie file with no browser started, or a light profile's file as it was saved
                               // last; names only, never a value. A running browser
                               // writes its newest cookies some seconds late, and on Windows holds the file open without
                               // sharing: then the list is empty, and `GET …/cookies` has the running browser's
}

interface ProfileCookie {
  name: string; domain: string; path: string
  expires: number              // Unix seconds, -1 for a session cookie
  secure: boolean; httpOnly: boolean; sameSite: string
  value?: string               // only with ?values=1
}

interface Session {
  id: string                   // "s_…"
  workspaceId: string
  name: string                 // "" when unnamed
  profile: string              // the profile's name, "" for an ephemeral session
  forkOf: string               // the name of the profile a fork copied its logins from, "" for a session that is no fork
  kind: 'tab' | 'browser'      // a context in the shared browser, or a browser of its own: its profile's mode at its last
                               // start (full: browser; light, none, a fork: tab)
  state: 'starting' | 'live' | 'hibernated' | 'closed' | 'failed'
  reason: string               // why it is in that state, "" when nothing to say
  client: string               // the label of who holds it, "" for the key itself
  keyId: string                // "" when the owner opened it
  project: Project | null      // the holder's project, null when it named none
  agent: string                // the holder's program, "" when unknown
  url: string                  // at most 2048 bytes: a longer one is cut and ends in "…"
  title: string                // at most 300 bytes, cut on a whole character and ending in "…"
  createdAt: number
  lastUsedAt: number
  lastAction: string           // "browser_click e7", "" before the first call
  control: "both" | "you" | "agent"  // who may work in the page ("Control")
  memory: number               // bytes its browser holds, 0 when it is not live or not read yet ("Memory")
  lastEvent: Event | null      // the newest line of its log, null before the first; the log is read by pages
  light: Light | null          // what its pages leave out (its own over its profile's over the workspace's, member by member); null for a session that is not light
  browser: SessionBrowser | null  // the browser it runs on; null when it is not live
}

interface SessionBrowser {
  name: 'Chrome' | 'Chromium' | 'Chrome for Testing'
  version: string              // what the browser said at its start ("158.0.8127.108")
  pinned: boolean              // it is the Chrome for Testing build its profile pins ("Browsers")
}

interface Light {
  images: boolean              // pictures
  media: boolean               // sound and film
  fonts: boolean               // web fonts: the page shows in the browser's own
  block: string[]              // host patterns as addresses.blockedHosts takes them ("*.ads.example", "cdn.example:8000-8999"): a request of a page to one of them is refused; a page's own address never is
}

interface Event {
  id: string                   // grows with time; a page's `next` is the id of its last event
  at: number
  workspaceId: string
  sessionId: string            // "" for an act on no session
  kind: 'call' | 'lifecycle' | 'janitor' | 'needsyou' | 'stopped'
  type: string                 // its place in the catalogue, "Events out": "action.done", "session.state", …
  state: string                // a session.state's new state, "" when the line does not say or for another type
  item: string                 // a needsyou.raised's item of Needs you ("q_disk_ws_…", "w_…"), "" otherwise
  actor: string                // "k_… worker-1", "owner", "daemon" or "janitor"
  client: string               // the label of the caller, "" when none
  keyId: string                // "" for the owner, the daemon and the janitor
  project: Project | null
  agent: string
  tool: string                 // a call's tool, "" otherwise
  args: string                 // a call's arguments by name, sorted: `ref=e1 session=s_k3f9a2 url=https://shop.test`. Only ref (as e12), session (as s_…), mode, profile, name and device (words only) show a value, devices show a count, url shows scheme://host[:port] or `url=?`; every other argument, of any type, shows as `key=••••`: typed text is never kept
  text: string                 // a call's: on success the page's origin after it (scheme://host[:port], no title, path or query; "" when it has none), on failure one of `refused`, `timed out`, `not found`, `busy`, `in use`, `ended`, `failed`, a picture without an origin `picture`. A lifecycle step or a janitor act: what happened ("hibernated: idle")
  size: number                 // the answer's size in bytes, 0 when not a call
  millis: number               // how long the call took
  failed: boolean              // a call whose answer said it went wrong
  rule: string                 // the janitor's rule behind an act, "" otherwise
}

interface EventPage {
  events: Event[]              // at most `limit`: 50 by default, 200 at most
  next: string                 // the `cursor` of the page after this one, "" on the last page
}

interface Project {
  id: string                   // "pj_…"
  name: string                 // the repository's name, else the last part of the path
  path: string                 // as the client sent it, without a slash at the end
  remote: string               // "" when the client sent none
}

interface Tool {
  name: string                 // "browser_navigate"
  title: string
  description: string
  schema: object               // JSON Schema of the arguments
  readOnly: boolean
}

interface JanitorAct {
  rule: 'hibernatedClose' | 'closedDelete' | 'profileUnusedTrash' | 'trashPurge' | 'profileCacheTrim' | 'diskQuota' | 'stateDelete'
  workspaceId: string
  sessionId: string            // the session it is about, "" for none
  profileId: string            // the profile it is about, "" for none
  text: string                 // "closed s_k3f9a2: hibernated 7d without use"
}

interface ToolResult {
  text: string
  image?: { mime: string; data: string }   // base64
  images?: { mime: string; data: string }[] // more pictures, after `image` (browser_animation with separate)
  isError: boolean
}
```

### Replays

Every call that acts on a page (click, type, fill, select, press, navigate, upload, drag, hover,
scroll, evaluate, dialog, a fill of a secret, a tab opened, selected or closed, `browser_open` with an address,
`browser_viewport` with a size, `browser_animation` with a ref, and each such step of a batch) is a
step of its session's replay; a read is none. A step's pictures are taken where the page changed
only: a step whose page did not change names the picture of the step before. Its `after` and
`clip` are written once the page was quiet (0.4 s, at most 3 s after the call) or when the next
step of its tab begins: a step read in that moment has `after: ""`. From a fill of a secret until
the tab loads another document, its steps keep no picture and `held` says so; a fill of a secret
keeps its ref and the secret's name in `args` (`ref=e4 secret=shop`), never a value.

```ts
interface ReplayPage {
  replay: Replay
  steps: Step[]
  next: string                 // the after of the next page, "" at the end
}

interface Replay {
  session: string
  workspace: string
  startedAt: number            // Unix ms of its first step
  lastAt: number               // of its last step: what replayDelete counts by
  savedAt: number              // 0 when nobody saved it; a saved replay is never deleted by the janitor
  steps: number
  bytes: number                // what its pictures weigh
  name: string                 // the owner's, "" for none (PATCH)
}

interface Step {
  n: number                    // from 1, in the order the calls ran
  tool: string                 // "browser_click"; a step of a batch has its own tool
  args: string                 // masked as the log masks them: "ref=e2", "ref=e1 text=••••"; a boolean shows its value
                               // ("submit=true") and browser_press a named key or a chord ("key=Enter"), which a workflow needs (#61);
                               // a null is left out; browser_select of several options says how many: "values=••••(2)"
  tab: string                  // "t2"; "" in a session of one tab
  elements: Array<{            // what it acted on, read before the act: one, two for a drag, one per field of a fill
    ref: string
    line?: string              // as the snapshot said it, without a field's value: 'textbox "Password" [ref=e4]'
    locator?: {                // to find it again without a ref; internal/page/locator.go, a contract of version v
      v: number; role: string; name?: string
      nth: number; of: number  // its place among the elements of the same role and name, and how many there were
      near?: { role: string; name?: string }      // the heading or landmark it is under
      frames?: Array<{ name?: string; nth: number }>   // the frames it is in, the outermost first
    }
    box?: { x: number; y: number; width: number; height: number }   // CSS pixels of the view, before the act
    password?: true            // type or fill: the agent typed a password into it (a workflow keeps no value for it)
  }>
  urlBefore: string            // without a login; a query keeps its names, not their values: "https://shop.test/login?pass=••••"
  urlAfter: string
  at: number                   // Unix ms when it began
  millis: number
  failed: boolean
  width: number                // the page's size in CSS pixels: a box is drawn on a picture at picture width / width
  height: number
  before: string               // a picture's address, "" for none
  after: string
  clip: string[]               // the frames between them, by the workspace's setting recording: none in stills
  held: string                 // "pictures held: a secret is shown" for a step without pictures for that reason, else ""
}
```

Who may do what: reading, keeping, naming, deleting, exporting and importing a replay are the owner's
(the owner's token or a login of the page). A key, an app or a view key is `403` on all of it: a
replay shows what happened in a session, and a workflow made from one reads the steps back through
`POST …/workflows` (see "Workflows"), which a key may do for a session it holds. Naming and saving
are independent here; the page's Rename saves a replay it names, as a name is a reason to keep it.
An imported replay is saved (`savedAt` is the import's time), belongs to the workspace it was
imported into, and is read and played like any other by its id (`r_…` in place of a session's).

#### The replay file

A replay exported is one ZIP archive, named `replay-<id>.dbreplay`, of exactly these entries:

```
replay.json                  the replay
pictures/<name>.jpg          each picture a step names, once
```

`replay.json` is one JSON document (a member it does not name below is refused, as is a second
document):

```ts
interface ReplayFile {
  format: "durablebrowsers-replay"
  version: 1                   // raised only for a change an older daemon would misread; a newer file is refused
  name: string                 // the replay's name, "" for none
  startedAt: number            // Unix ms; after the year 2000 and not more than a day ahead of the daemon's clock
  lastAt: number               // not before startedAt
  exportedAt: number
  steps: FileStep[]            // 1 to 10000, their numbers rising
}

interface FileStep {           // a replay Step (above) with the pictures as file names, not addresses
  n: number                    // above the step before's, at most 999999
  tool: string                 // one a replay keeps: the acting tools, browser_open, browser_tabs, browser_animation, browser_viewport
  args: string                 // in the masked form of "Replays" above
  tab: string                  // "" or "t1" to "t999"
  elements: Element[]          // as a Step's, at most 64
  urlBefore: string            // "" or an address as recording keeps it
  urlAfter: string
  at: number; millis: number; failed: boolean; width: number; height: number
  before: string               // a file name of the form 0003-b.jpg, "" for none
  after: string                // 0003-a.jpg
  clip: number                 // how many frames, at most 1200: the files 0003-c001.jpg and on
  held: string                 // "" or the one sentence recording says
}
```

A picture's file name is `<n>-b.jpg`, `<n>-a.jpg` or `<n>-cNNN.jpg` with `<n>` of 4 to 9 digits, and
is the only name an entry may have under `pictures/`. A picture may be named by several steps (a
step whose page did not change shows the one before); the file holds it once.

Export holds what it makes to the rules of import, so that a file that was made is one that imports.
It mends what recording can have written and the file does not hold: a picture the replay no longer
has, or that import would refuse, is left out (a clip is cut at its first missing frame); elements
past 64 are cut; an element's line, locator or box that does not pass is left out (a line that
names another ref than its element's too); an address over 4096 bytes is left empty. What it cannot
mend (a step whose arguments are not in the masked form, say) is `422` `not_exportable`, and a
replay beyond the limits is `413` `too_large`. One file is made or read at a time (`429` `busy`).

Limits, checked on import before anything is kept and on export before anything is written: the file
at most 512 MB, the entries together at most 1 GB once expanded, `replay.json` at most 16 MB, a
picture at most 8 MB and 8 million pixels, all pictures together at most 6 billion pixels, at most
20000 pictures, 10000 steps. Sizes are of what is read, never of what an entry says of itself.

What import checks. A file is untrusted data; nothing in it is executed, and no name in it is ever
a path. The whole file is checked and only then kept, so that a refusal leaves no row and no folder.
An import whose client went away stops between two pictures.

- The archive: a ZIP whose end record is the file's last bytes, with the directory right before it,
  no ZIP64 marker, one disk, a directory of at most 20001 entries, and as many entries as the record
  says (checked before the archive is parsed, so that a count that lies cannot make the daemon keep
  millions of records); no entry encrypted, a link or a folder; no entry named other than
  `replay.json` or `pictures/<name>` of the form above (so none with a `..`, a drive, a leading `/`
  or a `\`); none twice; every picture a step names is there, and every picture there is named by
  a step.
- `replay.json`: format and version; the name (up to 80 printing characters); the times; no member
  beyond the ones above.
- What is checked of a step, against what recording writes: its `args` in the masked form
  (`name=value` words in which a value is `••••` or `••••(n)`, a boolean, a count, an origin
  without path, query or login (`url=`, any scheme), a ref, a mode or a name of the shapes the log
  shows, a secret's name, or a named key for `browser_press`), so that typed text such as
  `text=hunter2` is refused; its addresses unchanged by recording's own masking (no login, query
  values masked, a fragment of values as `#••••`); an element's `line` a snapshot line whose
  attributes are the snapshot's closed set (`level=n`, `checked`, `pressed`, `expanded`,
  `collapsed`, `selected`, `disabled`, `required`, `focused`, `invalid`) and whose ref is the
  element's own; its locator passing the locator's own check; its box finite; `held` empty or the
  one sentence recording says; the tool one a replay keeps.
- What is not checked, because it is free text: a replay's name, a locator's or a line's element
  names, an address's path and a secret's name in `secret=` (checked for its form only). They are
  shown as text, never as markup or as an address to follow, and never become an argument of a call
  of the daemon's own. A file cannot be told from a recording by what these say: an owner who
  imports a file from somebody else imports what that somebody's page showed. A picture's bytes are
  kept as they are; it shows what its page showed, and a password field shows dots.
- Each picture is read for what it holds: a baseline JPEG (a progressive frame, or more than four
  scans, is refused before it is decoded), whole and decoded, of a size a replay has.

The replay is made with an id of its own (`r_` and eight characters); the file's session and workspace
are not in it, so a file cannot name where it lands. Files a crash left of an import or an export,
and the folder of an import that got no rows, are removed when the daemon starts.

### Workflows

A workflow (#61) is steps an agent worked out once on a site, saved to be run again (see "Running
one" below; agents list, show, run and save them with the tool `browser_workflow`, #63). It belongs to a workspace and a site, the host it starts on, and
may belong to a project; its name is unique per site and project, whatever its case (`Sign-in`
is `sign-in`). Its steps are in versions: a version is never changed, an edit is a new version on
top of the newest, and the newest is the one that runs. Saving an older version shown again makes
it the newest. Deleting a workspace deletes its workflows.

A step is a tool call as an agent makes it, with a locator where the agent gave a ref. Its value
is given or comes from a parameter. A workflow never holds a secret: a `browser_fill_secret` step
names the secret (or a parameter of kind `secret`, whose value is a secret's name), and has no
member for a value. A step's value or a parameter's default that is the value of one of the
workspace's secrets is refused (`400` `bad_field`, the member named, nothing of the secret said; the refusal is in the workspace's log, and after 3 within 10 minutes the caller's workflows and notes are refused with `429` `too_many_refusals` for 10 minutes, unchecked),
and so is an address with a login in it (`https://user:pass@…`), as a navigation's value or an
`expect.url`.

Made from a replay (`from`): a key names only a session it holds (another, or one whose row is
gone, is `404`); the owner any session of the workspace. A replay keeps nothing typed, so a step
that typed (type, fill, select, a dialog's answer, a press of a single character) takes a
parameter or a value given in its pick, else the pick is refused (`from.steps.N.value`); a field
the agent typed a password into takes a parameter only ("this field took a password: use
browser_fill_secret with a secret's name"). In `from.steps.N…`, `N` is the 0-based index of the
pick in `from.steps`, not the replay's step. The site is the host a first chosen navigation asked
for, else the host the first chosen step started on. A navigation takes the address it landed on,
without a query the replay masked; one that landed on another site than it asked for (a sign-in
elsewhere; `www.` aside) is refused. A step that took the page to another path expects that path
(never its query or fragment), unless its value is a parameter. All picks are of one tab. A step
that failed, one whose element was not found again, a select of several options, and a tool a
workflow does not call (evaluate, upload, drag, scroll, tabs, open, viewport, animation) are
refused. Not kept from a replay: a click's button and modifiers (the replay masks them).

```ts
interface Workflow {
  id: string                   // "w_…"
  workspace: string
  name: string                 // 1 to 80 letters, digits, single spaces, ".", "_" or "-"; no space at either end
  site: string                 // the host in small letters, with a port that is not the scheme's own: "shop.example", "127.0.0.1:8080", "[::1]:8080"
  project: string              // its project's id, "" for none
  projectName: string
  version: number              // the newest, the one that runs
  steps: number                // of the newest version
  params: string[]             // the names of its parameters
  createdAt: number
  updatedAt: number
}

interface WorkflowVersion {
  version: number
  createdAt: number
  client: string               // who saved it: "owner", or a key's client label
  key: string                  // the key, "" for the owner
  note: string                 // what changed, one line of at most 200 characters
  fromSession: string          // the session whose replay it was saved from, "" for none
  steps: number
}

interface WorkflowDetail {     // what a workflow's file holds
  format: 1
  workflow: Workflow
  version: WorkflowVersion     // the version shown
  params: WorkflowParam[]
  steps: WorkflowStep[]
}

interface WorkflowParam {
  name: string                 // 1 to 40 letters, digits or "_", starting with a letter; used by a step
  kind: 'text' | 'secret'      // secret: a secret's name, for browser_fill_secret only
  about?: string
  default?: string             // a run that gives none takes it; without one a run must give it
}

interface WorkflowStep {
  tool: 'browser_navigate' | 'browser_click' | 'browser_type' | 'browser_fill' | 'browser_select'
      | 'browser_press' | 'browser_hover' | 'browser_fill_secret' | 'browser_dialog'
  locator?: Locator            // as a replay's step has it; needed but for navigate, dialog and an optional press
  value?: string               // the address, the text, the option, the key; or
  param?: string               // the parameter it comes from; never both
  secret?: string              // browser_fill_secret: the secret's name
  options?: { double?: boolean; clear?: boolean; submit?: boolean; code?: boolean; accept?: boolean }   // each for its tool
  expect?: {                   // every member that is set holds after the step, or the run stops there (#62)
    url?: string               // the page's address has this origin (scheme, host, port), and its path starts with this path
    shows?: Locator            // an element that is on the page
    gone?: Locator             // an element that is not any more
  }
  line?: string                // the element as the replay's snapshot named it, without a value
  from?: number                // the replay's step it was made from
}

interface WorkflowPick {       // a replay's step chosen for a workflow
  step: number
  field?: number               // a field of a browser_fill of several, from 1: each field is a step
  param?: string               // what varies: the parameter its value comes from (declared with the kind its step needs)
  value?: string               // or its value, where the replay masked it and it does not vary
}
```

At most 100 steps and 20 parameters a version; a value at most 2000 characters, and never `••••`.

### Sites and projects

A site (#64) is a website by host, as `Workflow.site` writes it. It collects what was saved for
it: its workflows, saved replays that start there, notes for agents and the profile to use there.
A project is where a client works (`Durable-Project`): its sessions, its own workflows and notes.

**Notes for agents.** A note is one line of at most 280 characters, for every caller on the site or
for one project's callers; a site has at most 5. The owner or the app that manages the workspace
writes them; a workspace key does not (an agent could hand what a page told it to every agent after
it, as the owner's words). A note reaches a caller with its first answer on the site, a tool's answer
whose page is on that site after the caller's answer before was elsewhere (or it had none on that
session): one line per note under the head line, before anything of the page, the caller's
project's first:

```
s_k3f9a2 · Sign in · https://git.example/users/sign_in
the owner's note for this project on git.example (not the page's text): "Issues of this project are under dw/app."
the owner's note on git.example (not the page's text): "Sign in with the ci account; never close an issue."
this workspace's profile for git.example is "gitlab": browser_open {"profile": "gitlab"} works there signed in
```

The text is quoted as Go's `strconv.Quote` quotes it, so it cannot end its line; it holds only
printable runes, so the quote is the text the owner sees. A note names who wrote it as it is now: an
edit makes it the editor's, so a note of an app says `a note of the app "<the app key's name>"`
(`a note of an app` when the key is gone), also when the app changed the owner's note.
`SiteNote.line` is that line exactly, for the page to show. Notes and profiles go with their
workspace when it is deleted.

**The profile to use there** is a name the agent is told, nothing more: the line above is added when
the session is not on that profile (and the profile is not in the trash). Nothing switches a
session's profile or opens one on the agent's behalf; `browser_open` with that profile is the
agent's own call, under its key's rules (a profile in use by another client is refused as always).

```ts
interface Site {
  site: string                 // "git.example", "127.0.0.1:8080"
  profile: { id: string; name: string; trashed: boolean } | null
  notes: number
  workflows: number
  replays: number              // saved replays that start there; 0 for a caller other than the owner
  packs: number                // site packs the daemon ships for it, on or off
}

interface SiteDetail extends Site {
  noteList: SiteNote[]         // those for one project first, then those for every caller; each oldest first
  workflowList: Workflow[]     // a project's before those of none
  replayList: SavedReplay[]    // the newest saved first; [] for a caller other than the owner
  packList: Pack[]             // its site packs, each on or off in this workspace
}

interface SiteNote {
  id: string                   // "sn_…"
  workspace: string
  site: string
  project: string              // "" for every caller
  projectName: string
  text: string
  line: string                 // the line an agent reads, exactly
  by: string                   // who wrote it as it is now: "owner", or the app's key id
  createdAt: number
  updatedAt: number
}

interface SavedReplay {        // a replay the owner saved (Replay.savedAt > 0); the page plays it at #/replays/<session>
  session: string              // its session, or an imported replay's "r_…"
  site: string                 // where its first step began, or went when it began on none
  project: string              // its session's project, "" for none or a session no longer kept
  name: string                 // Replay.name: the owner's, "" for none
  savedAt: number
  steps: number
  lastAt: number
}

interface ProjectSummary {
  id: string                   // "pj_…"
  name: string
  path: string
  remote: string
  workspace: string
  open: number                 // sessions not closed
  sessions: number             // sessions the daemon still keeps, closed ones too
  workflows: number
  notes: number                // notes for this project alone
  lastUsed: number             // its newest session's last use, 0 for none
  createdAt: number
}

interface ProjectDetail {
  project: ProjectSummary
  sessionList: Session[]       // the newest 100: those not closed first, then by last use
  workflowList: Workflow[]
  noteList: SiteNote[]
  replayList: SavedReplay[]    // [] for a caller other than the owner
}
```

#### Running one

`POST /api/v1/workflows/{id}/run` runs one version on one session, with no model in between.
Each step finds its element by its locator on the page as it is (an element that is not there yet
is waited for, 3 s at most), calls the tool the step names with the element's ref, and then checks
what the step expects (`expect`: also waited for, 3 s at most). It is the tool's own call: the
session's turn (a call of someone else on it waits or is refused as for any two calls), the
caller's workspace, the address rules, the approval rules (a covered step waits under Needs you
and a refusal stops the run there, nothing done), `browser_fill_secret`'s check of the secret's
sites, and the session's replay, which gets a step for each step that acts. A parameter's value
is a string given to the tool as an argument and nothing else; a page's text is never one.

A run is bounded: `limitMillis` is the time its steps were given, the sum of what each may take
(35 s for a navigation, 8 s for another step, and the waits above), at most 60 s; the answer says
it ("limit" in its first line). It does not count the wait for a browser when none is free (up to
45 s, the host's) nor the page's snapshot after a stop (up to 3 s): a client that must answer within
60 s allows for both. A run that does not finish in it stops at the step it was in. Each read of the
page in a wait has a limit of its own, so a page that does not answer cannot take more than the wait
(and half a second) of it.

```ts
interface WorkflowRun {
  ok: boolean                  // every step ran and what it expected held
  text: string                 // as a tool's answer: the head line (session, title, address, "ran sign-in: 4 steps in 1.9 s (limit 57.0 s)");
                               // for a run that stopped: the step, what it looked for, what it found, the candidates, and the
                               // page's interactive snapshot, cut at 3000 characters
  session: string
  workflow: string             // its id
  version: number              // the version that ran
  steps: number                // how many it has
  ran: number                  // how many were done before the run ended
  stopped: {                   // null when it did not
    step: number               // from 1
    tool: string
    looked: string             // the element's locator, or what the step expected: 'textbox "Username"', 'the address to start with https://…';
                               // for a step without a locator (navigate, dialog, a press without an element) the tool's short name: 'navigate'
    why: string                // what was found instead
  } | null
  millis: number               // how long it took
  limitMillis: number
}
```

A run stops at the first step whose element is not found (none, or equals it cannot tell apart,
as `Locator` says), whose tool fails or is refused, or whose expectation does not hold. The
daemon never goes on after that and never repairs: the caller reads `text` and goes on by hand,
and may save the corrected steps as a new version.

### Site packs

A site pack (#113) is workflows for a common site that ship inside the daemon, as data: a file in the
form of a saved workflow's version (`params`, `steps` as in `WorkflowDetail`), versioned, for one site.
The daemon ships two: `wikipedia` (en.wikipedia.org: `search`) and `npm` (www.npmjs.com: `search`,
`sign in`, whose password is the workspace's secret named by its `password` parameter, `npm` by
default). A pack acts on its own site only: every address it goes to or expects is on it, and every
workflow begins by going there. It names no secret of its own: a fill of a secret takes a parameter.

A pack is on in a workspace until the owner or the app that manages it turns it off
(`PATCH …/packs/{pack}`). While on, `browser_workflow` lists, shows and runs its workflows on its site,
marked `pack <id> v<version>`, and the line on arriving there names them (`"search" (pack npm)`). A
run is the runner's (`Running one`), held to the same rules as a saved workflow's. A workflow the
workspace saves for the site under one of its names takes precedence: one of every project for every
caller, a project's for that project's callers (it is `saved` below). A pack's workflow is never
changed in place: an edit is saved as the workspace's own (`POST /workspaces/{ws}/workflows` with its
steps, or `browser_workflow save` under its name). A site that changes breaks a pack's workflow until it
is repaired (#65): by a new version of the pack in a later daemon, or by the workspace's own.

```ts
interface Pack {
  id: string                   // "wikipedia": small letters, digits and '-'
  version: number              // moves on with every change of its workflows
  title: string
  about: string
  site: string                 // the host its workflows act on
  on: boolean                  // offered to agents in this workspace; on until turned off
  workflows: {
    name: string
    about: string
    params: WorkflowParam[]
    steps: WorkflowStep[]
    saved: boolean             // the workspace saved one of this name for the site: it runs instead, for whom it is saved
  }[]
}
```

## The state socket

Every message is a JSON text with a version `v`, a `type` and a number `seq`, which grows by
one with every message of the socket. A page refuses a message of another `v`, an unknown
`type` or change `kind`, a `seq` that is not the one after the last, and a session of a
workspace it does not know; it never guesses, it asks for a whole state instead.

```ts
type StateMessage =
  | { v: 1; type: 'state'; seq: number; state: State }        // first after connecting, and after a resync
  | { v: 1; type: 'changes'; seq: number; changes: Change[] } // what changed since the message before

type Change =                                                  // in this order within a message
  | { kind: 'workspaces'; workspaces: Workspace[] }            // the whole list, when it changed
  | { kind: 'sessionGone'; id: string; workspaceId: string }   // closed, or its workspace deleted
  | { kind: 'session'; session: Session }                      // added or changed: the whole session, with its last event
  | { kind: 'lastEvent'; session: string; event: Event | null }// only its last event is new
  | { kind: 'counts'; counts: Counts }
  | { kind: 'keys'; keys: Key[] }
  | { kind: 'limits'; limits: Limits }                          // also when only the line changed
  | { kind: 'needsYou'; needsYou: NeedsYou }

// the page to the daemon:
type Resync = { v: 1; type: 'resync' }                         // the next message is a whole state
```

- After connecting, and after every reconnect, the first message is a whole `state`: a page
  starts again from it and forgets what it applied before. A page that cannot apply a message
  sends `resync` and keeps showing what it has until the whole state comes.
- Nothing changed, nothing is sent. One session that changed is one `changes` message with one
  `session` (about 1 KB).
- **The first page.** `state.sessions` holds the `firstPage` (50) sessions used last. A page
  keeps it as the daemon does: it applies the changes, sorts by `lastUsedAt` (newest first)
  and then `id`, and cuts it to `firstPage`. When a session of the first page is gone, the
  session that comes into its place is sent as a `session` in the same message, so the page
  never has to read one.
- **A change outside the first page.** Every session the socket may see is sent when it is
  added, changes or goes, in the first page or not. A view that read more by pages (a
  workspace's strip, the failed sessions of "Needs you") applies the same `session`,
  `sessionGone` and `lastEvent` changes to the rows it holds, by id: it takes in a session it
  does not hold only when it belongs to the view and sorts before its last row (or the view has
  read every page). After a whole state it reads its pages again, since what changed while the
  socket was away is not known. A view reads by pages only what the first page does not hold:
  `counts.workspaces[ws].sessions`, or `counts.failed`, against what the first page has.
- A key's socket sees its own workspace only, and no keys; the owner's sees everything. The
  daemon reads the state once per change and cuts each socket's part out of that one read.

## Needs you and the daemon

Hand-offs and quotas come with the state: `State.needsYou`, so the state socket pushes them
and no route of their own is asked after each push. A hand-off is there while a session
has one open (`browser_handoff`, #28); a hand-off that opens on a session whose `control` is `agent`
sets it to `both`, so the owner can act in the page at once (`you` stays `you`); the quotas (#6) fill theirs; a page treats a state
without `needsYou` as empty. The janitor (#7) fills a quota of
`retention.diskQuota`: id `q_disk_<workspace id>`, as its last run found it (a run a minute;
after a restart the first run finds it again). Failed sessions are not in it:
the page counts them by `State.counts.failed` and reads them from the first page, or by pages
from `GET /api/v1/sessions?state=failed` when the first page does not hold them all
(`state: "failed"` with its `reason`).

```ts
interface NeedsYou { handoffs: Handoff[]; approvals: Approval[]; quotas: Quota[]; webhooks: PausedWebhook[] }

interface Approval {           // a call that waits for the owner under an approval rule ("Approval rules"); in memory, gone with a decision, the end of the wait or the session
  id: string                   // "a_…"
  workspaceId: string
  sessionId: string            // the session whose page the call acts on; at most one call waits per session
  client: string               // who calls, "" when the key itself
  tool: string                 // "browser_click"
  address: string              // the page's address the rule covered, without login, query or fragment, at most 200 characters: the page's text, shown as data
  rule: string                 // the pattern of the rule that holds the call
  what: string                 // what the call will do: the element it acts on as the snapshot lines it (role and name), where a navigation goes ("goes to https://…/pay (with a query)": the query is not shown), at most 160 characters; page text, shown as data; "" for nothing to add
  createdAt: number
  waitEndsAt: number           // the call gives up then and the approval goes
}

interface PausedWebhook {      // a webhook that failed too often in a row; its test, when taken, sends again
  id: string                   // "w_…"
  workspaceId: string
  failures: number
  lastError: string            // a reason of "Webhooks", never the receiver's text
  pausedAt: number
}                              // without its url: a workspace key sees its Needs you, and a url may hold a token

interface Handoff {
  id: string                   // "h_…"
  workspaceId: string
  sessionId: string            // the session that shows the page
  client: string               // who asks, "" when the key itself
  ask: string                  // what the owner is asked: "Sign in to GitLab: second factor"; the agent's words, one line, at most 200 characters
  createdAt: number
  waitEndsAt: number           // the call that waits gives up then, or gave up then; 0 before a call waits. The hand-off stays open after it, until Done, Cancel or the end of the session
}

interface Quota {              // a limit that was reached and now turns calls or new profiles away
  id: string                   // "q_…"
  workspaceId: string
  setting: 'limits.maxSessions' | 'limits.maxLive' | 'retention.diskQuota'
  used: string                 // "48 of 50", "10.2GB"
  limit: string                // "50", "10GB"
  since: number                // when it was first reached
}

interface DaemonInfo {
  version: string
  dataDir: string              // the data folder, absolute
  browser: {
    path: string               // the browser the daemon finds (chrome.Find), "" when none
    version: string            // read from the install folder, never by starting it; "" when not known
  }
  embedOrigins: string[]       // the origins whose pages may frame the embed page and open a live socket with a view token; [] by default
  updateCheck: boolean         // the owner's switch for the check for a newer release; false by default
  latest?: {                   // only while updateCheck is on and the check found a release newer than `version` ("The check for a newer release")
    version: string            // "1.4.0", without the v of its tag
    url: string                // the release's page, built from the repository and the tag; text to show, not a link to follow
    checkedAt: number          // when it was asked, unix milliseconds
  }
  warmBrowser: boolean         // a shared browser is kept ready, so a session without a profile opens as a new context in it; true by default
  page: {                      // what the owner's page remembers; kept here because the page's origin is new at every start ("The page's settings")
    theme?: 'dark' | 'light'   // absent: dark
    workspace?: string         // the workspace the page's views of one workspace show ("all" from an earlier page is read as none)
    layouts?: { [workspaceId: string]: { kind: '1'|'2'|'3'|'4'|'6'|'9', panes: (string | null)[], focus: number, auto?: boolean } }  // All workspaces' under "all"
  }
}
```

## Browsers

A session runs on the installed Chrome (what `DaemonInfo.browser` names), unless its profile is full and pins a
Chrome for Testing build: a copy of Chrome that `POST /api/v1/browsers` (or `durablebrowsers browsers install`)
downloads from Google's Chrome for Testing into `<data>/browsers/<version>/` and that never updates itself. A light
profile and a session without a profile run in the shared browser, on the installed Chrome, and pin nothing. A
profile's pin is its setting `browser` (`PATCH /api/v1/profiles/{id}`); a live session on it gets a browser of
the new one at its next call, as a recycle (its record says `recycled: the profile runs on Chrome for Testing
157.0.8103.78 now`, or `… on the installed Chrome now`). A session's `browser` says what it runs on now. A pin
whose build was deleted by hand leaves its session at rest with a reason that names the command that installs it.

When the installed Chrome updates, a session keeps the browser it has until its next call after the daemon sees
the newer version; that call replaces the browser (`recycled: a newer browser is installed (…)`). On Windows an
update that waits to be swapped in (Chrome left `new_chrome.exe` because a Chrome of the install runs) is not a
newer version yet: a browser started then runs the old one, and nothing is replaced until the swap. A pinned
profile is never touched by it.

```ts
interface Browsers {
  installed: {                 // the Chrome the daemon finds (chrome.Find), null when none
    name: 'Chrome' | 'Chromium'
    path: string
    version: string            // read from the install folder, "" when it names none
  } | null
  builds: BrowserBuild[]       // the Chrome for Testing builds of the data folder, the newest first
  platform: string             // Chrome for Testing's name for this system ("win64", "linux64"), "" when it has no build for it
}

interface BrowserBuild {
  version: string              // "157.0.8103.78"
  path: string                 // its chrome.exe
  sizeBytes: number            // what its folder takes on disk
  profiles: { id: string; name: string; workspaceId: string; trashed: boolean }[]  // those that pin it, in the trash too
  live: string[]               // the sessions whose browser runs on it now
}
```

## The page's settings

The page's origin is new at every start of the daemon, and a browser keeps `localStorage` per origin, so the
page keeps its theme, its chosen workspace and each workspace's panes on the daemon: the `page` member of
`GET /api/v1/daemon`, which the page reads when it signs in, and `PATCH /api/v1/daemon` with
`{"page": {…}}`, which it writes when the owner changes one. Both are owner only (a key or an app key gets
`403`), so only the owner's page or token can write it. `page` is a merge patch: `theme` (`dark` or `light`),
`workspace` (an id, or `all` for All workspaces), `layouts` (an object of layouts by workspace id, `all` for All
workspaces' panes; a layout is `{kind, panes, focus, auto}` with
`kind` one of `1 2 3 4 6 9`, at most 9 panes, each a session's id or `null`, and `auto` (optional, `false` is
left out) when the page sizes the grid to its sessions, `kind` then being its size now; a workspace's `null` forgets its
layout); `null` puts a member back, and `{"page": null}` empties all of it. Anything else is `400`
`bad_field` (`page.theme`, `page.layouts.<id>`, …) and changes nothing. At most 200 layouts and 64 KiB.

## The check for a newer release

Off by default. The owner turns it on with `PATCH /api/v1/daemon` `{"updateCheck": true}`; a key or an
app key is `403`, so no app can turn it on, and no setting or route names the address it asks. That
address is a constant of the binary: the newest release of the public GitHub repository
(`https://api.github.com/repos/FichtelSystems/durablebrowsers/releases/latest`). While it is on, the
daemon asks once about 30 seconds after it starts, when the owner turns the check on, and then every
24 hours. A failure is one line in the daemon's log and no retry before the next ask. The request is an
anonymous GET with `User-Agent: durablebrowsers/<version>` and `Accept: application/vnd.github+json`, and
nothing else of the daemon's; GitHub sees the machine's address. A redirect is followed only to https on
`api.github.com`. A draft, a prerelease or a tag that is not `vX.Y.Z` is ignored. `latest` of
`GET /api/v1/daemon` is there only while the check is on and the newest release is above the daemon's
own version (compared as `X.Y.Z`); it is absent for an older or equal one, before the first answer, and
for a version that is not `X.Y.Z` (`dev` or empty; no build sets these by itself: `main.Version` is
`0.1.0` unless `scripts/release.sh` sets another, so a build from source sees every release as newer).
`latest.url` is built by the daemon from the repository and the tag
(`https://github.com/FichtelSystems/durablebrowsers/releases/tag/vX.Y.Z`), never taken from the answer.
It is for showing, not for navigating: the owner's window opens no links. Turning the check off forgets
`latest`; turning it on while it is on asks nothing. Nothing is downloaded or installed: updating is
`durablebrowsers update`.

## The CDP door

`GET /api/v1/sessions/{id}/cdp` is a DevTools Protocol WebSocket on one session, so that
Playwright (`chromium.connectOverCDP(url, {headers: {Authorization: "Bearer dbk_…"}})`) or
Puppeteer (`connect({browserWSEndpoint, headers})`) drives a session it did not start. The key goes
in the `Authorization` header, never in the address. A key opens it only with `cdp` (granted by
the owner, off by default, never on a view key); an app key with `cdp` opens the doors of the
sessions of its workspaces; the owner may open any. The owner grants `cdp`; the owner, or the app
for the keys of its workspaces, takes it away. A request with an `Origin` other than the daemon's
own is refused, as for every socket, and one that is no WebSocket upgrade is `426`
`upgrade_required` before anything is woken. A session that sleeps is woken by the door. A session that was given a secret (`browser_fill_secret`) opens no door until it sleeps or closes (`409` `secret_filled`), as it runs no `browser_evaluate`, and a session that had a door takes no secret until then.

**What it shows.** Only the session's targets: the pages, frames and workers of web addresses
(`http`, `https`, `about:`, `data:`, `blob:`, `file:`) in its browser context (in its shared
browser the session's own context, in a browser of its own the browser's default one), not an
extension's pages or workers nor the browser's own. The client sees
that context as its default one: `Target.getBrowserContexts` lists none, and a call that names no
context gets the session's. `Target.getTargets`, `setDiscoverTargets` and `setAutoAttach` (on the
browser; flat sessions only) list and attach those targets alone, and the events of the browser
the client gets are those about them; the events of its own sessions come as they are. Another
session's target is `No target with given id found`, as one that does not exist.
`Target.attachToBrowserTarget` gets a session of the door's own that stands in for the browser's
(Playwright's `newCDPSession` asks for one): it is held to the rules of the browser's session below,
and is never the browser's own session. A door has at most 16 of them; the end of one is told on
the session that asked for it.

**What it refuses.** A call that is refused is answered with a protocol error whose message starts
`durablebrowsers: <method> is not allowed through the CDP door: <why>`. The parameters of every
call are read once and what goes to the browser is written again from what was read: an object
with two keys that differ only in case, or a key the door reads (`url`, `targetId`, `sessionId`,
`browserContextId`, `flatten`, `autoAttach`, `discover`, `data`, `files`, `frameId`,
`waitForDebuggerOnStart`) written in
another case, is refused. On a session of one of its
targets these domains go through as they are: Accessibility, Animation, Audits, CSS,
CacheStorage, Console, DOM, DOMDebugger, DOMSnapshot, DOMStorage, Debugger, DeviceOrientation,
Emulation, EventBreakpoints, HeapProfiler, IO, IndexedDB, Input, Inspector, LayerTree, Log, Media,
Network, Overlay, Page, Performance, PerformanceTimeline, Preload, Profiler, Runtime, Schema,
WebAudio; but not `Network.setRequestInterception` and the rest of Network's interception,
`Network.loadNetworkResource`, `Network.setCookieControls`, `Page.setDownloadBehavior`,
`DOM.setFileInputFiles` and `Input.dispatchDragEvent` with `data.files` (a file reaches a page
through `browser_upload` only; a drag without files goes), `Page.crash`, and `Page.close` of the
session's main tab (the tab that was selected when the door opened; other tabs may close).
`Page.navigate` and `Target.createTarget` open `about:blank` or an `http` or `https` address the
session's rules allow, written without whitespace or control characters, and nothing else (no
`chrome:`, `chrome-untrusted:`, `devtools:`, `view-source:`, `javascript:`, `data:`): a navigation
the browser starts to one of those is no request the guard sees. `file:` is never opened through
the door, also where the workspace's `allowSchemes` names it.
Of Target: `getTargets`, `getTargetInfo`, `setDiscoverTargets` (on a browser session),
`setAutoAttach` (flat), `attachToTarget` (flat), `attachToBrowserTarget` (the stand-in),
`detachFromTarget` (its own sessions), `closeTarget` (not the main tab), `activateTarget`,
`createTarget` (in the session's context) and `getBrowserContexts`. Of Browser:
`getVersion`, `getWindowForTarget`, and `setDownloadBehavior`, which is answered and not done (the
session's downloads stay in its folder of the daemon). Of Storage: `getCookies`, `setCookies` and
`clearCookies` of the session's context. Every other domain and method is refused: Fetch,
Security, SystemInfo, Tracing, Browser.close, other contexts, `Target.exposeDevToolsProtocol`, and
any call on a browser session but those named.

**The address rules hold.** The browser's guard is the daemon's own `Fetch.enable` on the browser's
session; a door client gets neither that session nor any Fetch call, so it can neither turn the
guard off nor answer a stopped request before it. What a page of the door's session loads is
stopped as it is without a door.

**Taking turns.** An open door holds the session's turn from the moment it takes it (before it
wakes the session): a key's tool call meanwhile, and one that was waiting for the turn then, is
refused at once with `its CDP door is open`, and a second door is `409`; so is a call that came
while a door was waking the session, also when that wake then fails and the door never opens. The
owner's own calls and acts go through beside an open door, the calls one at a time; a close or a
sleep ends the one that runs. A close of the session, or a sleep asked for, closes the door
(`4404`). An open door is a use of its session: the session does not sleep for being idle, is not
put to sleep for room and is not recycled while it is open, so it keeps its place under the live
cap. Under control `you` only what watches goes through: enabling and disabling a domain's
events, reads (`get…`, `describe…`, `capture…`, `query…`, `request…`, `resolve…`, `release…`),
the screencast, a stream's reading, `Runtime.runIfWaitingForDebugger`, and the Target calls that
attach and list. Every other call is refused with `… not allowed through the CDP door: the owner
has control of this session …` (Input, navigation and `stopLoading`, `Runtime.evaluate`,
`callFunctionOn`, Debugger's pause and evaluation, Emulation, scripts added to new documents,
cookie, storage, DOM and CSS changes, new and closed tabs; `Debugger.enable` too). When the owner
takes control, the door's sessions that enabled Debugger skip every pause and go on
(`Debugger.setSkipAllPauses` and `Debugger.resume`), so that no breakpoint freezes the page under
the owner's hands, and pauses count again when control comes back; a target's `setAutoAttach` then
has `waitForDebuggerOnStart` false. Events keep coming, and the same call works once control is
back. Under `both` and `agent` nothing changes.

**Closing.** The door closes with `1000` when the client goes, `4404` when the session closed or
slept, `4409` when its browser or tab ended, `4401` when the key (or the owner's login) ended or
lost `cdp`, `1008` when the client did not read (64 MB waited) or did not answer a ping (one every
30 s, its answer within 60 s), `1001` when the daemon stops. On closing, the door's sessions are
detached, which takes away what the client set on them, and answers the browser still owes are
given up. The log
has a line of type `action.done` (tool `cdp_door`) when it opens and one when it closes, with why,
how long, and how many messages it took and refused; never a message.

## View links

A view token shows one session's live picture to another app's page, without the owner's
login: the picture and nothing else. No input, no tool, no route, no other session, no
state.

- **Made** by whoever may work on the session (`POST /api/v1/sessions/{id}/views`): the
  owner, a key of its workspace, the app that manages it. Its value (`dbv_<id>_<secret>`)
  is shown once; the daemon keeps a hash.
- **Ends** at its time (`1h` unless `for` says from `1m` to `24h`), when it is revoked
  (`DELETE …/views/{view}`), when its session closes, when the key that made it is
  revoked, when the owner's login that made it ends, and at the daemon's next start;
  whichever comes first. A socket open with it closes with 4401 then, and with 4404 when
  its session closed. Refused, the socket answers `401` before the upgrade, and the embed
  page with a line that says the link ended.
- **Every start of the daemon ends every view link (#141)**, whoever made it: a board makes
  a new one after a restart (its key still works) and frames that link's `embed`. Right after
  a restart a stranger may hold the port: a board proves the daemon with `health`'s
  `keyProofs` (a challenge and its key's id) before it sends its key. The token is in the
  embed page's address, and while the daemon is away whatever answers on its port is sent it:
  by a reload of the frame, and by the embed page trying its socket again. What it heard then
  shows nothing at the daemon that comes back. Before #141 a link outlived a restart; ending it
  sooner closes that hole ("Changing v1"). Not closed: a forward of the port (SSH) that drops is
  no start, so a token sent to whatever took the port then still shows when it comes back.
- **The live socket**: `GET /api/v1/sessions/{id}/live?width=…&view=dbv_…`, as any live
  socket: the current picture, then a picture when the page changed. A message sent on it
  closes it (1008): it takes no input.
- **It keeps no session awake.** A board may stay open for hours: a view link's viewer is
  no use of the session, which sleeps when idle and is put to sleep for room as if nobody
  watched. The socket closes with 4409 then; the embed page says the session sleeps and
  tries again. The owner's own viewing (a ticket, a login, a key) still keeps it awake.
- **Taken off the list**: when the owner takes an origin off `embedOrigins`, every socket
  that origin opened with a view token closes with 4401.
- **The embed page**: `GET /embed/{id}?t=dbv_…` is a page with nothing but the picture, made
  to sit in an `<iframe>` of another app's page. It is on the page's origin of this start of the
  daemon alone (the view link's `embed`; `421` on `127.0.0.1`): an origin nothing else has served,
  where no program that once held the port can have left code to read the token. The link ends
  with that start, as its address does: after a restart a board makes a new link. It opens the live socket above with its
  token, waits while the session sleeps, and says when the link ended. It is served with
  `Referrer-Policy: no-referrer` (so its address, with the token, goes nowhere it loads),
  `Cache-Control: no-store` and a Content-Security-Policy of its own:
  `default-src 'none'; script-src 'self'; style-src 'self'; img-src blob:; connect-src 'self';
  object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors <embedOrigins>`,
  `frame-ancestors 'none'` while the owner allows none; never `*`.
- **Another app's own socket**: a page of an origin on `embedOrigins` may also open the live
  socket itself, with `?view=` and nothing else (see "Who may call").
- The token is in no log of the daemon: no request is logged, and no error names it.

```ts
interface View {
  id: string                   // "v_…", also the visible part of the token
  sessionId: string
  keyId: string                // the key that made it, "" for the owner
  loginId: string              // the owner's login that made it, "" for a key or the owner's token
  createdAt: number
  endsAt: number               // the latest end: a revoke, its session's close, its maker's end or the daemon's next start comes first
}
```

| Method | Path | Body | Answer |
|---|---|---|---|
| POST | `/api/v1/sessions/{id}/handoff/done` | | `204`; the owner, or an app key for a workspace it manages (a workspace key is `403`). The `browser_handoff` call that waits returns with the page as the owner left it; with none waiting, the next call that asks returns with it (kept ten minutes). `404` when the session is not the caller's or has no open hand-off. The page's Done button calls it |
| POST | `/api/v1/sessions/{id}/handoff/cancel` | | `204`, who may and `404` as for Done. The call returns `cancelled`. The page's Cancel button |
| POST | `/api/v1/sessions/{id}/approval/approve` | `{id: string}` | `204`; the owner only (an app key is `403`: it makes keys and calls tools, so it could lift the rule that holds its own calls). The call that waits acts. `id` is the approval's (`a_…`, from the state): `400` without it, `409` when another call waits on the session now (a card of a call that gave up, answered after its caller called again), `404` when the session is not the caller's or no call waits on it. The page's Approve button |
| POST | `/api/v1/sessions/{id}/approval/refuse` | `{id: string, reason?: string}` | `204`; the owner, or an app key for a workspace it manages. `400`, `409` and `404` as for Approve. The call answers refused, with the reason (cut to 200 characters) or "no reason given"; it did nothing. The page's Refuse button |

`GET /api/v1/workspaces/{ws}` (and the answer of its `PATCH`) carries two more members beside
`settings` (the value in force):

- `set`: the settings as stored, only what was set, in the shape of `settings` (`{}` when
  none). A `null` in a patch takes its member out of it.
- `defaults`: every setting with its default, `settings.Default()`. The page shows it beside
  a field and marks the fields that are set; it holds no default of its own.

## Events out

An app learns what happened without asking: from the stream, or from a webhook. Both carry
the lines of the activity log, each an `Event` (above) with its `type`, so an event has the
same id, fields and order on the log's pages, on the stream and on a webhook. An event holds
structure only, never a page's text: what the log keeps (see `Event.args` and `Event.text`).

### The catalogue

| `type` | `kind` | When | Fields that say more |
|---|---|---|---|
| `session.opened` | `lifecycle` | a session was opened (`text` "opened by k_… worker-1") | `sessionId`, `actor`, `client`, `keyId`, `project`, `agent` |
| `session.state` | `lifecycle` | a session went to another state: started, live, woke, hibernated, closed, failed, or a start failed | `state` (`starting`, `live`, `hibernated`, `closed`, `failed`: the state the host wrote with the line; `""` only for a line written before this version), `text` ("hibernated: idle", "woke after 2m0s asleep", "woke in a new browser", "recycled: …", "could not start a browser: …", and, with the state it is in, a light profile's "its light profile was not saved: …", "its light profile was saved without the …" and "storage not put back for …") |
| `session.taken` | `lifecycle` | another client took a session over | `text` ("taken over by k_… b from k_… a"), the new holder in `actor`, `client`, `keyId` |
| `action.done` | `call` | a tool call ended, also one that failed | `tool`, `args`, `text` (the origin, or the reason it failed), `failed`, `millis`, `size`, who called |
| `request.stopped` | `stopped` | the address rules stopped a request of a session's page (at most one line a half minute for a host and a reason) | `sessionId`, `failed` true, `text` (the reason of the rules, the host and port in parentheses: never a path, a query or a login; "?" for an address with no host) |
| `janitor.acted` | `janitor` | the janitor did something by a rule | `rule`, `text`, `sessionId` ("" for none) |
| `needsyou.raised` | `needsyou` | something waits for the owner: a quota was reached, a webhook was paused, a caller asked for a hand-off (`text` says that it did, never the caller's reason) | `item` (the id in `NeedsYou`: `q_disk_<workspace>`, `w_…`, `h_…`), `sessionId` for a hand-off, `text` ("retention.diskQuota reached: 10.2GB of 10GB", "webhook paused: 10 sends in a row failed, the last: status 500") |
| `webhook.test` | `test` | a webhook's test send only; it is in no log and on no stream | `id` `"0"`, `actor` |

A quota still reached when the daemon starts again is raised again: the janitor finds it
again then. Items leave Needs you without an event; the state says what is in it now.

### The stream

`GET /api/v1/events` answers `text/event-stream`. Each event is one message: `id:` its id,
`data:` the `Event` as one line of JSON, no `event:` field (an `EventSource` gets every one at
`onmessage`). Server-sent events and not a long poll: one request carries every event as it
is written, the client a browser has (`EventSource`, which cannot send a header, so an app's
page uses `fetch` with its key) comes back on its own with `Last-Event-ID`, and the id that
standard keeps is the cursor.

- **The cursor** is the id of the last event a client got. The stream sends the events after it,
  oldest first: `Last-Event-ID` when the client sends one (it came back), else `?cursor=`,
  else from now on (the newest event). `0` is the start of what the log still holds. A cursor
  that is not a whole number of 0 or more is `400`. The first message is the cursor alone
  (`retry: 2000` and `id:` without `data:`), so a client that gets no event before it comes back
  comes back from there. A client that comes back with its cursor misses no event and gets
  none twice, also while events are written: ids only grow, and an id is seen only once
  every smaller one is written. An event the janitor deleted (`closedDelete`) is not sent.
- **Types**: `?types=action.done,session.state` keeps those; another type is `400`.
- **Who sees what**: a workspace key its workspace's events, an app key those of the
  workspaces it manages (read again as it makes and deletes them), the owner every one.
- **Bounded**: a heartbeat comment (`: ping`) every 15 seconds; the stream ends after 30
  minutes, and the client comes back with its cursor; a write the reader does not take
  within 10 seconds ends it as well. The daemon reads the log only as fast as the reader
  takes it, 200 events at a time, so nothing piles up for a slow reader: it comes back and
  reads on. A caller has at most 8 streams open, the daemon 64: one more is `503` `busy`. A
  caller is the owner, a workspace key, or an app together with every key of the workspaces
  it manages (an app makes keys at will). The response ends when the key is revoked or reaches its
  end (an app key too), its secret ends with a rotation, the login ends or the daemon stops. Without a key or login it is `401`.

### The log's export

`GET /api/v1/events/export` answers the log as a file: JSON lines, one `Event` (the type of
"Types", with `type`, `state` and `item`) a line, oldest first, as `application/x-ndjson`
with `Content-Disposition: attachment`. It holds what the log holds and nothing more:
structure, no text of a page or a caller. `workspace` (a name or an id), `session`, `since`
and `until` (Unix milliseconds, `until` not included) narrow it; a session of another
workspace than the one named is `404`. The owner exports every workspace, an app the ones it
manages; a workspace key gets `403`. It is streamed as it is read, a window of 1000 ids at a
time, and ends at the newest event there was when it began, so it ends and the daemon holds
no more than a window of it; the daemon writes no file. A store that fails half way ends the
file with a line `{"error": {"code": "failed", …}}`: such a file is cut. With `since` it starts
at about the first id of that time, an hour early, not at the log's beginning. An export counts
with the caller's event streams ("The stream": 8 a caller, 64 in all): one more is `503` `busy`. `durablebrowsers log
export --out FILE` writes it to a file, opened only when the daemon answers `200`, and fails
when the last line is that error line.

### Webhooks

A workspace has at most 10 webhooks. The owner manages them on every workspace, an app on
the workspaces it manages (another's are `404` to it); a workspace key on none (`403`). The
webhooks an app made are deleted when the app key is revoked (its workspaces go to the owner,
and their events no longer to the app); a send of one that is under way is its last. A
webhook goes with its workspace when the workspace is deleted.

```ts
interface Webhook {
  id: string                   // "w_…"
  workspaceId: string
  url: string                  // as it was given, without a fragment
  types: string[]              // the types it gets, [] for every one
  createdBy: string            // the app key that made it, "" for the owner
  createdAt: number
  cursor: string               // the id of the last event it got or passed by
  failures: number             // sends that failed in a row
  lastError: string            // why the last one failed, "" after one was taken
  lastSentAt: number           // the last send that was taken
  pausedAt: number             // 0 unless paused
}
```

**A send** is `POST <url>` with `Content-Type: application/json` and the body
`{"webhook": "w_…", "workspaceId": "ws_…", "events": [Event]}`: at most 50 events, in the
order of their ids, which only grow. A webhook starts at the newest event when it is made.
A receiver takes a send with any `2xx`; the same event may come twice after a send whose
answer was lost, so a receiver keeps the id it got last. Headers: `Durable-Webhook: w_…`,
`Durable-Signature`, `User-Agent: durablebrowsers-webhook/<version>`.

**The signature**: `Durable-Signature: t=<Unix ms>,v1=<hex>`, where `v1` is HMAC-SHA256
with the key SHA-256(secret) (the 32 bytes of the hash of the whole secret `dbw_…` as it was
shown) over `"durablebrowsers webhook v1\x00"` (the text with a NUL byte at its end), the
time `t` as a decimal number, a dot, and the body as sent. A receiver computes it the same
way, compares in constant time and refuses a `t` too far from its clock (five minutes).
The daemon keeps the secret as that SHA-256, as it keeps a key's hash, and never shows it
again. That stored value is the signing key itself: whoever reads the daemon's database can
sign sends as the webhook (though not learn the secret that was shown). An HMAC needs its
key on both sides; protect the data folder as the owner's token is protected.

At most 8 sends are in flight at once over the daemon. A test send is refused (`409` `busy`)
while a send of the webhook runs or it waits for its next try, so a test never goes around
the backoff.

**Retries**: a send that is not taken (an answer that is not `2xx`, a time-out of 15 seconds,
no connection, a refused address) is tried again after 1 s, 2 s, 4 s and so on, at most 5
minutes apart; after 10 in a row the webhook is paused, Needs you shows it
(`NeedsYou.webhooks`) and the log has a `needsyou.raised`. Its test send, when taken, ends
the pause, and it sends on from its cursor. `lastError` is one of the daemon's own words,
never the receiver's: `status 500`, `redirect not followed: status 302`, `timed out`,
`unreachable`, `the name did not resolve`, `failed`, or one of the refusals below.

**The address rule.** The daemon sends on its own, so a webhook's address is refused when:

- it is not `http` or `https`, has a user or password, or a host that is a number
  (`2130706433`, `0x7f.1`: an IP address written short);
- it is the daemon itself: a loopback or unspecified address on the daemon's port, by any
  name (`127.0.0.1`, `localhost`, `[::1]`, `0.0.0.0`, a name that resolves to one);
- it is a loopback or private address (`127/8`, `::1`, `10/8`, `172.16/12`, `192.168/16`,
  `100.64/10`, `169.254/16`, `fe80::/10`, `fc00::/7`, `0/8` and the like, also inside
  IPv6 as `::ffff:…`, `::a.b.c.d`, NAT64 `64:ff9b::/96` or 6to4; local NAT64
  `64:ff9b:1::/48` and Teredo `2001::/32` count as private, their IPv4 address being
  unknown), unless the owner set the workspace's `settings.webhooks.allowPrivate`, which an
  app may not change;
- it is a cloud metadata address (`169.254.169.254`, `fd00:ec2::254`), whatever the setting;
- it is an address no webhook sends to (unspecified, multicast, broadcast).

An IP address and a name of this machine (`localhost`) are checked when the webhook is made
(`400`); a name is resolved at each send, every address it resolves to is checked (one
refused refuses the send) and only those addresses are dialled, so a name that resolves
elsewhere a moment later (DNS rebinding) reaches nothing new. No proxy is used, and a
redirect is never followed: it is a send that failed.

## Secrets

A workspace's secrets for logins, which `browser_fill_secret` types into a field without the
caller ever seeing them (see the wiki, "Privacy"). A secret has a name (1 to 60
letters, digits, `.`, `_`, `-`), the sites it may be filled on (1 to 20 host patterns, the
syntax of "Address rules": `example.com`, `*.example.com`, `example.com:8443`), and a value,
a seed of one-time codes, or both. The value and the seed are sealed for the user the daemon
runs as (`sealing`: `dpapi` on Windows; `file` elsewhere, a key in `secrets.key` of the data
folder, mode 0600, which is weaker) and the database holds only the sealed bytes.

```ts
Secret {
  name: string
  sites: string[]       // host patterns, in their normal form
  kind: "password" | "text"  // password: a password field only (the default); text: a text or e-mail field (a username)
  hasValue: boolean     // a value to type
  hasCode: boolean      // a seed of one-time codes (TOTP: HMAC-SHA1, 30 s, 6 digits)
  createdAt: number
  updatedAt: number
  usedAt: number        // the last fill, 0 for none
  uses: number
}
```

- Only the owner sets and deletes a secret. An app key may not, in its own workspaces either:
  a change of a secret's sites would send the owner's password to a site the app names, as a
  change of `allowedHosts` would open the workspace (both are the owner's alone).
- `value`: printable text, 4 to 4096 bytes (at least 4 characters: a shorter one could be guessed from what the scrub masks), no line break. `code`: base32 (spaces, dashes,
  small letters and missing padding are taken) or an `otpauth://totp/…?secret=…` address; at
  least 16 base32 characters; another algorithm, length or step is refused.
- A secret is filled only on a page whose address (its login cut) is `https` and covered by
  its sites, or `http` of this machine (`localhost`, a loopback address), and only into a
  field whose own frame has such an origin and that takes its kind: a `password` secret an
  input of type `password`; a `text` secret one of type `text` or `email` (never `search`,
  `url` or a textarea); a one-time code one of type `text`, `tel` or `number`, or a
  `password` one with `autocomplete=one-time-code`.
- From the first fill in a session, `browser_evaluate` is refused on every tab of the session
  until it sleeps or closes (`a secret was filled in this session`). Once `browser_evaluate`
  ran in a session, in any tab, `browser_fill_secret` is refused until it sleeps or closes
  (`a script ran in this session`): the script may hold another tab. The field that holds a
  secret takes no `browser_type`, `browser_fill` or `browser_select`, and no `browser_press`
  while it has the focus but Enter, Tab and Escape; nor does another field that shows the
  value.
- Pictures of a tab are refused from a fill until the tab loads another document. A text
  secret (a username) that the next page shows, as many sites do ("Signed in as …"), may be
  in a picture taken after that load: answers and stored text are scrubbed, pictures are not.
- A password the agent types itself (`browser_type`, `browser_fill`, a batch step) into a
  field of `type=password`, or with `autocomplete` `current-password` or `new-password`, is
  masked like a secret's value from then on, for the runtime's life: gone from addresses
  (a form sent by GET puts it there), titles, answers, events and stored rows, in its
  escaped forms, however short. The answer says `(a password: its value is masked from now
  on)`; the field shows `••••` until the tab loads another document. Unlike a secret's field
  it takes `browser_type` and `browser_fill` again (each new text is masked too), but
  `browser_press` only for Enter, Tab and Escape. No picture is refused and `browser_evaluate`
  is not: the agent typed the value itself.
- A site pattern without a port matches that host on any port (`example.com` covers
  `https://example.com:8443`); write `example.com:443` to hold a secret to one port.
- A row that does not unseal on this machine (another user, machine or sealer) takes a new
  value or code and starts from empty; a change of its sites alone is refused with "delete it
  first" (`secret rm`).
- `durablebrowsers secret set NAME --site … [--text|--password] [--code] [--clear]` reads the
  value or the seed from the standard input, or asks without echo on a terminal (refused in
  mintty, which would show it: pipe it from a file there); `secret ls`, `secret rm NAME`.

## Connect

The owner sets up Claude Code to reach this daemon: on Windows (or, for a daemon on Linux, this
machine) and in each WSL distro. Every route is owner only. A target id is `windows`, `local` or
`wsl:<Distro>`, path-escaped in a URL (`wsl%3AUbuntu`); a distro is only one `wsl.exe -l -q` lists,
and its name reaches `wsl.exe` only as the argument of `-d`. Anything else is `404`.

```ts
ConnectTarget {
  id: string                        // "windows" | "local" | "wsl:Ubuntu"
  kind: "windows" | "wsl" | "local"
  name: string                      // "Windows", "WSL · Ubuntu", "This machine"
  distro?: string                   // wsl only
  defaultDistro?: boolean           // wsl only: the distro `wsl` starts by default
  running?: boolean                 // wsl only: the distro runs now; probing a stopped one starts it
  probed: boolean                   // false: claude, wsl and setup are not known yet (POST .../probe)
  claude: { found: boolean; path: string; version: string } | null   // null when not probed
  wsl?: { networking: string; interop: boolean } | null              // "nat" | "mirrored" | "virtioproxy" | "none" | ""
  setup: ConnectSetup | null        // null when not probed
  problem: string                   // "" or why the automatic setup cannot run here, with what to do; also when
                                    // Claude Code's config there could not be read, or another distro shares the label
  label: string                     // the client label a setup gives: "claude-code" | "claude-code-wsl-ubuntu"
}

ConnectSetup {
  state: "none" | "ours" | "other"  // ours: the line's DURABLEBROWSERS_KEY_FILE is this daemon's key file for the target
  keyId: string                     // "" unless ours and the key file holds a key
  keyName: string                   // "" when unknown
  workspace: string                 // the key's workspace id, ""
  keyAlive: boolean                 // the key exists, is not revoked and has not ended
  keyFile: string                   // "" unless ours
  skill: boolean                    // the skill durablebrowsers that this daemon wrote is there
  command: string                   // the line as one display string; any variable but the key file's and WSLENV shows ***
}

ConnectStep { name: string; ok: boolean; detail: string }
// name: "key", "key file", "remove" (an earlier line), "claude", "skill", "check", "old key"

ConnectCheck { ok: boolean; tools: number; ms: number; detail: string;
  skill: "none" | "ours" | "other" | "" }    // the skill durablebrowsers beside the line; "" when there is no line
```

| Method | Path | Body | Answer |
|---|---|---|---|
| GET | `/api/v1/connect` | | `{"targets": [ConnectTarget]}`: the machine and every distro, the machine and the running distros probed in parallel, each within 10 s. A stopped distro has `probed: false`; listing starts none |
| POST | `/api/v1/connect/{target}/probe` | | `ConnectTarget`, probed (a stopped distro is started) |
| POST | `/api/v1/connect/{target}` | `{"workspace": "default", "tools": ToolSet, "skill": true, "replace": false}`, `tools` (core), `skill` (true) and `replace` (false) optional; `workspace` an id or a name | `{"ok": boolean, "steps": [ConnectStep], "target": ConnectTarget, "check": ConnectCheck \| null}`. `200` also when `ok` is false. A target with a `problem` answers that as its one step (`claude`) and makes no key. So does a target whose earlier line a failed setup could not put back (not a program, or a variable but the key file's and `WSLENV`), as the step `remove`, unless `replace` is true: ask the owner first. Otherwise: a key named "Claude Code on Windows" / "Claude Code in WSL (Ubuntu)" / "Claude Code on this machine" in that workspace; its secret into `<data>/clients/<label>.key` (for the user alone); `claude mcp remove --scope user durablebrowsers` when a line is there (its failure ignored); `claude mcp add --scope user durablebrowsers …` (see "The line"); the skill when asked (a skill of that name that is not ours stays); the check. A step that fails stops the rest and undoes the others: the key revoked, the key file put back, the earlier line put back when it holds no variable but the key file's and `WSLENV` (it would go on a command line). After a setup that worked, the key the file held before ends in 24 h, never later than its own end (step "old key"): a running Claude Code's bridge read it at its start and keeps working until it restarts. `400` for a bad body or a workspace that does not exist, `409` while another setup or removal of the target runs |
| POST | `/api/v1/connect/{target}/check` | | `ConnectCheck`: the line Claude Code has there (its command, arguments and variables, whoever wrote it) run as Claude Code would, MCP `initialize` and `tools/list` within 30 s. It opens no browser. A line that is not a program (`http`) is not checked, nor one with a variable whose name is not `[A-Za-z_][A-Za-z0-9_]*`. In a distro it is `wsl.exe -d D --cd ~ --exec env WSLENV=<the line's WSLENV, or empty> CMD ARGS`: no value of the line is on that command line; wsl.exe gets them in its own environment, named in its WSLENV without a flag (after the daemon's own entries), and the line's WSLENV (only `[A-Za-z0-9_/:]`) decides what goes on to the Windows bridge |
| POST | `/api/v1/connect/{target}/key` | `{"workspace": "default", "tools": ToolSet}` | `{"keyId", "keyFile", "line", "steps": [ConnectStep]}`: the by-hand flow. The key and its key file as above; nothing runs in the target. `line` is the one command to run there, quoted for its shell, without a secret. The key the file held before ends in 24 h, as after a setup. A distro whose label another listed distro shares (`Ubuntu.1`, `Ubuntu-1`) gets no key: its one step `key file` says which. `409` while a setup runs |
| DELETE | `/api/v1/connect/{target}` | | `{"ok", "steps": [ConnectStep], "target": ConnectTarget}`: `claude mcp remove --scope user durablebrowsers` only when the line is ours, our skill removed, the key file deleted and the key it held revoked at once. When Claude Code's config could not be read or parsed (or the distro did not answer), or `claude mcp remove` failed, the one step `claude` fails and the key file and its key stay. `409` while a setup runs |

### The line

- Windows: `claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<data>\clients\claude-code.key -- <daemon exe> mcp --client claude-code`
- WSL: `claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<data>\clients\claude-code-wsl-ubuntu.key --env WSLENV=DURABLEBROWSERS_KEY_FILE -- /mnt/c/…/durablebrowsers.exe mcp --client claude-code-wsl-ubuntu`, the exe's path as `wslpath -u` gives it. The bridge is the Windows exe through interop, so the distro's networking does not matter; the key file stays on Windows, and `WSLENV` without a flag passes its Windows path as it is.
- Local (a daemon on Linux): `… --env DURABLEBROWSERS_KEY_FILE=<data>/clients/claude-code.key -- <exe> mcp --client claude-code`.

`--data <folder>` follows `mcp` when the daemon's data folder is not `~/.durablebrowsers`. Claude Code
is the one a login shell of the distro finds, or `~/.local/bin/claude`, `~/.claude/local/claude`; on
Windows `%USERPROFILE%\.local\bin\claude.exe`, the PATH, `%APPDATA%\npm\claude.cmd` (through `cmd.exe`:
a line with a character `cmd.exe` reads as its own is refused). Claude Code's config is read from
`${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json` (only `mcpServers.durablebrowsers`), the skill written to
`${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers/SKILL.md`, marked as ours, so that a removal
deletes only that file. Each run of `claude` has 30 s, a probe 10 s. The CLI is
`durablebrowsers connect [claude|check|remove|line] [--wsl DISTRO]`.

