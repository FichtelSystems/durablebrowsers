<script lang="ts">
  import { ApiError, type Client } from '../lib/client';
  import { canSetUp, checkText, claudeText, stateOf, wslText } from '../lib/connect';
  import type { ConnectCheck, ConnectStep, ConnectTarget, ToolSet, Workspace } from '../lib/types';
  import CopyLine from './CopyLine.svelte';
  import Icon from './Icon.svelte';
  import Note from './Note.svelte';
  import Segmented from './Segmented.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import Steps from './Steps.svelte';

  let {
    client,
    target,
    workspace,
    workspaces = [],
    onchange,
  }: { client: Client; target: ConnectTarget; workspace: Workspace; workspaces?: Workspace[]; onchange: (t: ConnectTarget) => void } = $props();
  const workspaceName = (id: string) => workspaces.find((w) => w.id === id)?.name ?? id;

  type Work = '' | 'probe' | 'setup' | 'check' | 'remove' | 'key';
  let work = $state<Work>('');
  let tools = $state<'core' | 'full'>('core');
  let skill = $state(true);
  let steps = $state<ConnectStep[]>([]);
  let check = $state<ConnectCheck | null>(null);
  let error = $state('');
  let byHand = $state(false);
  let line = $state('');

  const st = $derived(stateOf(target));
  const dot = $derived(st.kind === 'ours' ? 'live' : st.kind === 'problem' ? 'failed' : st.kind === 'none' ? 'hibernated' : 'closed');
  const message = (err: unknown) => (err instanceof ApiError ? err.message : err instanceof Error ? err.message : String(err));

  async function run<T>(w: Work, f: () => Promise<T>, done: (v: T) => void) {
    work = w;
    error = '';
    try {
      done(await f());
    } catch (err) {
      error = message(err);
    } finally {
      work = '';
    }
  }

  const probe = () => run('probe', () => client.connectProbe(target.id), onchange);

  function setUp() {
    // A line durablebrowsers did not write may hold what it cannot put back if a later step fails.
    const replace = target.setup?.state === 'other';
    if (replace && !confirm(`Claude Code on ${target.name} has another durablebrowsers line:\n\n${target.setup?.command ?? ''}\n\nSetting up replaces it. If a step fails, it may not come back: note it first. Go on?`)) return;
    return run(
      'setup',
      () => client.connectSetup(target.id, { workspace: workspace.id, tools: tools as ToolSet, skill, replace }),
      (out) => {
        steps = out.steps;
        check = out.check ?? null;
        line = '';
        onchange(out.target);
      },
    );
  }

  const runCheck = () => run('check', () => client.connectCheck(target.id), (c) => ((check = c), (steps = [])));

  function remove() {
    if (!confirm(`Remove durablebrowsers from Claude Code on ${target.name}? Its key is revoked and its key file deleted.`)) return;
    return run(
      'remove',
      () => client.connectRemove(target.id),
      (out) => {
        steps = out.steps;
        check = null;
        onchange(out.target);
      },
    );
  }

  const makeKey = () =>
    run(
      'key',
      () => client.connectKey(target.id, { workspace: workspace.id, tools: tools as ToolSet }),
      (out) => (line = out.line),
    );
</script>

