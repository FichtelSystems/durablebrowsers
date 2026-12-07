<script lang="ts">
  import { noteProblem, noteReach } from '../lib/sites';
  import type { SiteNote } from '../lib/types';
  import { ago, routeHash } from '../lib/view';
  import Icon from './Icon.svelte';
  import NoteField from './NoteField.svelte';

  let {
    notes,
    now,
    site = false,
    onsave,
    ondelete,
  }: { notes: SiteNote[]; now: number; site?: boolean; onsave?: (id: string, text: string) => Promise<boolean>; ondelete?: (id: string) => void } = $props();

  let editing = $state('');
  let draft = $state('');
  const problem = $derived(editing ? noteProblem(draft) : '');

  function edit(n: SiteNote) {
    editing = n.id;
    draft = n.text;
  }
  async function save() {
    if (problem || !onsave) return;
    if (await onsave(editing, draft)) editing = '';
  }
</script>

<ul class="notes">
  {#each notes as n (n.id)}
    <li class="note card">
      {#if editing === n.id}
        <form
          class="edit"
          onsubmit={(e) => {
            e.preventDefault();
            void save();
          }}
        >
          <NoteField bind:value={draft} label="The note's text" focus onescape={() => (editing = '')} />
          <button class="btn primary sm" type="submit" disabled={!!problem}>Save</button>
          <button class="btn quiet sm" type="button" onclick={() => (editing = '')}>Cancel</button>
        </form>
        {#if problem}<p class="muted">{problem}</p>{/if}
      {:else}
        <div class="line">
          <Icon name="info" size={14} />
          <span class="text">{n.text}</span>
          {#if onsave}<button class="btn quiet icon sm" onclick={() => edit(n)} aria-label="Change" title="Change"><Icon name="edit" size={13} /></button>{/if}
          {#if ondelete}<button class="btn quiet icon sm del" onclick={() => ondelete(n.id)} aria-label="Delete" title="Delete"><Icon name="trash" size={13} /></button>{/if}
        </div>
        <div class="meta muted">
          {#if site}<a class="mono" href={routeHash({ view: 'sites', id: n.site })}>{n.site}</a> ·{/if}
          reaches {noteReach(n)} · changed {ago(n.updatedAt, now)}
        </div>
        <div class="preview mono" title="What an agent reads with its first answer on the site">{n.line}</div>
      {/if}
    </li>
  {/each}
</ul>

<style>
  .notes {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .note {
    padding: 10px 12px;
  }

  .line,
  .edit {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .line :global(.icon) {
    flex: none;
    color: var(--text-3);
  }

  .text {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .meta {
    margin: 4px 0 0 22px;
    font-size: 12px;
  }

  .preview {
    margin: 6px 0 0 22px;
    color: var(--text-3);
    overflow-wrap: anywhere;
  }

  .del:hover:not(:disabled) {
    color: var(--failed);
  }
</style>
