<script lang="ts">
  // One session in the live grid. The whole tile opens it enlarged (a link stretched over it); only the
  // project is a control of its own.
  import Icon from './Icon.svelte';
  import Live from './Live.svelte';
  import Shutter from './Shutter.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import WorkspaceChip from './WorkspaceChip.svelte';
  import { TILE_MAX } from '../lib/live';
  import type { Client } from '../lib/client';
  import type { Need } from '../lib/shell';
  import { sessionLabel } from '../lib/shell';
  import ProjectPill from './ProjectPill.svelte';
  import type { Group } from '../lib/projects';
  import type { Session } from '../lib/types';
  import { ago, lightWhy, routeHash } from '../lib/view';

  let {
    client,
    session,
    now,
    need,
    wsName = '',
    group,
    arrive = false,
    onproject,
  }: {
    client: Client;
    session: Session;
    now: number;
    need?: Need;
    wsName?: string;
    group?: Group;
    arrive?: boolean;
    onproject?: (key: string) => void;
  } = $props();

  const failed = $derived(!need && session.lastEvent?.kind === 'call' && session.lastEvent.failed);
  const who = $derived(session.client || session.agent || (session.keyId ? 'agent' : 'you'));
</script>

<article class="tile" class:asks={!!need} class:failed class:arrive aria-label={sessionLabel(session)}>
  <header class="head">
    <StateDot state={session.state} word={false} />
    {#if group}<ProjectPill {group} {onproject} />{/if}
    <a class="open ellipsis" href={routeHash({ view: 'session', id: session.id })} title="{session.title || session.url || session.id}: enlarge">
      {session.title || session.name || (session.state === 'starting' ? 'Starting…' : 'New tab')}
    </a>
    <WorkspaceChip name={wsName} />
    <span class="who ellipsis" title="Held by {who}">{who}</span>
  </header>

  <div class="picture">
    {#if session.state === 'live'}
      <Live {client} session={session.id} max={TILE_MAX} />
    {:else}
      <span class="still"><Spinner label="Starting" />Starting a browser</span>
    {/if}
    <Shutter event={session.lastEvent} />
  </div>

  <footer class="foot">
    {#if need}
      <Icon name={need.kind === 'approval' ? 'alert' : 'handoff'} size={12} />
      <span class="ellipsis what">{need.kind === 'approval' ? 'Waits for your approval:' : 'Asks you:'} {need.text}</span>
    {:else if failed}
      <Icon name="alert" size={12} />
      <span class="ellipsis what mono">{session.lastAction || session.lastEvent?.tool} failed</span>
    {:else}
      <span class="ellipsis what mono">{session.lastAction || 'no call yet'}</span>
    {/if}
    {#if session.light}<span class="light" title={lightWhy(session.light)}><Icon name="light" size={12} /></span>{/if}
    <span class="age">{ago(session.lastUsedAt, now)}</span>
  </footer>
</article>

<style>
  .tile {
    position: relative;
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    overflow: hidden;
    transition: border-color 0.15s;
  }

  .tile:hover {
    border-color: var(--border-strong);
  }

  .tile:has(.open:focus-visible) {
    outline: 2px solid var(--focus);
    outline-offset: 1px;
  }

  .tile.asks {
    border-color: color-mix(in srgb, var(--starting) 70%, transparent);
    box-shadow: 0 0 0 1px color-mix(in srgb, var(--starting) 30%, transparent);
  }

  .tile.failed {
    border-color: color-mix(in srgb, var(--failed) 50%, transparent);
  }

  @media (prefers-reduced-motion: no-preference) {
    .arrive {
      animation: arrive 0.28s cubic-bezier(0.2, 0.7, 0.2, 1);
    }
  }

  @keyframes arrive {
    from {
      opacity: 0;
      transform: scale(0.97);
    }
  }

  .head {
    display: flex;
    flex: none;
    align-items: center;
    gap: 8px;
    height: 34px;
    padding: 0 10px 0 11px;
    border-bottom: 1px solid var(--border);
  }

  .open {
    flex: 1;
    min-width: 0;
    color: var(--text);
    font-weight: 600;
    text-decoration: none;
    outline: none;
  }

  /* The link covers the tile, so that the picture opens it too. */
  .open::after {
    content: '';
    position: absolute;
    inset: 0;
  }

  .who {
    flex: 0 1 auto;
    max-width: 34%;
    color: var(--text-3);
    font-size: 12px;
  }

  .picture {
    position: relative;
    display: flex;
    flex: 1 1 auto;
    align-items: center;
    justify-content: center;
    min-height: 0;
    background: var(--bg);
  }

  .still {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-3);
    font-size: 12px;
  }

  .foot {
    display: flex;
    flex: none;
    align-items: center;
    gap: 7px;
    height: 28px;
    padding: 0 11px;
    border-top: 1px solid var(--border);
    color: var(--text-3);
    font-size: 11.5px;
  }

  .what {
    flex: 1;
    min-width: 0;
  }

  .foot .mono {
    font-size: 11.5px;
  }

  .asks .foot {
    background: color-mix(in srgb, var(--starting) 12%, var(--surface));
    color: var(--starting);
  }

  .failed .foot {
    color: var(--failed);
  }

  .light {
    position: relative;
    z-index: 1;
    display: inline-flex;
    flex: none;
  }

  .age {
    flex: none;
    min-width: 62px;
    font-variant-numeric: tabular-nums;
    text-align: right;
  }
</style>
