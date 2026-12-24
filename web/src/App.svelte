<script lang="ts">
  import Bar from './Bar.svelte';
  import { setDaemon } from './context.ts';
  import type { Daemon } from './daemon/daemon.svelte.ts';
  import History from './history/History.svelte';
  import Live from './live/Live.svelte';
  import { place } from './route.svelte.ts';

  let { daemon }: { daemon: Daemon } = $props();
  // svelte-ignore state_referenced_locally
  setDaemon(daemon);
</script>

<div class="app">
  <Bar />
  <main>
    {#if place.route.view === 'live'}
      <Live />
    {:else}
      <History session={place.route.session} />
    {/if}
  </main>
</div>

<style>
  .app {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr);
    height: 100%;
    min-width: 640px;
  }

  main {
    position: relative;
    min-height: 0;
  }
</style>
