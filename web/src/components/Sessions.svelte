<script lang="ts">
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import StateDot from './StateDot.svelte';
  import Tile from './Tile.svelte';
  import { ApiError, type Client } from '../lib/client';
  import { sizeText } from '../lib/profiles';
  import type { Session, Workspace } from '../lib/types';
  import { routeHash } from '../lib/view';

  let {
    client,
    workspace,
    sessions,
    limits,
    now,
    every = null,
    wsName = () => '',
  }: {
    client: Client;
    workspace: Workspace;
    sessions: Session[];
    limits: { live: number; maxLive: number; memory?: number; memoryBudget?: number };
    now: number;
    // On All workspaces: every workspace, to choose where a session opens; workspace is the last one chosen.
    every?: Workspace[] | null;
    wsName?: (s: Session) => string;
  } = $props();

  let into = $state('');
  const target = $derived(every?.some((w) => w.id === into) ? into : workspace.id);

  const pressure = $derived(limits.memory && limits.memoryBudget ? limits.memory / limits.memoryBudget : 0);
  const states = $derived(
    (['live', 'starting', 'hibernated', 'failed'] as const)
      .map((state) => ({ state, n: sessions.filter((s) => s.state === state).length }))
      .filter((x) => x.n > 0),
  );
  const words: Record<string, string> = { live: 'live', starting: 'starting', hibernated: 'asleep', failed: 'failed' };

  let profile = $state('');
  let url = $state('');
  let busy = $state(false);
  let error = $state('');

  async function open(e: SubmitEvent) {
    e.preventDefault();
    busy = true;
    error = '';
    try {
      const s = await client.openSession(target, { profile: profile.trim() || undefined, url: url.trim() || undefined });
      profile = '';
      url = '';
      location.hash = routeHash({ view: 'session', id: s.id });
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    } finally {
      busy = false;
    }
  }
</script>

<Page>
  <PageHead title="Overview" sub="{every ? 'All workspaces' : workspace.name} · {sessions.length} {sessions.length === 1 ? 'session' : 'sessions'} · {limits.live} of {limits.maxLive} browsers of the daemon in use{limits.memory ? ` · ${sizeText(limits.memory)}${limits.memoryBudget ? ` of ${sizeText(limits.memoryBudget)}` : ''}` : ''}">
    {#if states.length}
      <div class="states">
        {#each states as x (x.state)}
          <span class="chip"><StateDot state={x.state} word={false} />{x.n} {words[x.state]}</span>
        {/each}
      </div>
    {/if}
    {#snippet actions()}
      <form class="open" onsubmit={open}>
        {#if every}
          <select class="field" aria-label="Workspace to open it in" title="The workspace the session opens in" value={target} onchange={(e) => (into = e.currentTarget.value)}>
            {#each every as w (w.id)}<option value={w.id}>{w.name}</option>{/each}
          </select>
        {/if}
        <label class="in">
          <Icon name="profile" size={13} />
          <input placeholder="Profile (keeps logins)" bind:value={profile} aria-label="Profile" />
        </label>
        <label class="in url">
          <Icon name="globe" size={13} />
          <input placeholder="Address" bind:value={url} aria-label="Address" spellcheck="false" />
        </label>
        <button class="btn primary" disabled={busy}><Icon name="plus" size={14} />Open a session</button>
      </form>
    {/snippet}
  </PageHead>
  {#if error}
    <Note bad>{error}</Note>
  {/if}
  {#if pressure >= 0.9}
    <Note bad={pressure > 1}>
      Memory is at {Math.round(pressure * 100)}% of its budget. Above it the idle sessions used longest ago are put to sleep; their next call wakes them.
    </Note>
  {/if}
  {#if sessions.length === 0}
    <Empty icon="browser" title={every ? 'No session in any workspace' : 'No session in this workspace'}>
      An agent with one of its keys opens one with its first <span class="mono">browser_navigate</span>. Or open one yourself above.
      {#snippet actions()}
        <a class="btn" href={routeHash({ view: 'connect' })}><Icon name="plug" size={14} />Connect a client</a>
      {/snippet}
    </Empty>
  {:else}
    <List grid>
      {#each sessions as session (session.id)}
        <Tile {client} {session} {now} wsName={wsName(session)} />
      {/each}
    </List>
  {/if}
</Page>

<style>
  .states {
    display: flex;
    gap: 6px;
    align-self: flex-start;
    margin-top: 4px;
  }

  .open {
    display: flex;
    gap: 6px;
  }

  .in {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 190px;
    height: var(--ctl);
    padding: 0 9px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-sm);
    background: var(--bg);
    color: var(--text-3);
  }

  .in.url {
    width: 250px;
  }

  .in:focus-within {
    border-color: var(--focus);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--focus) 25%, transparent);
  }

  .in input {
    flex: 1;
    min-width: 0;
    height: 100%;
    padding: 0;
    border: 0;
    background: none;
    color: var(--text);
    font: inherit;
    outline: none;
  }

  .in input::placeholder {
    color: var(--text-3);
  }
</style>
