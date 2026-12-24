<script lang="ts">
  import type { Doing, Step } from '../daemon/types.ts';
  import StepLine from '../kit/StepLine.svelte';

  /** What the agent did in this browser, the newest at the end, where the list stays unless somebody reads further up. */
  let { steps, doing, loading }: { steps: Step[]; doing: Doing | null; loading: boolean } = $props();

  let list = $state<HTMLElement>();
  let atEnd = true;

  function watchEnd(element: HTMLElement) {
    const seen = new IntersectionObserver((entries) => (atEnd = entries.at(-1)!.isIntersecting), { root: element.parentElement, rootMargin: '0px 0px 40px' });
    seen.observe(element);
    return () => seen.disconnect();
  }

  $effect(() => {
    void [steps, doing];
    if (list && atEnd) list.scrollTop = list.scrollHeight;
  });
</script>

<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<div class="list ui-fade" bind:this={list} role="region" aria-label="Last steps" aria-busy={loading} tabindex="0">
  <ol>
    {#each steps as step (step.n)}
      <li><StepLine {step} /></li>
    {/each}
    {#if doing}<li><StepLine {doing} /></li>{/if}
  </ol>
  <span class="end" {@attach watchEnd}></span>
</div>

<style>
  .list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    scrollbar-width: thin;
    scrollbar-color: var(--line-strong) transparent;
    scrollbar-gutter: stable;
  }

  .list:focus-visible {
    outline-offset: -2px;
  }

  ol {
    margin: 0;
    padding: 6px 0;
    list-style: none;
  }

  .end {
    display: block;
    height: 1px;
  }
</style>
