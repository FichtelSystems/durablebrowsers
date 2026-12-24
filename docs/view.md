# The daemon and the window

The window shows what the daemon tells it and can do nothing to a browser: no route here acts. The page
is inside the window's program; the daemon serves no page.

## Who may look

The window's program reads `owner.token` in the data folder, checks that the daemon is the one of that
folder, and trades it on the same connection for a view token. The check is
`GET /api/v1/health?challenge=…`, whose `proofAt` is an HMAC under the token over the challenge and the
address the daemon listens on (`proof`, without the address, is for bridges of 1.6):

`POST /view/token` with `Authorization: Bearer <owner token>` → `{"token": "dbv_…"}`

A view token is held in the daemon's memory and ends with it. It opens the routes below and nothing
else. The page gets it from the window (`daemon()`, below) and asks again after a `401`.

- Requests: `Authorization: Bearer dbv_…`.
- The socket: subprotocols `durablebrowsers.view.1` and the token; the answer names the first.
- Allowed origins: the window's (`http://tauri.localhost`, `tauri://localhost`), and the one given to
  `serve --dev-origin`.

Times are milliseconds since 1970. An address never has a `user:password@`. Text of a page (titles,
element names) is cut and on one line, and is shown as text.

## Live: `GET /view/live` (WebSocket)

From the daemon, as JSON text:

```ts
type Told =
  | { type: 'state'; version: string; projects: Project[]; browsers: Browser[] }  // first, and after a gap
  | { type: 'project'; project: Project }     // new or renamed
  | { type: 'browser'; browser: Browser }     // opened or changed: the whole of it
  | { type: 'gone'; id: string }              // closed or asleep: not open any more
  | { type: 'pointer'; id: string; x: number; y: number; box: Box | null; tool: string }

interface Project { id: string; name: string; path: string }

interface Browser {
  id: string                 // s_k3f9a2
  project: string | null     // Project.id
  agent: string              // the program: "claude-code"
  client: string             // its label, "" for none
  opened: number
  used: number               // the end of its last call
  use: number                // its calls until then, each half as much after ten minutes
  starting: boolean          // no page yet
  title: string
  url: string
  width: number              // of the page, CSS pixels
  height: number
  device: string | null      // "iPhone 15"
  tabs: number
  profile: string | null
  doing: Doing | null        // the call that runs now
  last: Step | null          // the last that ended
}

interface Doing { tool: string; text: string; since: number }
type Box = [x: number, y: number, width: number, height: number]   // CSS pixels of the page
```

`browsers` are the open ones only. `text` is what the History says too, written by the daemon: `Click
button "Sign in"`, `Open https://git.example/`, `Wait for "Saved"`. `pointer` comes right before a click,
a hover, a drag or typing: where it lands.

From the page:

```ts
{ type: 'watch', browsers: { id: string; width: number; wait: number }[] }  // all it wants pictures of, each time whole
{ type: 'seen', id: string }                                  // it drew the last picture of this one
```

Pictures come as binary messages, only for what is watched: one byte `1`, one byte length of the id, the
id, two bytes each (big endian) for the page's width and height in CSS pixels, then a JPEG at most
`width` pixels wide. After a picture the daemon sends the next one of that browser only when `seen` came:
the newest wins and a slow window slows nobody. `wait` is the least time between two, in milliseconds. A page that does not change sends none.

## History

`GET /view/history?project=&find=&before=` → `{ sessions: Past[], next: string | null }`, newest first, 40
at a time; `before` is the `next` of the answer before. `find` looks in titles, addresses and the text of
steps.

`GET /view/history/{id}?from=` → `{ session: Past, steps: Step[], next: number | null }`, in order, 100 at
a time.

`GET /view/projects` → `{ projects: (Project & { sessions: number; last: number })[] }`, the one used last
first.

`GET /view/pictures/{id}` → a JPEG that never changes.

```ts
interface Past {
  id: string
  project: string | null
  agent: string
  client: string
  state: 'open' | 'asleep' | 'closed'
  opened: number
  used: number
  title: string              // of the last page
  url: string
  sites: string[]            // hosts, in the order they were first opened, 5 at most
  profile: string | null
  steps: number
  failed: number
  picture: string | null     // the last one
}

interface Step {
  n: number
  at: number
  took: number
  tool: string               // browser_click
  text: string               // Click button "Sign in"
  url: string                // after it
  error: string | null       // what the agent read when it failed
  box: Box | null            // what it acted on, in the picture before
  width: number              // of the page, CSS pixels
  height: number
  before: string | null      // picture ids
  after: string | null
}
```

A step that only reads (a snapshot, a find) has one picture at most: `after`.

## What the page asks its window

Tauri commands; a page without a window (the dev server) has stand-ins.

```ts
daemon(): Promise<{ url: string; token: string }>    // starts the daemon when none runs
agents(): Promise<Agent[]>                           // where Claude Code is on this computer
connect(where: string): Promise<Agent>               // sets it up there
update(): Promise<Update | null>                     // the event `update` tells a change
install(): Promise<void>                             // now, instead of when nobody works

interface Agent { where: string; name: string; state: 'connected' | 'missing' | 'broken'; said: string }
interface Update { version: string; state: 'found' | 'loading' | 'ready' | 'failed'; said: string }
```

`where` is `windows` or `wsl:<distribution>`, `name` what a person reads ("Claude Code in Ubuntu").
