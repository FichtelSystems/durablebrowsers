<script lang="ts">
  import { untrack } from 'svelte';
  import { ApiError, type Client } from '../lib/client';
  import type { ProjectDetail, ProjectSummary, Workspace } from '../lib/types';
  import { ago, routeHash, shortUrl } from '../lib/view';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import IconLink from './IconLink.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import SavedReplays from './SavedReplays.svelte';
  import Section from './Section.svelte';
  import SiteNotes from './SiteNotes.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import WorkflowTable from './WorkflowTable.svelte';

  let {
    client,
    workspace,
    now,
    id,
    onopen,
    onworkspace,
  }: { client: Client; workspace: Workspace; now: number; id: string; onopen: (id: string) => void; onworkspace?: (ws: string) => void } = $props();

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  let list = $state<ProjectSummary[] | null>(null);
  let detail = $state<ProjectDetail | null>(null);
  let error = $state('');

  let listRead = 0;
  let projectRead = 0;
  let shownWorkspace = untrack(() => workspace.id);
  // The workspace a project's detail asked for, so that changing to it does not close the project.
  let opening = '';

  $effect(() => {
    const ws = workspace.id;
    const mine = ++listRead;
    list = null;
    if (ws !== shownWorkspace) {
      shownWorkspace = ws;
      // A project opened from another workspace brought its own along: it stays open.
      if (untrack(() => id) && untrack(() => opening) !== ws) onopen('');
    }
    client
      .projects(ws)
      .then((l) => mine === listRead && ((list = l), (error = '')))
      .catch((e) => mine === listRead && (error = say(e)));
  });
  $effect(() => {
    const mine = ++projectRead;
    const ws = workspace.id;
    detail = null;
    if (!id) return;
    error = '';
    client
      .project(id)
      .then((d) => {
        if (mine !== projectRead) return;
        if (d.project.workspace !== ws) {
          if (!onworkspace) return onopen('');
          opening = d.project.workspace;
          return onworkspace(d.project.workspace);
        }
        detail = d;
      })
      .catch((e) => mine === projectRead && ((detail = null), (error = say(e))));
  });
</script>

<Page>
  {#if id && detail}
    <PageHead title={detail.project.name} sub={detail.project.remote ? `${detail.project.path} · ${detail.project.remote}` : detail.project.path}>
      {#snippet actions()}
        <button class="btn quiet sm" onclick={() => onopen('')}><Icon name="enter" size={13} />All projects</button>
        <a class="btn quiet sm" href={routeHash({ view: 'live', project: detail!.project.id })}><Icon name="overview" size={13} />Live</a>
        <a class="btn quiet sm" href={routeHash({ view: 'activity', scope: 'project', id: detail!.project.id })}><Icon name="activity" size={13} />Activity</a>
      {/snippet}
    </PageHead>
  {:else}
    <PageHead title="Projects" sub="{workspace.name} · the folders clients work in, each with its sessions, workflows and notes" />
  {/if}
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if id}
    {#if !detail}
      {#if !error}<Spinner label="Reading the project" />{/if}
    {:else}
      <Section title="Sessions" count={detail.sessionList.length} about="those not closed first; a closed one stays until retention deletes it">
        {#if detail.sessionList.length}
          <List box height="44vh">
            <table class="table">
              <thead>
                <tr><th>Session</th><th>State</th><th>Page</th><th>Client</th><th>Profile</th><th>Last used</th></tr>
              </thead>
              <tbody>
                {#each detail.sessionList as s (s.id)}
                  <tr>
                    <td>
                      <IconLink href={s.state === 'closed' ? routeHash({ view: 'activity', scope: 'session', id: s.id }) : routeHash({ view: 'session', id: s.id })} icon="browser">
                        <span class="mono">{s.id}</span>
                      </IconLink>
                    </td>
                    <td><StateDot state={s.state} /></td>
                    <td class="page"><span class="ellipsis" title={s.url}>{s.title || shortUrl(s.url)}</span></td>
                    <td class="muted">{s.client || '—'}{s.agent ? ` · ${s.agent}` : ''}</td>
                    <td class="muted">{s.profile || 'none'}</td>
                    <td class="muted">{ago(s.lastUsedAt, now)}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </List>
        {:else}
          <Empty small icon="browser" title="No session">A session of a client in this folder shows here.</Empty>
        {/if}
      </Section>

      <Section title="Workflows" count={detail.workflowList.length} about="this project's own; those of every project are on each site">
        {#if detail.workflowList.length}
          <List box height="30vh"><WorkflowTable workflows={detail.workflowList} by="site" {now} /></List>
        {:else}
          <Empty small icon="workflow" title="No workflow of its own">A workflow saved with this project is offered to its agents first.</Empty>
        {/if}
      </Section>

      <Section title="Notes for its agents" count={detail.noteList.length} about="notes for this project alone; write and change them on the site">
        {#if detail.noteList.length}
          <SiteNotes notes={detail.noteList} {now} site />
        {:else}
          <Empty small icon="info" title="No note for this project">Open a site to write a note for this project's agents there.</Empty>
        {/if}
      </Section>

      <Section title="Saved replays" count={detail.replayList.length}>
        <SavedReplays replays={detail.replayList} {now} />
      </Section>
    {/if}
  {:else if list === null}
    {#if !error}<Spinner label="Reading the projects" />{/if}
  {:else if list.length === 0}
    <Empty icon="folder" title="No project yet">
      A project is made the first time a client says where it works: the stdio bridge sends its folder on its own, other clients the Durable-Project header.
      {#snippet actions()}
        <a class="btn" href={routeHash({ view: 'connect' })}><Icon name="plug" size={14} />Connect a client</a>
      {/snippet}
    </Empty>
  {:else}
    <List box height="70vh">
      <table class="table">
        <thead>
          <tr><th>Project</th><th>Path</th><th>Open</th><th>Sessions</th><th>Workflows</th><th>Notes</th><th>Last used</th></tr>
        </thead>
        <tbody>
          {#each list as p (p.id)}
            <tr>
              <td><IconLink href={routeHash({ view: 'projects', id: p.id })} icon="folder"><strong>{p.name}</strong></IconLink></td>
              <td class="muted mono path"><span class="ellipsis" title={p.path}>{p.path}</span></td>
              <td class="mono">{p.open}</td>
              <td class="muted mono">{p.sessions}</td>
              <td class="muted mono">{p.workflows}</td>
              <td class="muted mono">{p.notes}</td>
              <td class="muted">{ago(p.lastUsed, now)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </List>
  {/if}
</Page>

<style>
  .page,
  .path {
    max-width: 320px;
  }

  .page .ellipsis,
  .path .ellipsis {
    display: block;
  }
</style>
