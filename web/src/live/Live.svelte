<script lang="ts">
  import { IconButton, ZoomControl, zoomStep } from '@fichtelsystems/ui/shared/button';
  import { onDestroy, tick } from 'svelte';
  import { useDaemon } from '../context.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import { arrange, neighbour, roomFor, type Shape } from './arrange.ts';
  import Enlarged from './Enlarged.svelte';
  import type { Box } from './glide.ts';
  import Nothing from './Nothing.svelte';
  import { Plan } from './plan.ts';
  import Strip from './Strip.svelte';
  import Tile from './Tile.svelte';

  const PADDING = 12;
  /** How large the browsers are; at 1 all of them just fit. */
  const SIZES = [0.5, 0.65, 0.8, 1, 1.15, 1.3, 1.5, 1.75, 2, 2.5, 3];
  const KEPT = 'durablebrowsers.size';

  const daemon = useDaemon();
  /** Of the part of the view that the browsers have, without the bar under them. */
  let width = $state(0);
  let height = $state(0);
  let wall = $state<HTMLElement>();
  let left = $state(0);
  let size = $state(SIZES.includes(Number(localStorage.getItem(KEPT))) ? Number(localStorage.getItem(KEPT)) : 1);
  /** The browser the keys stand on, and the one that is shown large. */
  let current = $state<string | null>(null);
  let large = $state<string | null>(null);
  /** The project that has the wall for itself; undefined for all. */
  let only = $state<string | null>();
  let shapes = $state.raw<Shape[]>([]);

  const open = $derived([...daemon.browsers.values()]);
  const alone = $derived(only !== undefined && open.some((browser) => browser.project === only));
  const wanted = $derived(alone ? open.filter((browser) => browser.project === only) : open);
  const several = $derived(new Set(open.map((browser) => browser.project)).size > 1);
  const room = $derived({ width: width - 2 * PADDING, height: height - 2 * PADDING });
  const placed = $derived(arrange(shapes, roomFor(room, size)));
  // One that has just closed leaves the plan a moment later.
  const tiles = $derived(placed.tiles.filter((tile) => daemon.browsers.has(tile.id)));
  const scrolls = $derived(placed.width > room.width + 1);
  const stop = $derived(tiles.some((tile) => tile.id === current) ? current : (tiles[0]?.id ?? null));

  const plan = new Plan((next) => (shapes = next));
  $effect(() => plan.offer(wanted));
  $effect(() => plan.hold(large !== null));
  $effect(() => localStorage.setItem(KEPT, String(size)));
  onDestroy(() => plan.end());

  const tileOf = (id: string | null) => (id ? wall?.querySelector<HTMLElement>(`[data-tile="${CSS.escape(id)}"]`) : null);

  /** Where a browser stands on the screen. */
  function boxOf(id: string): Box | null {
    return tileOf(id)?.getBoundingClientRect() ?? null;
  }

  /** Another size keeps what was in the middle there. */
  async function resize(next: number) {
    const middle = wall ? (wall.scrollLeft + width / 2) / wall.scrollWidth : 0.5;
    size = next;
    await tick();
    if (wall) wall.scrollLeft = middle * wall.scrollWidth - width / 2;
  }

  /** The wheel goes sideways, as the wall does; with Ctrl it changes the size. */
  function wheel(node: HTMLElement) {
    let turned = 0;
    const turn = (event: WheelEvent) => {
      plan.touched();
      if (event.ctrlKey) {
        event.preventDefault();
        turned += event.deltaY;
        if (Math.abs(turned) < 40) return;
        void resize(zoomStep(SIZES, size, turned > 0 ? -1 : 1));
        turned = 0;
      } else if (scrolls && !event.deltaX && !event.shiftKey) {
        event.preventDefault();
        node.scrollLeft += event.deltaY * (event.deltaMode === 1 ? 32 : 1);
      }
    };
    node.addEventListener('wheel', turn, { passive: false });
    return () => node.removeEventListener('wheel', turn);
  }

  function walk(event: KeyboardEvent) {
    if (event.ctrlKey || event.altKey || event.metaKey) return;
    plan.touched();
    if (event.key === 'Escape' && alone) return void show(undefined);
    const to = stop && neighbour(tiles, stop, event.key);
    if (!to) return;
    event.preventDefault();
    tileOf(to)?.focus();
  }

  /** The next one while one is large, in the order of the wall. */
  function next(by: 1 | -1) {
    const order = tiles.map((tile) => tile.id);
    if (order.length === 0) return;
    const at = order.indexOf(large ?? '');
    // One that closed has no place any more: on from where the wall begins.
    large = at < 0 ? order[0]! : order[(at + by + order.length) % order.length]!;
    tileOf(large)?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
  }

  async function back() {
    const was = large;
    large = null;
    await tick();
    tileOf(was && daemon.browsers.has(was) ? was : stop)?.focus({ preventScroll: true });
  }

  async function show(project: string | null | undefined) {
    only = project;
    await tick();
    tileOf(stop)?.focus();
  }
