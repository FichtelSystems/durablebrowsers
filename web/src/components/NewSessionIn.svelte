<script lang="ts">
  // On All workspaces a new session asks which workspace it opens in; the last one chosen is first in focus.
  import type { Workspace } from '../lib/types';

  let {
    open = $bindable(),
    workspaces,
    initial,
    onpick,
  }: { open: boolean; workspaces: Workspace[]; initial: string; onpick: (id: string) => void } = $props();

  let dialog = $state<HTMLDialogElement>();

  $effect(() => {
    if (!dialog) return;
    if (open && !dialog.open) {
      dialog.showModal();
      dialog.querySelector<HTMLElement>('.item.on')?.focus();
    } else if (!open && dialog.open) dialog.close();
  });

  function pick(id: string) {
    open = false;
    onpick(id);
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const items = [...(dialog?.querySelectorAll<HTMLElement>('.item') ?? [])];
    const at = items.indexOf(document.activeElement as HTMLElement);
    items[(at + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length]?.focus();
  }
</script>

<dialog bind:this={dialog} class="ask" aria-label="New session in" onclose={() => (open = false)} {onkeydown}>
  <h2>New session in</h2>
  <div class="list" role="menu" aria-label="Workspaces">
    {#each workspaces as ws (ws.id)}
      <button class="item" class:on={ws.id === initial} role="menuitem" onclick={() => pick(ws.id)}>
        <span class="ellipsis">{ws.name}</span>
        {#if ws.id === initial}<span class="hint">last chosen</span>{/if}
      </button>
    {/each}
  </div>
  <button class="btn quiet sm cancel" onclick={() => (open = false)}>Cancel</button>
</dialog>

<style>
  .ask {
    width: min(340px, calc(100vw - 32px));
    margin: 18vh auto auto;
    padding: 14px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow-lg);
  }

  .ask[open] {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .ask::backdrop {
    background: var(--backdrop);
    backdrop-filter: blur(2px);
  }

  h2 {
    margin: 0 0 2px 4px;
    font-size: 13px;
    font-weight: 600;
  }

  .list {
    display: flex;
    flex-direction: column;
    gap: 1px;
    max-height: 50vh;
    overflow: auto;
  }

  .item {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text-2);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .item .ellipsis {
    flex: 1;
  }

  .item:hover,
  .item:focus-visible {
    background: var(--surface-2);
    color: var(--text);
  }

  .item.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .hint {
    color: var(--text-3);
    font-size: 11px;
  }

  .cancel {
    align-self: flex-end;
  }
</style>
