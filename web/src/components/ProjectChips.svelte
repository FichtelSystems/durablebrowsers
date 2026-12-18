<script lang="ts">
  // The projects with something running, one click each, All first. The order is the order they were first
  // seen, so a chip never moves under the pointer; one that comes or goes opens or folds its own width.
  import type { Snippet } from 'svelte';
  import ProjectMark from './ProjectMark.svelte';
  import type { Group } from '../lib/projects';
  import { routeHash } from '../lib/view';

  let { groups, chosen, running, children }: { groups: Group[]; chosen: string; running: number; children?: Snippet } = $props();

  const still = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;

  // Width and opacity together, so that the neighbours slide rather than jump.
  function fold(node: HTMLElement) {
    const w = node.offsetWidth;
    return {
      duration: still ? 0 : 180,
      css: (t: number) => `width: ${t * w}px; opacity: ${t}; margin-right: ${(t - 1) * 6}px`,
    };
  }

  const title = (g: Group) =>
    [g.kind === 'project' ? `Project ${g.name}` : g.kind === 'client' ? `Client ${g.name}` : `Workspace ${g.name}`, g.project?.path, g.workspaceName && `in ${g.workspaceName}`]
      .filter(Boolean)
      .join(', ');
</script>

<div class="projectbar">
  <nav class="projects" aria-label="Projects">
    <a class="pj all" class:on={!chosen} href={routeHash({ view: 'live' })} aria-current={!chosen ? 'page' : undefined} title="Every running session, in every workspace">
      <span class="name">All</span><span class="n">{running}</span>
    </a>
    <span class="sep" aria-hidden="true"></span>
    {#each groups as g (g.key)}
      <a class="pj" class:on={g.key === chosen} class:asleep={!g.running} href={routeHash({ view: 'live', project: g.key })} aria-current={g.key === chosen ? 'page' : undefined} title={title(g)} transition:fold>
        <ProjectMark key={g.key} name={g.name} size={20} />
        <span class="name">{g.name}</span>
        {#if g.qualifier}<span class="qual">{g.qualifier}</span>{/if}
        <span class="n">{g.running}</span>
        {#if g.waiting}<span class="wait" title="{g.waiting} {g.waiting === 1 ? 'waits' : 'wait'} for you"></span>{/if}
      </a>
    {/each}
  </nav>
  {#if children}<div class="end">{@render children()}</div>{/if}
</div>

<style>
  .projectbar {
    display: flex;
    flex: none;
    align-items: center;
    gap: 12px;
    height: 46px;
    padding: 0 12px 0 10px;
    border-bottom: 1px solid var(--border);
  }

  .projects {
    display: flex;
    flex: 1;
    align-items: center;
    min-width: 0;
    height: 100%;
    overflow-x: auto;
    overflow-y: hidden;
    scrollbar-width: none;
    /* The row fades out at its end when it scrolls: the chips beyond are a scroll away. */
    mask-image: linear-gradient(to right, var(--text) calc(100% - 24px), transparent);
  }

  .pj {
    position: relative;
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 7px;
    height: 30px;
    margin-right: 6px;
    padding: 0 10px 0 5px;
    border: 1px solid var(--border);
    border-radius: 15px;
    color: var(--text-2);
    font-size: 13px;
    text-decoration: none;
    white-space: nowrap;
    overflow: hidden;
    transition:
      background 0.12s,
      border-color 0.12s,
      color 0.12s;
  }

  .pj:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .pj.on {
    border-color: var(--border-strong);
    background: var(--surface-3);
    color: var(--text);
  }

  .pj:focus-visible {
    outline-offset: -2px;
  }

  .all {
    padding-left: 12px;
  }

  .name {
    font-weight: 550;
  }

  .qual {
    color: var(--text-3);
    font-size: 12px;
  }

  .n {
    min-width: 2ch;
    color: var(--text-3);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  .on .n {
    color: var(--text-2);
  }

  /* Chosen while nothing of it runs: there, but quiet. */
  .asleep:not(:hover) .name {
    color: var(--text-3);
  }

  .wait {
    position: absolute;
    top: 4px;
    left: 20px;
    width: 7px;
    height: 7px;
    border: 1.5px solid var(--bg);
    border-radius: 50%;
    background: var(--starting);
  }

  .sep {
    flex: none;
    width: 1px;
    height: 18px;
    margin: 0 8px 0 2px;
    background: var(--border-strong);
  }

  .end {
    display: flex;
    flex: none;
    align-items: center;
    gap: 8px;
  }
</style>
