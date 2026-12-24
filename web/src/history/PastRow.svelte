<script lang="ts">
  import type { Past, Project } from '../daemon/types.ts';
  import ProjectName from '../kit/ProjectName.svelte';
  import { hour, took } from '../kit/time.ts';
  import Thumb from './Thumb.svelte';

  let { past, project }: { past: Past; project: Project | null | undefined } = $props();
</script>

<a href="#/history/{encodeURIComponent(past.id)}">
  <Thumb picture={past.picture} />
  <span class="what">
    <span class="title">{past.title || past.url || 'No page'}</span>
    <span class="sites">{past.sites.join(', ')}</span>
  </span>
  <span class="project"><ProjectName {project} /></span>
  <span class="right">{hour(past.opened)}</span>
  <span class={["right", { open: past.state === "open" }]}>{past.state === 'open' ? 'open now' : took(past.used - past.opened)}</span>
  <span class="right">{past.steps} {past.steps === 1 ? 'step' : 'steps'}</span>
  <span class="right failed">{past.failed > 0 ? `${past.failed} failed` : ''}</span>
</a>

<style>
  a {
    display: grid;
    grid-template-columns: 96px minmax(0, 1fr) 150px 44px 72px 72px 64px;
    gap: 0 16px;
    align-items: center;
    height: 76px;
    border-bottom: 1px solid var(--line);
    color: var(--ink-muted);
    font-size: var(--text-md);
    text-decoration: none;
    contain-intrinsic-size: auto 76px;
    content-visibility: auto;
  }

  a:hover {
    background: var(--hover);
  }

  a:focus-visible {
    outline-offset: -2px;
  }

  .what {
    display: grid;
    gap: 2px;
  }

  .title,
  .sites {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .title {
    color: var(--ink);
    font-size: var(--text-base);
    font-weight: 500;
  }

  .project {
    min-width: 0;
  }

  .right {
    text-align: right;
    white-space: nowrap;
  }

  .open {
    color: var(--success);
  }

  .failed {
    color: var(--danger);
  }

  @media (width < 900px) {
    a {
      grid-template-columns: 96px minmax(0, 1fr) 116px 40px 66px 60px 52px;
      gap: 0 12px;
    }
  }
</style>
