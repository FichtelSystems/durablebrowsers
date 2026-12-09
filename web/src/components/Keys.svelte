<script lang="ts">
  // A secret exists in this component's memory from the answer that made it (or rotated it) until the
  // box is closed, and nowhere else: not in storage, not in the address, not in a log.
  import { onMount } from 'svelte';
  import { ApiError, type Client } from '../lib/client';
  import type { AppLimits, Key, Tool, ToolSet, Workspace } from '../lib/types';
  import {
    choiceOf,
    endAt,
    endsText,
    graceText,
    limitsText,
    localInput,
    managedWorkspaces,
    noEnd,
    revokeWords,
    toolSetOf,
    toolsText,
    type EndChoice,
    type ToolChoice,
  } from '../lib/keys';
  import { daemonBase } from '../lib/connect';
  import { pasteLines, type PasteLine } from '../lib/paste';
  import { ago, routeHash } from '../lib/view';
  import CopyLine from './CopyLine.svelte';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import KeyEnd from './KeyEnd.svelte';
  import KeyTools from './KeyTools.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Segmented from './Segmented.svelte';

  let {
    client,
    workspace,
    keys,
    appKeys,
    workspaces,
    now,
  }: { client: Client; workspace: Workspace; keys: Key[]; appKeys: Key[]; workspaces: Workspace[]; now: number } = $props();

  let registry = $state<Tool[] | null>(null);
  onMount(() => {
    client.tools().then(
      (t) => (registry = t),
      () => {},
    );
  });

  let name = $state('');
  let role = $state<Key['role']>('control');
  let toolChoice = $state<ToolChoice>({ kind: 'core', picked: [] });
  let end = $state<EndChoice>(noEnd());
  let busy = $state(false);
  let error = $state('');
  let made = $state<{ name: string; secret: string; app: boolean; role: Key['role']; rotated: boolean } | null>(null);

  let appName = $state('');
  let appTools = $state<ToolChoice>({ kind: 'full', picked: [] });
  let appEnd = $state<EndChoice>(noEnd());
  let limit = $state({ maxWorkspaces: '', maxSessions: '', maxLive: '' });

  // The key being changed: its tools and end as edited, as they were (to send only what changed), and
  // the grace of a rotation.
  let editing = $state<string | null>(null);
  let editTools = $state<ToolChoice>({ kind: 'core', picked: [] });
  let editEnd = $state<EndChoice>(noEnd());
  let editFrom = '';
  let grace = $state('1h');

  let how = $state('Claude Code');
  const line = $derived<PasteLine | undefined>(
    made && !made.app && made.role === 'control'
      ? pasteLines({ origin: daemonBase(location.origin), name: made.name, secret: made.secret }).find((l) => l.label === how)
      : undefined,
  );

  const message = (err: unknown) => (err instanceof ApiError ? err.message : err instanceof Error ? err.message : String(err));

  async function create(e: SubmitEvent) {
    e.preventDefault();
    if (!name.trim()) return;
    const set = role === 'view' ? { tools: undefined } : toolSetOf(toolChoice);
    const at = endAt(end);
    if ('error' in set) return void (error = set.error);
    if ('error' in at) return void (error = at.error);
    busy = true;
    error = '';
    try {
      const out = await client.createKey(workspace.id, name.trim(), set.tools, { role, expiresAt: at.at || undefined });
      made = { name: out.key.name, secret: out.secret, app: false, role: out.key.role, rotated: false };
      name = '';
      end = noEnd();
    } catch (err) {
      error = message(err);
    } finally {
      busy = false;
    }
  }

  async function createApp(e: SubmitEvent) {
    e.preventDefault();
    if (!appName.trim()) return;
    const set = toolSetOf(appTools);
    const at = endAt(appEnd);
    if ('error' in set) return void (error = set.error);
    if ('error' in at) return void (error = at.error);
    busy = true;
    error = '';
    try {
      const limits: Partial<AppLimits> = {};
      for (const k of ['maxWorkspaces', 'maxSessions', 'maxLive'] as const) {
        const v = limit[k].trim();
        if (v === '') continue;
        const n = Number(v);
        if (!Number.isInteger(n) || n < 0) throw new Error(`${k}: a whole number, 0 or more`);
        limits[k] = n;
      }
      const out = await client.createAppKey(appName.trim(), limits, set.tools, at.at || undefined);
      made = { name: out.key.name, secret: out.secret, app: true, role: 'control', rotated: false };
      appName = '';
      appEnd = noEnd();
      limit = { maxWorkspaces: '', maxSessions: '', maxLive: '' };
    } catch (err) {
      error = message(err);
    } finally {
      busy = false;
    }
  }

  async function revokeApp(key: Key) {
    if (!confirm(revokeWords(key, managedWorkspaces({ workspaces }, key.id)))) return;
    try {
      await client.revokeKey(key.id);
    } catch (err) {
      error = message(err);
    }
  }

  async function revoke(key: Key) {
    if (!confirm(`Revoke the key "${key.name}"? Whatever uses it stops working at once.`)) return;
    try {
      await client.revokeKey(key.id);
    } catch (err) {
      error = message(err);
    }
  }

  function edit(key: Key) {
    if (editing === key.id) return void (editing = null);
    editing = key.id;
    editTools = choiceOf(key.tools);
    editEnd = key.expiresAt ? { ...noEnd(), mode: 'date', date: localInput(key.expiresAt) } : noEnd();
    editFrom = JSON.stringify([editTools, editEnd]);
    grace = '1h';
    error = '';
  }

  async function save(key: Key) {
    const patch: { tools?: ToolSet; expiresAt?: number } = {};
    const [fromTools, fromEnd] = JSON.parse(editFrom);
    if (key.role !== 'view' && JSON.stringify(editTools) !== JSON.stringify(fromTools)) {
      const set = toolSetOf(editTools);
      if ('error' in set) return void (error = set.error);
      patch.tools = set.tools;
    }
    if (JSON.stringify(editEnd) !== JSON.stringify(fromEnd)) {
      const at = endAt(editEnd);
      if ('error' in at) return void (error = at.error);
      patch.expiresAt = at.at;
    }
    if (Object.keys(patch).length === 0) return void (editing = null);
    try {
      await client.patchKey(key.id, patch);
      editing = null;
      error = '';
    } catch (err) {
      error = message(err);
    }
  }

  async function rotate(key: Key) {
    try {
      const out = await client.rotateKey(key.id, grace);
      made = { name: out.key.name, secret: out.secret, app: out.key.kind === 'app', role: out.key.role, rotated: true };
      editing = null;
      error = '';
    } catch (err) {
      error = message(err);
    }
  }
