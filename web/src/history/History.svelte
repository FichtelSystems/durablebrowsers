<script lang="ts">
  import { TextField } from '@fichtelsystems/ui/shared/form';
  import { PixelSkeleton } from '@fichtelsystems/ui/shared/pixel';
  import { onMount } from 'svelte';
  import { useDaemon } from '../context.ts';
  import type { UsedProject } from '../daemon/types.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import { PastList } from './past.svelte.ts';
  import PastRow from './PastRow.svelte';
  import Session from './Session.svelte';

  let { session }: { session: string | null } = $props();

  const daemon = useDaemon();
  const list = new PastList(daemon.history);
  let projects = $state.raw<UsedProject[]>([]);
  let project = $state<string | null>(null);
  let words = $state('');
  let find = $state('');
  let scroller = $state<HTMLElement>();
  /** The list is read once it is looked at, and stays as it is behind a session. */
  // svelte-ignore state_referenced_locally
  let wanted = $state(session === null);
  const byId = $derived(new Map(projects.map((one) => [one.id, one])));

  let was: string | null = null;
  $effect(() => {
    if (session === null) wanted = true;
    // Back from a session, the keyboard stands on its row again.
    if (session === null && was !== null) scroller?.querySelector<HTMLElement>(`a[href$="/${encodeURIComponent(was)}"]`)?.focus({ preventScroll: true });
    was = session;
  });

  $effect(() => {
    const typed = words.trim();
    const timer = setTimeout(() => (find = typed), 200);
    return () => clearTimeout(timer);
  });

  $effect(() => {
    if (!wanted) return;
    scroller?.scrollTo(0, 0);
    void list.open({ project, find });
  });

  const names = () =>
    daemon.history.projects().then(
      (found) => (projects = found),
      () => {},
    );
  onMount(() => void names());

  // What could not be read is read when the daemon is back.
  $effect(() => {
    if (daemon.link !== 'open' || list.state !== 'failed') return;
    void names();
    void list.open({ project, find });
  });

  function atEnd(element: HTMLElement) {
    const seen = new IntersectionObserver((entries) => entries.some((entry) => entry.isIntersecting) && void list.further(), { root: scroller, rootMargin: '900px' });
    seen.observe(element);
    return () => seen.disconnect();
  }
</script>

<div class={["history", { behind: session !== null }]} inert={session !== null} bind:this={scroller}>
  <div class="column">
    <h1 class="ui-sr-only">History</h1>
    <div class="narrow">
      <TextField type="search" label="Find in titles, addresses and steps" labelHidden placeholder="Find in titles, addresses and steps" clearable bind:value={words} />
      <div class="projects ui-fade-across" role="group" aria-label="Only one project">
        {#each projects as one (one.id)}
          <button type="button" aria-pressed={project === one.id} onclick={() => (project = project === one.id ? null : one.id)}><ProjectName project={one} /></button>
        {/each}
      </div>
    </div>

    {#each list.days as day (day.name)}
      <section aria-label={day.name}>
        <h2>{day.name}</h2>
        <ul>
          {#each day.sessions as past (past.id)}
            <li><PastRow {past} project={past.project ? (byId.get(past.project) ?? daemon.projects.get(past.project)) : null} /></li>
          {/each}
        </ul>
      </section>
    {/each}

    {#if list.state === 'failed'}
      <p class="said">The history cannot be read while the daemon does not answer.</p>
    {:else if list.sessions.length === 0 && list.state === 'ready'}
      <p class="said">{find || project ? 'Nothing was found.' : 'What agents do in their browsers is kept here.'}</p>
    {:else if list.sessions.length === 0}
      <PixelSkeleton shape="rows" rows={6} delay={300} />
    {/if}
    {#if list.more}
      {#key list.sessions.length}<div class="end" {@attach atEnd}></div>{/key}
    {/if}
  </div>
</div>
{#if session !== null}
  {#key session}<Session id={session} project={(id) => byId.get(id) ?? daemon.projects.get(id)} />{/key}
{/if}

<style>
  .history {
    position: absolute;
    inset: 0;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--line-strong) transparent;
    scrollbar-gutter: stable;
  }

  .behind {
    visibility: hidden;
  }

  .column {
    max-width: 1200px;
    margin: 0 auto;
    padding: 0 16px 48px;
  }

  .narrow {
    display: grid;
    grid-template-columns: 340px minmax(0, 1fr);
    gap: 16px;
    align-items: center;
    padding: 16px 0 8px;
  }

  .projects {
    display: flex;
    gap: 4px;
    overflow-x: auto;
    scrollbar-width: none;

    --scrollbar-room: 0px;
  }

  .projects button {
    flex: none;
    height: 32px;
    padding: 0 10px;
    border: 1px solid transparent;
    background: none;
    color: var(--ink-muted);
    font: var(--text-md) / 30px var(--font-sans);
    cursor: pointer;
  }

  .projects button:hover {
    color: var(--ink);
  }

  .projects button:focus-visible {
    outline-offset: -2px;
  }

  .projects button[aria-pressed='true'] {
    border-color: var(--ink);
    color: var(--ink);
  }

  h2 {
    position: sticky;
    z-index: 1;
    top: 0;
    margin: 0;
    padding: 18px 0 8px;
    border-bottom: 1px solid var(--line);
    background: var(--page);
    font-size: var(--text-md);
    font-weight: 600;
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .said {
    margin: 32px 0;
    color: var(--ink-muted);
  }

  .end {
    height: 72px;
  }
</style>
