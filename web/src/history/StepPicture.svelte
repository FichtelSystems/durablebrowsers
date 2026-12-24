<script lang="ts">
  import { useDaemon } from '../context.ts';
  import { paint } from '../daemon/pictures.ts';
  import type { Step } from '../daemon/types.ts';
  import BoxMark from '../kit/BoxMark.svelte';
  import type { Side } from './keys.ts';

  /** The picture before or after a step, as large as it fits, with what was acted on outlined on the one before. */
  let { step, side, onwheel }: { step: Step | undefined; side: Side; onwheel: (by: number) => void } = $props();

  const daemon = useDaemon();
  let width = $state(0);
  let height = $state(0);
  let canvas = $state<HTMLCanvasElement>();
  const picture = $derived(step ? step[side] : null);
  /** What is drawn now: the last picture stays until the next one is there. */
  let drawn = $state.raw<{ picture: string; aspect: number } | null>(null);
  const across = $derived(drawn ? Math.floor(Math.min(width, height * drawn.aspect)) : 0);

  $effect(() => {
    const [id, on] = [picture, canvas];
    if (!id || !on) return;
    let left = false;
    void daemon.history
      .picture(id)
      .then((blob) => createImageBitmap(blob))
      .then((bitmap) => {
        if (!left) {
          paint(on, bitmap);
          drawn = { picture: id, aspect: bitmap.width / bitmap.height };
        }
        bitmap.close();
      })
      .catch(() => {
        if (!left) drawn = null;
      });
    return () => {
      left = true;
    };
  });

  function wheel(element: HTMLElement) {
    let turned = 0;
    const turn = (event: WheelEvent) => {
      if (event.ctrlKey) return;
      event.preventDefault();
      turned += event.deltaY;
      if (Math.abs(turned) < 60) return;
      onwheel(turned);
      turned = 0;
    };
    element.addEventListener('wheel', turn, { passive: false });
    return () => element.removeEventListener('wheel', turn);
  }
</script>

<div class="room" bind:clientWidth={width} bind:clientHeight={height} {@attach wheel}>
  <div class={["page", { hidden: !picture || !drawn }]} style:width="{across}px" style:height="{drawn ? Math.round(across / drawn.aspect) : 0}px">
    <canvas bind:this={canvas} aria-label="The page {side} this step"></canvas>
    {#if drawn && step?.box && side === 'before' && drawn.picture === picture && step.width > 0}
      <BoxMark box={step.box} scale={across / step.width} failed={!!step.error} />
    {/if}
  </div>
  {#if step && !picture}<p>There is no picture of this step.</p>{/if}
</div>

<style>
  .room {
    position: relative;
    display: grid;
    grid-area: picture;
    place-items: center;
    overflow: hidden;
    background: var(--canvas);
  }

  .page {
    position: absolute;
    overflow: hidden;
  }

  .hidden {
    visibility: hidden;
  }

  canvas {
    display: block;
    width: 100%;
    height: 100%;
  }

  p {
    position: absolute;
    color: var(--ink-muted);
  }
</style>
