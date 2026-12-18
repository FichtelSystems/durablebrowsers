<script lang="ts">
  // Every live and starting session as a tile, arranged by their count; asleep ones folded under it.
  // The arrangement is a class, never a style attribute: the page's policy refuses those.
  import { onMount, untrack } from 'svelte';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import StateDot from './StateDot.svelte';
  import ProjectPill from './ProjectPill.svelte';
  import Tile from './Tile.svelte';
  import WorkspaceChip from './WorkspaceChip.svelte';
  import type { Client } from '../lib/client';
  import type { Group } from '../lib/projects';
  import { arrangement, asleepSessions, liveMembers, needsBySession, sessionLabel } from '../lib/shell';
  import type { NeedsYou, Session } from '../lib/types';
  import { ago, routeHash } from '../lib/view';

  let {
    client,
    sessions,
    filter = () => true,
    scope = '',
    needs,
    now,
    busy = false,
    setUp = true,
    wsName = () => '',
    groupOf = () => undefined,
    top = 0,
    onscrolled,
    onproject,
    onnew,
    onwake,
  }: {
    client: Client;
    sessions: Session[];
    filter?: (s: Session) => boolean;
    // The name of the project chosen, '' on All: an empty grid then says that nothing of it runs.
    scope?: string;
    needs: NeedsYou;
    now: number;
    busy?: boolean;
    // False while no client has a key: the empty grid offers Connect.
    setUp?: boolean;
    wsName?: (s: Session) => string;
    // The project a tile names, as a control that chooses it; none when one is chosen already.
    groupOf?: (s: Session) => Group | undefined;
    top?: number;
    onscrolled?: (top: number) => void;
    onproject?: (key: string) => void;
    onnew: () => void;
    onwake: (id: string) => void;
  } = $props();

  const shown = $derived(sessions.filter((s) => filter(s)));
  const members = $derived(liveMembers(shown));
  const asleep = $derived(asleepSessions(shown));
  const arranged = $derived(arrangement(members.length));
  const asks = $derived(needsBySession(needs));

  const ASLEEP_ROWS = 50;
  let asleepOpen = $state(false);

  // Tiles there when the grid came are no arrivals, also those another project's filter hid: only a session
  // that starts later comes in moving.
  const before = new Set(untrack(() => liveMembers(sessions).map((s) => s.id)));

  let scroller: HTMLDivElement | undefined = $state();
  onMount(() => {
    if (scroller && top) scroller.scrollTop = top;
  });
</script>

