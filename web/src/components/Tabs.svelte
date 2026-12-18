<script lang="ts" generics="T extends string">
  // The tabs of one place (Setup or Library): links, so that a tab is an address and the keyboard reaches it.
  // `end` sits at the row's right end: the workspace a view of one workspace shows.
  import type { Snippet } from 'svelte';
  import Badge from './Badge.svelte';

  type TabLink = { id: T; label: string; href: string; count?: number; tone?: 'warn' | 'bad'; title?: string };
  let { tabs, current, label, end }: { tabs: TabLink[]; current: T; label: string; end?: Snippet } = $props();
</script>

<nav class="tabs" aria-label={label}>
  <span class="place">{label}</span>
  {#each tabs as t (t.id)}
    <a class="tab" class:on={t.id === current} href={t.href} aria-current={t.id === current ? 'page' : undefined} title={t.title}>
      <span>{t.label}</span>
      {#if t.count}<Badge count={t.count} tone={t.tone ?? 'warn'} />{/if}
    </a>
  {/each}
  {#if end}<span class="grow"></span><span class="end">{@render end()}</span>{/if}
</nav>

<style>
  .tabs {
    display: flex;
    flex: none;
    align-items: stretch;
    gap: 2px;
    height: 40px;
    padding: 0 16px;
    border-bottom: 1px solid var(--border);
    overflow-x: auto;
    scrollbar-width: none;
  }

  .place {
    display: inline-flex;
    flex: none;
    align-items: center;
    margin-right: 10px;
    padding-right: 16px;
    border-right: 1px solid var(--border);
    color: var(--text-3);
    font-size: 12px;
    font-weight: 600;
    align-self: center;
    height: 18px;
  }

  .grow {
    flex: 1;
  }

  .end {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 8px;
    color: var(--text-3);
    font-size: 12px;
  }

  .tab {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 6px;
    padding: 0 10px;
    border-bottom: 2px solid transparent;
    color: var(--text-3);
    font-size: 13px;
    font-weight: 500;
    text-decoration: none;
    white-space: nowrap;
  }

  .tab:hover {
    color: var(--text);
  }

  .tab.on {
    border-bottom-color: var(--text);
    color: var(--text);
  }

  .tab:focus-visible {
    outline: 2px solid var(--focus);
    outline-offset: -4px;
    border-radius: var(--radius-sm);
  }
</style>
