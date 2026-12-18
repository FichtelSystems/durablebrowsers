<script lang="ts">
  import { ApiError, type Client } from '../lib/client';
  import type { Counts, Key, Workspace } from '../lib/types';
  import { ago, routeHash } from '../lib/view';
  import { deleteWords } from '../lib/workspaces';
  import Badge from './Badge.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';

  let {
    client,
    workspaces,
    counts,
    keys,
    current,
    now,
    adding = $bindable(false),
    onchoose,
  }: {
    client: Client;
    workspaces: Workspace[];
    counts: Counts['workspaces'];
    keys: Key[];
    current: string;
    now: number;
    adding?: boolean;
    onchoose: (id: string) => void;
  } = $props();

  let newName = $state('');
  let renaming = $state('');
  let rename = $state('');
  let busy = $state('');
  let error = $state('');

  async function run(id: string, f: () => Promise<unknown>): Promise<boolean> {
    busy = id;
    error = '';
    try {
      await f();
      return true;
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
      return false;
    } finally {
      busy = '';
    }
  }

  async function create(e: SubmitEvent) {
    e.preventDefault();
    const name = newName.trim();
    if (!name) return;
    let made: Workspace | null = null;
    if (await run('new', async () => (made = await client.createWorkspace(name)))) {
      newName = '';
      adding = false;
      if (made) onchoose((made as Workspace).id);
    }
  }

  async function saveName(e: SubmitEvent, ws: Workspace) {
    e.preventDefault();
    const name = rename.trim();
    if (!name || name === ws.name) return void (renaming = '');
    if (await run(ws.id, () => client.renameWorkspace(ws.id, name))) renaming = '';
  }

  function remove(ws: Workspace) {
    const n = keys.filter((k) => k.workspaceId === ws.id).length;
    if (!confirm(deleteWords(ws, counts[ws.id]?.sessions ?? 0, n))) return;
    void run(ws.id, () => client.deleteWorkspace(ws.id));
  }
</script>

<Page>
  <PageHead title="Workspaces" sub="Each holds its own sessions, profiles, keys and settings. Live shows every one; the views of one workspace show the one chosen beside their tabs.">
    {#snippet actions()}
      {#if !adding}<button class="btn primary" onclick={() => (adding = true)}><Icon name="plus" size={14} />New workspace</button>{/if}
    {/snippet}
  </PageHead>
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if adding}
    <form class="new card" onsubmit={create}>
      <span class="form-title"><Icon name="plus" size={14} />New workspace</span>
      <!-- svelte-ignore a11y_autofocus -->
      <input class="field" placeholder="Its name, e.g. shop" bind:value={newName} aria-label="Name of the workspace" autofocus onkeydown={(e) => e.key === 'Escape' && (adding = false)} />
      <span class="grow"></span>
      <button type="button" class="btn quiet" onclick={() => ((adding = false), (newName = ''))}>Cancel</button>
      <button class="btn primary" disabled={busy === 'new' || !newName.trim()}>Create the workspace</button>
    </form>
  {/if}

  <List box height="70vh">
    <table class="table">
      <thead>
        <tr><th>Workspace</th><th>Sessions</th><th>Keys</th><th>Created</th><th></th></tr>
      </thead>
      <tbody>
        {#each workspaces as ws (ws.id)}
          {@const c = counts[ws.id]}
          {@const n = keys.filter((k) => k.workspaceId === ws.id).length}
          <tr class:on={ws.id === current}>
            <td>
              {#if renaming === ws.id}
                <form class="rename" onsubmit={(e) => saveName(e, ws)}>
                  <!-- svelte-ignore a11y_autofocus -->
                  <input class="field" bind:value={rename} aria-label="New name of {ws.name}" autofocus onkeydown={(e) => e.key === 'Escape' && (renaming = '')} />
                  <button class="btn sm primary" disabled={busy === ws.id || !rename.trim()}>Save</button>
                  <button type="button" class="btn sm quiet" onclick={() => (renaming = '')}>Cancel</button>
                </form>
              {:else}
                <div class="name">
                  <span class="avatar" aria-hidden="true">{ws.name.slice(0, 1).toUpperCase()}</span>
                  <strong class="ellipsis">{ws.name}</strong>
                  {#if ws.id === current}<span class="chip">shown</span>{/if}
                  {#if ws.managedBy}<span class="chip" title="Made by the app {ws.managedBy.name}, within its limits">app {ws.managedBy.name}</span>{/if}
                  <span class="mono muted id">{ws.id}</span>
                </div>
              {/if}
            </td>
            <td class="muted">
              <span class="num">{c?.sessions ?? 0}{#if c?.failed}<Badge count={c.failed} tone="bad" title="{c.failed} failed" />{/if}</span>
            </td>
            <td class="muted">{n}</td>
            <td class="muted">{ago(ws.createdAt, now)}</td>
            <td class="act">
              <a class="btn sm" href={routeHash({ view: 'live' })} onclick={() => onchoose(ws.id)} title="Choose it and show its live sessions"><Icon name="overview" size={13} />Live</a>
              <a class="btn quiet sm" href={routeHash({ view: 'keys' })} onclick={() => onchoose(ws.id)}><Icon name="key" size={13} />Keys</a>
              <a class="btn quiet sm" href={routeHash({ view: 'connect' })} onclick={() => onchoose(ws.id)}><Icon name="plug" size={13} />Connect</a>
              <button class="btn quiet sm" disabled={busy === ws.id} onclick={() => ((renaming = ws.id), (rename = ws.name))}><Icon name="edit" size={13} />Rename</button>
              <button
                class="btn quiet icon sm del"
                disabled={busy === ws.id || workspaces.length === 1}
                onclick={() => remove(ws)}
                title={workspaces.length === 1 ? 'The last workspace is kept' : 'Delete the workspace'}
                aria-label="Delete {ws.name}"><Icon name="trash" size={13} /></button
              >
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </List>
</Page>

<style>
  .new {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px;
    margin-bottom: 18px;
    padding: 12px 14px;
  }

  .new .field {
    flex: 0 1 280px;
  }

  .form-title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
  }

  .grow {
    flex: 1;
  }

  .name,
  .rename,
  .num {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .rename .field {
    width: 220px;
  }

  .id {
    font-size: 11px;
  }

  tr.on td {
    background: color-mix(in srgb, var(--surface-2) 60%, transparent);
  }

  .avatar {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 22px;
    height: 22px;
    border: 1px solid var(--border-strong);
    border-radius: 6px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: 11px;
    font-weight: 600;
  }

  tr.on .avatar {
    border-color: var(--text-3);
    background: var(--text);
    color: var(--bg);
  }

  .act {
    text-align: right;
    white-space: nowrap;
  }

  .act :global(.btn) {
    margin-left: 4px;
  }

  .del:hover:not(:disabled) {
    color: var(--failed);
  }
</style>
