<script lang="ts">
  import type { Pack, PackWorkflow } from '../lib/types';
  import Icon from './Icon.svelte';
  import Switch from './Switch.svelte';

  let {
    packs,
    busy = false,
    ontoggle,
    onown,
  }: { packs: Pack[]; busy?: boolean; ontoggle: (pack: Pack, on: boolean) => void; onown: (pack: Pack, w: PackWorkflow) => void } = $props();
</script>

<ul class="packs">
  {#each packs as p (p.id)}
    <li class="pack card">
      <div class="head">
        <Icon name="layers" size={14} />
        <strong>{p.title}</strong>
        <span class="chip mono">pack {p.id} v{p.version}</span>
        <span class="grow"></span>
        <Switch checked={p.on} label={p.on ? 'Offered to agents' : 'Off'} onchange={(on) => ontoggle(p, on)} />
      </div>
      {#if p.about}<p class="muted">{p.about}</p>{/if}
      <table class="table">
        <thead>
          <tr><th>Workflow</th><th>Parameters</th><th>Steps</th><th></th></tr>
        </thead>
        <tbody>
          {#each p.workflows as w (w.name)}
            <tr>
              <td><Icon name="workflow" size={13} /> <strong>{w.name}</strong>{#if w.about}<div class="muted">{w.about}</div>{/if}</td>
              <td class="mono">{w.params.map((x) => `{${x.name}}`).join(' ')}</td>
              <td class="muted mono">{w.steps.length}</td>
              <td class="end">
                {#if w.saved}
                  <span class="chip">a saved one of this name runs instead</span>
                {:else}
                  <button class="btn quiet sm" disabled={busy} onclick={() => onown(p, w)}><Icon name="edit" size={13} />Edit as this workspace's</button>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </li>
  {/each}
</ul>

<style>
  .packs {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .pack {
    padding: 10px 12px;
  }

  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .head :global(.icon) {
    color: var(--text-3);
  }

  .grow {
    flex: 1;
  }

  .pack p {
    margin: 6px 0 8px;
  }

  .end {
    text-align: right;
  }
</style>
