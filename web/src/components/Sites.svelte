<script lang="ts">
  import { untrack } from 'svelte';
  import { ApiError, type Client } from '../lib/client';
  import { SITE_NOTES_MAX, noteProblem } from '../lib/sites';
  import type { Pack, PackWorkflow, Profile, ProjectSummary, Site, SiteDetail, Workspace } from '../lib/types';
  import Empty from './Empty.svelte';
  import { routeHash } from '../lib/view';
  import Icon from './Icon.svelte';
  import IconLink from './IconLink.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import NoteField from './NoteField.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import SavedReplays from './SavedReplays.svelte';
  import Section from './Section.svelte';
  import SiteNotes from './SiteNotes.svelte';
  import SitePacks from './SitePacks.svelte';
  import Spinner from './Spinner.svelte';
  import WorkflowTable from './WorkflowTable.svelte';

  let { client, workspace, now, id, onopen }: { client: Client; workspace: Workspace; now: number; id: string; onopen: (site: string) => void } = $props();

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  let list = $state<Site[] | null>(null);
  let error = $state('');

  let listRead = 0;
  let siteRead = 0;

  async function reload() {
    const mine = ++listRead;
    try {
      const got = await client.sites(workspace.id);
      if (mine !== listRead) return;
      list = got;
      error = '';
    } catch (e) {
      if (mine === listRead) error = say(e);
    }
  }
  $effect(() => {
    void workspace.id;
    list = null;
    void reload();
  });

  let detail = $state<SiteDetail | null>(null);
  let profiles = $state<Profile[]>([]);
  let projects = $state<ProjectSummary[]>([]);
  let text = $state('');
  let project = $state('');
  let busy = $state(false);
  const problem = $derived(text ? noteProblem(text) : '');
  const full = $derived(!!detail && detail.noteList.length >= SITE_NOTES_MAX);

  async function open(site: string) {
    const mine = ++siteRead;
    const ws = workspace.id;
    error = '';
    try {
      const [d, ps, pj] = await Promise.all([client.site(ws, site), client.profiles(ws, false), client.projects(ws)]);
      if (mine !== siteRead) return;
      detail = d;
      profiles = ps;
      projects = pj;
    } catch (e) {
      if (mine !== siteRead) return;
      detail = null;
      error = say(e);
    }
  }
  $effect(() => {
    void workspace.id;
    if (id) {
      untrack(() => (detail = null));
      void open(id);
    } else {
      siteRead++;
      detail = null;
    }
  });

  async function act(fn: () => Promise<unknown>): Promise<boolean> {
    busy = true;
    error = '';
    try {
      await fn();
      if (detail) await open(detail.site);
      await reload();
      return true;
    } catch (e) {
      error = say(e);
      return false;
    } finally {
      busy = false;
    }
  }

  async function addNote(e: SubmitEvent) {
    e.preventDefault();
    if (!detail || problem || !text.trim()) return;
    const site = detail.site;
    if (await act(() => client.addSiteNote(workspace.id, site, text, project))) text = '';
  }
  const saveNote = (nid: string, t: string) => act(() => client.editSiteNote(nid, t));
  function deleteNote(nid: string) {
    if (confirm('Delete this note? Agents on the site no longer get it.')) void act(() => client.deleteSiteNote(nid));
  }
  async function setProfile(select: HTMLSelectElement) {
    if (!detail) return;
    const site = detail.site;
    const saved = detail.profile?.name ?? '';
    if (!(await act(() => client.setSiteProfile(workspace.id, site, select.value)))) select.value = saved;
  }
  const togglePack = (p: Pack, on: boolean) => void act(() => client.setPackOn(workspace.id, p.id, on));
  async function ownPackWorkflow(p: Pack, w: PackWorkflow) {
    let made = '';
    const done = await act(async () => {
      const d = await client.createWorkflow(workspace.id, {
        name: w.name, site: p.site, steps: w.steps, params: w.params, note: `from the pack ${p.id} v${p.version}`,
      });
      made = d.workflow.id;
    });
    if (done && made) location.hash = routeHash({ view: 'workflows', id: made });
  }
</script>

