<script lang="ts">
  import { PixelArt, STATE_SHAPES } from '@fichtelsystems/ui/shared/pixel';
  import { workArt } from './work.ts';

  /** What an agent does now, or how its last act ended; it always takes the same room. */
  let { tool, failed = false, size = 15 }: { tool?: string | null; failed?: boolean; size?: number } = $props();
</script>

<span class="state" style:width="{size}px" style:height="{size}px">
  {#if tool}<PixelArt art={workArt(tool)} tone="running" {size} />
  {:else if failed}<PixelArt art={STATE_SHAPES.failed} tone="danger" {size} />
  {:else}<PixelArt art={STATE_SHAPES.idle} tone="muted" {size} />{/if}
</span>

<style>
  .state {
    display: grid;
    flex: none;
    place-items: center;
  }
</style>
