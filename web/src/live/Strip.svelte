<script lang="ts">
  import type { Placed, Room } from './arrange.ts';

  /** The whole wall in small under it: which part is seen, and the way to the others. */
  let { tiles, wall, room, left, working, onleft }: { tiles: Placed[]; wall: Room; room: Room; left: number; working: (id: string) => boolean; onleft: (left: number) => void } = $props();

  const HIGH = 24;
  let width = $state(0);
  const across = $derived(width / Math.max(1, wall.width));
  const down = $derived(HIGH / Math.max(1, wall.height));
  const most = $derived(Math.max(0, wall.width - room.width));
  /** Where in the part that is seen the hand holds it. */
  let held = $state<number | null>(null);

  function at(event: PointerEvent): number {
    return (event.clientX - (event.currentTarget as HTMLElement).getBoundingClientRect().left) / across;
  }

  function grab(event: PointerEvent) {
    if (event.button !== 0) return;
    (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId);
    const on = at(event);
    held = on >= left && on <= left + room.width ? on - left : room.width / 2;
    onleft(on - held);
  }

  function keys(event: KeyboardEvent) {
    const to = { ArrowRight: left + room.width * 0.2, ArrowLeft: left - room.width * 0.2, PageDown: left + room.width, PageUp: left - room.width, Home: 0, End: most }[event.key];
    if (to === undefined) return;
    event.preventDefault();
    onleft(to);
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div
  class={["strip", { held: held !== null }]}
  bind:clientWidth={width}
  role="scrollbar"
  tabindex="0"
  aria-label="Browsers further left and right"
  aria-controls="wall"
  aria-orientation="horizontal"
  aria-valuemin={0}
  aria-valuemax={Math.round(most)}
  aria-valuenow={Math.round(left)}
  onpointerdown={grab}
  onpointermove={(event) => held !== null && onleft(at(event) - held)}
  onpointerup={() => (held = null)}
  onpointercancel={() => (held = null)}
  onkeydown={keys}
>
  {#each tiles as tile (tile.id)}
    <i class={{ works: working(tile.id) }} style:translate="{tile.x * across}px {tile.y * down}px" style:width="{Math.max(2, tile.width * across - 1)}px" style:height="{Math.max(2, tile.height * down - 1)}px"></i>
  {/each}
  <b style:translate="{left * across}px 0" style:width="{Math.min(width, room.width * across)}px"></b>
</div>

<style>
  .strip {
    position: relative;
    flex: 1 1 0;
    min-width: 0;
    height: 24px;
    cursor: grab;
    touch-action: none;
  }

  .held {
    cursor: grabbing;
  }

  i,
  b {
    position: absolute;
    top: 0;
    left: 0;
    pointer-events: none;
  }

  i {
    background: var(--line-strong);
  }

  .works {
    background: color-mix(in srgb, var(--running) 45%, var(--line-strong));
  }

  /* The part that is seen. */
  b {
    height: 24px;
    background: color-mix(in srgb, var(--ink) 12%, transparent);
    box-shadow: inset 0 0 0 1px var(--ink-muted);
  }

  .strip:hover b,
  .held b {
    box-shadow: inset 0 0 0 1px var(--ink);
  }
</style>
