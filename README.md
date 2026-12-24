# durablebrowsers

Real Chrome browsers for coding agents. Any MCP client asks for a browser and gets one that outlives the
conversation, keeps its logins, sleeps when idle and repairs itself. You only watch: a window shows every open
browser live and what each agent did.

![Live: every open browser, the most used the largest](docs/pictures/live-light.jpg)

- **It is the agent's.** Nothing waits for you: no approvals, no menus, nothing to set up. What fails is
  repaired, and what cannot be is answered with the call that helps next.
- **It outlives everything.** The conversation, the terminal, a crash of the browser, an update of
  durablebrowsers: the next call finds the same pages with the same logins.
- **It costs little.** Sessions share browsers, idle ones sleep, and pages are read as short text instead of
  pictures.
- **It is yours.** Everything stays on your computer. The daemon listens on loopback only, and no page can
  reach it.

## Install

**Windows**: download the setup from the [latest release](https://github.com/FichtelSystems/durablebrowsers/releases/latest)
and run it. It needs no administrator. Chrome has to be installed. The setup is not signed, so SmartScreen asks:
More info, Run anyway. A newer version is installed by its setup, over the old one, also while agents work.

**Linux**: install the `.deb` of the release, which has the window too, or unpack `durablebrowsers` from the
tarball into a folder of your `PATH`. The daemon starts with the first call; to have it run from the login on,
`systemctl --user enable --now durablebrowsers`.

Then connect your agent:

```bash
durablebrowsers connect all        # Claude Code, here and in every WSL distribution
```

Any other MCP client starts `durablebrowsers mcp` (stdio), or speaks HTTP to `http://127.0.0.1:4330/mcp` with a
key from `durablebrowsers key create NAME`:

```json
{ "mcpServers": { "durablebrowsers": {
    "command": "durablebrowsers", "args": ["mcp", "--client", "my-agent"],
    "env": { "DURABLEBROWSERS_KEY_FILE": "/home/me/.durablebrowsers/clients/my-agent.key" } } } }
```

The key file does not have to exist: the first call makes it. A client over HTTP has only its key and opens no files
of this computer (uploads by path, `save`, `file:` addresses); one that needs them starts `durablebrowsers mcp`.

## What an agent gets

| | |
|---|---|
| Read | `browser_navigate`, `snapshot`, `read`, `find`, `screenshot`, `pdf`, `transcript` |
| Act | `browser_click`, `type`, `press`, `fill`, `fill_secret`, `select`, `hover`, `scroll`, `drag`, `upload`, `dialog`, `wait`, `batch` |
| Look under the page | `browser_evaluate`, `console`, `network`, `cookies`, `state` |
| Look at a design | `browser_viewport`, `render`, `animation`, `watch` |
| Browsers | `browser_open`, `close`, `tabs`, `downloads`, `profiles` |

A page is read as text, a line an element, with a ref on what can be operated:

```
s_k3f9a2 · Sign in · https://shop.example/login
main
  heading "Sign in" [level=1]
  textbox "Email" [ref=e3]
  textbox "Password" [ref=e4]
  button "Sign in" [ref=e5]
```

An action answers with what changed. Every conversation has a browser of its own, sub-agents open more beside
it, and a profile (`browser_open {"profile": "shop"}`) keeps logins for as long as you like.

## Logins it may use and never read

Store a password once, and an agent fills it into the login fields of its sites by its name:

```bash
durablebrowsers secret set shop --site shop.example          # asks for the value, which is not shown
durablebrowsers secret set shop-user --site shop.example --text   # a user name, for a text field
durablebrowsers secret set shop --code                       # the seed of its one-time codes
durablebrowsers secret ls
durablebrowsers secret rm shop
```

A value is never an argument; without a terminal it is the first line of standard input. A site of your own
computer needs its port (`localhost:5173`). What an agent gets to read has `••••` in its place. Once a secret was
filled, that browser and its profile run no `browser_evaluate` and give no cookie values or state away; one that
ran a script takes no secret.

## The window

**Live** shows every open browser as it is now, those of all projects together and the most used the largest,
with the call that runs in it. How large they are is yours to set, and a click shows one over the others.
**History** has every session with its steps and a picture before and after each. Neither can do anything to a
browser.

## Settings

Everything works without any. `config.toml` in `~/.durablebrowsers` has a few lines, each with its default in a
comment: how many browsers run at once, how much memory and disk they get, how long an idle one stays awake,
hosts that no page may open, the port. It is read again as soon as it is saved.

## When something does not work

```bash
durablebrowsers doctor --fix       # tries everything an agent needs, and repairs what it can
durablebrowsers status             # what runs
durablebrowsers stats              # which tools failed, and how
```

## How it is built

`durablebrowsers` is one program: the daemon that holds the browsers, the bridge an MCP client starts, and the
command line. The window is a second one, `durablebrowsers-app`. The daemon speaks the DevTools Protocol with
Chrome over a pipe and never opens a debugging port, which would hand every login to every program on the
computer. `docs/view.md` is what the daemon tells the window.

```bash
cargo build --release -p daemon                    # target/release/durablebrowsers
cargo test                                         # on a browser that is played
DURABLEBROWSERS_REAL_CHROME=1 cargo test           # and on a real Chrome
```

The page of the window is built with the company's own UI library, which is not public yet; the program and its
command line do not need it.

### What it stands on

Each dependency has a reason to be here:

| | |
|---|---|
| `tokio`, `futures` | hundreds of things that wait at the same time |
| `axum`, `hyper`, `hyper-util`, `http-body-util` | HTTP and WebSockets, both sides |
| `serde`, `serde_json`, `toml` | the messages and the settings file |
| `rusqlite` with SQLite inside | sessions and the History |
| `sha2`, `hmac`, `getrandom` | keys that are kept as hashes, and the proof that a daemon is yours |
| `aes-gcm`, `sha1`, `zeroize` | stored secrets: their seal outside Windows, one-time codes, memory that is wiped |
| `clap` | the command line |
| `rpassword` | a secret typed into the terminal without being shown, on Windows and Linux |
| `aho-corasick` | hundreds of spellings of a secret found in one pass over what a page writes |
| `tracing`, `tracing-subscriber` | the log |
| `parking_lot`, `thiserror`, `anyhow` | locks that do not poison, errors |
| `base64`, `image`, `url` | pictures, addresses |
| `windows-sys`, `libc` | pipes, process trees and Windows' own seal, which the standard library does not have |
| `tauri` | the window, with its plugins for one instance, for its size and place, and for signed updates |
| `semver`, `windows-registry` | versions compared, and the installer's entries in Windows |

## License

MIT
