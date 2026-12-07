# durablebrowsers

**Browsers for your agents, kept alive and in view.**

Any session asks for a browser and gets one: Claude Code, a softpipe worker, any MCP
client, any app over HTTP. The browser outlives the session that asked. Its logins are
kept, it sleeps when nobody uses it and wakes on the next call, and you watch every one
of them live in one window and take the mouse when a page needs you.

It is a browser host for development agents and other programs: browsers that outlive the
session, logins kept per profile, a browser per project folder, the owner watching live in a
window, and an HTTP API for apps. It runs on your own machine, for one user.

## Install

Download the latest release from
[github.com/FichtelSystems/durablebrowsers/releases/latest](https://github.com/FichtelSystems/durablebrowsers/releases/latest).
It is for Windows, one user, no administrator rights, and you need Google Chrome.

- `durablebrowsers-setup-X.Y.Z.exe` installs the app and opens its window. The files are not
  signed yet, so Windows SmartScreen says "Windows protected your PC": choose **More info**,
  then **Run anyway**.
- Or the zip: unzip it and run `install.cmd`.
- A Linux daemon is attached too (`durablebrowsers-X.Y.Z-linux-amd64`).

`SHA256SUMS` lists the checksum of each file (`certutil -hashfile <file> SHA256`).

## Connect Claude Code

After the setup, or from the downloaded `durablebrowsers.exe` (run `durablebrowsers install`
once), open a new terminal so that the PATH holds the program:

```bash
durablebrowsers start                            # the daemon, now (later it starts at each logon)
durablebrowsers key create --name claude --key-file ~/.durablebrowsers.key   # the key goes to the file, not the screen
claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=<that file> -- durablebrowsers mcp --client claude-code
durablebrowsers doctor                           # the browser, the data folder, the port, /mcp
durablebrowsers window                           # the page, signed in; starts the daemon if none runs
```

`key create` needs a running daemon (`no daemon runs on the data folder ...` means it was not
started yet). It needs `--name` (what the key is for); `--client` is the label of the client that
will use it. With `--key-file` it writes the key to that new file (owner only; an existing file is
refused before a key is made) and prints the lines to paste, with that file named and no key in
them; without it, it prints the key once. The `claude mcp add --scope user` line puts the stdio
bridge into every Claude Code: it sends each folder as its project (so each folder gets its own
browser) and starts the daemon when none runs. A client that cannot run a program uses the HTTP
line `key create` prints after it, on the path `/mcp/c/<label>` (for example
`http://127.0.0.1:4330/mcp/c/claude-code`) with `--header "Durable-Project: $PWD"`.

The client's first `browser_navigate` opens a browser; name a profile to keep its logins:
`browser_open {"profile": "gitlab"}`. The [wiki](docs/wiki/Home.md) says the rest: profiles and
logins, keys, limits, updating, privacy, and what to do when something goes wrong.

## Build from source

You need Go 1.27 (the version in `go.mod`), Node 26, Google Chrome and `bash` (Git Bash on
Windows).

```bash
cd web && npm ci && npm run build && cd ..     # the page, embedded into the binary
go build -o bin/durablebrowsers.exe ./cmd/durablebrowsers
go build -ldflags -H=windowsgui -o bin/durablebrowsersw.exe ./cmd/durablebrowsersw   # the launcher, no console (Windows)
bin/durablebrowsers serve                      # the daemon on 127.0.0.1:4330, data in ~/.durablebrowsers
bin/durablebrowsers open                       # the page, signed in
bin/durablebrowsers stop                       # stop it; sessions with a profile sleep and wake later
```

Use `--data DIR --port N` for a daemon of your own beside the installed one. Without the page
built, the binary serves a placeholder. `bash scripts/release.sh X.Y.Z` builds the release files
into `dist/X.Y.Z/`.

## Tests

```bash
bash scripts/check.sh        # format, go vet (Windows and Linux), go test on a fake browser
bash scripts/check.sh web    # also the page: checks, unit tests, build
bash scripts/check.sh real   # also the tests that start a real, headless Chrome
cd web && npm run dev:mock   # the page on fixtures, no daemon needed
```

[`web/API.md`](web/API.md) is the API the page is built against.

## License

[MIT](LICENSE), Copyright (c) 2026 FichtelSystems.
