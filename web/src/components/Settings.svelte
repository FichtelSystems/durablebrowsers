<script lang="ts">
  // A workspace's settings (read with its route, saved with a merge patch that carries only what
  // changed), the owner's switches for the check for a newer release and the warm browser and,
  // read-only, what the daemon runs.
  import { ApiError, type Client } from '../lib/client';
  import { draftOf, fieldError, groups, isEmpty, isSet, settingsPatch, valueOf, type Draft } from '../lib/settings';
  import type { DaemonInfo, State, Workspace, WorkspaceDetail } from '../lib/types';
  import BrowsersCard from './BrowsersCard.svelte';
  import Icon from './Icon.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import SettingField from './SettingField.svelte';
  import Spinner from './Spinner.svelte';
  import Switch from './Switch.svelte';

  let { client, workspace, snapshot }: { client: Client; workspace: Workspace; snapshot: State } = $props();

  let detail = $state<WorkspaceDetail | null>(null);
  let draft = $state<Draft>({});
  let reset = $state(new Set<string>());
  let errors = $state<Record<string, string>>({});
  let error = $state('');
  let saved = $state(false);
  let busy = $state(false);
  let daemon = $state<DaemonInfo | null>(null);

  $effect(() => {
    const id = workspace.id;
    detail = null;
    error = '';
    client.workspace(id).then(
      (d) => id === workspace.id && load(d),
      (e) => (error = e instanceof ApiError ? e.message : String(e)),
    );
  });

  $effect(() => {
    client.daemon().then(
      (d) => (daemon = d),
      () => (daemon = null),
    );
  });

  let updateError = $state('');
  let rereads = $state(0);
  let copied = $state(false);

  async function setUpdateCheck(on: boolean) {
    updateError = '';
    try {
      daemon = await client.setUpdateCheck(on);
      rereads = 0;
    } catch (e) {
      updateError = e instanceof ApiError ? e.message : String(e);
    }
  }

  $effect(() => {
    if (!daemon?.updateCheck || daemon.latest || rereads >= 5) return;
    const t = setTimeout(async () => {
      rereads++;
      try {
        daemon = await client.daemon();
      } catch {
      }
    }, 2000);
    return () => clearTimeout(t);
  });

  let warmError = $state('');

  async function setWarmBrowser(on: boolean) {
    warmError = '';
    try {
      daemon = await client.setWarmBrowser(on);
    } catch (e) {
      warmError = e instanceof ApiError ? e.message : String(e);
    }
  }

  async function copyAddress(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
    } catch {
      copied = false;
    }
  }

  function load(d: WorkspaceDetail) {
    detail = d;
    draft = draftOf(d.settings);
    reset = new Set();
    errors = {};
  }

  const patch = $derived(detail ? settingsPatch(detail.settings, draft, reset) : {});
  const changed = $derived(!isEmpty(patch));

  function toggleReset(path: string) {
    const next = new Set(reset);
    if (next.has(path)) next.delete(path);
    else next.add(path);
    reset = next;
    saved = false;
  }

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (!detail || !changed || busy) return;
    busy = true;
    error = '';
    errors = {};
    saved = false;
    try {
      load(await client.patchSettings(detail.id, patch));
      saved = true;
    } catch (err) {
      const at = err instanceof ApiError ? fieldError(err) : null;
      if (at) errors = { [at.path]: at.message };
      else error = err instanceof ApiError ? err.message : String(err);
    } finally {
      busy = false;
    }
  }
</script>

