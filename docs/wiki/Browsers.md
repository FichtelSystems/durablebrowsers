# Browsers

Every session runs on the Google Chrome installed on your PC (else Chromium), unless its profile is
pinned to a **Chrome for Testing** build: a copy of Chrome of one version that durablebrowsers keeps in
its data folder and that never updates itself. Pin a profile when a site or a test must see the same
browser for weeks, whatever Chrome's own updates do. Microsoft Edge is never used.

## See what runs where

- In the page: **Browsers** (under Setup in the menu, `#/browsers`) lists the installed Chrome with its version and every build with
  its size, the profiles pinned to it and the sessions that run on it now. Profiles has a column
  **Runs on**. An enlarged session names the browser it runs on and its version, with
  `· pinned` for a build its profile pins.
- In a terminal:

```
durablebrowsers browsers
BROWSER              VERSION         SIZE    PROFILES                    PATH
Chrome (installed)   158.0.8127.108  -       the others                  C:\Program Files\Google\Chrome\Application\chrome.exe
Chrome for Testing   157.0.8103.78   521 MB  default/shop; 1 running     C:\Users\you\.durablebrowsers\browsers\157.0.8103.78\chrome-win64\chrome.exe
```

## Install a build

```
durablebrowsers browsers install            the newest stable version
durablebrowsers browsers install 157        the newest build of milestone 157
durablebrowsers browsers install 157.0.8103.78
durablebrowsers browsers install beta       also dev and canary
```

Or Browsers in the page, "Install a build". The daemon downloads the build from Google's Chrome for Testing
(`googlechromelabs.github.io/chrome-for-testing` for the list, `storage.googleapis.com` for the file:
about 200 MB, a minute or a few) into `browsers\<version>\` of the data folder; it takes about 500 MB
there. The download is checked (its length and the MD5 Google sends) and unpacked into a folder of its own
that takes the version's name in one step: a build is there whole or not at all, and a cut download leaves
nothing (what is left is removed at the daemon's next start). A version that is there already is not
downloaded again. Google sees the request: see [Privacy](Privacy.md).

## Pin a profile

```
durablebrowsers browsers pin shop 157.0.8103.78     profile shop of workspace default runs on that build
durablebrowsers browsers pin shop installed         back to the installed Chrome
durablebrowsers browsers pin shop 157.0.8103.78 --workspace dev
```

Or the select in the **Runs on** column of Profiles. Only a full profile can be pinned: a light profile
and a session without a profile run as tabs of the shared browser, which is the installed Chrome. A build
must be installed before a profile is pinned to it.

If a session runs on the profile, it keeps its browser until its next call; that call starts a browser of
the new one on the same folder and loads the page again, as after a sleep. Its log says
`recycled: the profile runs on Chrome for Testing 157.0.8103.78 now`. Logins are kept: a profile that
Chrome 158 used and that was pinned to 157 came back signed in (seen on this PC, 2026-12-07). A Chrome
profile is made for one version going forward, though: a site's data that a newer Chrome wrote in a
form an older one does not read can be lost when you pin a profile to an older version than it ran on.

The first start of a build just installed can be slow: on this PC (2026-12-09) it took longer than the 30 s
a command waits, so `session open` gave up and the session stayed asleep with `could not start a browser:
… context canceled`; the next call woke it on the build in under a second.

If a pinned build is missing (its folder was deleted by hand), the profile's session does not start and
says `the profile runs on Chrome for Testing 157.0.8103.78, which is not installed: run
`durablebrowsers browsers install 157.0.8103.78`, or pin the profile to another browser`.

## Remove a build

```
durablebrowsers browsers rm 157.0.8103.78
```

Or "Remove" in Browsers in the page. A build that a profile is pinned to (also one in the trash) or that a
browser runs on is kept, and the message names them: pin them to another browser, or let the session
sleep, first.

## When the installed Chrome updates

Chrome updates itself while browsers of it run. A browser that runs is never touched by the update: it
keeps the version it started with, and its session goes on.

On Windows, Chrome's updater puts the new version into a folder beside the old one. While any Chrome of
the install runs (your own Chrome, or a browser of durablebrowsers), it cannot swap the program and
leaves the new one beside it as `new_chrome.exe`. Until the swap every Chrome started there, those of
durablebrowsers too, runs the old version, so durablebrowsers replaces nothing yet. The swap is made by
the first Chrome that starts while none of the install runs: close your Chrome and let the sessions on
the installed Chrome sleep (or run `durablebrowsers stop`), and the next start runs the new version. When
durablebrowsers' own start is the one that swaps, Chrome starts itself again and the first try gets no
answer; durablebrowsers tries again on its own, which only takes a little longer.

Once the new version is in place, each session's next call replaces its browser with one on the new
version and loads its page again, as after a sleep (durablebrowsers looks at most once a minute). Its log
says `recycled: a newer browser is installed (159.0…, it ran 158.0…)`. A session with a profile keeps its
logins; a session without one keeps its cookies but not its other site data. The enlarged session then
shows the new version.

A profile pinned to a Chrome for Testing build is never touched by an update of the installed Chrome.

On Linux, Chrome from a package keeps no version folders: durablebrowsers cannot see the update, and a
browser runs on its version until it is recycled by age (`recycleAfter`), sleeps or closes.

This is read from Chrome's own code and durablebrowsers' code; a real update was not watched yet.
