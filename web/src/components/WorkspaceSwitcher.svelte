<script lang="ts">
  import type { Counts, Workspace } from '../lib/types';
  import { ALL } from '../lib/view';
  import Badge from './Badge.svelte';
  import Icon from './Icon.svelte';

  let {
    workspaces,
    counts,
    current,
    onchoose,
    onnew,
  }: { workspaces: Workspace[]; counts: Counts['workspaces']; current: string; onchoose: (id: string) => void; onnew: () => void } = $props();

  let open = $state(false);
  let box = $state<HTMLElement>();
  const all = $derived(current === ALL);
  const here = $derived(workspaces.find((w) => w.id === current));
  const failed = $derived(all ? 0 : workspaces.reduce((n, w) => (w.id === current ? n : n + (counts[w.id]?.failed ?? 0)), 0));
  const total = $derived(workspaces.reduce((n, w) => n + (counts[w.id]?.sessions ?? 0), 0));

  function pick(id: string) {
    open = false;
    onchoose(id);
    box?.querySelector<HTMLElement>('.current')?.focus();
  }

  function onkeydown(e: KeyboardEvent) {
    if (!open) return;
    if (e.key === 'Escape') {
      e.preventDefault();
      open = false;
      box?.querySelector<HTMLElement>('.current')?.focus();
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      const items = [...(box?.querySelectorAll<HTMLElement>('.menu button') ?? [])];
      const at = items.indexOf(document.activeElement as HTMLElement);
      items[(at + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length]?.focus();
    }
  }

  function onwindow(e: MouseEvent) {
    if (open && box && !box.contains(e.target as Node)) open = false;
  }
</script>

<svelte:window onclick={onwindow} />

{#snippet row(ws: Workspace)}
  {@const c = counts[ws.id]}
  <span class="avatar" aria-hidden="true">{ws.name.slice(0, 1).toUpperCase()}</span>
  <span class="ellipsis name">{ws.name}</span>
  {#if ws.managedBy}<span class="by ellipsis">{ws.managedBy.name}</span>{/if}
  {#if c?.failed}<Badge count={c.failed} tone="bad" title="{c.failed} failed" />{/if}
  <span class="count" title="{c?.sessions ?? 0} sessions">{c?.sessions || ''}</span>
{/snippet}

{#snippet allRow()}
  <span class="avatar" aria-hidden="true"><Icon name="layers" size={11} /></span>
  <span class="ellipsis name">All workspaces</span>
  <span class="count" title="{total} sessions">{total || ''}</span>
{/snippet}

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="switcher" bind:this={box} {onkeydown}>
  <button
    class="current"
    aria-haspopup="true"
    aria-expanded={open}
    title={all ? 'The sessions of every workspace: choose one' : here?.managedBy ? `Workspace ${here.name}, managed by the app ${here.managedBy.name}` : 'The workspace shown: choose another'}
    onclick={() => (open = !open)}
  >
    {#if all}{@render allRow()}{:else if here}{@render row(here)}{:else}<span class="ellipsis name muted">No workspace</span>{/if}
    {#if failed && !open}<span class="elsewhere" title="{failed} failed in other workspaces"></span>{/if}
    <Icon name="updown" size={14} />
  </button>
  {#if open}
    <div class="menu card" role="menu" aria-label="Workspaces">
      {#each workspaces as ws (ws.id)}
        <!-- svelte-ignore a11y_autofocus -->
        <button class="item" class:on={ws.id === current} role="menuitemradio" aria-checked={ws.id === current} autofocus={ws.id === current} onclick={() => pick(ws.id)}>
          {@render row(ws)}
        </button>
      {/each}
      {#if workspaces.length}
        <!-- svelte-ignore a11y_autofocus -->
        <button class="item every" class:on={all} role="menuitemradio" aria-checked={all} autofocus={all} onclick={() => pick(ALL)} title="The sessions of every workspace, each marked with its workspace">
          {@render allRow()}
        </button>
      {/if}
      <button class="item new" role="menuitem" onclick={() => ((open = false), onnew())}><Icon name="plus" size={14} /><span class="name">New workspace</span></button>
    </div>
  {/if}
</div>

<style>
  .switcher {
    position: relative;
    margin-bottom: 2px;
  }

  .current,
  .item {
    display: flex;
    align-items: center;
    gap: 9px;
    width: 100%;
    height: 34px;
    padding: 0 8px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .current {
    border-color: var(--border);
    background: var(--surface);
    font-weight: 500;
  }

  .current:hover {
    border-color: var(--border-strong);
  }

  .current :global(svg) {
    flex: none;
    color: var(--text-3);
  }

  .name {
    flex: 1;
  }

  .menu {
    position: absolute;
    z-index: 20;
    top: calc(100% + 4px);
    right: 0;
    left: 0;
    display: flex;
    flex-direction: column;
    gap: 1px;
    max-height: 60vh;
    padding: 4px;
    overflow: auto;
    box-shadow: var(--shadow-lg);
  }

  .item {
    height: 30px;
    color: var(--text-2);
  }

  .item:hover,
  .item:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }

  .new {
    margin-top: 3px;
    border-top: 1px solid var(--border);
    border-radius: 0 0 var(--radius-sm) var(--radius-sm);
  }

  .every {
    margin-top: 3px;
    border-top: 1px solid var(--border);
    border-radius: 0 0 var(--radius-sm) var(--radius-sm);
  }

  .new :global(svg) {
    flex: none;
    width: 18px;
  }

  .item.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .avatar {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 18px;
    height: 18px;
    border: 1px solid var(--border-strong);
    border-radius: 5px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: 10px;
    font-weight: 600;
  }

  .current .avatar,
  .item.on .avatar {
    border-color: var(--text-3);
    background: var(--text);
    color: var(--bg);
  }

  .by {
    flex: 0 1 auto;
    max-width: 40%;
    color: var(--text-3);
    font-size: 11px;
  }

  .count {
    min-width: 12px;
    color: var(--text-3);
    font-size: 11px;
    font-weight: 400;
    text-align: right;
  }

  .elsewhere {
    flex: none;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--failed);
  }
</style>
