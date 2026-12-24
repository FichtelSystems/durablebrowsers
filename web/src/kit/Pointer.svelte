<script lang="ts" module>
  import { definePixelArt } from '@fichtelsystems/ui/shared/pixel';

  // Light with a dark edge: it lies on pages of any colour.
  const ARROW = definePixelArt({
    tones: { k: '#111', w: '#fff' },
    frames: `
      k.........
      kk........
      kwk.......
      kwwk......
      kwwwk.....
      kwwwwk....
      kwwwwwk...
      kwwkkkkk..
      kwk.......
      kk........
    `,
  });
</script>

<script lang="ts">
  import { PixelArt } from '@fichtelsystems/ui/shared/pixel';
  import type { Landed } from '../daemon/daemon.svelte.ts';
  import BoxMark from './BoxMark.svelte';

  /** `scale`: pixels on the screen for one of the page. */
  let { landed, scale, large = false }: { landed: Landed; scale: number; large?: boolean } = $props();
</script>

{#key landed.turn}
  {#if landed.box}<BoxMark box={landed.box} {scale} brief />{/if}
{/key}
<!-- Each landing starts the clock anew, and the arrow still comes from its last place. -->
<span class={["arrow", { again: landed.turn % 2 === 0 }]} style:translate="{Math.round(landed.x * scale)}px {Math.round(landed.y * scale)}px"><PixelArt art={ARROW} size={large ? 30 : 20} /></span>

<style>
  .arrow {
    position: absolute;
    top: 0;
    left: 0;
    display: grid;
    animation: stands 4s steps(1) forwards;
    transition: translate calc(var(--dur-step) * 2) steps(5);
  }

  .again {
    animation-name: stands-again;
  }

  @keyframes stands {
    to {
      visibility: hidden;
    }
  }

  @keyframes stands-again {
    to {
      visibility: hidden;
    }
  }
</style>
