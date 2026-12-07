<script lang="ts">
  // A fill of a secret keeps the secret's name, never a value.
  import { ApiError, type Client } from '../lib/client';
  import type { ReplayStep, Session, Workflow, WorkflowDetail, WorkflowParam, WorkflowStep, WorkflowVersion, Workspace } from '../lib/types';
  import { ago } from '../lib/view';
  import {
    cleanStep,
    editLocator,
    expectText,
    locatorText,
    mayDropEdits,
    missing,
    pickable,
    picksOf,
    suggestName,
    syncParams,
    takesLocator,
    takesValue,
    toolWord,
    valueText,
    type Choice,
  } from '../lib/workflows';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Section from './Section.svelte';
  import Spinner from './Spinner.svelte';
  import WorkflowTable from './WorkflowTable.svelte';

  let {
    client,
    workspace,
    sessions,
    now,
    id,
    onopen,
  }: { client: Client; workspace: Workspace; sessions: Session[]; now: number; id: string; onopen: (id: string) => void } = $props();

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  let list = $state<Workflow[] | null>(null);
  let error = $state('');
  let busy = $state(false);

  async function reload() {
    try {
      list = await client.workflows(workspace.id);
      error = '';
    } catch (e) {
      error = say(e);
    }
  }
  $effect(() => {
    void workspace.id;
    list = null;
    composing = false;
    void reload();
  });

  let detail = $state<WorkflowDetail | null>(null);
  let versions = $state<WorkflowVersion[]>([]);
  let draft = $state<{ params: WorkflowParam[]; steps: WorkflowStep[] } | null>(null);
  let editing = $state(-1);
  let note = $state('');

  async function open(wid: string, version = 0) {
    error = '';
    try {
      const [d, vs] = await Promise.all([client.workflow(wid, version || undefined), client.workflowVersions(wid)]);
      detail = d;
      versions = vs;
      draft = null;
      editing = -1;
    } catch (e) {
      detail = null;
      error = say(e);
    }
  }
  $effect(() => {
    if (id) void open(id);
    else detail = null;
  });

  const shown = $derived(draft ?? (detail ? { params: detail.params, steps: detail.steps } : null));
  const changed = $derived(!!draft && !!detail && JSON.stringify(draft.steps.map(cleanStep)) + JSON.stringify(draft.params) !== JSON.stringify(detail.steps.map(cleanStep)) + JSON.stringify(detail.params));

  function edit(i: number) {
    if (!detail) return;
    draft ??= structuredClone({ params: $state.snapshot(detail.params), steps: $state.snapshot(detail.steps) });
    editing = editing === i ? -1 : i;
  }

  function setLocator(i: number, role: string, name: string, nth: number) {
    const s = draft!.steps[i];
    s.locator = editLocator(s.locator, role, name, nth);
  }
  function setValue(i: number, mode: 'value' | 'param', text: string) {
    const s = draft!.steps[i];
    if (mode === 'param') {
      s.param = text.trim();
      s.value = '';
      if (s.tool === 'browser_fill_secret' && s.param) s.secret = '';
    } else {
      s.param = '';
      if (s.tool === 'browser_fill_secret') s.secret = text.trim();
      else s.value = text;
    }
    draft!.params = syncParams(draft!.params, draft!.steps);
  }
  function setExpect(i: number, url: string, showsRole: string, showsName: string) {
    const s = draft!.steps[i];
    const shows = showsRole.trim() ? editLocator(s.expect?.shows, showsRole, showsName, s.expect?.shows?.nth ?? 1) : undefined;
    s.expect = { ...(url.trim() ? { url: url.trim() } : {}), ...(shows ? { shows } : {}), ...(s.expect?.gone ? { gone: s.expect.gone } : {}) };
  }
  function removeStep(i: number) {
    draft!.steps.splice(i, 1);
    draft!.params = syncParams(draft!.params, draft!.steps);
    editing = -1;
  }

  async function saveVersion() {
    if (!detail || !draft) return;
    busy = true;
    error = '';
    try {
      const d = await client.saveWorkflowVersion(detail.workflow.id, { base: detail.workflow.version, note: note.trim(), params: $state.snapshot(draft.params), steps: draft.steps.map((s) => cleanStep($state.snapshot(s))) });
      note = '';
      await open(d.workflow.id);
      await reload();
    } catch (e) {
      error = say(e);
    } finally {
      busy = false;
    }
  }

  function showVersion(select: HTMLSelectElement) {
    if (!detail) return;
    if (!mayDropEdits(changed, (q) => confirm(q))) {
      select.value = String(detail.version.version);
      return;
    }
    void open(detail.workflow.id, Number(select.value));
  }

  async function rename() {
    if (!detail) return;
    const name = prompt('New name of the workflow:', detail.workflow.name)?.trim();
    if (!name || name === detail.workflow.name) return;
    try {
      await client.renameWorkflow(detail.workflow.id, name);
      await open(detail.workflow.id, detail.version.version);
      await reload();
    } catch (e) {
      error = say(e);
    }
  }

  async function remove() {
    if (!detail || !confirm(`Delete "${detail.workflow.name}" with all ${detail.workflow.version} of its versions? Agents cannot run it afterwards.`)) return;
    try {
      await client.deleteWorkflow(detail.workflow.id);
      onopen('');
      await reload();
    } catch (e) {
      error = say(e);
    }
  }

  let composing = $state(false);
  let session = $state('');
  let replay = $state<ReplayStep[] | null>(null);
  let replayMore = $state(false);
  let chosen = $state(new Map<number, Choice>());
  let newName = $state('');
  const withReplay = $derived(sessions.filter((s) => s.workspaceId === workspace.id));
  const short = $derived(replay ? missing(replay, chosen) : []);

  async function loadReplay() {
    error = '';
    replay = null;
    chosen = new Map();
    try {
      const got = await client.replaySteps(session.trim());
      replay = got.steps;
      replayMore = got.more;
    } catch (e) {
      error = say(e);
    }
  }

  function toggle(rs: ReplayStep) {
    const next = new Map(chosen);
    if (next.has(rs.n)) next.delete(rs.n);
    else next.set(rs.n, { fields: Array.from({ length: pickable(rs).fields }, () => ({ param: '', value: '' })) });
    chosen = next;
    if (!newName && replay) newName = suggestName(replay.filter((s) => next.has(s.n)));
  }

  function setChoice(n: number, field: number, what: 'param' | 'value', text: string) {
    const next = new Map(chosen);
    const c = structuredClone($state.snapshot(next.get(n)!));
    c.fields[field][what] = text;
    next.set(n, c);
    chosen = next;
  }

  async function create(ev: SubmitEvent) {
    ev.preventDefault();
    if (!replay) return;
    busy = true;
    error = '';
    try {
      const d = await client.createWorkflow(workspace.id, { name: newName.trim(), from: { session: session.trim(), steps: picksOf(replay, chosen) } });
      composing = false;
      replay = null;
      chosen = new Map();
      newName = '';
      await reload();
      onopen(d.workflow.id);
    } catch (e) {
      error = say(e);
    } finally {
      busy = false;
    }
  }

  const versionLabel = (v: WorkflowVersion) => `version ${v.version} · ${ago(v.createdAt, now)} · ${v.client}${v.note ? ` · ${v.note}` : ''}`;
