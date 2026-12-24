<script lang="ts">
  import { Button } from '@fichtelsystems/ui/shared/button';
  import { PixelArt, STATE_SHAPES, type PixelTone } from '@fichtelsystems/ui/shared/pixel';
  import { onMount } from 'svelte';
  import { useDaemon } from '../context.ts';
  import type { Agent } from '../daemon/types.ts';
  import State from '../kit/State.svelte';

  const daemon = useDaemon();
  let agents = $state.raw<Agent[]>([]);
  let busy = $state<string | null>(null);

  const LOOKS: Record<Agent['state'], [readonly string[], PixelTone]> = {
    connected: [STATE_SHAPES.done, 'success'],
    missing: [STATE_SHAPES.idle, 'muted'],
    broken: [STATE_SHAPES.failed, 'danger'],
  };

  onMount(() => {
    void daemon.shell.agents().then(
      (found) => (agents = found),
      () => {},
    );
  });

  async function connect(agent: Agent) {
    busy = agent.where;
    let now: Agent;
    try {
      now = await daemon.shell.connect(agent.where);
    } catch (error) {
      now = { ...agent, state: 'broken', said: error instanceof Error ? error.message : String(error) };
    }
    agents = agents.map((one) => (one.where === agent.where ? now : one));
    busy = null;
  }
</script>

<div class="nothing">
  {#if daemon.known}
    <h1>When an agent opens a browser, it appears here.</h1>
    {#if agents.length > 0}
      <ul aria-label="Agents">
        {#each agents as agent (agent.where)}
          {const [shape, tone] = $derived(LOOKS[agent.state])}
          <li>
            <PixelArt art={shape} {tone} size={15} />
            <span>{agent.name}</span>
            <span class="said" role="status">{agent.said}</span>
            <span class="action">
              {#if agent.state !== 'connected'}<Button size="sm" busy={busy === agent.where} disabled={busy !== null && busy !== agent.where} aria-label="Connect {agent.name}" onclick={() => connect(agent)}>Connect</Button>{/if}
            </span>
          </li>
        {/each}
      </ul>
    {/if}
  {:else}
    <h1 class="starts" role="status"><State tool="browser_open" size={20} />durablebrowsers does not answer. It is being started.</h1>
  {/if}
</div>

<style>
  .nothing {
    display: grid;
    gap: 32px;
    align-content: center;
    box-sizing: border-box;
    width: min(100%, 720px);
    height: 100%;
    margin: 0 auto;
    padding: 0 32px 8vh;
  }

  h1 {
    margin: 0;
    font-size: var(--text-xl);
    font-weight: 600;
    line-height: 1.35;
  }

  .starts {
    display: flex;
    gap: 14px;
    align-items: center;
  }

  ul {
    margin: 0;
    padding: 0;
    border-top: 1px solid var(--line);
    list-style: none;
  }

  li {
    display: grid;
    grid-template-columns: 15px minmax(0, max-content) minmax(0, 1fr) 84px;
    gap: 12px;
    align-items: center;
    height: 44px;
    border-bottom: 1px solid var(--line);
  }

  .said {
    overflow: hidden;
    color: var(--ink-muted);
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .action {
    display: grid;
    justify-items: end;
  }
</style>
