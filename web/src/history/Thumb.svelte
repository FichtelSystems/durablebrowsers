<script lang="ts">
  import { useDaemon } from '../context.ts';
  import { paint } from '../daemon/pictures.ts';

  /** A small picture, read once it comes into sight. */
  let { picture }: { picture: string | null } = $props();

  const daemon = useDaemon();
  const WIDE = 96;

  function load(canvas: HTMLCanvasElement) {
    const id = picture;
    if (!id) return;
    const seen = new IntersectionObserver(
      (entries) => {
        if (!entries.some((entry) => entry.isIntersecting)) return;
        seen.disconnect();
        void draw(canvas, id).catch(() => {});
      },
      { rootMargin: '300px' },
    );
    seen.observe(canvas);
    return () => seen.disconnect();
  }

  async function draw(canvas: HTMLCanvasElement, id: string) {
    const bitmap = await createImageBitmap(await daemon.history.picture(id), { resizeWidth: Math.round(WIDE * Math.max(1.5, devicePixelRatio)), resizeQuality: 'high' });
    paint(canvas, bitmap);
    bitmap.close();
  }
</script>

<canvas {@attach load}></canvas>

<style>
  canvas {
    display: block;
    width: 96px;
    height: 60px;
    background: var(--canvas);
    object-fit: cover;
    object-position: top;
  }
</style>
