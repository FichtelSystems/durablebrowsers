<script lang="ts">
  // The head of the live grid with one project chosen: its mark and name, where it is, what runs, and the
  // ways to its activity and its details (notes, workflows, replays, history in Library).
  import Icon from './Icon.svelte';
  import ProjectMark from './ProjectMark.svelte';
  import StateDot from './StateDot.svelte';
  import type { Group } from '../lib/projects';
  import { routeHash } from '../lib/view';

  let { group }: { group: Group } = $props();

  const where = $derived(group.project ? [group.project.path, group.project.remote].filter(Boolean).join('\n') : '');
  const kind = $derived(group.kind === 'project' ? 'Project' : group.kind === 'client' ? 'Client' : 'Workspace');
</script>

<header class="projecthead">
  <ProjectMark key={group.key} name={group.name} size={30} />
  <div class="titles">
    <h1 class="ellipsis" title={where || undefined}>{group.name}{#if group.qualifier}<span class="qual">{group.qualifier}</span>{/if}</h1>
    <p class="sub ellipsis">
      <span>{kind}</span>
      {#if group.workspaceName}<span>in {group.workspaceName}</span>{/if}
      {#if group.project?.path}<span class="mono path" title={where}>{group.project.path}</span>{/if}
    </p>
  </div>
  <span class="count">
    <StateDot state={group.running ? 'live' : 'hibernated'} word={false} />
    {#if group.running}<b>{group.running}</b> running{:else}asleep{/if}
  </span>
  {#if group.waiting}
    <a class="waits" href={routeHash({ view: 'needs' })}><Icon name="handoff" size={13} /><b>{group.waiting}</b> {group.waiting === 1 ? 'needs' : 'need'} you</a>
  {/if}
  <span class="grow"></span>
  {#if group.project}
    <a class="btn quiet sm" href={routeHash({ view: 'activity', scope: 'project', id: group.project.id })} title="Every call and step of this project's sessions"><Icon name="activity" size={13} />Activity</a>
    <a class="btn quiet sm" href={routeHash({ view: 'projects', id: group.project.id })} title="Its sessions, workflows, notes for its agents and saved replays"><Icon name="folder" size={13} />Details</a>
  {/if}
  <a class="btn quiet sm" href={routeHash({ view: 'live' })} title="Every running session"><Icon name="x" size={13} />All</a>
</header>

<style>
  .projecthead {
    display: flex;
    flex: none;
    align-items: center;
    gap: 12px;
    height: 58px;
    padding: 0 12px 0 16px;
    border-bottom: 1px solid var(--border);
  }

  .titles {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-width: 0;
  }

  h1 {
    font-size: 15px;
    font-weight: 650;
    letter-spacing: -0.01em;
    line-height: 1.25;
  }

  .qual {
    margin-left: 8px;
    color: var(--text-3);
    font-weight: 500;
  }

  .sub {
    display: flex;
    gap: 10px;
    color: var(--text-3);
    font-size: 12px;
  }

  .path {
    min-width: 0;
    overflow: hidden;
    font-size: 11.5px;
    text-overflow: ellipsis;
  }

  .count,
  .waits {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 7px;
    margin-left: 6px;
    color: var(--text-3);
    font-size: 12.5px;
    white-space: nowrap;
  }

  b {
    color: var(--text);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
  }

  .waits {
    height: 24px;
    padding: 0 9px;
    border-radius: 12px;
    background: color-mix(in srgb, var(--starting) 14%, transparent);
    color: var(--starting);
    text-decoration: none;
  }

  .waits b {
    color: inherit;
  }

  .grow {
    flex: 1;
  }
</style>
