<script lang="ts">
  import Icon from './Icon.svelte';
  import Segmented from './Segmented.svelte';
  import StateDot from './StateDot.svelte';
  import WorkspaceChip from './WorkspaceChip.svelte';
  import type { Session } from '../lib/types';
  import { layoutKinds, layoutNames, sessionLabel, type LayoutChoice } from '../lib/shell';
  import { shortUrl } from '../lib/view';

  let {
    sessions,
    shown,
    focused,
    choice,
    overview,
    busy = false,
    wsName = () => '',
    newTitle = 'A new session in the focused pane (n)',
    onshow,
    onnew,
    onchoice,
  }: {
    sessions: Session[];
    shown: Set<string>;
    focused: string | null;
    choice: LayoutChoice;
    overview: boolean;
    busy?: boolean;
    wsName?: (s: Session) => string;
    newTitle?: string;
    onshow: (id: string) => void;
    onnew: () => void;
    onchoice: (c: LayoutChoice) => void;
  } = $props();

  const layouts: { value: LayoutChoice; label: string; icon: `l${LayoutChoice}` }[] = [
    { value: 'auto', label: 'Layout: Auto, a pane per session: the grid grows and shrinks with them', icon: 'lauto' },
    ...layoutKinds.map((k) => ({ value: k, label: `Layout: ${layoutNames[k]}`, icon: `l${k}` as const })),
  ];
</script>

<div class="strip">
  <div class="tabs" role="tablist" aria-label="Sessions">
    {#each sessions as s (s.id)}
      <button
        class="tab"
        class:shown={!overview && shown.has(s.id)}
        class:focused={!overview && focused === s.id}
        role="tab"
        aria-selected={!overview && focused === s.id}
        title="{s.id} · {s.state}{s.url ? ' · ' + shortUrl(s.url) : ''}"
        onclick={() => onshow(s.id)}
      >
        <StateDot state={s.state} word={false} />
        <span class="ellipsis">{sessionLabel(s)}</span>
        <WorkspaceChip name={wsName(s)} />
      </button>
    {/each}
    <button class="new" title={newTitle} aria-label="New session" disabled={busy} onclick={onnew}><Icon name="plus" size={15} /></button>
  </div>

  {#if !overview}
    <div class="tools">
      <Segmented label="Layout" options={layouts} value={choice} iconsOnly onchange={onchoice} />
    </div>
  {/if}
</div>

<style>
  .strip {
    display: flex;
    flex: none;
    align-items: stretch;
    gap: 12px;
    height: 42px;
    padding: 0 10px 0 8px;
    border-bottom: 1px solid var(--border);
    background: var(--rail);
  }

  .tabs {
    display: flex;
    flex: 1;
    align-items: flex-end;
    gap: 2px;
    min-width: 0;
    overflow-x: auto;
    scrollbar-width: none;
  }

  .tab {
    position: relative;
    display: inline-flex;
    flex: 0 1 190px;
    align-items: center;
    gap: 8px;
    min-width: 72px;
    height: 34px;
    padding: 0 12px;
    border: 1px solid transparent;
    border-bottom: 0;
    border-radius: var(--radius) var(--radius) 0 0;
    background: none;
    color: var(--text-3);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .tab:hover {
    background: var(--surface-2);
    color: var(--text-2);
  }

  .tab.shown {
    color: var(--text-2);
  }

  .tab.focused {
    border-color: var(--border);
    background: var(--bg);
    color: var(--text);
    font-weight: 500;
  }

  .tab.focused::after {
    content: '';
    position: absolute;
    right: 0;
    bottom: -1px;
    left: 0;
    height: 1px;
    background: var(--bg);
  }

  .new {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 28px;
    height: 28px;
    margin: 0 0 3px 4px;
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text-3);
    cursor: pointer;
  }

  .new:hover:not(:disabled) {
    background: var(--surface-3);
    color: var(--text);
  }

  .new:disabled {
    opacity: 0.5;
    cursor: default;
  }

  .tools {
    display: flex;
    flex: none;
    align-items: center;
    gap: 8px;
  }
</style>
