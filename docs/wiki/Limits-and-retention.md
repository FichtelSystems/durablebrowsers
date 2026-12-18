# Limits and retention

Limits keep the machine usable when many agents ask for browsers. Retention keeps the data folder
from growing for ever. Both are settings of a workspace: in the page, Settings (the groups Limits,
Retention and the rest), with a time such as `10m`, `12h`, `7d` or `never` and a size such as `500MB`
or `none`. A setting you did not change runs by its default.

## Limits

- The daemon holds at most 20 live browsers at once (`durablebrowsers serve --max-live N`) and 500
  sessions that are not closed. A workspace may set `Sessions` and `Live browsers` of its own (0:
  none of its own, the daemon's still hold); an app key has the limits it was made with.
- A session over the session cap is refused at once. Nothing is closed to make room.
- When a call needs a browser and none is free, the daemon puts the session that was idle longest to
  sleep, if it can wake (it has a profile), nobody watches it and you do not hold it, and it has been idle for
  `Idle before it may sleep` (2 minutes by default). If none can sleep, the call waits in line, up to
  20 seconds by default (45 at most), and then answers `busy`.
- A call that waited too long is answered `busy` to the client; it can try again.
- A watch (`browser_watch`, the full tool set) holds its session as a call does, for up to 30
  minutes: calls on that session wait for it, and one that gives up names the watch. At most 4
  run at once in a workspace, one per session; closing the session or stopping the daemon ends
  it. Its pictures are kept in the daemon's memory for 30 minutes after its end. Seeing a running
  watch in the page: after 1.0, #111.
- Memory is shown: an enlarged session shows what its browser's processes hold at its foot, and the
  top bar the total of the daemon's browsers (point at it), as the private memory Task Manager lists, and the
  budget it is held to; from 90 % of the budget the top bar shows it in amber. A session with a profile has a browser of its own and shows all
  of it; a session without one shares a browser, and shows its tab's renderer and an equal part of the
  browser's other processes. The figures are read every 5 seconds and may be that old.
- The memory budget: the daemon's browsers may hold half of the machine's memory by default
  (`durablebrowsers serve --memory-budget 8GB` sets it), and a workspace may set `Memory budget` for its
  own sessions (none by default). Above a budget, at the next reading, the sessions used longest ago
  are put to sleep, one after the other, until the use is at nine tenths of the budget; between that and
  the budget nothing happens. Only a session that can wake sleeps for it: one with a profile that has been
  idle for `Idle before it may sleep`, that nobody watches, that is not waiting for you (a hand-off), that
  you do not hold (control `you`) or keep. A session without a profile is never closed for memory; it
  counts, and the next one is taken. Each sleep is an event of the session with the numbers (the budget,
  what was in use before and about after, what the session held), and its next call wakes it.
- `Memory of one session` (none by default): a session whose browser holds more than that is replaced
  between two calls, as `recycleAfter` does, and the call's answer says so. A browser that is replaced
  is left alone for a minute.

## The warm browser: sessions without a profile open at once

A session without a profile (a throwaway session, a light profile's, a fork) runs as a tab of a
shared browser. So that the first one after a quiet time does not wait for Chrome to start, the
daemon keeps one shared browser ready while it runs: it starts it a moment after the daemon
answers, starts another when the last room in the running ones is taken (ten sessions each),
starts it again when it crashes, replaces it when it is due (after `recycleAfter`, 12 hours by
default, or when a newer Chrome is installed) and ends it when the daemon stops. Measured on this
PC: a session opens in about 90 to 120 ms with it, about 350 to 870 ms without it (the time Chrome
takes to start, more on a busy machine).

It costs memory: an idle Chrome of about 60 MB private, counted in the total and the memory
budget like any browser. Shared browsers no session uses beyond that one end. Over the memory
budget they go before any session sleeps, the warm one last, and no new one is kept ready while the
use is near the budget. It is on by default, one setting for the whole daemon (not per workspace). In
the page: Settings, the "Warm browser" card, the switch "Keep a browser ready". In a terminal:

```
durablebrowsers warm          # on or off
durablebrowsers warm off      # no browser runs that no session uses
durablebrowsers warm on
durablebrowsers warm default  # back to on
```

Off, a shared browser ends with its last session, and the next session waits for a new one. The
setting is kept in the data folder and holds after a restart. Only you, the owner, set it (an app's
key cannot); by hand over the API it is `PATCH /api/v1/daemon` `{"warmBrowser": false}` with the
owner's token.

## Light pages: less memory, a faster load

An agent that reads text pays in memory and time for pictures it never sees. A light session leaves
them out: images, sound and film, web fonts, and any request to the hosts of a block list. The live
picture then shows the page without them, and the enlarged session says so in its toolbar (`Light:
images, fonts left out`, with the reason on hover); its tile in Live carries a light mark at its foot.

- In the page, Settings has the group `Light pages` for the workspace: `Leave out images`, `Leave
  out sound and film`, `Leave out fonts` (each `true` or `false`, `false` by default) and `Leave out
  these hosts`, host patterns separated by commas.
- A profile may set its own (`light` in its settings, over the REST API), and a session its own when
  it is opened: `browser_open` and `POST /api/v1/workspaces/{ws}/sessions` take `light`, such as
  `{"images": true, "block": ["*.ads.example"]}`. The session's members win over the profile's, the
  profile's over the workspace's, member by member; a member that is not set is the next one's. A change
  holds from the session's next call.
- A host pattern is written as in `addresses.blockedHosts`: `example.com`, `*.example.com`,
  `example.com:8080`, `localhost:4300-4399`, `[::1]:443`. A request of a page to a host of the list is
  refused whatever it is (a script, a frame's pictures, a fetch); the address a page itself is at,
  and a navigation or frame to it, is never refused by the list: that is `addresses`' rule. The call's
  answer says `stopped N requests: the session's light page leaves out this host`. The pictures, sounds and
  fonts that are left out are not counted there: each is the setting's doing.
- Only the requests of the left-out kinds and hosts go through the daemon to be decided; every other
  request of a page loads as before. What a light page saves on a page of large pictures is measured
  in a later milestone (M5, "Light pages").

## Retention: what the janitor does

The janitor runs a minute after the daemon starts and then every minute. It touches only sessions that
are asleep or closed, and only when nobody is using them. Every act is an event of the log, with the
rule that caused it.

| Setting | Default | What happens |
|---|---|---|
| Idle session hibernates after (`idleHibernate`) | 10 min | A live session nobody calls or watches sleeps; one without a profile closes. |
| Hibernated session closes after (`hibernatedClose`) | 7 days | A session nobody woke is closed. One closed by its client with `keep` is exempt. |
| Closed session is deleted after (`closedDelete`) | 30 days | Its record, events and folder go. |
| Unused profile goes to the trash after (`profileUnusedTrash`) | never | A profile no session used for that long goes to the trash. |
| Trash is emptied after (`trashPurge`) | 7 days | A profile in the trash is deleted for good; until then it can be restored. |
| Replays nobody saved are deleted after (`replayDelete`) | 14 days | A session's replay ([Replays and workflows](Replays-and-workflows.md)) goes that long after its last step: its pictures and its steps. A saved one stays. |
| Pictures with an id (fixed, no setting) | 1 day, 50 a session | A picture a tool answered with ([Keys and clients](Keys-and-clients.md#pictures-pdfs-and-first-frames)) goes after a day, the oldest first beyond 50 or 64 MB, and with its session. |
| Cache trimmed above (`profileCacheTrim`) | 500 MB | A sleeping profile above it loses Chrome's caches, never its cookies or storage. |
| Disk quota (`diskQuota`) | none | Above it the caches go first; then new profiles are refused, and the page's "Needs you" shows "Limits reached" with a button to Settings, until it is below again. Only the owner may set it. |

Not built yet: `Downloads are deleted after` (7 days by default) is a setting that does nothing yet,
because the janitor has no rule for it. A change of a setting holds from the next run.

## See and run it by hand

```
durablebrowsers gc --dry-run
```

prints what the next run would do and changes nothing: `The next run has nothing to do.`, or
`The next run would take 2 acts (nothing was changed):` and a table of RULE, WORKSPACE and WHAT.

```
durablebrowsers gc
```

runs it now: `The janitor ran: nothing to do.` or `The janitor ran: 2 acts.` and the same table. A
purge waits up to 30 seconds for a folder that a browser that just ended still holds; if the run takes
over 2 minutes the command says it may still be going on, and `gc --dry-run` shows what is left.
