<script lang="ts">
  import { meterLevel } from '../lib/meter';

  let { used, of, label }: { used: number; of: number; label: string } = $props();
  const m = $derived(meterLevel(used, of));
</script>

<div class="meter {m.level}" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={of} aria-valuenow={used}>
  <svg viewBox="0 0 100 4" preserveAspectRatio="none" aria-hidden="true">
    <rect class="track" width="100" height="4" rx="2" />
    {#if m.share > 0}<rect class="fill" width={Math.max(m.share * 100, 3)} height="4" rx="2" />{/if}
  </svg>
</div>

<style>
  .meter {
    height: 4px;
  }

  svg {
    display: block;
    width: 100%;
    height: 4px;
  }

  .track {
    fill: var(--surface-3);
  }

  .fill {
    fill: var(--text-2);
  }

  .high .fill {
    fill: var(--starting);
  }

  .over .fill {
    fill: var(--failed);
  }
</style>
