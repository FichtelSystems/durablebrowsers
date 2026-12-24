<script lang="ts">
  import { Button } from '@fichtelsystems/ui/shared/button';
  import { useDaemon } from './context.ts';

  const daemon = useDaemon();
  let asked = $state(false);
  let failed = $state('');

  async function install() {
    asked = true;
    failed = '';
    try {
      await daemon.shell.install();
    } catch (error) {
      failed = error instanceof Error ? error.message : String(error);
    } finally {
      asked = false;
    }
  }
</script>

{#if daemon.update?.state === 'ready'}
  <div class="update">
    <span role="status" title={failed || undefined}>{failed ? `${daemon.update.version} could not be installed` : `${daemon.update.version} is ready`}</span>
    <Button size="sm" busy={asked} onclick={install}>Restart now</Button>
  </div>
{/if}

<style>
  .update {
    display: flex;
    flex: none;
    gap: 12px;
    align-items: center;
    color: var(--ink-muted);
  }
</style>