<Page>
  <PageHead title="Settings" sub="{workspace.name} · what this workspace runs by" />
  {#if workspace.managedBy}
    <Note>Managed by the app "{workspace.managedBy.name}". It may change most of these settings; the address rules, allowed schemes, disk quota and private webhooks are the owner's alone.</Note>
  {/if}
  {#if error}<Note bad>{error}</Note>{/if}

  {#if !detail}
    {#if !error}<Spinner label="Reading the settings" />{/if}
  {:else}
    <form onsubmit={save} oninput={() => (saved = false)}>
      {#each groups as group (group.title)}
        <section class="card">
          <header>
            <h2>{group.title}</h2>
            <p class="sub">{group.sub}</p>
          </header>
          {#each group.fields as spec (spec.path)}
            <SettingField {spec} bind:value={draft[spec.path]} error={errors[spec.path]} reset={reset.has(spec.path)} isSet={isSet(detail.set, spec.path)} fallback={String(valueOf(detail.defaults, spec.path))} onreset={() => toggleReset(spec.path)} />
          {/each}
        </section>
      {/each}
      <div class="bar" class:dirty={changed}>
        {#if changed}
          <span class="what"><Icon name="edit" size={14} />Changed, not saved yet</span>
          <button type="button" class="btn quiet" disabled={busy} onclick={() => detail && load(detail)}>Discard</button>
        {:else if saved}
          <span class="what" role="status"><Icon name="check" size={14} />Saved</span>
        {:else}
          <span class="what muted">Nothing changed</span>
        {/if}
        <button class="btn primary" disabled={!changed || busy}>Save</button>
      </div>
    </form>
  {/if}

  <section class="card daemon">
    <header>
      <h2>The daemon</h2>
      <p class="sub">Read-only: it is set when the daemon starts</p>
    </header>
    <dl>
      <dt>Version</dt>
      <dd class="mono">{snapshot.version}</dd>
      <dt>Browsers</dt>
      <dd class="mono">{snapshot.limits.live} live of {snapshot.limits.maxLive}</dd>
      <dt>Browser in use</dt>
      <dd class="mono">{daemon ? `${daemon.browser.path} (${daemon.browser.version})` : 'the daemon does not say yet'}</dd>
      <dt>Data folder</dt>
      <dd class="mono">{daemon ? daemon.dataDir : 'the daemon does not say yet'}</dd>
    </dl>
  </section>

  <BrowsersCard {client} />

  {#if daemon && daemon.updateCheck !== undefined}
    <section class="card daemon">
      <header>
        <h2>Updates</h2>
        <p class="sub">The owner's switch: off until turned on</p>
      </header>
      {#if updateError}<div class="pad"><Note bad>{updateError}</Note></div>{/if}
      <dl>
        <dt>Newer release</dt>
        <dd><Switch checked={daemon.updateCheck} label="Ask once a day whether one is out" onchange={setUpdateCheck} /></dd>
        {#if daemon.updateCheck && daemon.latest}
          <dt>Newest</dt>
          <dd>
            <p class="out">durablebrowsers {daemon.latest.version} is out</p>
            <div class="address">
              <code class="mono">{daemon.latest.url}</code>
              <button type="button" class="btn sm" onclick={() => daemon?.latest && copyAddress(daemon.latest.url)}><Icon name={copied ? 'check' : 'copy'} size={13} />{copied ? 'Copied' : 'Copy'}</button>
            </div>
          </dd>
        {/if}
      </dl>
      <p class="explain muted">When it is on, the daemon asks api.github.com for the newest release once after it starts, when you turn it on and then every 24 hours. GitHub sees this computer's address and the program's name and version, nothing else. It never downloads or installs: to update, run <span class="mono">durablebrowsers update</span> or the new release's setup.</p>
    </section>
  {/if}

  {#if daemon && daemon.warmBrowser !== undefined}
    <section class="card daemon">
      <header>
        <h2>Warm browser</h2>
        <p class="sub">The owner's switch for every workspace: on until turned off</p>
      </header>
      {#if warmError}<div class="pad"><Note bad>{warmError}</Note></div>{/if}
      <dl>
        <dt>Ready browser</dt>
        <dd><Switch checked={daemon.warmBrowser} label="Keep a browser ready" onchange={setWarmBrowser} /></dd>
      </dl>
      <p class="explain muted">About 60 MB while idle; a session without a profile then opens in about 0.1 s instead of waiting for Chrome to start. Off, no browser runs that no session uses.</p>
    </section>
  {/if}
</Page>

<style>
  form,
  .daemon {
    max-width: 860px;
  }

  section {
    margin-bottom: 16px;
    overflow: hidden;
  }

  header {
    padding: 14px 18px 12px;
    border-bottom: 1px solid var(--border);
  }

  h2 {
    font-size: 14px;
    font-weight: 600;
  }

  .sub {
    margin-top: 2px;
    color: var(--text-3);
  }

  .sub::first-letter {
    text-transform: uppercase;
  }

  .bar {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 0 0 24px;
    padding: 10px 12px 10px 16px;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
  }

  .bar.dirty {
    position: sticky;
    bottom: 0;
    z-index: 2;
    border-color: var(--border-strong);
    box-shadow: var(--shadow-lg);
  }

  .what {
    display: inline-flex;
    flex: 1;
    align-items: center;
    gap: 7px;
    color: var(--text-2);
  }

  .pad {
    padding: 14px 18px 0;
  }

  .explain {
    margin: 0;
    padding: 0 18px 16px;
  }

  .out {
    margin: 0 0 6px;
  }

  .address {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  code {
    min-width: 0;
    padding: 4px 8px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    user-select: all;
    word-break: break-all;
  }

  dl {
    display: grid;
    grid-template-columns: 180px 1fr;
    gap: 10px 16px;
    margin: 0;
    padding: 14px 18px 16px;
  }

  dt {
    color: var(--text-2);
  }

  dd {
    margin: 0;
    word-break: break-all;
  }
</style>
