<script lang="ts">
  // A key made here is held in this component's memory until the flow is left, and nowhere else.
  import { onMount } from 'svelte';
  import { ApiError, type Client } from '../lib/client';
  import { daemonBase, flows, replaceTarget, sshCommands, type Flow } from '../lib/connect';
  import { KEY_ENV, pasteLines } from '../lib/paste';
  import type { ConnectTarget, Workspace } from '../lib/types';
  import { routeHash } from '../lib/view';
  import ConnectCard from './ConnectCard.svelte';
  import CopyLine from './CopyLine.svelte';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Section from './Section.svelte';
  import Segmented from './Segmented.svelte';
  import Spinner from './Spinner.svelte';

  let { client, workspace, workspaces = [] }: { client: Client; workspace: Workspace; workspaces?: Workspace[] } = $props();

  let flow = $state<Flow>('claude');
  let targets = $state<ConnectTarget[] | null>(null);
  let error = $state('');
  let secret = $state('');
  let making = $state(false);
  let keyError = $state('');
  let sshUser = $state('');

  const message = (err: unknown) => (err instanceof ApiError ? err.message : err instanceof Error ? err.message : String(err));

  async function load() {
    error = '';
    targets = null;
    try {
      targets = await client.connect();
    } catch (err) {
      error = message(err);
      targets = [];
    }
  }

  onMount(load);

  function pick(f: Flow) {
    flow = f;
    secret = '';
    keyError = '';
  }

  async function makeKey(name: string) {
    making = true;
    keyError = '';
    try {
      secret = (await client.createKey(workspace.id, name)).secret;
    } catch (err) {
      keyError = message(err);
    } finally {
      making = false;
    }
  }

  const sshName = 'Claude Code over SSH';
  const cursorName = 'Cursor';
  const ssh = $derived(sshCommands({ origin: daemonBase(location.origin), label: 'claude-code-ssh', user: sshUser.trim() || undefined }));
  const cursor = $derived(secret ? (pasteLines({ origin: daemonBase(location.origin), name: cursorName, secret }).find((l) => l.label === 'Cursor')?.text ?? '') : '');
</script>

{#snippet keyButton(name: string)}
  <button class="btn" disabled={making || !!secret} onclick={() => makeKey(name)}>
    {#if making}<Spinner label="Making" />{:else}<Icon name="key" size={14} />{/if}Make a key
  </button>
{/snippet}

<Page>
  <PageHead title="Connect" sub="{workspace.name} · give a client these browsers">
    {#snippet actions()}
      {#if flow === 'claude'}
        <button class="btn" onclick={load} disabled={targets === null}><Icon name="restore" size={14} />Look again</button>
      {/if}
    {/snippet}
  </PageHead>

  <div class="choose">
    <Segmented label="Where the client runs" value={flow} options={flows} onchange={pick} />
  </div>

  {#if flow === 'claude'}
    {#if error}<Note bad>{error}</Note>{/if}
    {#if targets === null}
      <p class="muted looking"><Spinner label="Looking" /> Looking for Claude Code on this PC and in WSL. A distro that is stopped is not started.</p>
    {:else if targets.length === 0 && !error}
      <Empty icon="terminal" title="Nowhere to set up" small>The daemon found no Claude Code on this PC or in WSL. Install it, then Look again; another machine, Cursor and apps are under the other choices above.</Empty>
    {:else}
      <div class="grid">
        {#each targets as t (t.id)}
          <ConnectCard {client} target={t} {workspace} {workspaces} onchange={(n) => (targets = targets && replaceTarget(targets, n))} />
        {/each}
      </div>
    {/if}
  {:else if flow === 'ssh'}
    <Section title="Claude Code on another machine" about="The machine reaches this daemon through an SSH tunnel; nothing is opened to the network.">
      <ol class="how">
        <li>
          <strong>Forward the port.</strong>
          <span class="muted">From this PC, keep this open while the machine uses the browsers.</span>
          <label class="host">Login <input class="field" placeholder="user@host" bind:value={sshUser} aria-label="Login on the other machine" /></label>
          <CopyLine text={ssh.forward} label="Forward the port" />
        </li>
        <li>
          <strong>Put the key in a file there.</strong>
          <span class="muted">In that machine's shell: run this, paste the key, press Enter and Ctrl-D.</span>
          <CopyLine text={ssh.file} label="Make the key file" />
          {#if secret}
            <CopyLine text={secret} label="The key" />
            <span class="muted">Shown once. Leaving this flow forgets it.</span>
          {:else}
            <div>{@render keyButton(sshName)}</div>
          {/if}
          {#if keyError}<Note bad>{keyError}</Note>{/if}
        </li>
        <li>
          <strong>Run one line.</strong>
          <span class="muted">Same shell. It adds the bridge to Claude Code, which reads the key from the file.</span>
          <CopyLine text={ssh.add} label="Add to Claude Code" />
        </li>
      </ol>
    </Section>
  {:else if flow === 'http'}
    <Section title="Cursor and other HTTP clients" about="For a client that cannot run a program: it calls the daemon over HTTP with a key.">
      <div class="http">
        {#if secret}
          <span class="muted">The key, shown once. Leaving this flow forgets it.</span>
          <CopyLine text={secret} label="The key" />
          <span class="muted">Put this in <span class="mono">.cursor/mcp.json</span> or <span class="mono">~/.cursor/mcp.json</span>:</span>
          <CopyLine text={cursor} label="mcp.json" wrap={false} />
        {:else}
          <div>{@render keyButton(cursorName)}</div>
        {/if}
        {#if keyError}<Note bad>{keyError}</Note>{/if}
        <p class="muted">
          The file names no secret: set <span class="mono">{KEY_ENV}</span> to the key in the environment Cursor starts from.
        </p>
      </div>
    </Section>
  {:else}
    <Section title="An app">
      <p class="app">
        A program that makes its own workspaces and keys uses an app key over the REST API, within limits you set. Make one in the
        <a href={routeHash({ view: 'keys' })}>app keys part of Keys</a>.
      </p>
    </Section>
  {/if}
</Page>

<style>
  .choose {
    margin-bottom: 16px;
  }

  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(340px, 1fr));
    gap: 12px;
    align-items: start;
  }

  .looking {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .how {
    display: flex;
    flex-direction: column;
    gap: 18px;
    max-width: 760px;
    margin: 0;
    padding-left: 20px;
  }

  .how li {
    padding-left: 4px;
  }

  .how li > :global(*) {
    margin-top: 6px;
  }

  .how li > strong {
    display: block;
    margin-top: 0;
  }

  .how .muted {
    display: block;
  }

  .host {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }

  .http {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 760px;
  }

  .app {
    max-width: 560px;
    margin: 0;
  }
</style>
