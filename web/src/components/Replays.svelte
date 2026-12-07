<script lang="ts">
  // A replay is exported as one file and imported into any data folder; the daemon checks a file whole,
  // and a file never brings in what recording masks.
  import { ApiError, type Client } from '../lib/client';
  import { fileProblem, isKept, replayTitle, spanText } from '../lib/replay';
  import { sizeText } from '../lib/profiles';
  import type { Replay, Workspace } from '../lib/types';
  import { ago } from '../lib/view';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import ReplayPlayer from './ReplayPlayer.svelte';
  import Spinner from './Spinner.svelte';

  let { client, workspace, now, id, onopen }: { client: Client; workspace: Workspace; now: number; id: string; onopen: (id: string) => void } = $props();

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  let list = $state<Replay[] | null>(null);
  let error = $state('');
  let busy = $state(false);
  let picker = $state<HTMLInputElement>();

  async function reload() {
    try {
      list = await client.replays(workspace.id);
      error = '';
    } catch (e) {
      error = say(e);
    }
  }
  $effect(() => {
    void workspace.id;
    list = null;
    void reload();
  });

  async function importFile(file: File | undefined) {
    if (!file) return;
    const problem = fileProblem(file);
    if (problem) {
      error = problem;
      return;
    }
    busy = true;
    error = '';
    try {
      const made = await client.importReplay(workspace.id, file);
      await reload();
      onopen(made.session);
    } catch (e) {
      error = say(e);
    } finally {
      busy = false;
      if (picker) picker.value = '';
    }
  }
</script>

{#if id}
  <ReplayPlayer {client} {id} {now} onback={() => onopen('')} onchanged={() => void reload()} />
{:else}
  <Page>
    <PageHead title="Replays" sub="{workspace.name} · what each session did, step by step, with a picture before and after">
      {#snippet actions()}
        <input bind:this={picker} class="file" type="file" accept=".dbreplay,application/zip" aria-label="A replay file" onchange={(e) => void importFile(e.currentTarget.files?.[0])} />
        <button class="btn sm" disabled={busy} onclick={() => picker?.click()} title="Import a replay file exported from this or another data folder"><Icon name="upload" size={13} />Import a file</button>
      {/snippet}
    </PageHead>
    {#if error}
      <Note bad>{error}</Note>
    {/if}

    {#if list === null}
      {#if !error}<Spinner label="Reading the replays" />{/if}
    {:else if list.length === 0}
      <Empty icon="film" title="No replay yet">
        Every session records its steps while it works. A session's replay shows up here after its first step; open a session's Replay from its pane. Or import a file exported from another data folder.
      </Empty>
    {:else}
      <List box height="75vh">
        <table class="table">
          <thead>
            <tr><th>Replay</th><th>Steps</th><th>Ran</th><th>Size</th><th>Last step</th><th>Kept</th></tr>
          </thead>
          <tbody>
            {#each list as r (r.session)}
              <tr class="row-link" onclick={() => onopen(r.session)}>
                <td>
                  <a class="link" href="#/replays/{r.session}" onclick={(e) => e.stopPropagation()}>
                    <Icon name="film" size={13} /><strong>{replayTitle(r)}</strong>
                  </a>
                  {#if r.name}<span class="muted mono sid">{r.session}</span>{/if}
                </td>
                <td class="muted mono">{r.steps}</td>
                <td class="muted">{spanText(r)}</td>
                <td class="muted">{sizeText(r.bytes)}</td>
                <td class="muted">{ago(r.lastAt, now)}</td>
                <td>{#if isKept(r)}<span class="chip">saved</span>{:else}<span class="muted" title="replayDelete deletes it when its last step is old enough">until old</span>{/if}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </List>
    {/if}
  </Page>
{/if}

<style>
  .file {
    display: none;
  }

  .row-link {
    cursor: pointer;
  }

  .link {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: inherit;
    text-decoration: none;
  }

  .sid {
    margin-left: 8px;
  }
</style>
