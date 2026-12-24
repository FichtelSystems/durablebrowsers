<script lang="ts" module>
  import { definePixelArt } from '@fichtelsystems/ui/shared/pixel';

  /** The company's grid of three by three places: a wall of windows, one of them live. */
  const MARK = definePixelArt({
    frames: `
      iiiiiiii
      iiiiiiii
      ........
      iiiii.ss
      iiiii.ss
      iiiii...
      iiiii.ii
      iiiii.ii
    `,
  });
</script>

<script lang="ts">
  import { PixelArt } from '@fichtelsystems/ui/shared/pixel';

  /** A multiple of 8, so that it is filled. */
  let { size = 16 }: { size?: number } = $props();
</script>

<PixelArt art={MARK} {size} />
