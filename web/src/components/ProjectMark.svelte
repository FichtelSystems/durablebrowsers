<script lang="ts">
  // A project's mark: two letters of its name in one of a few shapes and fills, chosen by its key. No colour
  // of its own: colour belongs to a state.
  import { markStyle, monogram } from '../lib/projects';

  let { key, name, size = 20 }: { key: string; name: string; size?: number } = $props();
  const style = $derived(markStyle(key));
  const letters = $derived(monogram(name));
</script>

<svg class="pmark {style.fill}" viewBox="0 0 24 24" width={size} height={size} aria-hidden="true" focusable="false">
  {#if style.shape === 'circle'}
    <circle class="shape" cx="12" cy="12" r="11" />
  {:else if style.shape === 'square'}
    <rect class="shape" x="1" y="1" width="22" height="22" rx="5" />
  {:else if style.shape === 'hexagon'}
    <path class="shape" d="M10.5 1.4a3 3 0 0 1 3 0l7.8 4.5a3 3 0 0 1 1.5 2.6v7a3 3 0 0 1-1.5 2.6l-7.8 4.5a3 3 0 0 1-3 0l-7.8-4.5a3 3 0 0 1-1.5-2.6v-7a3 3 0 0 1 1.5-2.6z" />
  {:else}
    <path class="shape" d="M1 5a4 4 0 0 1 4-4h11.5L23 7.5V19a4 4 0 0 1-4 4H5a4 4 0 0 1-4-4z" />
  {/if}
  <text x="12" y="12.2" class:wide={letters.length > 1 && letters === letters.toUpperCase()}>{letters}</text>
</svg>

<style>
  .pmark {
    flex: none;
    display: block;
  }

  text {
    font-family: var(--font);
    font-size: 11.5px;
    font-weight: 700;
    letter-spacing: -0.02em;
    text-anchor: middle;
    dominant-baseline: central;
  }

  /* Two capitals take more room than a capital and a small letter. */
  text.wide {
    font-size: 10px;
  }

  .solid .shape {
    fill: var(--text-2);
  }

  .solid text {
    fill: var(--bg);
  }

  .soft .shape {
    fill: var(--surface-3);
    stroke: var(--border-strong);
    stroke-width: 1;
  }

  .soft text {
    fill: var(--text);
  }

  .line .shape {
    fill: none;
    stroke: var(--text-3);
    stroke-width: 1.4;
  }

  .line text {
    fill: var(--text-2);
  }
</style>
