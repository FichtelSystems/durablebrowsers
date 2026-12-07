<script lang="ts">
  // By default it flows in the page's own scroll; with `box` it is framed and scrolls in itself (up to
  // `height`), for a list that may grow long beside other things on the page. `grid` lays the children
  // out as tiles, otherwise they stack. With `count` it is a windowed list for a long one: `row(i)`
  // draws row i, every row is `rowHeight` high, and only the rows in view (and a few beyond) are in the
  // DOM, however long the list is.
  import type { Snippet } from 'svelte';
  import { ROW_HEIGHT, nearEnd, windowOf } from '../lib/activity';

  let {
    box = false,
    grid = false,
    height = '360px',
    count,
    rowHeight = ROW_HEIGHT,
    row,
    first = '',
    onnearend,
    label = '',
    children,
  }: {
    box?: boolean;
    grid?: boolean;
    height?: string;
    count?: number;
    rowHeight?: number;
    row?: Snippet<[number]>;
    first?: string;
    onnearend?: () => void;
    label?: string;
    children?: Snippet;
  } = $props();

  let scroller = $state<HTMLDivElement>();
  let scrollTop = $state(0);
  let viewport = $state(0);

  const win = $derived(windowOf(scrollTop, viewport, count ?? 0, rowHeight));
  const visible = $derived(Array.from({ length: win.end - win.start }, (_, k) => win.start + k));

  $effect(() => {
    if (count !== undefined && nearEnd(win.end, count)) onnearend?.();
  });

  let seen = { first: '', count: 0 };
  $effect.pre(() => {
    const now = { first, count: count ?? 0 };
    if (scroller && scroller.scrollTop > 0 && seen.first && now.first !== seen.first && now.count > seen.count) {
      scroller.scrollTop += (now.count - seen.count) * rowHeight;
    }
    seen = now;
  });
</script>

{#if count !== undefined && row}
  <div
    class="list box"
    style:height
    bind:this={scroller}
    bind:clientHeight={viewport}
    onscroll={() => (scrollTop = scroller?.scrollTop ?? 0)}
    role="log"
    aria-label={label || undefined}
  >
    <div class="space" style:height="{count * rowHeight}px">
      <div class="rows" style:transform="translateY({win.start * rowHeight}px)">
        {#each visible as i (i)}
          <div class="row" style:height="{rowHeight}px">{@render row(i)}</div>
        {/each}
      </div>
    </div>
  </div>
{:else}
  <div class="list" class:box class:grid style:max-height={box ? height : undefined}>
    {@render children?.()}
  </div>
{/if}

<style>
  .box {
    overflow: auto;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }

  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
    gap: 12px;
  }

  .space {
    position: relative;
  }

  .rows {
    position: absolute;
    inset: 0 0 auto 0;
  }

  .row {
    overflow: hidden;
    border-bottom: 1px solid var(--border);
    box-sizing: border-box;
  }
</style>
