<script lang="ts">
  import { Button, SegmentedControl } from '@fichtelsystems/ui/shared/button';
  import { onMount, tick, untrack } from 'svelte';
  import { useDaemon } from '../context.ts';
  import type { Project } from '../daemon/types.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import StepLine from '../kit/StepLine.svelte';
  import { day, hour, second, took } from '../kit/time.ts';
  import { bestSide, nextFailed, stepAfterKey, type Side } from './keys.ts';
  import StepPicture from './StepPicture.svelte';
  import { SessionSteps } from './steps.svelte.ts';

  let { id, project }: { id: string; project: (id: string) => Project | undefined } = $props();

  const daemon = useDaemon();
  // svelte-ignore state_referenced_locally
  const record = new SessionSteps(daemon.history, id);
  const live = $derived(daemon.browsers.get(id));
  const past = $derived(record.session);
  const steps = $derived(record.steps);
  let at = $state(0);
  /** The picture somebody asked for, for this step only. */
  let chosen = $state<Side | null>(null);
  const step = $derived(steps[at]);
  const side = $derived<Side>(chosen ?? (step ? bestSide(step) : 'after'));
  const failed = $derived(steps.filter((one) => one.error).length);
  let list = $state<HTMLElement>();

  $effect(() => {
    const last = live?.last;
    if (last) untrack(() => record.grew(last));
  });

  onMount(() => {
    void record.load(false);
    list?.focus();
    return () => record.end();
  });

  // The pictures of the steps beside this one, so that a key shows them at once.
  $effect(() => {
    for (const near of [steps[at], steps[at + 1], steps[at + 2], steps[at - 1]]) for (const picture of near ? [near.before, near.after] : []) if (picture) daemon.history.picture(picture).catch(() => {});
  });

  async function go(to: number | null) {
    if (to === null || to === at) return;
    at = to;
    chosen = null;
    await tick();
    list?.querySelector(`[data-at="${to}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  function keys(event: KeyboardEvent) {
    if (event.ctrlKey || event.altKey || event.metaKey) return;
    if (event.key === 'Escape') location.hash = '#/history';
    else if (event.key === 'ArrowLeft') chosen = step?.before ? 'before' : null;
    else if (event.key === 'ArrowRight') chosen = step?.after ? 'after' : null;
    else {
      const to = stepAfterKey(event.key, at, steps.length);
      if (to === null) return;
      void go(to);
    }
    event.preventDefault();
    event.stopPropagation();
  }
</script>

<!-- Before the radio buttons of the switch take the arrows for themselves. -->
<svelte:window onkeydowncapture={keys} />

<div class="session">
  <header>
    <Button size="sm" icon="arrow-left" href="#/history">History</Button>
    {#if past}
      <span class="project"><ProjectName project={past.project ? project(past.project) : null} /></span>
      <h1>{past.title}</h1>
      <span>{day(past.opened)}, {hour(past.opened)}</span>
      <span class={{ open: live }}>{live ? 'open now' : took(past.used - past.opened)}</span>
      {#if failed > 0}<Button size="sm" class="to-failed" onclick={() => go(nextFailed(steps, at))} title="To the next failed step">{failed} failed</Button>{/if}
    {/if}
  </header>

  {#if record.state === 'failed'}
    <p class="said" role="status">This session cannot be read. It may be older than what is kept.</p>
  {:else}
    <StepPicture {step} {side} onwheel={(by) => go(stepAfterKey(by > 0 ? 'ArrowDown' : 'ArrowUp', at, steps.length))} />
    <div class="told">
      {#if step}
        <div class="line">
          <h2 class={{ wrong: step.error }}>{step.text}</h2>
          {#if step.before && step.after}
            <SegmentedControl label="Picture" size="sm" options={[{ value: 'before', label: 'Before' }, { value: 'after', label: 'After' }]} value={side} onchange={(value) => (chosen = value)} />
          {/if}
        </div>
        <p class="facts"><span class="address" title={step.url}>{step.url}</span><span>{second(step.at)}</span><span>took {took(step.took)}</span></p>
        {#if step.error}<p class="error">{step.error}</p>{/if}
      {/if}
    </div>
    <div class="steps ui-fade" role="listbox" aria-label="Steps" aria-activedescendant={step ? `step-${at}` : undefined} aria-busy={record.state === 'loading'} tabindex="0" data-quiet-focus bind:this={list}>
      {#each steps as one, index (one.n)}
        <!-- The keys belong to the list. -->
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_interactive_supports_focus -->
        <div class="step" role="option" id="step-{index}" data-at={index} aria-selected={index === at} onclick={() => go(index)}><StepLine step={one} /></div>
      {/each}
    </div>
  {/if}
</div>

<style>
  .session {
    position: absolute;
    inset: 0;
    display: grid;
    grid-template: 'head head' auto 'picture steps' minmax(0, 1fr) 'told steps' 124px / minmax(0, 1fr) 340px;
    gap: 0 16px;
    padding: 0 16px;
    background: var(--page);
  }

  header {
    display: flex;
    grid-area: head;
    gap: 16px;
    align-items: center;
    height: 52px;
    color: var(--ink-muted);
    font-size: var(--text-md);
    white-space: nowrap;
  }

  .project {
    flex: none;
    color: var(--ink);
    font-weight: 600;
  }

  h1 {
    flex: 1;
    min-width: 0;
    margin: 0;
    overflow: hidden;
    color: var(--ink);
    font-size: var(--text-md);
    font-weight: 400;
    text-overflow: ellipsis;
  }

  .open {
    color: var(--success);
  }

  header > :global(.to-failed) {
    color: var(--danger);
  }

  .told {
    grid-area: told;
    padding: 12px 0;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--line-strong) transparent;
  }

  .line {
    display: flex;
    gap: 16px;
    align-items: center;
    justify-content: space-between;
    min-height: 28px;
  }

  h2 {
    min-width: 0;
    margin: 0;
    overflow: hidden;
    font-size: var(--text-lg);
    font-weight: 600;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .wrong {
    color: var(--danger);
  }

  .facts {
    display: flex;
    gap: 16px;
    margin: 2px 0 0;
    color: var(--ink-muted);
    font-size: var(--text-md);
    white-space: nowrap;
  }

  .address {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .error {
    max-width: 100ch;
    margin: 6px 0 0;
    overflow-wrap: anywhere;
  }

  .steps {
    grid-area: steps;
    margin-bottom: 16px;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--line-strong) transparent;
    scrollbar-gutter: stable;
  }

  .steps:focus-visible {
    outline-offset: -2px;
  }

  .step {
    padding: 0 8px;
    cursor: pointer;
    contain-intrinsic-size: auto 28px;
    content-visibility: auto;
  }

  .step:hover {
    background: var(--hover);
  }

  .step[aria-selected='true'] {
    background: var(--press);
    box-shadow: inset 2px 0 var(--ink);
  }

  .said {
    grid-column: 1 / -1;
    color: var(--ink-muted);
  }

  @media (width < 900px) {
    .session {
      grid-template: 'head' auto 'picture' minmax(0, 1fr) 'told' 124px 'steps' minmax(120px, 30%) / minmax(0, 1fr);
    }
  }
</style>
