<script lang="ts">
  // A flash over a session's picture when it takes one, with the count of that flash. Lies over its
  // parent (which is positioned) and takes no pointer.
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import type { Event } from '../lib/types';
  import { FLASH_MS, pictureWords, Shutter } from '../lib/shutter';

  let { event }: { event: Event | null | undefined } = $props();

  const shutter = new Shutter(untrack(() => event));
  let count = $state(0);
  let shots = $state(0);
  let timer: ReturnType<typeof setTimeout> | undefined;

  $effect(() => {
    const e = event;
    untrack(() => {
      if (!shutter.seen(e, count > 0)) return;
      count = shutter.count;
      shots++;
      clearTimeout(timer);
      timer = setTimeout(() => {
        shutter.done();
        count = 0;
      }, FLASH_MS);
    });
  });

  $effect(() => () => clearTimeout(timer));
</script>

{#if count > 0}
  {#key shots}
    <span class="flash" aria-hidden="true"></span>
  {/key}
  <span class="label" role="status"><Icon name="camera" size={12} />{pictureWords(count)}</span>
{/if}

<style>
  .flash {
    position: absolute;
    inset: 0;
    z-index: 2;
    border: 2px solid var(--agent);
    border-radius: inherit;
    background: color-mix(in srgb, var(--agent) 22%, transparent);
    pointer-events: none;
    animation: flash 0.7s ease-out forwards;
  }

  @keyframes flash {
    0% {
      opacity: 0;
    }
    15% {
      opacity: 1;
    }
    100% {
      opacity: 0;
    }
  }

  .label {
    position: absolute;
    bottom: 8px;
    left: 8px;
    z-index: 3;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 2px 8px;
    border: 1px solid color-mix(in srgb, var(--agent) 60%, transparent);
    border-radius: var(--radius-sm);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    color: var(--agent);
    font-size: 11px;
    font-weight: 600;
    pointer-events: none;
    animation: label 0.2s ease-out;
  }

  @keyframes label {
    from {
      opacity: 0;
      transform: translateY(3px);
    }
  }

  /* Without motion: the outline shows for the flash, the colour stays faint and nothing moves. */
  @media (prefers-reduced-motion: reduce) {
    .flash {
      background: color-mix(in srgb, var(--agent) 8%, transparent);
      animation: none;
    }

    .label {
      animation: none;
    }
  }
</style>
