<script lang="ts">
  // A session's project as a control: a click shows only that project's sessions. It sits above a tile's
  // stretched link, so it is its own target.
  import ProjectMark from './ProjectMark.svelte';
  import type { Group } from '../lib/projects';

  let { group, onproject }: { group: Group; onproject?: (key: string) => void } = $props();
</script>

<button class="pill" title="Show only {group.name}{group.project?.path ? ` (${group.project.path})` : ''}" onclick={() => onproject?.(group.key)}>
  <ProjectMark key={group.key} name={group.name} size={16} />
  <span class="ellipsis">{group.name}</span>
</button>

<style>
  .pill {
    position: relative;
    z-index: 1;
    display: inline-flex;
    flex: 0 1 auto;
    align-items: center;
    gap: 5px;
    min-width: 0;
    max-width: 34%;
    height: 22px;
    padding: 0 7px 0 3px;
    border: 1px solid var(--border);
    border-radius: 11px;
    background: var(--surface-2);
    color: var(--text-2);
    font: inherit;
    font-size: 11.5px;
    font-weight: 550;
    cursor: pointer;
  }

  .pill:hover {
    border-color: var(--border-strong);
    background: var(--surface-3);
    color: var(--text);
  }
</style>
