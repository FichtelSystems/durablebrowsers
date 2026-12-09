<script lang="ts">
  // A cookie's value is read only when asked for, for one profile at a time, from the browser that runs
  // on it: nothing here starts a browser to read cookies.
  import { ApiError, type Client } from '../lib/client';
  import { actions, byUse, cloneName, cookiesBySite, expiryText, heldText, modeChange, sitesText, sizeText, standing } from '../lib/profiles';
  import { pinChoices, pinOf, runsOn } from '../lib/browsers';
  import type { Browsers, Profile, ProfileCookie, Session, Workspace } from '../lib/types';
  import { ago } from '../lib/view';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Segmented from './Segmented.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';

  let {
    client,
    workspace,
    sessions,
    now,
    onshow,
  }: { client: Client; workspace: Workspace; sessions: Session[]; now: number; onshow: (sessionId: string) => void } = $props();

  let list = $state<Profile[] | null>(null);
  // The builds a full profile may be pinned to; null while unread or from a daemon without the route.
  let browsers = $state<Browsers | null>(null);
  let trash = $state(false);
  let busy = $state('');
  let error = $state('');
  let exported = $state<{ file: string; workspaceId: string } | null>(null);
  // The one profile whose cookies are open; values only after the owner asked, and gone when the panel
  // closes.
  let panel = $state<{ id: string; values: boolean; cookies: ProfileCookie[]; total: number; error: string } | null>(null);

  const rows = $derived(byUse(list ?? []));
  const stamp = $derived(sessions.map((s) => `${s.id}:${s.state}`).join(' '));

  let wanted = 0;
  $effect(() => {
    void stamp;
    const ws = workspace.id;
    const mode = trash;
    const n = ++wanted;
    client.profiles(ws, mode).then(
      (l) => {
        if (n === wanted) {
          list = l;
          error = '';
        }
      },
      (e) => {
        if (n === wanted) error = say(e);
      },
    );
  });

  $effect(() => {
    void stamp;
    client.browsers().then(
      (b) => (browsers = b),
      () => (browsers = null),
    );
  });

  $effect(() => {
    void workspace.id;
    void trash;
    list = null;
    panel = null;
    exported = null;
  });

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  async function reload() {
    list = await client.profiles(workspace.id, trash);
  }

  async function run(id: string, what: () => Promise<unknown>) {
    busy = id;
    error = '';
    try {
      await what();
      await reload();
    } catch (e) {
      error = say(e);
    } finally {
      busy = '';
    }
  }

  async function open(p: Profile) {
    const held = standing(p, sessions);
    if (held.session && actions(p, sessions).open === 'show') return onshow(held.session.id);
    busy = p.id;
    error = '';
    try {
      const s = await client.openSession(workspace.id, { profile: p.name });
      // Opened to sign in: the owner types, which the default (only the agent) would not take.
      await client.setControl(s.id, 'both').catch(() => {});
      onshow(s.id);
    } catch (e) {
      error = say(e);
    } finally {
      busy = '';
    }
  }

  function clone(p: Profile) {
    const name = prompt(`Name of the copy of "${p.name}":`, cloneName(p.name, (list ?? []).map((x) => x.name)))?.trim();
    if (!name) return;
    void run(p.id, () => client.cloneProfile(p.id, name));
  }

  function reset(p: Profile) {
    if (!confirm(`Reset "${p.name}"? Every login, cookie and stored site data of it is deleted. Its name and settings stay.`)) return;
    void run(p.id, () => client.resetProfile(p.id));
  }

  // A light profile keeps its logins and site storage in a sealed file and runs as a tab of a shared
  // browser; a full one keeps a Chrome profile folder.
  function changeMode(p: Profile) {
    const m = modeChange(p, sessions);
    if (!confirm(m.ask)) return;
    void run(p.id, () => client.setProfileMode(p.id, m.to));
  }

  // A pin is a change of the profile's settings; a live session of it gets the new browser at its next call.
  function pin(p: Profile, version: string) {
    void run(p.id, async () => {
      await client.pinProfile(p.id, version || null);
      browsers = await client.browsers();
    });
  }

  function remove(p: Profile) {
    if (!confirm(`Delete "${p.name}"? It goes to the trash, where it can be restored until it is purged.`)) return;
    void run(p.id, () => client.deleteProfile(p.id));
  }

  async function exportIt(p: Profile) {
    exported = null;
    await run(p.id, async () => {
      exported = await client.exportProfile(p.id);
    });
  }

  async function cookies(p: Profile, values: boolean) {
    busy = p.id;
    error = '';
    try {
      const got = await client.profileCookies(p.id, values);
      panel = { id: p.id, values, cookies: got.cookies, total: got.total, error: '' };
    } catch (e) {
      panel = { id: p.id, values: false, cookies: [], total: 0, error: say(e) };
    } finally {
      busy = '';
    }
  }

  const toggleCookies = (p: Profile) => (panel?.id === p.id ? (panel = null) : void cookies(p, false));
  const ask = (p: Profile) => {
    if (confirm(`Show the values of the cookies of "${p.name}"? They are logins: anyone who sees them can sign in as you.`)) void cookies(p, true);
  };
