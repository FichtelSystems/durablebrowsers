<script lang="ts">
  import type { Project } from '../daemon/types.ts';
  import Sprite from './Sprite.svelte';

  /** A project as it is named everywhere: its figure and its name. `mark`: the figure alone. */
  let { project, size = 14, mark = false }: { project: Project | null | undefined; size?: number; mark?: boolean } = $props();
</script>

<span class="project" title={project?.path}>
  <span class="figure" style:width="{size}px" style:height="{size}px">{#if project}<Sprite path={project.path} {size} />{/if}</span>
  {#if !mark}<span class={["name", { none: !project }]}>{project?.name ?? 'No project'}</span>{/if}
</span>

<style>
  .project {
    display: flex;
    gap: 8px;
    align-items: center;
    min-width: 0;
    max-width: 100%;
  }

  .figure {
    display: grid;
    flex: none;
  }

  .name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .none {
    color: var(--ink-muted);
  }
</style>
