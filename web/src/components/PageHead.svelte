<script lang="ts">
  import type { Snippet } from 'svelte';
  let { title, sub, children, actions }: { title?: string; sub?: string; children?: Snippet; actions?: Snippet } = $props();
</script>

<div class="head">
  {#if title || sub}
    <div class="titles">
      {#if title}<h1>{title}</h1>{/if}
      {#if sub}<p class="sub">{sub}</p>{/if}
    </div>
  {/if}
  {@render children?.()}
  <span class="grow"></span>
  {#if actions}<div class="actions">{@render actions()}</div>{/if}
</div>

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 14px;
    min-height: var(--ctl);
    margin-bottom: 18px;
  }

  .titles {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }

  h1 {
    font-size: 18px;
    font-weight: 650;
    letter-spacing: -0.015em;
  }

  .sub {
    color: var(--text-3);
  }

  .grow {
    flex: 1;
  }

  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
</style>
