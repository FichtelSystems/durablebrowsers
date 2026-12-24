<script lang="ts">
  import { useDaemon } from '../context.ts';
  import Pointer from './Pointer.svelte';
  import { PixelSkeleton } from '@fichtelsystems/ui/shared/pixel';
  import type { Browser } from '../daemon/types.ts';

  /** What one browser shows now, `width` by `height` pixels large, with the agent's pointer on it. */
  let { browser, width, height, large = false }: { browser: Browser; width: number; height: number; large?: boolean } = $props();

  const daemon = useDaemon();
  const aspect = $derived(browser.width > 0 && browser.height > 0 ? browser.width / browser.height : 1.6);
  const across = $derived(Math.round(Math.min(width, height * aspect)));
  const down = $derived(Math.round(across / aspect));
  const landed = $derived(daemon.pointers.get(browser.id));
</script>

<span class={["screen", { away: daemon.link === "away" }]} style:width="{width}px" style:height="{height}px">
  {#if browser.starting}
    <PixelSkeleton height="{height}px" cell={large ? 4 : 2} label="" />
  {:else}
    <span class="page" style:width="{across}px" style:height="{down}px">
      <canvas {@attach (canvas) => daemon.pictures.show(browser.id, canvas, { width: across, height: down })}></canvas>
      {#if landed && browser.width > 0}<Pointer {landed} scale={across / browser.width} {large} />{/if}
    </span>
  {/if}
</span>

<style>
  .screen {
    display: grid;
    place-items: center;
    overflow: hidden;
    background: var(--canvas);
  }

  .page {
    position: relative;
    display: block;
    overflow: hidden;
  }

  canvas {
    display: block;
    width: 100%;
    height: 100%;
  }

  .away {
    filter: grayscale(1);
    opacity: 0.4;
  }
</style>
