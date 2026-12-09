# Other machines

The daemon answers on this machine alone (`127.0.0.1`), unless you name one more address. With
`--listen` an agent on another machine (a VPN peer, a Linux box, a VM) reaches it over HTTPS,
with a key. Claude Code in WSL on this PC needs none of this: [Connect](Connect.md) sets it up
through the Windows program.

## What answers there

- The API under `/api/v1` and MCP under `/mcp`, each with a key: a workspace key or an app key, as
  on this machine.
- Over TLS alone. A request in plain HTTP is refused.
- Not your page, not its sign-in, not the owner. The owner's token, the page's logins and the owner's
  routes (keys, logins, quit, the daemon's settings) work on the daemon's machine alone; there they
  answer `403` `local_only`. You run `durablebrowsers` commands where the daemon runs.
- A browser's page cannot call it: a request with an `Origin` is refused.

## Start it

Pick the address the other machines reach: the machine's address in your VPN, or the address of the
network adapter they come in on. Not `0.0.0.0` (every address at once) and not `127.0.0.1`.

```
durablebrowsers serve --listen 10.8.0.5:4331
```

The daemon still serves your page on `127.0.0.1:4330` as before. Its log says, besides:

```
made a certificate for the address beyond loopback: a client trusts this file certificate=…/tls/cert.pem
durablebrowsers serves beyond loopback, over TLS to keys alone address=https://10.8.0.5:4331 certificate=…/tls/cert.pem sha256=AB:CD:…
```

On Windows the firewall asks once whether `durablebrowsers` may be reached on networks: allow
private networks only.

When the address is not there yet (a VPN that connects after the daemon starts), the daemon serves
`127.0.0.1` anyway, says `the address beyond loopback is not there`, and tries it again every
10 seconds until it is.

On Linux put it into the unit: `durablebrowsers install --listen 10.8.0.5:4331` (see
[Install](Install.md)). A daemon that the tray, `start`, `update` or the MCP bridge starts listens on
`127.0.0.1` alone: `--listen` is a flag of `serve` and of the Linux unit.

## The certificate

Without your own, the daemon makes one for the address on its first start with `--listen` and keeps
it in `<data>/tls/` (`cert.pem`, and `key.pem`, which only you can read). It is kept across starts,
so a client trusts it once. It is made again when you name another address, or 30 days before it
ends (it lasts two years), also while the daemon runs; then the clients take the new `cert.pem`. It is for that one address and
signs nothing else, so trusting it lets nobody pass for another site.

Copy `cert.pem` to the client machine (it holds no secret). The log's `sha256` is what a client
shows for it.

Your own certificate: `--tls-cert FILE --tls-key FILE` (PEM). It must name the IP address; its DNS
names are taken as the daemon's names there too (`https://pc.example.net:4331`; a wildcard for one
label; never `localhost`). When you renew its files, the daemon takes them within a minute, without a
restart; files that do not fit are not taken, and the log says so.

## A client

Make a key on the daemon's machine, with the client's label, and put it into a file on the client;
it is shown once:

```
durablebrowsers key create --name laptop --client laptop
```

Check the line from the client:

```
curl --cacert cert.pem -H "Authorization: Bearer $DURABLEBROWSERS_KEY" https://10.8.0.5:4331/api/v1/state
```

Claude Code on the client: a `.mcp.json` in the project, with the key read from the environment
(never written into the file):

```json
{
  "mcpServers": {
    "durablebrowsers": {
      "type": "http",
      "url": "https://10.8.0.5:4331/mcp/c/laptop",
      "headers": { "Authorization": "Bearer ${DURABLEBROWSERS_KEY}" }
    }
  }
}
```

and Claude Code started with `NODE_EXTRA_CA_CERTS=/path/to/cert.pem` and `DURABLEBROWSERS_KEY` set.
Another client trusts the file its own way (`--cacert` for curl, `REQUESTS_CA_BUNDLE` or an SSL
context for Python).

## When it goes wrong

- `403 forbidden_host`: the address in the URL is not the one `--listen` named (or a name of your own
  certificate), or the port differs.
- `401`: no key, or the owner's token: keys alone work there.
- `403 local_only`: an owner's route, or a socket ticket or view token; run it on the daemon's
  machine. A view link made there has its token and no address: the embed page is on the daemon's
  machine.
- `404 not_here`: not under `/api/v1` or `/mcp`; the page is on the daemon's machine.
- A client that says the certificate is not trusted, or is for another name: it does not have the
  current `cert.pem`, or calls by a name the certificate does not hold.
- `serve` refuses `--listen` with `0.0.0.0`, `127.0.0.1` or a name: name one IP address of this
  machine. "cannot assign requested address": the machine has no such address now (a VPN
  address is there only while it is connected).

## Not built yet

The stdio bridge (`durablebrowsers mcp --url`) reaches a daemon on loopback alone (an SSH forward);
beyond loopback a client calls `/mcp` over HTTPS itself. The address is a flag, not a setting of the
page.