<section class="card target">
  <div class="head">
    <strong>{target.name}</strong>
    {#if target.defaultDistro}<span class="chip">default</span>{/if}
    <span class="grow"></span>
    <StateDot state={dot} label={st.word} />
  </div>

  {#if st.kind === 'unprobed'}
    <p class="muted">{target.running === false ? 'This distro is stopped.' : 'Not looked at yet.'} Looking starts it and finds Claude Code.</p>
    <div class="actions">
      <button class="btn" disabled={work !== ''} onclick={probe}>
        {#if work === 'probe'}<Spinner label="Looking" />{:else}<Icon name="search" size={14} />{/if}Start and look
      </button>
    </div>
  {:else}
    <dl class="facts">
      <dt>Claude Code</dt>
      <dd>{claudeText(target)}</dd>
      {#if target.wsl}
        <dt>This distro</dt>
        <dd>{wslText(target)}</dd>
      {/if}
      {#if target.setup?.state === 'ours'}
        <dt>Uses</dt>
        <dd>{st.detail}{target.setup.workspace && target.setup.workspace !== workspace.id ? ` · workspace ${workspaceName(target.setup.workspace)}` : ''}</dd>
      {/if}
    </dl>

    {#if st.kind === 'problem'}
      <Note bad>{st.detail}</Note>
    {:else if st.kind === 'noclaude'}
      <Note>{st.detail}</Note>
    {:else if st.kind === 'other'}
      <Note>{st.detail}<br />Setting up replaces it.</Note>
    {/if}

    {#if canSetUp(target)}
      <div class="actions">
        {#if st.kind === 'ours'}
          <button class="btn" disabled={work !== ''} onclick={runCheck}>
            {#if work === 'check'}<Spinner label="Checking" />{:else}<Icon name="done" size={14} />{/if}Check
          </button>
        {/if}
        <button class="btn primary" disabled={work !== ''} onclick={setUp}>
          {#if work === 'setup'}<Spinner label="Setting up" />{/if}{st.kind === 'ours' ? 'Set up again' : 'Set up'}
        </button>
        {#if st.kind === 'ours'}
          <button class="btn quiet revoke" disabled={work !== ''} onclick={remove}>
            {#if work === 'remove'}<Spinner label="Removing" />{:else}<Icon name="trash" size={14} />{/if}Remove
          </button>
        {/if}
      </div>
      <div class="opts">
        <span class="muted">Tools</span>
        <Segmented
          label="Tools of the key"
          value={tools}
          options={[
            { value: 'core', label: 'Core', title: 'The tools most agents need' },
            { value: 'full', label: 'Full', title: 'Every tool: adds browser_render (render checks of files), cookies, scripts and more' },
          ]}
          onchange={(v) => (tools = v)}
        />
        <label class="check"><input type="checkbox" bind:checked={skill} />Install the durablebrowsers skill</label>
        <span class="muted">Uses workspace {workspace.name}</span>
      </div>
    {/if}
  {/if}

  {#if error}<Note bad>{error}</Note>{/if}
  {#if steps.length}
    <div class="result"><Steps {steps} /></div>
  {/if}
  {#if check}
    <p class="check-line" class:bad={!check.ok}><Icon name={check.ok ? 'check' : 'alert'} size={14} />{checkText(check)}</p>
  {/if}

  {#if canSetUp(target)}
    <details class="hand" bind:open={byHand}>
      <summary>By hand</summary>
      <p class="muted">Make the key file here, then run this one line in {target.kind === 'wsl' ? `the ${target.distro} terminal` : 'a terminal on this machine'}.</p>
      <div class="actions">
        <button class="btn" disabled={work !== ''} onclick={makeKey}>
          {#if work === 'key'}<Spinner label="Making" />{:else}<Icon name="key" size={14} />{/if}Make the key file
        </button>
      </div>
      {#if line}<CopyLine text={line} label="The line to run" />{/if}
    </details>
  {/if}
</section>

<style>
  .target {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 14px;
  }

  .head {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .grow {
    flex: 1;
  }

  .facts {
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 3px 14px;
    margin: 0;
  }

  dt {
    color: var(--text-3);
  }

  dd {
    margin: 0;
    word-break: break-word;
  }

  .actions,
  .opts {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
  }

  .check {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .revoke:hover:not(:disabled) {
    color: var(--failed);
  }

  .result {
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }

  .check-line {
    display: flex;
    align-items: center;
    gap: 6px;
    margin: 0;
    color: var(--live);
  }

  .check-line.bad {
    color: var(--failed);
  }

  .hand {
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }

  summary {
    color: var(--text-2);
    cursor: pointer;
  }

  .hand p {
    margin: 8px 0;
  }

  .hand .actions {
    margin-bottom: 8px;
  }
</style>
