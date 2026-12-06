# durablebrowsers

A host of browsers for AI agents, on your own Windows machine. Any MCP client (Claude Code and
others) asks for a browser and gets one that outlives it, with its logins kept, and you watch
every one live in the app's window.

This repository holds the releases only. Download them from
[Releases](https://github.com/FichtelSystems/durablebrowsers/releases/latest).

## Install

1. Download `durablebrowsers-setup-X.Y.Z.exe` from the latest release and run it. It installs for
   your Windows user only (no administrator rights), adds the program to your PATH, the Start menu
   and a tray icon at logon, and opens the window. You need Google Chrome; Microsoft Edge is never
   used as the agents' browser.
2. The files are not signed yet, so Windows SmartScreen says "Windows protected your PC". Choose
   **More info**, then **Run anyway**. `SHA256SUMS` in each release lists the files' checksums.

Or unzip `durablebrowsers-X.Y.Z-windows-amd64.zip` and run `install.cmd`.

## Connect an agent

Make a key for it (the key goes into a file, never onto the screen), then add the MCP server.
For Claude Code:

```
durablebrowsers key create --name claude --client claude-code --key-file ~/.durablebrowsers.key
claude mcp add --scope user durablebrowsers --env DURABLEBROWSERS_KEY_FILE=~/.durablebrowsers.key -- durablebrowsers mcp --client claude-code
```

`durablebrowsers doctor` checks the setup. `durablebrowsers help` lists every command.

## Upgrade

Run the new setup, also while the app runs. It stops the daemon (sessions with a profile sleep
and wake on their next call), swaps the program, starts the new daemon and waits for its answer.
If the new one does not answer, the old program is put back and a message box says so.

## Uninstall

```
durablebrowsers uninstall
```

It keeps your data folder (`~/.durablebrowsers`, with your profiles and keys) unless you add
`--remove-data`.

## What runs where

Everything stays on your machine: the daemon listens on 127.0.0.1 only and answers only with a key
or your own sign-in. Nothing is sent anywhere.

`durablebrowsers-X.Y.Z-linux-amd64` is the daemon for Linux, for agents on another machine that
reach yours through a forwarded port; the app's window and installer are Windows only.

## License

Copyright (c) FichtelSystems. All rights reserved. See [LICENSE](LICENSE).
