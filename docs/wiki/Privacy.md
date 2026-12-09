# Privacy

durablebrowsers is a program on your machine. It has no account, no server of ours and no
telemetry.

## What stays on your machine

Everything is in the data folder (`~/.durablebrowsers`, or the `--data` you gave):

- the profiles (`profiles/`): the cookies and site data of each browser, as Chrome keeps them. Chrome
  encrypts the cookies for your Windows account;
- the database (`durablebrowsers.db`): workspaces, sessions, the activity log, saved tabs, the hash of
  every key (never a key itself), and the logins of your page: the public half of each page's
  signing key, whose private half stays in that browser and cannot be read by any script. A key's
  hash does not work as the key, but the daemon proves itself to a key's bridge with it: keep every
  copy of the database (a backup, `durablebrowsers.db.pre-update`) as you keep your keys;
- `owner.token`, the secret of the commands and the page, and the folders of sessions and uploads;
- `daemon.log`, when a command started the daemon: its own words, with no key, token or cookie in
  them. Text a page shows never becomes an argument of a call the daemon makes on its own.

The daemon closes the data folder to other users: every start it sets an access list on it for your
account alone (`icacls`, inheritance off). If it cannot, it refuses to start:
`the data folder <folder> cannot be closed to other users: ...`. Anyone who can read the folder, with
your Windows account or an administrator's, can read your profiles: protect it like your own browser
profile. Do not put it in a synced or shared folder. A webhook's signing key is stored as its hash in
the database, which is the key itself: the database is as sensitive as `owner.token`.

The daemon listens on loopback only (`127.0.0.1`, and `[::1]` on the same port), and refuses a request
whose Host or Origin is not its own. The page has an address of its own for each start of the daemon
(`http://<label>.localhost:<port>`, the label random), so nothing another program left in a browser
while it held the port (a cached page, a service worker, storage) is ever the page's. The daemon has a
key of its own for each start, kept in memory only; the page checks the daemon's signature with it
before it sends anything you typed. No session may open the daemon's own address.

## What is sent nowhere

The daemon sends nothing on its own: no usage numbers, no crash reports, no copy of your profiles or
logs, and no check for updates unless you turn it on in Settings (off by default, see below). The browsers it starts have sync, component updates and crash
reporting turned off.

What does leave the machine:

- the pages your agents visit. A browser contacts the sites it is told to, with the cookies of its
  profile, as yours does. Agents act as you on those sites;
- webhooks, only if you or an app made one: the daemon sends the workspace's events (structure, no
  page text) to that address, signed. It refuses the daemon's own address, cloud metadata addresses and,
  unless the owner allows it for the workspace, private networks;
- the check for a newer release, only if you turned it on in Settings ([Update](Update.md)): an
  anonymous request to `api.github.com` about 30 seconds after each start, when you turn it on and
  then every 24 hours. It carries the program's name and version, and GitHub sees this computer's
  address;
- a Chrome for Testing download, only when you install a build ([Browsers](Browsers.md)): the list of
  versions from `googlechromelabs.github.io` and the build from `storage.googleapis.com`, anonymous
  requests in which Google sees this computer's address and the version you asked for;
- your client: what an agent reads from a page goes to the model your client uses. That is the
  client's doing, not the daemon's.

## Deleting it

[Limits and retention](Limits-and-retention.md) says what the daemon deletes by itself. To remove
everything: `durablebrowsers uninstall --remove-data`. To remove one login of a site: delete the
profile (`durablebrowsers profile rm NAME`, then `--purge`).
