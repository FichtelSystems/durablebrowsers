<script lang="ts">
  // The top bar's menu: what is set up once (Setup) and what agents build up over time (Library). A popover,
  // so that its links are in the page also while it is closed, and Escape or a click beside it closes it.
  import Icon, { type IconName } from './Icon.svelte';
  import { places, routeHash, tabOf, type Route } from '../lib/view';

  let { route, version }: { route: Route; version: string } = $props();

  let box = $state<HTMLElement>();
  const current = $derived(tabOf(route));
  const groups = [places.setup, places.library];
</script>

<button class="btn quiet icon trigger" class:on={groups.some((g) => g.tabs.some((t) => t.id === current))} popovertarget="menu" aria-label="Menu" title="Setup and Library">
  <Icon name="menu" size={17} />
</button>
<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
<div id="menu" class="menu" popover="auto" bind:this={box} onclick={(e) => (e.target as Element).closest('a') && box?.hidePopover()}>
  {#each groups as g (g.label)}
    <section aria-label={g.label}>
      <h2>{g.label}</h2>
      {#each g.tabs as t (t.id)}
        <a class="item" class:on={t.id === current} href={routeHash(t.route)} aria-current={t.id === current ? 'page' : undefined}>
          <Icon name={t.icon as IconName} size={15} />
          <span class="label">{t.label}</span>
          <span class="hint">{t.hint}</span>
        </a>
      {/each}
    </section>
  {/each}
  <p class="foot">durablebrowsers {version}</p>
</div>

<style>
  .trigger {
    border-radius: var(--radius-sm);
  }

  /* On a page of Setup or Library the menu is where the page came from. */
  .trigger.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .menu {
    position: fixed;
    inset: 50px 10px auto auto;
    width: min(560px, calc(100vw - 20px));
    max-height: calc(100vh - 64px);
    margin: 0;
    padding: 10px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow-lg);
    overflow: auto;
  }

  .menu:popover-open {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 4px 10px;
  }

  section {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  h2 {
    padding: 6px 10px 6px;
    color: var(--text-3);
    font-size: 12px;
    font-weight: 600;
  }

  .item {
    display: grid;
    grid-template-columns: 16px 1fr;
    align-items: center;
    column-gap: 10px;
    padding: 7px 10px;
    border-radius: var(--radius-sm);
    color: var(--text-2);
    text-decoration: none;
  }

  .item :global(.icon) {
    grid-row: span 2;
    align-self: start;
    margin-top: 2px;
    color: var(--text-3);
  }

  .item:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .item.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .item:hover :global(.icon),
  .item.on :global(.icon) {
    color: var(--text);
  }

  .label {
    font-weight: 550;
  }

  .hint {
    overflow: hidden;
    color: var(--text-3);
    font-size: 12px;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .foot {
    grid-column: 1 / -1;
    margin-top: 6px;
    padding: 8px 10px 2px;
    border-top: 1px solid var(--border);
    color: var(--text-3);
    font-size: 11.5px;
  }

  @media (width < 560px) {
    .menu:popover-open {
      grid-template-columns: 1fr;
    }
  }
</style>
