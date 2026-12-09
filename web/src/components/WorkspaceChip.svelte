<script lang="ts">
  // Whose a session is, on All workspaces: its workspace's name. Nothing when name is "".
  let { name }: { name: string } = $props();
</script>

{#if name}<span class="chip ws" title="Workspace {name}"><span class="ellipsis">{name}</span></span>{/if}

<style>
  .ws {
    flex: 0 1 auto;
    min-width: 0;
    max-width: 120px;
    height: 18px;
    padding: 0 6px;
    color: var(--text-3);
    font-size: 10.5px;
    font-weight: 500;
  }
</style>
