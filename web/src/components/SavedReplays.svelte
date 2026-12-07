<script lang="ts">
  import type { SavedReplay } from '../lib/types';
  import { ago, routeHash } from '../lib/view';
  import Empty from './Empty.svelte';
  import IconLink from './IconLink.svelte';

  let { replays, now, site = true }: { replays: SavedReplay[]; now: number; site?: boolean } = $props();
</script>

{#if replays.length === 0}
  <Empty small icon="film" title="No saved replay">A replay is kept for 14 days unless it is saved in Replays; a saved one shows here.</Empty>
{:else}
  <table class="table">
    <thead>
      <tr><th>Replay</th>{#if site}<th>Site</th>{/if}<th>Steps</th><th>Last step</th><th>Saved</th></tr>
    </thead>
    <tbody>
      {#each replays as r (r.session)}
        <tr>
          <td>
            <IconLink href={routeHash({ view: 'replays', id: r.session })} icon="film">
              {#if r.name}<strong>{r.name}</strong>{:else}<span class="mono">{r.session}</span>{/if}
            </IconLink>
          </td>
          {#if site}<td>{#if r.site}<a class="mono" href={routeHash({ view: 'sites', id: r.site })}>{r.site}</a>{:else}<span class="muted">—</span>{/if}</td>{/if}
          <td class="muted mono">{r.steps}</td>
          <td class="muted">{ago(r.lastAt, now)}</td>
          <td class="muted">{ago(r.savedAt, now)}</td>
        </tr>
      {/each}
    </tbody>
  </table>
{/if}
