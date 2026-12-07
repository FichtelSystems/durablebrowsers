<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  let { bad = false, children }: { bad?: boolean; children: Snippet } = $props();
</script>

<p class="note" class:bad role={bad ? 'alert' : undefined}>
  <Icon name={bad ? 'alert' : 'info'} size={14} />
  <span>{@render children()}</span>
</p>

<style>
  .note {
    display: flex;
    align-items: flex-start;
    gap: 9px;
    margin-bottom: 14px;
    padding: 9px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-2);
  }

  .note :global(.icon) {
    margin-top: 2px;
    color: var(--text-3);
  }

  .bad {
    border-color: color-mix(in srgb, var(--failed) 40%, transparent);
    background: color-mix(in srgb, var(--failed) 7%, var(--surface));
    color: var(--failed);
  }

  .bad :global(.icon) {
    color: var(--failed);
  }
</style>
