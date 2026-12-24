<script lang="ts">
  import type { Doing, Step } from '../daemon/types.ts';
  import State from './State.svelte';
  import { second } from './time.ts';

  /** One step in a list: how it ended, or that it runs, what it was, and when. */
  let { step, doing }: { step?: Step; doing?: Doing } = $props();
  const failed = $derived(!!step?.error);
</script>

<span class={["step", { failed, doing }]}>
  <State tool={doing?.tool} {failed} />
  <span class="text">{doing?.text ?? step?.text}{#if failed}<span class="ui-sr-only">, failed</span>{/if}</span>
  <time>{second(doing?.since ?? step?.at ?? 0)}</time>
</span>

<style>
  .step {
    display: grid;
    grid-template-columns: 15px minmax(0, 1fr) auto;
    gap: 8px;
    align-items: start;
    padding: 5px 0;
    color: var(--ink-muted);
    font-size: var(--text-md);
    line-height: 18px;
  }

  .step > :global(.state) {
    margin-top: 1px;
  }

  .text {
    overflow-wrap: anywhere;
  }

  .doing .text {
    color: var(--ink);
  }

  .failed .text {
    color: var(--danger);
  }

  time {
    font-size: var(--text-sm);
  }
</style>
