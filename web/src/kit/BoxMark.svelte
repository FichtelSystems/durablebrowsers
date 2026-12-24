<script lang="ts">
  import type { Box } from '../daemon/types.ts';

  /** The outline of what was acted on. `brief`: for a moment only. */
  let { box, scale, failed = false, brief = false }: { box: Box; scale: number; failed?: boolean; brief?: boolean } = $props();
  const side = (pixels: number) => `${Math.max(2, Math.round(pixels * scale))}px`;
</script>

<!-- On a page the bright pair of the colours reads on any ground, with the dark line around it. -->
<span class={["box", { failed, brief }]} data-scheme="dark" style:left={side(box[0])} style:top={side(box[1])} style:width={side(box[2])} style:height={side(box[3])}></span>

<style>
  .box {
    position: absolute;
    outline: 2px solid var(--success);
    box-shadow: 0 0 0 4px rgb(0 0 0 / 0.6);
    pointer-events: none;
  }

  .failed {
    outline-color: var(--danger);
  }

  .brief {
    animation: brief 1.2s steps(1) forwards;
  }

  @keyframes brief {
    to {
      visibility: hidden;
    }
  }
</style>
