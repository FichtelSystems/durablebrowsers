<script lang="ts">
  // A small count in a state's colour: amber waits for the owner, red failed.
  let { count, tone, title }: { count: number; tone: 'warn' | 'bad'; title?: string } = $props();
</script>

<span class="badge {tone}" {title}>{count}</span>

<style>
  .badge {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    min-width: 18px;
    height: 17px;
    padding: 0 5px;
    border-radius: 9px;
    font-size: 10.5px;
    font-weight: 650;
  }

  .warn {
    background: color-mix(in srgb, var(--starting) 20%, transparent);
    color: var(--starting);
  }

  .bad {
    background: color-mix(in srgb, var(--failed) 18%, transparent);
    color: var(--failed);
  }
</style>
