<script lang="ts">
  import { IconButton } from '@fichtelsystems/ui/shared/button';
  import { onMount, untrack } from 'svelte';
  import { useDaemon } from '../context.ts';
  import type { Browser } from '../daemon/types.ts';
  import { SessionSteps } from '../history/steps.svelte.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import Screen from '../kit/Screen.svelte';
  import { hour } from '../kit/time.ts';
  import { fade } from 'svelte/transition';
  import { grow, type Box } from './glide.ts';
  import LastSteps from './LastSteps.svelte';
  import { BETWEEN, stage, STEPS_WIDE } from './stage.ts';

  /** One browser large over the others, with its last steps. `from`: where one stands on the wall. */
  let { id, from, onnext, onback }: { id: string; from: (id: string) => Box | null; onnext: (by: 1 | -1) => void; onback: () => void } = $props();

  /** Round it the others are seen, and inside its frame. */
  const AROUND = 52;
  const FRAME = 16;
  let width = $state(innerWidth);
  let height = $state(innerHeight);
  const room = $derived({ width: width - 2 * (AROUND + FRAME), height: height - 2 * (AROUND + FRAME) });

  const daemon = useDaemon();
  /** What it was last: one that closes stays on the screen. */
  let was = $state.raw<Browser | null>(null);
  let closed = $state(0);
  const now = $derived(daemon.browsers.get(id));
  const browser = $derived(now ?? (was?.id === id ? was : null));
  const project = $derived(browser?.project ? daemon.projects.get(browser.project) : null);
  const staged = $derived(stage(room, browser && browser.width > 0 ? browser.width / browser.height : 1.6));
  const told = $derived(staged.beside ? { width: STEPS_WIDE, height: Math.min(room.height, Math.max(staged.height, 420)) } : { width: staged.width, height: room.height - staged.height - BETWEEN });
  let place = $state<HTMLElement>();
  // On its way back nothing is large any more, and it still knows where to.
  // svelte-ignore state_referenced_locally
  let last = $state(id);
  $effect(() => {
    if (id) last = id;
  });

  $effect(() => {
    if (now) was = now;
    else closed = Date.now();
  });

  $effect(() => daemon.sight.large(id));

  const record = $derived(new SessionSteps(daemon.history, id));
  $effect(() => {
    const reading = record;
    untrack(() => void reading.load(true));
    return () => reading.end();
  });
  $effect(() => {
    const last = now?.last;
    const reading = record;
    if (last) untrack(() => reading.grew(last));
  });

  onMount(() => {
    place?.focus();
    return () => daemon.sight.large(null);
  });

  function keys(event: KeyboardEvent) {
    if (event.ctrlKey || event.altKey || event.metaKey) return;
    if (event.key === 'Escape') onback();
    else if (event.key === 'ArrowRight' || event.key === 'ArrowDown') onnext(1);
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') onnext(-1);
    else return;
    event.preventDefault();
  }
</script>

<svelte:window onkeydown={keys} />

<!-- The keyboard's way back is Escape and the button. -->
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div class="ground" bind:clientWidth={width} bind:clientHeight={height} onclick={(event) => event.target === event.currentTarget && onback()}>
  <div class="dim" transition:fade|global={{ duration: 160 }}></div>
  {#if browser}
    <div class={["panel", { beside: staged.beside }]} bind:this={place} tabindex="-1" data-quiet-focus role="dialog" aria-modal="true" in:grow|global={{ from: from(id) }} out:grow|global={{ from: from(last) }} aria-label="{browser.title || 'Browser'}, {project?.name ?? 'no project'}">
      <div class="picture">
        {#key id}<Screen {browser} width={staged.width} height={staged.height} large />{/key}
      </div>
      <div class="told" style:width="{told.width}px" style:height="{told.height}px">
        <header>
          <div class="who"><ProjectName {project} /><IconButton icon="x" label="Back to all browsers" hint={false} size="sm" onclick={onback} /></div>
          <h1 title={browser.title}>{browser.title || 'New browser'}</h1>
          <p class="address" title={browser.url}>{browser.url}</p>
        </header>
        {#key id}<LastSteps steps={record.steps} doing={now?.doing ?? null} loading={record.state === 'loading'} />{/key}
        <p class="closed" role="status">{#if !now}Closed at {hour(closed)}. This is its last picture.{/if}</p>
      </div>
    </div>
  {/if}
</div>

<style>
  .ground {
    position: absolute;
    inset: 0;
    display: grid;
    place-content: center;
    cursor: zoom-out;
  }

  .dim {
    position: absolute;
    inset: 0;
    background: color-mix(in srgb, var(--canvas) 45%, transparent);
    pointer-events: none;
  }

  .panel {
    display: flex;
    flex-direction: column;
    position: relative;
    gap: 16px;
    padding: 16px;
    background: var(--page);
    box-shadow:
      0 0 0 1px var(--line-strong),
      0 24px 80px rgb(0 0 0 / 45%);
    transform-origin: 0 0;
    cursor: default;
  }

  .beside {
    flex-direction: row;
  }

  .picture {
    display: grid;
    flex: none;
    align-self: start;
    outline: 1px solid var(--line);
  }

  .told {
    display: flex;
    flex: none;
    flex-direction: column;
    min-height: 0;
  }

  header {
    flex: none;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--line);
  }

  .who {
    display: flex;
    align-items: center;
    justify-content: space-between;
    height: 28px;
    margin-bottom: 6px;
    font-size: var(--text-md);
    font-weight: 600;
  }

  h1,
  .address {
    margin: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  h1 {
    font-size: var(--text-lg);
    font-weight: 600;
  }

  .address {
    color: var(--ink-muted);
    font-size: var(--text-md);
  }

  .closed {
    flex: none;
    margin: 0;
  }

  .closed:not(:empty) {
    padding-top: 10px;
    border-top: 1px solid var(--line);
  }
</style>
