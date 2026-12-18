<script lang="ts">
  // The bar over every view: the mark, Live, Needs you with its count, the palette, and on the right what the
  // daemon is doing. The use of browsers and memory stays small until it nears its limit.
  import Badge from './Badge.svelte';
  import Icon from './Icon.svelte';
  import Mark from './Mark.svelte';
  import Meter from './Meter.svelte';
  import StateDot from './StateDot.svelte';
  import TopMenu from './TopMenu.svelte';
  import { meterLevel } from '../lib/meter';
  import { sizeText } from '../lib/profiles';
  import type { State } from '../lib/types';
  import { placeOf, routeHash, type Route } from '../lib/view';

  let {
    route,
    waiting,
    limits,
    version,
    lost,
    light,
    ontheme,
    onpalette,
  }: { route: Route; waiting: number; limits: State['limits']; version: string; lost: boolean; light: boolean; ontheme: () => void; onpalette: () => void } = $props();

  const place = $derived(placeOf(route));
  const browsers = $derived(meterLevel(limits.live, limits.maxLive));
  const memory = $derived(limits.memory && limits.memoryBudget ? meterLevel(limits.memory, limits.memoryBudget) : null);
  // The fuller of the two is what the bar shows.
  const memoryFirst = $derived(!!memory && memory.share >= browsers.share);
  const near = $derived(browsers.level !== 'ok' || (memory?.level ?? 'ok') !== 'ok');
  const useTitle = $derived(
    [`Browsers: ${limits.live} running of at most ${limits.maxLive}`, limits.memory ? `Memory: ${sizeText(limits.memory)}${limits.memoryBudget ? ` of ${sizeText(limits.memoryBudget)}` : ''}` : '']
      .filter(Boolean)
      .join('\n'),
  );
</script>

<header class="top">
  <a class="brand" href={routeHash({ view: 'live' })} title="durablebrowsers {version}">
    <Mark size={22} />
    <span class="word">durablebrowsers</span>
  </a>

  <nav class="places" aria-label="durablebrowsers">
    <a class="place" class:on={place === 'live'} href={routeHash({ view: 'live' })} aria-current={place === 'live' ? 'page' : undefined}>Live</a>
    <a class="place" class:on={place === 'needs'} href={routeHash({ view: 'needs' })} aria-current={place === 'needs' ? 'page' : undefined} title="Hand-offs, approvals, failed sessions and limits, in every workspace">
      Needs you
      {#if waiting}<Badge count={waiting} tone="warn" title="{waiting} waiting for you" />{/if}
    </a>
  </nav>

  <button class="search" onclick={onpalette} title="Every command and every tool (Ctrl K)" aria-label="Search or run">
    <Icon name="search" size={14} />
    <span class="ellipsis what">Search or run…</span>
    <kbd>Ctrl K</kbd>
  </button>

  <div class="right">
    <span class="use" class:near role="group" aria-label="Use" title={useTitle}>
      {#if memoryFirst && memory}
        <span class="figure">{near ? 'Memory ' : ''}{Math.round(memory.share * 100)}%</span>
        <Meter used={limits.memory ?? 0} of={limits.memoryBudget ?? 0} label="Memory of the browsers of the budget" />
      {:else}
        <span class="figure">{near ? 'Browsers ' : ''}{limits.live}/{limits.maxLive}</span>
        <Meter used={limits.live} of={limits.maxLive} label="Browsers running of the daemon's most" />
      {/if}
    </span>
    <span class="daemon" title={lost ? 'The daemon does not answer' : `The daemon ${version} answers`}>
      <StateDot state={lost ? 'starting' : 'live'} word={false} label={lost ? 'the daemon does not answer' : 'the daemon answers'} />
    </span>
    <button class="btn quiet icon" onclick={ontheme} title={light ? 'Dark theme' : 'Light theme'} aria-label="Light theme" aria-pressed={light}>
      <Icon name={light ? 'moon' : 'sun'} size={15} />
    </button>
    <TopMenu {route} {version} />
  </div>
</header>

<style>
  .top {
    display: grid;
    grid-template-columns: auto auto minmax(0, 1fr) auto;
    align-items: center;
    gap: 6px;
    height: 50px;
    padding: 0 10px 0 14px;
    border-bottom: 1px solid var(--border);
    background: var(--bar);
  }

  .brand {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    margin-right: 14px;
    font-size: 14px;
    font-weight: 650;
    letter-spacing: -0.01em;
    text-decoration: none;
  }

  .places {
    display: flex;
    align-items: center;
    gap: 2px;
  }

  .place {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    height: 32px;
    padding: 0 11px;
    border-radius: var(--radius-sm);
    color: var(--text-2);
    font-weight: 500;
    text-decoration: none;
    white-space: nowrap;
  }

  .place:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .place.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .search {
    display: flex;
    align-items: center;
    justify-self: center;
    gap: 8px;
    width: min(100%, 400px);
    height: 32px;
    padding: 0 6px 0 11px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-3);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .search:hover {
    border-color: var(--border-strong);
    color: var(--text-2);
  }

  .search .what {
    flex: 1;
  }

  .right {
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .use {
    display: grid;
    grid-template-columns: auto 44px;
    align-items: center;
    gap: 8px;
    margin-right: 8px;
    color: var(--text-3);
    font-size: 11.5px;
    white-space: nowrap;
  }

  .figure {
    font-variant-numeric: tabular-nums;
    text-align: right;
  }

  /* Near a limit the use is the one loud thing of the bar. */
  .use.near {
    height: 26px;
    padding: 0 10px;
    border-radius: 13px;
    background: color-mix(in srgb, var(--starting) 14%, transparent);
    color: var(--starting);
    font-weight: 600;
  }

  .daemon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 26px;
    height: 30px;
  }

  @media (width < 1000px) {
    .word,
    .search kbd {
      display: none;
    }

    .brand {
      margin-right: 6px;
    }

    .use:not(.near) {
      display: none;
    }
  }

  @media (width < 640px) {
    .search .what {
      display: none;
    }

    .search {
      justify-self: end;
      width: 32px;
      padding: 0 8px;
    }
  }
</style>