</script>

<Page>
  <PageHead title="Profiles" sub="{workspace.name} · what is kept between sessions: logins, cookies, site data">
    {#snippet actions()}
      <Segmented
        label="Profiles or the trash"
        options={[
          { value: 'profiles', label: 'Profiles', icon: 'profile' },
          { value: 'trash', label: 'Trash', icon: 'trash' },
        ]}
        value={trash ? 'trash' : 'profiles'}
        onchange={(v) => (trash = v === 'trash')}
      />
    {/snippet}
  </PageHead>
  {#if error}
    <Note bad>{error}</Note>
  {/if}
  {#if exported}
    <Note>
      Saved as <span class="mono">{exported.file}</span> in the data folder, under <span class="mono">states/{exported.workspaceId}/</span>. It holds the profile's logins: keep it as you keep the profile. It is deleted after 7 days.
    </Note>
  {/if}

  {#if list === null}
    <Spinner label="Reading the profiles" />
  {:else if rows.length === 0}
    {#if trash}
      <Empty icon="trash" title="The trash is empty">A deleted profile waits here until the trash is emptied, and can be restored until then.</Empty>
    {:else}
      <Empty icon="profile" title="No profile yet">
        A profile keeps a browser's logins between sessions. An agent that opens one by name makes it: <span class="mono">browser_open {'{'}"profile": "gitlab"{'}'}</span>.
      </Empty>
    {/if}
  {:else}
    <List box height="70vh">
      <table class="table">
        <thead>
          <tr><th>Name</th><th>Mode</th><th>Runs on</th><th>Size</th><th>Last use</th><th>Sites with cookies</th><th>Held by</th><th></th></tr>
        </thead>
        <tbody>
          {#each rows as p (p.id)}
            {@const can = actions(p, sessions)}
            {@const held = standing(p, sessions).session}
            <tr>
              <td>
                <div class="name">
                  <span class="avatar" aria-hidden="true"><Icon name="profile" size={13} /></span>
                  <strong>{p.name}</strong>
                </div>
              </td>
              <td>
                <span class="chip" title={p.mode === 'light' ? 'Cookies, localStorage and IndexedDB in a sealed file; a tab of a shared browser. Not kept: service workers, the cache, permissions, history.' : 'A whole Chrome profile folder; a browser of its own'}>{p.mode}</span>
              </td>
              <td class="runs">
                {#if p.mode === 'full' && !trash && browsers}
                  <select class="field sm" aria-label="Browser of {p.name}" value={pinOf(p)} disabled={busy === p.id} onchange={(e) => pin(p, e.currentTarget.value)} title={runsOn(p, browsers)}>
                    {#each pinChoices(browsers.builds, p) as c (c.value)}<option value={c.value}>{c.label}</option>{/each}
                  </select>
                {:else}
                  <span class="muted" title={runsOn(p, browsers)}>{runsOn(p, browsers)}</span>
                {/if}
              </td>
              <td class="muted mono nowrap">{sizeText(p.sizeBytes)}</td>
              <td class="muted nowrap">{trash ? `trashed ${ago(p.trashedAt, now)}` : ago(p.lastUsedAt, now)}</td>
              <td class="muted sites" title={p.sites.join('\n')}>{can.cookies && p.sites.length === 0 ? 'running: see Cookies' : sitesText(p.sites)}</td>
              <td class="muted">
                <span class="held">{#if held}<StateDot state={held.state} word={false} />{/if}{heldText(p, sessions)}</span>
              </td>
              <td class="act">
                {#if trash}
                  <button class="btn sm" disabled={busy === p.id} onclick={() => run(p.id, () => client.restoreProfile(p.id))}><Icon name="restore" size={13} />Restore</button>
                {:else}
                  <button class="btn quiet sm" disabled={!can.cookies || busy === p.id} onclick={() => toggleCookies(p)} title={can.cookies ? 'Cookies of the running browser' : 'Cookies are read from a running browser: open the profile first'}><Icon name="cookie" size={13} />Cookies</button>
                  <button class="btn quiet sm" disabled={!can.export || busy === p.id} onclick={() => exportIt(p)} title={can.export ? 'Save its cookies as a file in the data folder' : 'Needs a running browser: open the profile first'}><Icon name="download" size={13} />Export</button>
                  <button class="btn quiet sm" disabled={busy === p.id} onclick={() => changeMode(p)} title={modeChange(p, sessions).ask}><Icon name="layers" size={13} />{modeChange(p, sessions).label}</button>
                  <button class="btn quiet sm" disabled={!can.clone || busy === p.id} onclick={() => clone(p)} title={can.clone ? 'A copy of it, signed in where it is' : 'A browser runs on it: close or hibernate its session first'}><Icon name="copy" size={13} />Clone</button>
                  <button class="btn quiet sm" disabled={!can.reset || busy === p.id} onclick={() => reset(p)} title={can.reset ? 'Delete its logins, cookies and site data' : 'A browser runs on it: close or hibernate its session first'}><Icon name="restore" size={13} />Reset</button>
                  <button class="btn quiet icon sm del" disabled={!can.remove || busy === p.id} onclick={() => remove(p)} title={can.remove ? 'Delete: to the trash' : 'A browser runs on it: close or hibernate its session first'} aria-label="Delete"><Icon name="trash" size={13} /></button>
                  <button class="btn sm" class:primary={can.open !== 'show'} disabled={busy === p.id} onclick={() => open(p)} title={can.open === 'show' ? 'A browser runs on it: show its session' : 'Start a session for you on it, and sign in by hand'}>
                    {#if can.open === 'show'}<Icon name="browser" size={13} />Show{:else}<Icon name="enter" size={13} />Open to log in{/if}
                  </button>
                {/if}
              </td>
            </tr>
            {#if panel?.id === p.id}
              <tr class="panel">
                <td colspan="8">
                  {#if panel.error}
                    <Note bad>{panel.error}</Note>
                  {:else}
                    <div class="bar">
                      <Icon name="cookie" size={14} />
                      <span class="muted">{panel.total} {panel.total === 1 ? 'cookie' : 'cookies'}{panel.total > panel.cookies.length ? `, the first ${panel.cookies.length}` : ''} of the running browser</span>
                      <span class="grow"></span>
                      {#if panel.values}
                        <button class="btn sm" onclick={() => cookies(p, false)}>Hide values</button>
                      {:else}
                        <button class="btn sm" onclick={() => ask(p)}><Icon name="eye" size={13} />Show values</button>
                      {/if}
                      <button class="btn quiet icon sm" onclick={() => (panel = null)} aria-label="Close the cookies" title="Close"><Icon name="x" size={14} /></button>
                    </div>
                    {#each cookiesBySite(panel.cookies) as group (group.site)}
                      <div class="site mono">{group.site}</div>
                      {#each group.cookies as c, i (`${c.domain}|${c.name}|${c.path}|${i}`)}
                        <div class="cookie">
                          <span class="mono">{c.name}</span>
                          <span class="muted">{c.path}</span>
                          <span class="muted">{expiryText(c, now)}{c.secure ? ' · secure' : ''}{c.httpOnly ? ' · httpOnly' : ''}</span>
                          {#if panel.values}<span class="mono value">{c.value ?? ''}</span>{/if}
                        </div>
                      {/each}
                    {/each}
                  {/if}
                </td>
              </tr>
            {/if}
          {/each}
        </tbody>
      </table>
    </List>
  {/if}
</Page>

<style>
  .name {
    display: flex;
    align-items: center;
    gap: 9px;
  }

  .name strong {
    font-weight: 600;
  }

  .avatar {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 24px;
    height: 24px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface-2);
    color: var(--text-2);
  }

  .held {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }

  .nowrap {
    white-space: nowrap;
  }

  .act {
    width: 1%;
    text-align: right;
    white-space: nowrap;
  }

  .act .btn {
    margin-left: 2px;
  }

  .act .btn:last-child {
    margin-left: 8px;
  }

  .del:hover:not(:disabled) {
    color: var(--failed);
  }

  .runs {
    max-width: 240px;
  }

  .runs .muted {
    display: block;
  }

  .sites {
    max-width: 260px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .panel td,
  .table tbody tr.panel:hover td {
    background: var(--surface-2);
  }

  .bar {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 8px;
    color: var(--text-2);
  }

  .grow {
    flex: 1;
  }

  .site {
    margin-top: 10px;
    color: var(--text-2);
  }

  .cookie {
    display: grid;
    grid-template-columns: 200px 80px 180px 1fr;
    gap: 10px;
    padding: 3px 0 3px 12px;
  }

  .value {
    word-break: break-all;
  }
</style>
