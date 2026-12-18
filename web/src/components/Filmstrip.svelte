<script lang="ts">
  // The grid's sessions beside an enlarged one: small live pictures, the one shown marked.
  import Live from './Live.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import { TILE_MAX } from '../lib/live';
  import type { Client } from '../lib/client';
  import type { Need } from '../lib/shell';
  import { sessionLabel } from '../lib/shell';
  import type { Session } from '../lib/types';
  import { routeHash } from '../lib/view';

  let { client, sessions, current, asks }: { client: Client; sessions: Session[]; current: string; asks: Map<string, Need> } = $props();
</script>

<nav class="strip" aria-label="The other live sessions">
  {#each sessions as s, i (s.id)}
    <a
      class="thumb"
      class:on={s.id === current}
      class:asks={asks.has(s.id)}
      href={routeHash({ view: 'session', id: s.id })}
      aria-current={s.id === current ? 'page' : undefined}
      title="{sessionLabel(s)}{i < 9 ? ` (${i + 1})` : ''}"
    >
      <span class="picture">
        {#if s.state === 'live'}<Live {client} session={s.id} max={TILE_MAX} />{:else}<Spinner label="Starting" />{/if}
      </span>
      <span class="label"><StateDot state={s.state} word={false} /><span class="ellipsis">{sessionLabel(s)}</span></span>
    </a>
  {/each}
</nav>

<style>
  .strip {
    display: flex;
    flex: none;
    gap: 8px;
    height: 124px;
    padding: 10px 12px;
    border-top: 1px solid var(--border);
    background: var(--bar);
    overflow-x: auto;
    overflow-y: hidden;
  }

  .thumb {
    display: flex;
    flex: none;
    flex-direction: column;
    width: 156px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
    text-decoration: none;
    overflow: hidden;
    transition: border-color 0.15s;
  }

  .thumb:hover {
    border-color: var(--border-strong);
    color: var(--text);
  }

  .thumb.asks {
    border-color: color-mix(in srgb, var(--starting) 70%, transparent);
  }

  .thumb.on {
    border-color: var(--text-2);
    color: var(--text);
  }

  .picture {
    display: flex;
    flex: 1;
    align-items: center;
    justify-content: center;
    min-height: 0;
    background: var(--bg);
    pointer-events: none;
  }

  .label {
    display: flex;
    flex: none;
    align-items: center;
    gap: 6px;
    height: 24px;
    padding: 0 8px;
    border-top: 1px solid var(--border);
    font-size: 11.5px;
  }

  .on .label {
    font-weight: 600;
  }
</style>
