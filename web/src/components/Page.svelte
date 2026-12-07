<script lang="ts">
  import type { Snippet } from 'svelte';
  let { column = false, children }: { column?: boolean; children: Snippet } = $props();
</script>

<div class="page" class:column>
  {@render children()}
</div>

<style>
  .page {
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 22px 28px 40px;
  }

  .column {
    display: flex;
    flex-direction: column;
  }
</style>
