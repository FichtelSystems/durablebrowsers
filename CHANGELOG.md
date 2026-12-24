# What changed

## 2.0.0

durablebrowsers is written anew, in Rust and Svelte. What agents have set up keeps working: the same tools, the
same keys, the same command lines. The logins, projects and the history of 1.x come along on the first start,
and 1.x finds its own data unchanged if you go back.

- **A window with two views.** Live shows every open browser at once, the most used the largest, and a click shows
  one over the others; History shows what each agent did, with a picture before and after each step. There are no
  menus, no settings and nothing that waits for you.
- **It repairs itself.** A browser that crashed, hung or did not start is replaced, with its pages and logins. An
  action that touched nothing is done again.
- **A new version is installed over the old one while agents work.** They see a slower call and no error. It does
  not look for new versions by itself.
- **Agents need less.** The console and the requests are recorded from the first page on, an error names the call
  that helps, and arguments are understood as agents write them.
- Only Chrome, or Chromium, as it is installed.

Gone: workspaces, app keys, roles, approvals and hand-off to a person (`browser_handoff`), webhooks, links to
watch, workflows (`browser_workflow`), Chrome for Testing.