</script>

<div class="live">
  <!-- Its size is the room of the view, not what stands in it. -->
  <div class="room" bind:clientWidth={width} bind:clientHeight={height}>
    {#if width > 0 && open.length > 0}
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
      <div
        id="wall"
        class="wall"
        bind:this={wall}
        inert={large !== null}
        onkeydown={walk}
        onpointermove={() => plan.touched()}
        onscroll={(event) => (left = event.currentTarget.scrollLeft)}
        role="group"
        aria-label="Open browsers"
        {@attach wheel}
      >
        <h1 class="ui-sr-only">Live</h1>
        <div class="all" style:width="{placed.width}px" style:height="{placed.height}px">
          {#each tiles as tile (tile.id)}
            <Tile
              browser={daemon.browsers.get(tile.id)!}
              {tile}
              stop={tile.id === stop}
              named={!alone}
              onfocus={() => (current = tile.id)}
              onopen={() => (large = tile.id)}
              onproject={several && !alone ? show : undefined}
            />
          {/each}
        </div>
      </div>
    {:else if width > 0 && large === null && (daemon.known || daemon.link === 'away')}
      <Nothing />
    {/if}
  </div>
  {#if open.length > 0}
    <footer inert={large !== null}>
      {#if alone}
        <span class="only"><ProjectName project={only ? daemon.projects.get(only) : null} /><IconButton icon="x" label="All projects" hint={false} size="sm" onclick={() => show(undefined)} /></span>
      {/if}
      {#if scrolls}
        <Strip {tiles} wall={placed} {room} left={Math.max(0, left)} working={(id) => !!daemon.browsers.get(id)?.doing} onleft={(to) => wall && (wall.scrollLeft = to)} />
      {:else}
        <span class="fits"></span>
      {/if}
      <ZoomControl value={size} steps={SIZES} onchange={resize} keys size="sm" labels={{ group: 'Size of the browsers', zoomOut: 'Smaller', zoomIn: 'Larger', reset: 'All of them fit' }} />
    </footer>
  {/if}
  {#if large !== null}
    <Enlarged id={large} from={boxOf} onnext={next} onback={back} />
  {/if}
</div>

<style>
  .live {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .room {
    position: relative;
    flex: 1 1 0;
    min-height: 0;
  }

  /* It scrolls by the bar under it, which lies on nothing. */
  .wall {
    display: flex;
    height: 100%;
    overflow: auto hidden;
    scrollbar-width: none;
  }

  .all {
    position: relative;
    flex: none;
    margin: auto;
    border: solid transparent;
    border-width: 0 12px;
    box-sizing: content-box;
  }

  footer {
    display: flex;
    flex: none;
    gap: 16px;
    align-items: center;
    height: 40px;
    padding: 0 12px;
    border-top: 1px solid var(--line);
  }

  .fits {
    flex: 1;
  }

  .only {
    display: flex;
    flex: none;
    gap: 6px;
    align-items: center;
    max-width: 30%;
    font-size: var(--text-md);
    font-weight: 600;
  }
</style>
