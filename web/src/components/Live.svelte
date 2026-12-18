<script lang="ts">
  import { untrack } from 'svelte';
  import { attachLive, FIRST_RATIO, liveWidth, PANE_MAX, type Attached, type LiveStatus } from '../lib/live';
  import type { Client } from '../lib/client';
  import { buttonInput, compositionInput, keyInput, moveInput, rateLimited, textInput, wheelInput } from '../lib/input';
  import type { AgentAim, RefsMessage } from '../lib/cursor';
  import type { LiveTab, OwnerInput } from '../lib/types';
  import AgentCursor from './AgentCursor.svelte';
  import Spinner from './Spinner.svelte';

  let {
    client,
    session,
    max = PANE_MAX,
    interactive = false,
    viewOnly = false,
    ontabs,
    cursor = false,
    tab,
    showRefs = false,
  }: {
    client: Client;
    session: string;
    max?: number;
    interactive?: boolean;
    viewOnly?: boolean;
    ontabs?: (tabs: LiveTab[]) => void;
    cursor?: boolean;
    tab?: string;
    showRefs?: boolean;
  } = $props();
  let overlay: ReturnType<typeof AgentCursor> | undefined = $state();

  let canvas: HTMLCanvasElement | undefined = $state();
  let keys: HTMLTextAreaElement | undefined = $state();
  let status = $state<LiveStatus>('waiting');
  let send: (input: OwnerInput) => void = () => {};
  let attached: Attached | undefined;
  const wantsTabs = $derived(!!ontabs);
  const works = $derived(interactive && !viewOnly);

  // The picture fills its box at the page's ratio; the width asked of the daemon follows the box (in
  // device pixels, in steps, a moment after it settles), so a focus or a resize never changes the
  // picture's shown size.
  let box: HTMLDivElement | undefined = $state();
  let boxWidth = $state(0);
  let boxHeight = $state(0);
  let ratio = $state(FIRST_RATIO);
  let width = $state(0);
  const wanted = $derived(boxWidth > 0 ? liveWidth(boxWidth, boxHeight, ratio, window.devicePixelRatio, max) : 0);
  const measured = $derived(width > 0);

  $effect(() => {
    if (!box) return;
    const seen = new ResizeObserver((entries) => {
      const r = entries[entries.length - 1].contentRect;
      boxWidth = r.width;
      boxHeight = r.height;
    });
    seen.observe(box);
    return () => seen.disconnect();
  });

  $effect(() => {
    const w = wanted;
    if (!w || w === untrack(() => width)) return;
    if (!untrack(() => width)) {
      width = w;
      return;
    }
    const t = setTimeout(() => (width = w), 400);
    return () => clearTimeout(t);
  });

  // The width is a resize of it (below), so that a change of size does not blank the picture.
  $effect(() => {
    if (!canvas || !measured) return;
    const tabs = wantsTabs ? (t: LiveTab[]) => ontabs?.(t) : undefined;
    const hooks = cursor ? { aim: (a: AgentAim) => overlay?.aim(a), refs: (r: RefsMessage) => overlay?.refs(r) } : undefined;
    const live = attachLive(canvas, client, session, untrack(() => width), (s) => (status = s), tabs, hooks, (w, h) => (ratio = w / h));
    live.showRefs(untrack(() => showRefs));
    attached = live;
    send = live.send;
    return () => {
      attached = undefined;
      send = () => {};
      live();
    };
  });

  $effect(() => {
    attached?.resize(width);
  });

  $effect(() => {
    attached?.showRefs(showRefs);
  });

  const rect = () => canvas!.getBoundingClientRect();

  // Everything goes through emit, which first sends what waits (a turn of the wheel, a move), so that
  // the daemon gets the owner's acts in the order they were made.
  function emit(m: OwnerInput) {
    flushSpin();
    moves.flush();
    send(m);
  }

  const moves = rateLimited<OwnerInput>((m) => {
    flushSpin();
    send(m);
  }, 40);

  let spin: { m: Extract<OwnerInput, { kind: 'wheel' }>; timer: ReturnType<typeof setTimeout> } | null = null;
  function flushSpin() {
    if (!spin) return;
    clearTimeout(spin.timer);
    const m = spin.m;
    spin = null;
    send(m);
  }
  function onwheel(e: WheelEvent) {
    if (!works) return;
    const m = wheelInput(rect(), e);
    if (!m || m.kind !== 'wheel') return;
    e.preventDefault();
    if (spin) {
      spin.m = { ...m, dx: Math.max(-5000, Math.min(5000, spin.m.dx + m.dx)), dy: Math.max(-5000, Math.min(5000, spin.m.dy + m.dy)) };
      return;
    }
    moves.flush();
    const mine = { m, timer: setTimeout(flushSpin, 50) };
    spin = mine;
  }

  let drag = false;
  function stopDrag() {
    drag = false;
    window.removeEventListener('mousemove', ondragmove);
    window.removeEventListener('mouseup', ondragup);
  }
  function ondragmove(e: MouseEvent) {
    const m = moveInput(rect(), e, true);
    if (m) moves.push(m);
  }
  function ondragup(e: MouseEvent) {
    const m = buttonInput('up', rect(), e);
    stopDrag();
    if (m) emit(m);
  }
  function onmousedown(e: MouseEvent) {
    if (!works) return;
    e.preventDefault();
    keys?.focus();
    const m = buttonInput('down', rect(), e);
    if (!m) return;
    emit(m);
    if (!drag) {
      drag = true;
      window.addEventListener('mousemove', ondragmove);
      window.addEventListener('mouseup', ondragup);
    }
  }
  function onmousemove(e: MouseEvent) {
    if (!works || drag) return;
    const m = moveInput(rect(), e);
    if (m) moves.push(m);
  }
  function onmouseleave() {
    if (!drag) moves.cancel();
  }
  const oncontextmenu = (e: MouseEvent) => e.preventDefault();

  $effect(() => () => {
    stopDrag();
    moves.cancel();
    if (spin) clearTimeout(spin.timer);
  });

  let composing = false;
  let justComposed = false;
  function onkeydown(e: KeyboardEvent) {
    // Taken: Escape leaves the page's keys, not the enlarged session.
    if (e.key === 'Escape' && !composing) return void (e.preventDefault(), keys?.blur());
    e.stopPropagation();
    if (composing || e.isComposing || e.keyCode === 229) return;
    const m = keyInput({ key: e.key, ctrlKey: e.ctrlKey, altKey: e.altKey, metaKey: e.metaKey, shiftKey: e.shiftKey, altGraph: e.getModifierState('AltGraph') });
    if (!((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'v')) e.preventDefault();
    if (m) emit(m);
  }

  function oncompositionstart() {
    composing = true;
  }
  function oncompositionend(e: CompositionEvent) {
    composing = false;
    justComposed = true;
    setTimeout(() => (justComposed = false), 0);
    const m = compositionInput(e.data);
    if (keys) keys.value = '';
    if (m) emit(m);
  }

  function oninput(e: Event) {
    if (composing || justComposed || (e as InputEvent).isComposing || !keys) return;
    const m = textInput(keys.value);
    keys.value = '';
    if (m) emit(m);
  }

  function onpaste(e: ClipboardEvent) {
    e.preventDefault();
    const m = textInput(e.clipboardData?.getData('text/plain') ?? '');
    if (m) emit(m);
  }
</script>

<div class="live" bind:this={box} style:--ratio={ratio} class:owner={interactive} class:viewonly={interactive && viewOnly}>
  {#if interactive}
    <!-- svelte-ignore a11y_no_static_element_interactions -->
    <canvas
      bind:this={canvas}
      width="16"
      height="10"
      class:shown={status === 'live'}
      {onmousedown}
      {onmousemove}
      {onmouseleave}
      {oncontextmenu}
      {onwheel}
    ></canvas>
    <textarea
      bind:this={keys}
      class="keys"
      disabled={viewOnly}
      rows="1"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      aria-label="The page of the session: click, then type. Escape leaves it."
      {onkeydown}
      {oncompositionstart}
      {oncompositionend}
      {oninput}
      {onpaste}
    ></textarea>
    {#if viewOnly}
      <span class="badge muted" role="status">view only: the agent has control</span>
    {/if}
  {:else}
    <canvas bind:this={canvas} width="16" height="10" class:shown={status === 'live'}></canvas>
  {/if}
  {#if cursor && status === 'live'}
    <AgentCursor bind:this={overlay} {canvas} {tab} {showRefs} />
  {/if}
  {#if status !== 'live'}
    <span class="wait muted">
      {#if status === 'gone'}closed{:else}<Spinner label="Waiting for the page" /> waiting for the page{/if}
    </span>
  {/if}
</div>

<style>
  .live {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 100%;
    height: 100%;
    background: var(--bg);
    container-type: size;
  }

  canvas {
    display: block;
    width: min(100cqw, 100cqh * var(--ratio));
    height: auto;
    aspect-ratio: var(--ratio);
    opacity: 0;
  }

  canvas.shown {
    opacity: 1;
  }

  .owner canvas {
    cursor: default;
  }

  .viewonly canvas {
    cursor: not-allowed;
  }

  /* No size to see, but it takes the focus and the input method's composing. */
  .keys {
    position: absolute;
    left: 0;
    bottom: 0;
    width: 1px;
    height: 1px;
    padding: 0;
    border: 0;
    opacity: 0;
    resize: none;
    pointer-events: none;
  }

  .owner:has(.keys:focus-visible) canvas,
  .owner:has(.keys:focus) canvas {
    outline: 2px solid var(--focus, currentColor);
    outline-offset: -2px;
  }

  .badge {
    position: absolute;
    top: 6px;
    right: 6px;
    padding: 2px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    font-size: 11px;
    pointer-events: none;
    opacity: 0;
    transition: opacity 0.12s;
  }

  /* View only is the default: say it when the pointer is on the page, not over every pane's picture. */
  .live:hover .badge {
    opacity: 1;
  }

  .wait {
    position: absolute;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 12px;
  }
</style>
