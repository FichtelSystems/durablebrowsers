<script lang="ts">
  import { PixelWordmark, pixelWave } from '@fichtelsystems/ui/shared/pixel';
  import { useDaemon } from './context.ts';
  import Mark from './kit/Mark.svelte';
  import State from './kit/State.svelte';
  import { place } from './route.svelte.ts';
  import UpdateLine from './UpdateLine.svelte';

  const daemon = useDaemon();
  const live = $derived(place.route.view === 'live');
</script>

<header>
  <span class="brand" {@attach pixelWave()}><Mark /><PixelWordmark text="durablebrowsers" cell={2} gap={0} /></span>
  <nav aria-label="Views">
    <a href="#/" aria-current={live ? 'page' : undefined}>Live <span class="count" aria-label="{daemon.count} open">{daemon.known ? daemon.count : ''}</span></a>
    <a href="#/history" aria-current={live ? undefined : 'page'}>History</a>
  </nav>
  <p class="away" role="status">
    {#if daemon.link === 'away' && (daemon.known || !live)}<State tool="browser_open" />durablebrowsers does not answer. It is being started.{/if}
  </p>
  <UpdateLine />
</header>

<style>
  header {
    display: flex;
    gap: 28px;
    align-items: center;
    height: 44px;
    padding: 0 16px;
    border-bottom: 1px solid var(--line);
    background: var(--page);
    white-space: nowrap;
  }

  .brand {
    display: flex;
    flex: none;
    gap: 10px;
    align-items: center;
  }

  nav {
    display: flex;
    flex: none;
    gap: 4px;
    align-self: stretch;
  }

  a {
    display: flex;
    gap: 6px;
    align-items: center;
    padding: 0 10px;
    border-block: 2px solid transparent;
    color: var(--ink-muted);
    text-decoration: none;
  }

  a:hover {
    color: var(--ink);
  }

  a:focus-visible {
    outline-offset: -4px;
  }

  a[aria-current] {
    border-bottom-color: var(--ink);
    color: var(--ink);
    font-weight: 600;
  }

  .count {
    min-width: 2ch;
    color: var(--ink-muted);
    font-weight: 400;
  }

  .away {
    display: flex;
    flex: 1;
    gap: 8px;
    align-items: center;
    min-width: 0;
    margin: 0;
    overflow: hidden;
    color: var(--ink-muted);
  }
</style>
