<script lang="ts">
  // Colour is the `--agent` token.
  import {
    applyAim,
    boxToPixels,
    cursorFading,
    cursorLabel,
    outlineShown,
    pointToPixels,
    prune,
    type AgentAim,
    type CursorView,
    type RefsMessage,
  } from '../lib/cursor';

  let { canvas, tab, showRefs = false }: { canvas: HTMLCanvasElement | undefined; tab?: string; showRefs?: boolean } = $props();

  let cursors = $state<CursorView[]>([]);
  let boxes = $state<RefsMessage | null>(null);
  let now = $state(Date.now());
  let frame = $state({ left: 0, top: 0, width: 0, height: 0 });

  const here = (t: string) => !tab || !t || t === tab;

  export function aim(a: AgentAim) {
    if (!here(a.tab)) return;
    now = Date.now();
    cursors = applyAim(cursors, a, now);
  }

  export function refs(r: RefsMessage) {
    boxes = r;
  }

  $effect(() => {
    if (!showRefs) boxes = null;
  });

  $effect(() => {
    const c = canvas;
    if (!c) return;
    const read = () => (frame = { left: c.offsetLeft, top: c.offsetTop, width: c.offsetWidth, height: c.offsetHeight });
    read();
    const watch = new ResizeObserver(read);
    watch.observe(c);
    if (c.parentElement) watch.observe(c.parentElement);
    return () => watch.disconnect();
  });

  // While a cursor is drawn the clock runs, so that outlines fade and an idle cursor goes.
  $effect(() => {
    if (!cursors.length) return;
    const t = setInterval(() => {
      now = Date.now();
      cursors = prune(cursors, now);
    }, 200);
    return () => clearInterval(t);
  });

  const px = (r: { left: number; top: number; width: number; height: number }) => `left:${r.left}px;top:${r.top}px;width:${r.width}px;height:${r.height}px`;
</script>

{#if frame.width > 0 && (cursors.length || (showRefs && boxes))}
  <div class="layer" style={px(frame)} aria-hidden="true">
    {#if showRefs && boxes && here(boxes.tab)}
      {#each boxes.boxes as b (b.ref)}
        <span class="ref" style={px(boxToPixels(b.box, frame))}><span class="tag">{b.ref}</span></span>
      {/each}
    {/if}
    {#each cursors as c (c.client)}
      <span class="outline" class:fade={!outlineShown(c, now)} style={px(boxToPixels(c.box, frame))}>
        <span class="tag">{c.ref} · {c.tool.replace(/^browser_/, '')}</span>
      </span>
      {@const p = pointToPixels(c.point, frame)}
      <span class="cursor" class:fade={cursorFading(c, now)} style="transform: translate({p.x}px, {p.y}px)">
        <svg width="16" height="20" viewBox="0 0 16 20"><path d="M1 1 L1 15 L5 11.5 L8 18.5 L10.5 17.5 L7.5 10.5 L13 10.5 Z" /></svg>
        <span class="label">{cursorLabel(c)}</span>
      </span>
    {/each}
  </div>
{/if}

<style>
  .layer {
    position: absolute;
    overflow: hidden;
    pointer-events: none;
  }

  .outline,
  .ref {
    position: absolute;
    box-sizing: border-box;
    border-radius: 2px;
  }

  .outline {
    border: 2px solid var(--agent);
    background: color-mix(in srgb, var(--agent) 14%, transparent);
    opacity: 1;
    transition: opacity 0.6s ease-out;
  }

  .ref {
    border: 1px solid var(--agent);
    opacity: 0.75;
  }

  .fade {
    opacity: 0;
  }

  .tag {
    position: absolute;
    left: -1px;
    bottom: 100%;
    padding: 0 4px;
    border-radius: 2px 2px 0 0;
    background: var(--agent);
    color: var(--bg);
    font: 10px/14px var(--mono);
    white-space: nowrap;
  }

  /* The cursor is placed by its transform, so that a move from the last point is a glide. */
  .cursor {
    position: absolute;
    left: 0;
    top: 0;
    transition:
      transform 0.28s cubic-bezier(0.2, 0.7, 0.2, 1),
      opacity 1.5s linear;
    will-change: transform;
  }

  .cursor svg {
    display: block;
    fill: var(--agent);
    stroke: var(--bg);
    stroke-width: 1;
    stroke-linejoin: round;
  }

  .label {
    position: absolute;
    left: 12px;
    top: 16px;
    padding: 1px 6px;
    border-radius: 8px;
    background: var(--agent);
    color: var(--bg);
    font-size: 11px;
    line-height: 14px;
    white-space: nowrap;
  }

  @media (prefers-reduced-motion: reduce) {
    .cursor,
    .outline {
      transition: none;
    }
  }
</style>
