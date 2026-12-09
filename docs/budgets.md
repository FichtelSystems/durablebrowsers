# Budgets

The numbers the work is held to, on this PC. `durablebrowsers bench --sessions 30` measures them and prints this table with what it measured; `TestRealBench` holds them, in `bash scripts/check.sh real`. The two rows of the page (30 tiles, the focused pane) it does not measure: they are the page's own.

On Linux (WSL on this PC, Chrome for Testing 158, 2026-12-08) 30 sessions held 5.22 GB private in 248 browser processes (7.55 GB in 336 before the reload button's WebUI and the spare renderer were switched off in `chrome.args`): Chrome there still holds more per browser than on Windows. `TestRealBench` takes that row as a known gap on Linux (#142); the others hold there as here.

| What | Budget |
|---|---|
| 30 sessions held by 30 clients, 10 of them in use | under 4 GB for all browsers |
| Five live browsers with profiles (M1's proof) | under 2 GB private working set for all their processes |
| Open an ephemeral session, warm (a browser kept ready) | under 300 ms |
| Open an ephemeral session, cold (warm browser off: a browser starts for it) | none: stated beside the warm one |
| Wake a hibernated profile session | under 1.5 s to the restored page |
| The daemon's own share of a tool call | under 10 ms |
| Snapshot of a page with 3000 elements | the daemon's part under 50 ms (Chrome's tree read stated beside it), paged at 6000 tokens |
| The daemon idle, no session live | under 60 MB, no CPU |
| The app with 30 tiles of still pages | under 3 % of one core |
| The focused pane | 60 frames a second, under 100 ms from input to picture |
| The `core` tool list | under 2000 tokens as a client receives it (`TestCoreListOnTheWire`) |