<section class="livegrid" aria-label="Live sessions">
  <div class="scroll" class:below={asleep.length > 0} bind:this={scroller} onscroll={() => onscrolled?.(scroller?.scrollTop ?? 0)}>
    {#if arranged === 'none' && scope}
      <div class="empty">
        <Empty icon="moon" title="No browsers running in {scope}">
          {#if asleep.length}Its sessions sleep with their logins and page kept; a call of its agent wakes them, or Wake below.{:else}A session shows here, live, the moment one of its agents opens one.{/if}
          {#snippet actions()}
            <a class="btn" href={routeHash({ view: 'live' })}><Icon name="overview" size={14} />Show all</a>
          {/snippet}
        </Empty>
      </div>
    {:else if arranged === 'none'}
      <div class="empty">
        <Empty icon="browser" title="Ready for your agents">
          {#if setUp}
            A session shows here, live, the moment an agent opens one with its first <span class="mono">browser_navigate</span>.
          {:else}
            Connect Claude Code, Cursor or another client: its sessions show here, live, the moment it opens one.
          {/if}
          {#snippet actions()}
            {#if !setUp}<a class="btn primary" href={routeHash({ view: 'connect' })}><Icon name="plug" size={14} />Connect a client</a>{/if}
            <button class="btn" disabled={busy} onclick={onnew}><Icon name="plus" size={14} />Open one yourself</button>
          {/snippet}
        </Empty>
      </div>
    {:else}
      <div class="grid {arranged}" class:fill={arranged !== 'many'}>
        {#each members as session (session.id)}
          <Tile {client} {session} {now} need={asks.get(session.id)} wsName={wsName(session)} group={groupOf(session)} arrive={!before.has(session.id)} {onproject} />
        {/each}
      </div>
    {/if}

    {#if asleep.length}
      <details class="asleep" bind:open={asleepOpen}>
        <summary>
          <Icon name="next" size={13} />
          <Icon name="moon" size={13} />
          <span><b>{asleep.length}</b> asleep</span>
          <span class="muted">their logins and page are kept; a call wakes them</span>
        </summary>
        {#if asleepOpen}
          <ul>
            {#each asleep.slice(0, ASLEEP_ROWS) as s (s.id)}
              {@const g = groupOf(s)}
              <li>
                <StateDot state="hibernated" word={false} />
                <a class="ellipsis name" href={routeHash({ view: 'session', id: s.id })} title={s.url || s.id}>{sessionLabel(s)}</a>
                {#if g}<ProjectPill group={g} {onproject} />{/if}
                <WorkspaceChip name={wsName(s)} />
                {#if s.profile}<span class="chip" title="Profile: its logins are kept">{s.profile}</span>{/if}
                <span class="grow"></span>
                <span class="age">{ago(s.lastUsedAt, now)}</span>
                <button class="btn quiet sm" onclick={() => onwake(s.id)} title="Start its browser again, on its page with its logins"><Icon name="play" size={12} />Wake</button>
              </li>
            {/each}
          </ul>
          {#if asleep.length > ASLEEP_ROWS}
            <p class="more muted">and {asleep.length - ASLEEP_ROWS} more, used longer ago: <a href={routeHash({ view: 'profiles' })}>Profiles</a> wakes any of them.</p>
          {/if}
        {/if}
      </details>
    {/if}
  </div>
</section>

<style>
  .livegrid {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-height: 0;
  }

  b {
    color: var(--text);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }

  .grow {
    flex: 1;
  }

  .scroll {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-height: 0;
    padding: 12px;
    overflow: auto;
    scrollbar-gutter: stable;
    container-type: size;
    --below: 0px;
  }

  .scroll.below {
    --below: 46px;
  }

  .empty {
    display: flex;
    flex: 1;
    align-items: center;
    justify-content: center;
    min-height: 260px;
  }

  .grid {
    display: grid;
    flex: none;
    gap: 10px;
  }

  /* Up to six fill the view; the rows keep a height that can be read, and scroll below it. */
  .fill {
    min-height: calc(100% - var(--below));
  }

  .one {
    grid-template: minmax(240px, 1fr) / minmax(0, 1fr);
  }

  .two {
    grid-template: minmax(240px, 1fr) / repeat(2, minmax(0, 1fr));
  }

  .three {
    grid-template: repeat(2, minmax(200px, 1fr)) / minmax(0, 3fr) minmax(0, 2fr);
  }

  .three > :global(:first-child) {
    grid-row: span 2;
  }

  .four {
    grid-template: repeat(2, minmax(200px, 1fr)) / repeat(2, minmax(0, 1fr));
  }

  /* Two wide above three: no cell stays empty. */
  .five {
    grid-template: repeat(2, minmax(200px, 1fr)) / repeat(6, minmax(0, 1fr));
  }

  .five > :global(*) {
    grid-column: span 2;
  }

  .five > :global(:nth-child(-n + 2)) {
    grid-column: span 3;
  }

  .six {
    grid-template: repeat(2, minmax(200px, 1fr)) / repeat(3, minmax(0, 1fr));
  }

  /* More flow in columns of a width that can be read, at most four. */
  .many {
    grid-template-columns: repeat(auto-fill, minmax(max(300px, calc((100% - 30px) / 4)), 1fr));
  }

  .many > :global(.tile .picture) {
    aspect-ratio: 16 / 10;
  }

  .many > :global(.tile .picture),
  .fill > :global(.tile .picture) {
    min-height: 0;
  }

  /* Two side by side would be thin on a tall view: one above the other. */
  @container (aspect-ratio < 1.1) {
    .two {
      grid-template: repeat(2, minmax(200px, 1fr)) / minmax(0, 1fr);
    }
  }

  /* Five and six would be small on a narrow view: they flow in two columns. */
  @container (width < 1000px) {
    .five,
    .six {
      grid-template: none / repeat(2, minmax(0, 1fr));
      min-height: 0;
    }

    .five > :global(*),
    .five > :global(:nth-child(-n + 2)) {
      grid-column: auto;
    }

    .five > :global(.tile .picture),
    .six > :global(.tile .picture) {
      aspect-ratio: 16 / 10;
    }
  }

  @container (width < 700px) {
    .fill:not(.one) {
      grid-template: none / minmax(0, 1fr);
      min-height: 0;
    }

    .three > :global(:first-child) {
      grid-row: auto;
    }

    .fill:not(.one) > :global(.tile .picture) {
      aspect-ratio: 16 / 10;
    }
  }

  .asleep {
    flex: none;
    margin-top: 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }

  summary {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 12px;
    color: var(--text-2);
    font-size: 12.5px;
    list-style: none;
    cursor: pointer;
    user-select: none;
  }

  summary::-webkit-details-marker {
    display: none;
  }

  summary:hover {
    color: var(--text);
  }

  summary > :global(:first-child) {
    color: var(--text-3);
    transition: transform 0.15s;
  }

  .asleep[open] summary > :global(:first-child) {
    transform: rotate(90deg);
  }

  summary > :global(:nth-child(2)) {
    color: var(--hibernated);
  }

  summary .muted {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  ul {
    margin: 0;
    padding: 4px 0;
    border-top: 1px solid var(--border);
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 34px;
    padding: 0 8px 0 14px;
  }

  li:hover {
    background: var(--surface-2);
  }

  .name {
    flex: 0 1 auto;
    min-width: 0;
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }

  .name:hover {
    text-decoration: underline;
  }

  .age {
    flex: none;
    min-width: 72px;
    color: var(--text-3);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  .more {
    padding: 4px 14px 10px;
    font-size: 12px;
  }
</style>