</script>

{#snippet editor(key: Key, cols: number)}
  <tr class="edit">
    <td colspan={cols}>
      <div class="editor">
        {#if key.role === 'view'}
          <span class="muted">A view key has no tool set.</span>
        {:else}
          <KeyTools bind:choice={editTools} {registry} />
        {/if}
        <KeyEnd bind:choice={editEnd} />
        <button class="btn primary" onclick={() => save(key)}>Save</button>
        <span class="rotate">
          <select class="field" bind:value={grace} aria-label="How long the old secret keeps working" title="After a rotation the old secret works for this long.">
            <option value="0s">old secret ends now</option>
            <option value="15m">old works 15 minutes</option>
            <option value="1h">old works 1 hour</option>
            <option value="24h">old works 24 hours</option>
            <option value="7d">old works 7 days</option>
          </select>
          <button class="btn" onclick={() => rotate(key)}><Icon name="restore" size={14} />Rotate the secret</button>
        </span>
      </div>
    </td>
  </tr>
{/snippet}

{#snippet named(key: Key, icon: 'key' | 'app')}
  <div class="name">
    <span class="avatar" aria-hidden="true"><Icon name={icon} size={13} /></span>
    <div class="names">
      <strong>{key.name}</strong>
      <span class="mono muted">{key.id}</span>
    </div>
  </div>
{/snippet}

<Page>
  <PageHead title="Keys" sub="{workspace.name} · a key lets a client use this workspace's browsers" />
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if made}
    <section class="made card">
      <div class="made-head">
        <span class="glyph"><Icon name="key" size={16} /></span>
        <div class="made-words">
          <strong>{made.rotated ? 'The new secret of' : 'The'} {made.app ? 'app key' : 'key'} "{made.name}"</strong>
          <span class="muted">{made.rotated ? 'Shown once. The old secret works for the grace you chose, then only this one does.' : 'Shown once. Copy it now: it cannot be read again.'}</span>
        </div>
        <button class="btn" onclick={() => (made = null)}><Icon name="check" size={14} />I have it</button>
      </div>
      {#if made.app}
        <p class="muted">The app makes its workspaces and their keys with it, within its limits, over the REST API (web/API.md).</p>
      {:else if made.role === 'view'}
        <p class="muted">A view key reads this workspace over the REST API as a bearer and has no MCP, so there are no lines for a client.</p>
      {/if}
      <div class="one">
        <span class="muted">Secret</span>
        <CopyLine text={made.secret} label="The secret" />
      </div>
      {#if made.role === 'control' && !made.app}
        <div class="one">
          <Segmented
            label="Line for"
            value={how}
            options={[
              { value: 'Claude Code', label: 'Claude Code' },
              { value: 'Claude Code (HTTP)', label: 'HTTP' },
              { value: 'Cursor', label: 'Cursor' },
            ]}
            onchange={(v) => (how = v)}
          />
          {#if line}
            <CopyLine text={line.text} label={line.label} wrap={line.label !== 'Cursor'} />
            {#if line.note}<span class="muted note">{line.note}</span>{/if}
          {/if}
          <a class="more" href={routeHash({ view: 'connect' })}><Icon name="plug" size={14} />Set it up from Connect</a>
        </div>
      {/if}
    </section>
  {/if}

  <form class="new card" onsubmit={create}>
    <span class="form-title"><Icon name="plus" size={14} />New key</span>
    <input class="field name" placeholder="What the key is for" bind:value={name} aria-label="Name of the key" />
    <select class="field" bind:value={role} aria-label="Role of the key" title="control: calls tools. view: reads the state, the log and the pictures, calls no tool and has no tool set.">
      <option value="control">control</option>
      <option value="view">view only</option>
    </select>
    {#if role === 'control'}
      <KeyTools bind:choice={toolChoice} {registry} />
    {/if}
    <KeyEnd bind:choice={end} />
    <span class="grow"></span>
    <button class="btn primary" disabled={busy || !name.trim()}>Create a key</button>
  </form>

  {#if keys.length === 0}
    <Empty icon="key" title="No key in this workspace yet" small>An MCP client or an app uses one to open browsers here. Make one above, or <a href={routeHash({ view: 'connect' })}>set up Claude Code from Connect</a>.</Empty>
  {:else}
    <List box height="60vh">
      <table class="table">
        <thead>
          <tr><th>Key</th><th>Role</th><th>Tools</th><th>Ends</th><th>Created</th><th>Last used</th><th></th></tr>
        </thead>
        <tbody>
          {#each keys as key (key.id)}
            <tr>
              <td>{@render named(key, 'key')}</td>
              <td><span class="chip">{key.role}</span></td>
              <td class="muted tools">{key.role === 'view' ? '-' : toolsText(key.tools)}</td>
              <td class="muted">
                {endsText(key.expiresAt, now)}
                {#if graceText(key.oldSecretUntil, now)}<br /><span class="note">{graceText(key.oldSecretUntil, now)}</span>{/if}
              </td>
              <td class="muted">{ago(key.createdAt, now)}</td>
              <td class="muted">{ago(key.lastUsedAt, now)}</td>
              <td class="act">
                <button class="btn quiet sm" onclick={() => edit(key)}><Icon name={editing === key.id ? 'x' : 'edit'} size={13} />{editing === key.id ? 'Close' : 'Change'}</button>
                <button class="btn quiet sm revoke" onclick={() => revoke(key)}>Revoke</button>
              </td>
            </tr>
            {#if editing === key.id}{@render editor(key, 7)}{/if}
          {/each}
        </tbody>
      </table>
    </List>
  {/if}

  <section class="apps">
    <PageHead title="App keys" sub="Every app of the daemon, with the workspaces it manages" />
    <form class="new card" onsubmit={createApp}>
      <span class="form-title"><Icon name="plus" size={14} />New app key</span>
      <input class="field name" placeholder="What the app is called" bind:value={appName} aria-label="Name of the app key" />
      <input class="field num" inputmode="numeric" placeholder="workspaces" bind:value={limit.maxWorkspaces} aria-label="Most workspaces of the app (empty: 20, 0: no cap)" title="Most workspaces of the app (empty: 20, 0: no cap)" />
      <input class="field num" inputmode="numeric" placeholder="sessions" bind:value={limit.maxSessions} aria-label="Most sessions of the app (empty: 30, 0: no cap)" title="Most sessions of the app (empty: 30, 0: no cap)" />
      <input class="field num" inputmode="numeric" placeholder="live" bind:value={limit.maxLive} aria-label="Most live browsers of the app (empty: 4, 0: no cap)" title="Most live browsers of the app (empty: 4, 0: no cap)" />
      <KeyTools bind:choice={appTools} {registry} />
      <KeyEnd bind:choice={appEnd} />
      <span class="grow"></span>
      <button class="btn primary" disabled={busy || !appName.trim()}>Create an app key</button>
    </form>
    {#if appKeys.length === 0}
      <Empty icon="app" title="No app key yet" small>An app key lets a program make workspaces of its own and their keys, within limits.</Empty>
    {:else}
      <List box height="40vh">
        <table class="table">
          <thead>
            <tr><th>App</th><th>Limits</th><th>Tools</th><th>Ends</th><th>Workspaces</th><th>Last used</th><th></th></tr>
          </thead>
          <tbody>
            {#each appKeys as key (key.id)}
              {@const managed = managedWorkspaces({ workspaces }, key.id)}
              <tr>
                <td>{@render named(key, 'app')}</td>
                <td class="muted">{limitsText(key.limits)}</td>
                <td class="muted tools">{toolsText(key.tools)}</td>
                <td class="muted">
                  {endsText(key.expiresAt, now)}
                  {#if graceText(key.oldSecretUntil, now)}<br /><span class="note">{graceText(key.oldSecretUntil, now)}</span>{/if}
                </td>
                <td class="muted">{managed.length ? managed.map((w) => w.name).join(', ') : '-'}</td>
                <td class="muted">{ago(key.lastUsedAt, now)}</td>
                <td class="act">
                  <button class="btn quiet sm" onclick={() => edit(key)}><Icon name={editing === key.id ? 'x' : 'edit'} size={13} />{editing === key.id ? 'Close' : 'Change'}</button>
                  <button class="btn quiet sm revoke" onclick={() => revokeApp(key)}>Revoke</button>
                </td>
              </tr>
              {#if editing === key.id}{@render editor(key, 7)}{/if}
            {/each}
          </tbody>
        </table>
      </List>
    {/if}
  </section>
</Page>

<style>
  .new {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 8px;
    margin-bottom: 14px;
    padding: 12px;
  }

  .form-title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: var(--ctl);
    padding-right: 6px;
    color: var(--text-2);
    font-weight: 600;
  }

  .grow {
    flex: 1;
  }

  .new .name {
    width: 220px;
  }

  .new .num {
    width: 96px;
  }

  .name {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .names {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }

  .names strong {
    font-weight: 600;
  }

  .names .mono {
    font-size: 11px;
  }

  .avatar {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 26px;
    border: 1px solid var(--border);
    border-radius: 6px;
    background: var(--surface-2);
    color: var(--text-2);
  }

  .tools {
    max-width: 280px;
  }

  .editor {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 8px;
    padding: 4px 0;
  }

  .edit td,
  .table tbody tr.edit:hover td {
    background: var(--surface-2);
  }

  .rotate {
    display: inline-flex;
    gap: 6px;
    margin-left: auto;
  }

  .revoke:hover:not(:disabled) {
    color: var(--failed);
  }

  .apps {
    margin-top: 36px;
  }

  .made {
    margin-bottom: 18px;
    padding: 16px;
    border-color: color-mix(in srgb, var(--live) 45%, var(--border));
  }

  .made-head {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 10px;
  }

  .made-words {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 2px;
  }

  .glyph {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 34px;
    height: 34px;
    border-radius: var(--radius);
    background: color-mix(in srgb, var(--live) 14%, transparent);
    color: var(--live);
  }

  .one {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 6px;
    margin-top: 10px;
  }

  .one > :global(.line) {
    align-self: stretch;
  }

  .more {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .note {
    color: var(--text-3);
    font-size: 12px;
  }

  .act {
    width: 1%;
    white-space: nowrap;
    text-align: right;
  }
</style>