</script>

<Page>
  {#if id && detail}
    <PageHead title={detail.workflow.name} sub="{detail.workflow.site}{detail.workflow.projectName ? ` · ${detail.workflow.projectName}` : ''} · {detail.workflow.steps} steps · version {detail.workflow.version}">
      {#snippet actions()}
        <button class="btn quiet sm" onclick={() => onopen('')}><Icon name="enter" size={13} />All workflows</button>
        <button class="btn quiet sm" onclick={rename}><Icon name="edit" size={13} />Rename</button>
        <button class="btn quiet icon sm del" onclick={remove} aria-label="Delete" title="Delete with every version"><Icon name="trash" size={13} /></button>
      {/snippet}
    </PageHead>
  {:else}
    <PageHead title="Workflows" sub="{workspace.name} · steps an agent worked out once on a site, saved to be run again">
      {#snippet actions()}
        <button class="btn sm" class:primary={!composing} onclick={() => (composing = !composing)}><Icon name={composing ? 'x' : 'plus'} size={13} />{composing ? 'Close' : 'New from a replay'}</button>
      {/snippet}
    </PageHead>
  {/if}
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if id}
    {#if !detail || !shown}
      {#if !error}<Spinner label="Reading the workflow" />{/if}
    {:else}
      <div class="bar">
        <select class="field" aria-label="Version shown" value={detail.version.version} onchange={(e) => showVersion(e.currentTarget)}>
          {#each versions as v (v.version)}
            <option value={v.version}>{versionLabel(v)}</option>
          {/each}
        </select>
        {#if detail.version.version !== detail.workflow.version}
          <span class="chip">an older version: saved, it becomes the newest</span>
        {/if}
        {#if detail.version.fromSession}
          <span class="muted">saved from the replay of <span class="mono">{detail.version.fromSession}</span></span>
        {/if}
      </div>

      <Section title="Parameters" count={shown.params.length}>
      {#if shown.params.length === 0}
        <p class="muted">None: every run is the same.</p>
      {:else}
        <div class="params card">
          {#each shown.params as p, i (p.name)}
            <div class="param">
              <span class="mono">{'{'}{p.name}{'}'}</span>
              <span class="chip">{p.kind === 'secret' ? 'a secret’s name' : 'text'}</span>
              {#if draft}
                <input class="field" placeholder="what it is" value={p.about ?? ''} aria-label="What {p.name} is" oninput={(e) => (draft!.params[i].about = e.currentTarget.value)} />
                <input class="field" placeholder="default: none" value={p.default ?? ''} aria-label="Default of {p.name}" oninput={(e) => (draft!.params[i].default = e.currentTarget.value)} />
              {:else}
                <span class="muted">{p.about || ''}</span>
                <span class="muted">{p.default ? `default ${p.default}` : 'no default: a run gives it'}</span>
              {/if}
            </div>
          {/each}
        </div>
      {/if}
      </Section>

      <Section title="Steps" count={shown.steps.length}>
      <List box height="60vh">
        <table class="table">
          <thead>
            <tr><th>#</th><th>Tool</th><th>Element</th><th>Value</th><th>Expects afterwards</th><th></th></tr>
          </thead>
          <tbody>
            {#each shown.steps as s, i (i)}
              <tr class:open={editing === i}>
                <td class="muted mono">{i + 1}</td>
                <td>{toolWord(s.tool)}{#if s.options?.submit}<span class="chip">submit</span>{/if}{#if s.options?.double}<span class="chip">double</span>{/if}</td>
                <td class="loc ellipsis" title={s.line ?? ''}>{locatorText(s.locator)}</td>
                <td class="mono val ellipsis">{valueText(s)}</td>
                <td class="muted exp ellipsis">{expectText(s)}</td>
                <td class="act">
                  <button class="btn quiet sm" onclick={() => edit(i)} aria-expanded={editing === i}><Icon name="edit" size={13} />Edit</button>
                </td>
              </tr>
              {#if draft && editing === i}
                {@const d = draft.steps[i]}
                <tr class="editor">
                  <td colspan="6">
                    {#if takesLocator(d.tool)}
                      <div class="row">
                        <span class="label">Element</span>
                        <input class="field role" value={d.locator?.role ?? ''} placeholder="role" aria-label="Role of the element" oninput={(e) => setLocator(i, e.currentTarget.value, d.locator?.name ?? '', d.locator?.nth ?? 1)} />
                        <input class="field grow" value={d.locator?.name ?? ''} placeholder="its name" aria-label="Name of the element" oninput={(e) => setLocator(i, d.locator?.role ?? '', e.currentTarget.value, d.locator?.nth ?? 1)} />
                        <input class="field num" inputmode="numeric" value={d.locator?.nth ?? 1} aria-label="Its place among equals, from 1" title="Its place among elements of the same role and name, from 1" oninput={(e) => setLocator(i, d.locator?.role ?? '', d.locator?.name ?? '', Number(e.currentTarget.value))} />
                      </div>
                    {/if}
                    {#if takesValue(d.tool) || d.tool === 'browser_fill_secret'}
                      <div class="row">
                        <span class="label">{d.tool === 'browser_fill_secret' ? 'Secret' : 'Value'}</span>
                        <input
                          class="field grow"
                          value={d.param ? '' : d.tool === 'browser_fill_secret' ? (d.secret ?? '') : (d.value ?? '')}
                          placeholder={d.tool === 'browser_fill_secret' ? 'the secret’s name' : d.tool === 'browser_navigate' ? 'https://…' : 'the same each run'}
                          aria-label={d.tool === 'browser_fill_secret' ? 'Name of the secret' : 'Value'}
                          oninput={(e) => setValue(i, 'value', e.currentTarget.value)}
                        />
                        <span class="muted">or the parameter</span>
                        <input class="field param" value={d.param ?? ''} placeholder="name" aria-label="Parameter the value comes from" oninput={(e) => setValue(i, 'param', e.currentTarget.value)} />
                      </div>
                    {/if}
                    <div class="row">
                      <span class="label">Expects</span>
                      <input class="field grow" value={d.expect?.url ?? ''} placeholder="the address starts with: https://…" aria-label="The address after the step starts with" oninput={(e) => setExpect(i, e.currentTarget.value, d.expect?.shows?.role ?? '', d.expect?.shows?.name ?? '')} />
                      <input class="field role" value={d.expect?.shows?.role ?? ''} placeholder="shows: role" aria-label="Role of an element the page shows after the step" oninput={(e) => setExpect(i, d.expect?.url ?? '', e.currentTarget.value, d.expect?.shows?.name ?? '')} />
                      <input class="field" value={d.expect?.shows?.name ?? ''} placeholder="its name" aria-label="Name of an element the page shows after the step" oninput={(e) => setExpect(i, d.expect?.url ?? '', d.expect?.shows?.role ?? '', e.currentTarget.value)} />
                    </div>
                    <div class="row end">
                      {#if d.line}<span class="muted">the replay named it: <span class="mono">{d.line}</span></span>{/if}
                      <span class="grow"></span>
                      <button class="btn quiet sm del" onclick={() => removeStep(i)} disabled={draft.steps.length < 2}><Icon name="trash" size={13} />Remove the step</button>
                    </div>
                  </td>
                </tr>
              {/if}
            {/each}
          </tbody>
        </table>
      </List>
      </Section>

      {#if draft}
        <form
          class="save card"
          onsubmit={(e) => {
            e.preventDefault();
            void saveVersion();
          }}
        >
          <input class="field grow" placeholder="What changed (optional)" bind:value={note} aria-label="What changed" />
          <button type="button" class="btn quiet sm" onclick={() => ((draft = null), (editing = -1))}>Discard</button>
          <button class="btn primary sm" disabled={busy || (!changed && detail.version.version === detail.workflow.version)}><Icon name="check" size={13} />Save as version {detail.workflow.version + 1}</button>
        </form>
      {/if}
    {/if}
  {:else}
    {#if composing}
      <form class="compose card" onsubmit={create}>
        <div class="row">
          <span class="form-title"><Icon name="plus" size={14} />New from a replay</span>
          <select class="field" bind:value={session} aria-label="Session whose replay to use">
            <option value="">a session…</option>
            {#each withReplay as s (s.id)}
              <option value={s.id}>{s.id}{s.name ? ` ${s.name}` : ''} · {s.title || s.url}</option>
            {/each}
          </select>
          <input class="field sid" bind:value={session} placeholder="or its id: s_…" aria-label="Id of the session" />
          <button type="button" class="btn sm" disabled={!session.trim()} onclick={loadReplay}>Read its replay</button>
        </div>
        {#if replay}
          {#if replay.length === 0}
            <p class="muted">This replay has no steps.</p>
          {:else}
            {#if replayMore}
              <Note>This replay is longer: its first {replay.length} steps are shown.</Note>
            {/if}
            <p class="muted">Choose the steps. A replay keeps nothing typed: mark what varies as a parameter, or type the value that stays. A secret is kept by its name.</p>
            <List box height="44vh">
              <table class="table">
                <thead><tr><th></th><th>#</th><th>Tool</th><th>Element</th><th>Parameter or value</th></tr></thead>
                <tbody>
                  {#each replay as rs (rs.n)}
                    {@const p = pickable(rs)}
                    {@const c = chosen.get(rs.n)}
                    <tr class:off={!p.ok}>
                      <td><input type="checkbox" checked={!!c} disabled={!p.ok} onchange={() => toggle(rs)} aria-label="Take step {rs.n}" /></td>
                      <td class="muted mono">{rs.n}</td>
                      <td>{toolWord(rs.tool)}</td>
                      <td class="loc ellipsis">{p.ok ? (rs.elements[0]?.line ?? locatorText(rs.elements[0]?.locator) ?? '') || rs.urlAfter : p.why}</td>
                      <td>
                        {#if c && p.needsValue}
                          {#each c.fields as f, fi (fi)}
                            <div class="pick" class:short={short.includes(rs.n) && !f.param.trim() && !f.value}>
                              <input class="field param" value={f.param} placeholder="parameter" aria-label="Parameter of step {rs.n}" oninput={(e) => setChoice(rs.n, fi, 'param', e.currentTarget.value)} />
                              <span class="muted">or</span>
                              {#if p.password[fi]}
                                <span class="muted" title="A workflow keeps no password: use browser_fill_secret with a secret's name, or a parameter given at each run">a password: no value</span>
                              {:else}
                                <input class="field" value={f.value} placeholder="value" disabled={!!f.param.trim()} aria-label="Value of step {rs.n}" oninput={(e) => setChoice(rs.n, fi, 'value', e.currentTarget.value)} />
                              {/if}
                            </div>
                          {/each}
                        {:else if c && rs.tool === 'browser_fill_secret'}
                          <span class="muted">the secret by its name</span>
                        {/if}
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </List>
            <div class="row end">
              <input class="field name" bind:value={newName} placeholder="Name: sign-in" aria-label="Name of the workflow" />
              <button class="btn primary sm" disabled={busy || chosen.size === 0 || !newName.trim() || short.length > 0} title={short.length ? `Steps ${short.join(', ')} typed a value: give each a parameter or a value` : ''}>
                <Icon name="check" size={13} />Save {chosen.size} {chosen.size === 1 ? 'step' : 'steps'}
              </button>
            </div>
          {/if}
        {/if}
      </form>
    {/if}

    {#if list === null}
      {#if !error}<Spinner label="Reading the workflows" />{/if}
    {:else if list.length === 0}
      <Empty icon="workflow" title="No workflow yet">
        A workflow is steps an agent worked out once on a site, saved to be run again without working them out anew. Save one from a session's replay with "New from a replay".
      </Empty>
    {:else}
      <List box height="70vh"><WorkflowTable workflows={list} by="project" grouped {now} /></List>
    {/if}
  {/if}
</Page>

<style>
  .bar,
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
  }

  .row.end {
    margin-top: 10px;
    margin-bottom: 0;
  }

  .grow {
    flex: 1;
    min-width: 160px;
  }

  .params {
    padding: 6px 12px;
  }

  .param {
    display: grid;
    grid-template-columns: 160px 110px 1fr 1fr;
    align-items: center;
    gap: 10px;
    padding: 5px 0;
  }

  .label {
    width: 64px;
    color: var(--text-3);
  }

  .role,
  .field.param {
    width: 130px;
  }

  .num {
    width: 64px;
  }

  .sid {
    width: 130px;
  }

  .name {
    width: 240px;
  }

  .loc {
    max-width: 340px;
  }

  .val,
  .exp {
    max-width: 260px;
  }

  .act {
    width: 1%;
    text-align: right;
    white-space: nowrap;
  }

  .chip {
    margin-left: 6px;
  }

  .editor td,
  .table tbody tr.editor:hover td,
  tr.open td {
    background: var(--surface-2);
  }

  .save,
  .compose {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    margin: 14px 0;
    padding: 12px;
  }

  .compose {
    display: block;
  }

  .form-title {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
  }

  .pick {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 2px 0;
  }

  .pick.short .field {
    border-color: var(--failed);
  }

  tr.off td {
    color: var(--text-3);
  }

  .del:hover:not(:disabled) {
    color: var(--failed);
  }
</style>
