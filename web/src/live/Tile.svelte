<script lang="ts">
  import { untrack } from 'svelte';
  import { useDaemon } from '../context.ts';
  import type { Browser } from '../daemon/types.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import Screen from '../kit/Screen.svelte';
  import State from '../kit/State.svelte';
  import { host } from '../kit/time.ts';
  import type { Placed } from './arrange.ts';
  import { glide } from './glide.ts';

  /** One browser on the wall: its picture and one line. `stop`: the one the Tab key comes to; `named`: with its project. */
  let {
    browser,
    tile,
    stop,
    named,
    onopen,
    onfocus,
    onproject,
  }: { browser: Browser; tile: Placed; stop: boolean; named: boolean; onopen: () => void; onfocus: () => void; onproject?: (project: string | null) => void } = $props();

  /** Narrower than these the line is without the address, or without the project's name. */
  const WIDE = 460;
  const ROOMY = 210;
  /** So long after its last call a page is shown as it moves. */
  const AWAKE = 30_000;

  const daemon = useDaemon();
  const line = $props.id();
  /** Nobody knows what goes on while the daemon is away. */
  const doing = $derived(daemon.link === 'away' ? null : browser.doing);
  const site = $derived(host(browser.url));
  const failed = $derived(!doing && !!browser.last?.error);
  const says = $derived(browser.starting ? 'Starting' : (doing?.text ?? browser.last?.text ?? ''));
  const project = $derived(browser.project ? daemon.projects.get(browser.project) : null);
  let whole = $state<HTMLElement>();

  function sight(element: HTMLElement) {
    return daemon.sight.add(tile.id, element);
  }

  $effect(() => daemon.sight.size(tile.id, tile.width));

  $effect(() => {
    const left = browser.doing ? Infinity : browser.used + AWAKE - Date.now();
    daemon.sight.awake(tile.id, left > 0);
    if (left <= 0 || left === Infinity) return;
    const timer = setTimeout(() => daemon.sight.awake(tile.id, false), left);
    return () => clearTimeout(timer);
  });

  // Not $state: only where it was, for the way to where it is.
  let was: Placed | null = null;
  $effect(() => {
    const now = tile;
    untrack(() => {
      if (was && whole) glide(whole, was, now);
      was = now;
    });
  });
</script>

<div class={["tile", { failed, works: doing }]} bind:this={whole} style:translate="{tile.x}px {tile.y}px" style:width="{tile.width}px" {@attach sight}>
  <button type="button" class="open" data-tile={browser.id} tabindex={stop ? 0 : -1} aria-label={browser.title || site || 'New browser'} aria-describedby={line} onclick={onopen} {onfocus}>
    <Screen {browser} width={tile.width} height={tile.height} />
  </button>
  <div class="line">
    <State tool={browser.starting ? 'browser_open' : doing?.tool} {failed} />
    <span class="says" id={line}>{says}</span>
    {#if tile.width >= WIDE}<span class="site">{site}</span>{/if}
    {#snippet name()}
      {#if tile.width >= ROOMY}<ProjectName {project} />{:else}<ProjectName {project} mark />{/if}
    {/snippet}
    {#if onproject}
      <button type="button" class="project" tabindex={stop ? 0 : -1} aria-label="Only {project?.name ?? 'browsers of no project'}" onclick={() => onproject(browser.project)}>{@render name()}</button>
    {:else if named}
      <span class="project">{@render name()}</span>
    {/if}
  </div>
</div>

<style>
  .tile {
    position: absolute;
    top: 0;
    left: 0;
    color: var(--ink-muted);
    font: var(--text-sm) / 26px var(--font-sans);
    transform-origin: 0 0;
  }

  button {
    padding: 0;
    border: 0;
    background: none;
    color: inherit;
    font: inherit;
    cursor: pointer;
  }

  .open {
    position: relative;
    display: block;
    width: 100%;
    cursor: zoom-in;
  }

  /* A frame that lies on the picture takes no room, so a state moves nothing. */
  .open::before {
    position: absolute;
    z-index: 1;
    inset: 0;
    box-shadow: inset 0 0 0 1px var(--line);
    content: '';
    pointer-events: none;
  }

  .works .open::before {
    box-shadow: inset 0 0 0 1px var(--ink-muted);
  }

  .failed .open::before {
    box-shadow: inset 0 0 0 2px var(--danger);
  }

  .open:hover::before {
    box-shadow: inset 0 0 0 2px var(--ink-muted);
  }

  .failed .open:hover::before {
    box-shadow: inset 0 0 0 3px var(--danger);
  }

  button:focus-visible {
    outline-offset: 1px;
  }

  .line {
    display: flex;
    gap: 6px;
    align-items: center;
    height: 26px;
  }

  .says,
  .site {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .says {
    flex: 1 1 0;
    min-width: 0;
  }

  .works .says {
    color: var(--ink);
  }

  .failed .says {
    color: var(--danger);
  }

  .site {
    flex: 0 1 auto;
    max-width: 30%;
    padding-inline: 6px;
  }

  .project {
    flex: 0 1 auto;
    max-width: 45%;
    min-width: 14px;
  }

  button.project:hover {
    color: var(--ink);
  }
</style>
