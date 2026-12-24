<script lang="ts">
  import { PixelArt } from '@fichtelsystems/ui/shared/pixel';
  import { sprite } from './sprite.ts';

  /** `size` is a multiple of 7, so that it is filled. */
  let { path, size = 14 }: { path: string; size?: number } = $props();
</script>

<PixelArt art={sprite(path)} {size} />
