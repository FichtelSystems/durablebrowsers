# Approval rules

Some clicks cost money. An approval rule makes a call wait until you say yes: the agent's call
stops before it acts, shows under "Needs you", and goes on when you approve or answers that you
refused. Rules belong to a workspace and are yours to set: an app key cannot change them, and
only you can approve (an app may refuse).

## Write a rule

A rule names a place and the tools it holds. It is part of the workspace's settings, set over the
REST API (the page's Settings does not show it yet), for example with `PATCH /api/v1/workspaces/{ws}`
and

```
{"settings": {"approvals": [
  {"pattern": "shop.example/checkout", "tools": ["browser_click"]},
  {"pattern": "localhost:4300-4399", "tools": ["*"]}
]}}
```

- The pattern is a host as in the address rules (`example.com`, `*.example.com`, `example.com:8080`,
  `localhost:4300-4399`, an IP address) and, after it, an optional path prefix. `shop.example/checkout`
  covers `/checkout` and everything under it (`/checkout/pay`), not `/checkout-2`. A pattern with no
  path covers the whole host. No scheme, no query. Capitals in the path count; a `;parameter` on a
  segment (`/checkout;jsessionid=1`) is not part of the path. A pattern is ASCII only: a host with
  other letters is written in punycode (`xn--bcher-kva.example`). Chrome maps a typed host by rules the
  daemon does not have (full-width letters, other dots, soft hyphens), so while a workspace has rules
  a call that names a host with a letter outside ASCII is refused with "write the host in ASCII"; type
  the punycode form.
- The tools are names such as `browser_click` or `browser_type`; a name the daemon does not have is
  refused when you save the rule. `*` stands for every tool that acts on a page, which includes
  `browser_cookies` `set` and `clear` and `browser_state` `import`; it does not hold the tools that
  only read (a snapshot, a screenshot).
- A call is held by a rule on the address of the page it acts on. A call that navigates
  (`browser_navigate`, `browser_open`, `browser_tabs open`) is also held by a rule on the address it
  goes to, as the browser is sent it: `shop.example/checkout` typed without `https://`, or with a space in
  front, is held all the same. Cookies and states are held by the site they are written for:
  `browser_cookies set` by each cookie's domain and path, `clear` with a `site` by that site, its parents
  and its subdomains, `browser_state import` by its cookies and origins, whatever page the agent is on
  (a `clear` of all cookies, or by name only, names no site and is held by the page's rule alone).
- At most 50 rules. A wrong rule is refused with its place, for example `settings.approvals[0].tools`.

## What you see

The page's "Needs you" shows "Waiting for your approval": the tool, the page's address (without
its query), what the call will do (the element, by its role and name, or where a navigation goes,
and that it has a query), the client that calls, the rule that holds it and how long the call still
waits. The buttons are Show the page, Approve, and Refuse; you may type a reason first and it goes
to the agent. The answers name the card they are for, so a stale Approve of a call that gave up
never approves the agent's retry. They are `POST /api/v1/sessions/{id}/approval/approve` and
`.../refuse`, with `{"id": "a_…"}` (and for a refusal `"reason"`). The session's log keeps each
decision, with who made it and the reason.

## What the agent gets

- Approved: the call acts and answers as it always does, provided the page is still the one you
  approved; if it moved while the call waited, the call ends: nothing was done, call again to ask again.
- Refused: an error that says the owner refused, with your reason or "no reason given", and that
  nothing was done.
- No answer in time: an error that says the owner did not answer in N seconds and nothing was done;
  calling again asks again.
- When rules exist and the page's address or the rules cannot be read, the call is held back with an
  error that says so: it fails closed.

## Limits

- The call waits 20 seconds, or its `timeout` when that is longer (a tool's own `timeout`, as
  `browser_wait` has one, never shortens it), at most 40, counted from the start of the call, so that
  it answers before a client gives up (often at 60). A step of `browser_batch` waits no longer than
  the batch's time budget. When the wait ends the card is gone; an approval is never kept for a later
  call.
- The call keeps its session's turn while it waits: nothing else moves that page through the daemon.
  Other sessions go on.
- Approvals are in memory. A daemon that stops puts its sessions to sleep and the calls that waited end.
- Only the address of the top page is matched, not that of an iframe from another site. A navigation
  that the server redirects is held by the address that was asked for, not the one it ended on.
- The CDP door (a Playwright or Puppeteer client on `/api/v1/sessions/{id}/cdp`) is not held by
  rules.
- A rule that names only `browser_click` holds clicks. `browser_press` (Enter in a field),
  `browser_fill`, `browser_select` and `browser_evaluate` can do what a click does, and a page's own
  script acts without any call. For a site you want held, name `*`.
