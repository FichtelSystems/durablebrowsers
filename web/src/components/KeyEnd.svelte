<script lang="ts">
  import type { EndChoice } from '../lib/keys';

  let { choice = $bindable() }: { choice: EndChoice } = $props();
</script>

<span class="end">
  <select class="field" bind:value={choice.mode} aria-label="End of the key">
    <option value="never">no end</option>
    <option value="span">ends in</option>
    <option value="date">ends on</option>
  </select>
  {#if choice.mode === 'span'}
    <input class="field num" inputmode="numeric" bind:value={choice.amount} aria-label="Length of time until the end" />
    <select class="field" bind:value={choice.unit} aria-label="Unit of that time">
      <option value="m">minutes</option>
      <option value="h">hours</option>
      <option value="d">days</option>
    </select>
  {:else if choice.mode === 'date'}
    <input class="field" type="datetime-local" bind:value={choice.date} aria-label="Date and time of the end" />
  {/if}
</span>

<style>
  .end {
    display: inline-flex;
    gap: 6px;
  }

  .num {
    width: 64px;
  }
</style>
