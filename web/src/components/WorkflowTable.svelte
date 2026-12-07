<script lang="ts">
  import type { Workflow } from '../lib/types';
  import { ago, routeHash } from '../lib/view';
  import { bySite } from '../lib/workflows';
  import IconLink from './IconLink.svelte';

  let { workflows, by, now, grouped = false }: { workflows: Workflow[]; by: 'project' | 'site'; now: number; grouped?: boolean } = $props();

  const groups = $derived(grouped ? bySite(workflows) : [{ site: '', workflows }]);
</script>

<table class="table">
  <thead>
    <tr><th>Name</th><th>{by === 'project' ? 'Project' : 'Site'}</th><th>Version</th><th>Steps</th><th>Parameters</th><th>Changed</th></tr>
  </thead>
  <tbody>
    {#each groups as g (g.site)}
      {#if grouped}
        <tr class="site"><td colspan="6"><IconLink href={routeHash({ view: 'sites', id: g.site })} icon="globe"><span class="mono">{g.site}</span></IconLink></td></tr>
      {/if}
      {#each g.workflows as w (w.id)}
        <tr>
          <td><IconLink href={routeHash({ view: 'workflows', id: w.id })} icon="workflow"><strong>{w.name}</strong></IconLink></td>
          {#if by === 'project'}
            <td class="muted">{w.projectName || 'any'}</td>
          {:else}
            <td><a class="mono" href={routeHash({ view: 'sites', id: w.site })}>{w.site}</a></td>
          {/if}
          <td class="muted mono">{w.version}</td>
          <td class="muted mono">{w.steps}</td>
          <td class="mono">{w.params.map((p) => `{${p}}`).join(' ')}</td>
          <td class="muted">{ago(w.updatedAt, now)}</td>
        </tr>
      {/each}
    {/each}
  </tbody>
</table>

<style>
  .site td {
    color: var(--text-2);
  }
</style>
