<script lang="ts">
  import type { Snippet } from 'svelte';
  let { title, count, about = '', actions, children }: { title: string; count?: number; about?: string; actions?: Snippet; children: Snippet } = $props();
</script>

<section class="section">
  <div class="head">
    <h2 class="caps">{title}{#if count !== undefined}<span class="count">{count}</span>{/if}</h2>
    {#if about}<p class="muted about">{about}</p>{/if}
    <span class="grow"></span>
    {#if actions}<div class="actions">{@render actions()}</div>{/if}
  </div>
  {@render children()}
</section>

<style>
  .section {
    margin-bottom: 26px;
  }

  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 6px 12px;
    margin-bottom: 8px;
  }

  .count {
    margin-left: 6px;
    color: var(--text-2);
  }

  .about {
    font-size: 12px;
  }

  .grow {
    flex: 1;
  }

  .actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }
</style>