<Page>
  {#if id}
    <PageHead title={id} sub="{workspace.name} · what is saved for this site, and what agents are told there">
      {#snippet actions()}
        <button class="btn quiet sm" onclick={() => onopen('')}><Icon name="enter" size={13} />All sites</button>
      {/snippet}
    </PageHead>
  {:else}
    <PageHead title="Sites" sub="{workspace.name} · per website: its workflows and site packs, saved replays, notes for agents and the profile to use there" />
  {/if}
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if id}
    {#if !detail}
      {#if !error}<Spinner label="Reading the site" />{/if}
    {:else}
      <Section title="Notes for agents" count={detail.noteList.length} about="An agent gets these with its first answer on the site, as your words and never as the page's text.">
        {#if detail.noteList.length}
          <SiteNotes notes={detail.noteList} {now} onsave={saveNote} ondelete={deleteNote} />
        {/if}
        {#if full}
          <p class="muted after">A site has at most {SITE_NOTES_MAX} notes: delete one to write another.</p>
        {:else}
          <form class="add card" onsubmit={addNote}>
            <NoteField bind:value={text} label="A new note" placeholder="What agents should know here, in one line" />
            <select class="field" bind:value={project} aria-label="Who gets it">
              <option value="">every agent</option>
              {#each projects as p (p.id)}
                <option value={p.id}>agents in {p.name}</option>
              {/each}
            </select>
            <button class="btn primary sm" type="submit" disabled={busy || !text.trim() || !!problem}><Icon name="plus" size={13} />Add the note</button>
          </form>
          {#if problem}<p class="muted after">{problem}</p>{/if}
        {/if}
      </Section>

      <Section title="Profile to use there" about="An agent whose session is not on it is told its name when it arrives; nothing switches a session's profile.">
        <div class="profile card">
          <Icon name="profile" size={14} />
          <select class="field" value={detail.profile?.name ?? ''} disabled={busy} aria-label="The profile to use on {detail.site}" onchange={(e) => void setProfile(e.currentTarget)}>
            <option value="">none</option>
            {#each profiles as p (p.id)}
              <option value={p.name}>{p.name}</option>
            {/each}
            {#if detail.profile?.trashed}
              <option value={detail.profile.name} disabled>{detail.profile.name} (in the trash)</option>
            {/if}
          </select>
          {#if detail.profile?.trashed}
            <span class="chip">in the trash: agents are not pointed to it</span>
          {:else if detail.profile}
            <span class="muted">agents are told: browser_open {`{"profile": "${detail.profile.name}"}`}</span>
          {/if}
        </div>
      </Section>

      <Section title="Workflows" count={detail.workflowList.length}>
        {#if detail.workflowList.length}
          <List box height="40vh"><WorkflowTable workflows={detail.workflowList} by="project" {now} /></List>
        {:else}
          <Empty small icon="workflow" title="No workflow for this site">Save one from a session's replay in Workflows.</Empty>
        {/if}
      </Section>

      {#if detail.packList.length}
        <Section
          title="Site packs"
          count={detail.packList.length}
          about="Workflows that ship with durablebrowsers for this site. Agents are offered those of a pack that is on; one saved here under the same name runs instead."
        >
          <SitePacks packs={detail.packList} {busy} ontoggle={togglePack} onown={(p, w) => void ownPackWorkflow(p, w)} />
        </Section>
      {/if}

      <Section title="Saved replays" count={detail.replayList.length}>
        <SavedReplays replays={detail.replayList} {now} site={false} />
      </Section>
    {/if}
  {:else if list === null}
    {#if !error}<Spinner label="Reading the sites" />{/if}
  {:else if list.length === 0}
    <Empty icon="globe" title="No site yet">
      A site shows here once something is saved for it: a workflow, a saved replay, a note for agents or the profile to use there.
    </Empty>
  {:else}
    <List box height="70vh">
      <table class="table">
        <thead>
          <tr><th>Site</th><th>Profile to use</th><th>Notes</th><th>Workflows</th><th>Site packs</th><th>Saved replays</th></tr>
        </thead>
        <tbody>
          {#each list as s (s.site)}
            <tr>
              <td><IconLink href={routeHash({ view: 'sites', id: s.site })} icon="globe"><span class="mono">{s.site}</span></IconLink></td>
              <td class="muted">{s.profile ? s.profile.name + (s.profile.trashed ? ' (in the trash)' : '') : '—'}</td>
              <td class="muted mono">{s.notes}</td>
              <td class="muted mono">{s.workflows}</td>
              <td class="muted mono">{s.packs}</td>
              <td class="muted mono">{s.replays}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </List>
  {/if}
</Page>

<style>
  .add,
  .profile {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-top: 8px;
    padding: 10px 12px;
  }

  .profile {
    margin-top: 0;
  }

  .profile :global(.icon) {
    color: var(--text-3);
  }

  .after {
    margin-top: 6px;
  }
</style>
