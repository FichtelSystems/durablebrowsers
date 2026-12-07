<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon, { type IconName } from './Icon.svelte';

  let {
    icon,
    title,
    children,
    actions,
    small = false,
  }: { icon: IconName; title: string; children?: Snippet; actions?: Snippet; small?: boolean } = $props();
</script>

<div class="empty" class:small>
  <span class="badge"><Icon name={icon} size={small ? 18 : 22} /></span>
  <p class="title">{title}</p>
  {#if children}<p class="text">{@render children()}</p>{/if}
  {#if actions}<div class="actions">{@render actions()}</div>{/if}
</div>

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    max-width: 440px;
    margin: 40px auto;
    padding: 0 16px;
    text-align: center;
  }

  .small {
    margin: 16px auto;
  }

  .badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    height: 44px;
    margin-bottom: 6px;
    border: 1px solid var(--border);
    border-radius: var(--radius-lg);
    background: var(--surface-2);
    color: var(--text-2);
  }

  .small .badge {
    width: 36px;
    height: 36px;
  }

  .title {
    color: var(--text);
    font-size: 14px;
    font-weight: 600;
  }

  .text {
    color: var(--text-3);
  }

  .actions {
    display: flex;
    gap: 8px;
    margin-top: 10px;
  }
</style>
