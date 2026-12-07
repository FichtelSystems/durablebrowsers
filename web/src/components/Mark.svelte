<script lang="ts">
  let { size = 24 }: { size?: number } = $props();
</script>

<svg class="mark" viewBox="0 0 256 256" width={size} height={size} aria-hidden="true" focusable="false">
  <rect class="tile" width="256" height="256" rx="56" />
  <rect class="back" x="84" y="44" width="128" height="104" rx="18" />
  <rect class="front" x="44" y="96" width="136" height="116" rx="18" />
  <path class="bar" d="M44 136H180" />
  <circle class="dot" cx="72" cy="116" r="9" />
</svg>

<style>
  .mark {
    flex: none;
  }

  .tile {
    fill: var(--mark-bg);
  }

  .back {
    fill: none;
    stroke: var(--mark-back);
    stroke-width: 16;
  }

  .front {
    fill: var(--mark-bg);
    stroke: var(--mark-fg);
    stroke-width: 16;
  }

  .bar {
    stroke: var(--mark-fg);
    stroke-width: 16;
  }

  .dot {
    fill: var(--live);
  }
</style>
