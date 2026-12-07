<script lang="ts">
  // The state of a session: a dot in the state's colour, and its word unless `word` is false.
  let { state, word = true, label }: { state: string; word?: boolean; label?: string } = $props();
</script>

<span class="state">
  <span class="dot {state}" aria-hidden="true"></span>
  {#if word}<span>{label ?? state}</span>{:else}<span class="sr">{label ?? state}</span>{/if}
</span>

<style>
  .state {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }

  .dot {
    flex: none;
    width: 7px;
    height: 7px;
    border-radius: 50%;
    background: var(--closed);
  }

  .live {
    background: var(--live);
  }

  .starting {
    background: var(--starting);
  }

  .hibernated {
    background: var(--hibernated);
  }

  .failed {
    background: var(--failed);
  }

  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
</style>
