<script lang="ts">
  import { stepLabel } from '../lib/connect';
  import type { ConnectStep } from '../lib/types';
  import Icon from './Icon.svelte';

  let { steps }: { steps: ConnectStep[] } = $props();
</script>

<ol class="steps">
  {#each steps as s (s.name)}
    <li class:bad={!s.ok}>
      <span class="mark" class:ok={s.ok}><Icon name={s.ok ? 'check' : 'x'} size={13} /></span>
      <span class="what">{stepLabel(s)}</span>
      {#if s.detail}<span class="muted detail">{s.detail}</span>{/if}
    </li>
  {/each}
</ol>

<style>
  .steps {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 2px 8px;
  }

  .mark {
    display: inline-flex;
    align-self: center;
    color: var(--failed);
  }

  .mark.ok {
    color: var(--live);
  }

  .bad .what {
    color: var(--failed);
  }

  .detail {
    font-size: 12px;
    word-break: break-word;
  }
</style>
