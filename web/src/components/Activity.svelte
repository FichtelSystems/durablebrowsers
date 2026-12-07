<script lang="ts">
  import { untrack } from 'svelte';
  import Empty from './Empty.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import type { Client } from '../lib/client';
  import { Feed, eventRow, newestEvent, projectsOf } from '../lib/activity';
  import { sessionLabel } from '../lib/shell';
  import type { Event, EventScope, State, Workspace } from '../lib/types';
  import { routeHash } from '../lib/view';

  let { client, workspace, snapshot, kind, id }: { client: Client; workspace: Workspace; snapshot: State; kind: EventScope['kind']; id: string } = $props();

  const scope = $derived<EventScope>({ kind, id });

  let events = $state.raw<Event[]>([]);
  let loaded = $state(false);
  let error = $state('');
  let feed = $state.raw<Feed | null>(null);

  $effect(() => {
    const f = new Feed(client, { kind: scope.kind, id: scope.id }, () => {
      events = f.events;
      loaded = f.loaded;
      error = f.error;
    });
    events = [];
    loaded = false;
    error = '';
    feed = f;
    void f.start();
    return () => f.dispose();
  });

  const newest = $derived(newestEvent(snapshot, scope));
  $effect(() => {
    void newest;
    untrack(() => void feed?.head());
  });

  const projects = $derived(projectsOf(snapshot, workspace.id));
  const session = $derived(scope.kind === 'session' ? snapshot.sessions.find((s) => s.id === scope.id) : undefined);
  const title = $derived(
    scope.kind === 'session'
      ? session
        ? sessionLabel(session)
        : scope.id
      : scope.kind === 'project'
        ? (projects.find((p) => p.id === scope.id)?.name ?? scope.id)
        : workspace.name,
  );
</script>

<Page column>
  <PageHead title="Activity" sub="{scope.kind === 'workspace' ? 'workspace' : scope.kind} · {title}">
    {#snippet actions()}
      <nav class="scopes" aria-label="Whose activity">
        <a class="scope" class:on={scope.kind === 'workspace'} href={routeHash({ view: 'activity', scope: 'workspace', id: '' })}>{workspace.name}</a>
        {#each projects as p (p.id)}
          <a class="scope" class:on={scope.kind === 'project' && scope.id === p.id} href={routeHash({ view: 'activity', scope: 'project', id: p.id })} title={p.path}>{p.name}</a>
        {/each}
        {#if session}
          <a class="scope on" href={routeHash({ view: 'activity', scope: 'session', id: session.id })}>{title}</a>
        {/if}
      </nav>
    {/snippet}
  </PageHead>

  {#if error}
    <Note bad>{error}</Note>
  {/if}
  {#if !loaded}
    <Spinner label="Reading the log" />
  {:else if events.length === 0 && !error}
    <Empty icon="activity" title="Nothing here yet">Every call and step of a session lands in this list, newest first, as it happens.</Empty>
  {:else}
    <div class="cols caps" aria-hidden="true">
      <span class="time">Time</span>
      <span class="who">Who</span>
      <span class="what">Call</span>
      <span class="num">Took</span>
      <span class="num">Size</span>
    </div>
    <List label="Activity" count={events.length} first={events[0]?.id ?? ''} height="calc(100vh - 160px)" onnearend={() => void feed?.more()}>
      {#snippet row(i)}
        {@const r = eventRow(events[i])}
        <div class="line" class:step={r.kind !== 'call'}>
          <span class="time mono muted" title={r.title}>{r.time}</span>
          <span class="who ellipsis" title={r.who}>{r.who}</span>
          <span class="what mono ellipsis" title="{r.what} {r.args}">
            <strong>{r.what}</strong>
            {r.args}
            {#if r.origin}<span class="muted">{r.origin}</span>{/if}
          </span>
          {#if r.reason}
            <StateDot state="failed" label={r.reason} />
          {/if}
          <span class="num mono muted">{r.took}</span>
          <span class="num mono muted">{r.size}</span>
        </div>
      {/snippet}
    </List>
  {/if}
</Page>

<style>
  .scopes {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    justify-content: flex-end;
  }

  .scope {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 0 11px;
    border: 1px solid var(--border);
    border-radius: 13px;
    color: var(--text-2);
    font-size: 12px;
    font-weight: 500;
    text-decoration: none;
  }

  .scope:hover {
    border-color: var(--border-strong);
    color: var(--text);
  }

  .scope.on {
    border-color: var(--text-2);
    background: var(--surface-3);
    color: var(--text);
  }

  .cols {
    display: flex;
    gap: 12px;
    padding: 0 13px 6px;
  }

  .line {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 100%;
    padding: 0 12px;
    font-size: 12px;
    white-space: nowrap;
  }

  .line:hover {
    background: var(--surface-2);
  }

  .step {
    background: color-mix(in srgb, var(--surface-2) 55%, transparent);
  }

  .step .what strong {
    font-weight: 500;
    color: var(--text-2);
  }

  .time {
    flex: none;
    width: 62px;
  }

  .who {
    flex: 0 0 210px;
    overflow: hidden;
    color: var(--text-2);
    text-overflow: ellipsis;
  }

  .what {
    flex: 1;
    min-width: 0;
    color: var(--text-3);
  }

  .what strong {
    margin-right: 4px;
    color: var(--text);
    font-weight: 600;
  }

  .num {
    flex: none;
    width: 58px;
    text-align: right;
  }
</style>
