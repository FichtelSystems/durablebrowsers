<script lang="ts">
  // The browsers the daemon can run a profile on: the installed Chrome and the Chrome for Testing builds in
  // its data folder. An install downloads about 200 MB while the request waits.
  import { ApiError, type Client } from '../lib/client';
  import { profilesText, versionWanted, whyKept } from '../lib/browsers';
  import { sizeText } from '../lib/profiles';
  import type { Browsers } from '../lib/types';
  import CopyLine from './CopyLine.svelte';
  import Icon from './Icon.svelte';
  import Note from './Note.svelte';
  import Spinner from './Spinner.svelte';

  let { client }: { client: Client } = $props();

  let browsers = $state<Browsers | null>(null);
  let error = $state('');
  let version = $state('');
  let installing = $state(false);
  let removing = $state('');
  let said = $state('');

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));
  const wanted = $derived(versionWanted(version));

  $effect(() => {
    client.browsers().then(
      (b) => (browsers = b),
      (e) => (error = say(e)),
    );
  });

  async function install(e: SubmitEvent) {
    e.preventDefault();
    if (!wanted || installing) return;
    installing = true;
    error = '';
    said = '';
    try {
      const got = await client.installBrowser(version.trim());
      said = got.fresh ? `Chrome for Testing ${got.build.version} is installed.` : `Chrome for Testing ${got.build.version} was installed already.`;
      version = '';
      browsers = await client.browsers();
    } catch (err) {
      error = say(err);
    } finally {
      installing = false;
    }
  }

  async function remove(v: string) {
    if (!confirm(`Remove Chrome for Testing ${v}? Its files are deleted from the data folder; it can be installed again.`)) return;
    removing = v;
    error = '';
    said = '';
    try {
      await client.removeBrowser(v);
      browsers = await client.browsers();
    } catch (err) {
      error = say(err);
    } finally {
      removing = '';
    }
  }
</script>

<section class="card">
  <header>
    <h2>Browsers</h2>
    <p class="sub">The installed Chrome, and Chrome for Testing builds a full profile can be pinned to</p>
  </header>
  {#if error}<div class="pad"><Note bad>{error}</Note></div>{/if}
  {#if said}<div class="pad"><Note>{said}</Note></div>{/if}

  {#if !browsers}
    {#if !error}<div class="pad"><Spinner label="Reading the browsers" /></div>{/if}
  {:else}
    <dl>
      <dt>Installed</dt>
      <dd>
        {#if browsers.installed}
          <strong>{browsers.installed.name} {browsers.installed.version}</strong>
          <div class="mono path">{browsers.installed.path}</div>
        {:else}
          <span class="muted">No Chrome or Chromium found on this computer</span>
        {/if}
      </dd>
    </dl>
    <h3>Chrome for Testing</h3>
    {#if browsers.builds.length === 0}
      <p class="explain muted">No build installed. A build is a copy of Chrome kept in the data folder, so a profile keeps its version while the installed Chrome updates.</p>
    {:else}
      <table class="table">
        <thead>
          <tr><th>Version</th><th>Size</th><th>Profiles on it</th><th>Running</th><th></th></tr>
        </thead>
        <tbody>
          {#each browsers.builds as b (b.version)}
            {@const why = whyKept(b)}
            <tr>
              <td><strong class="mono">{b.version}</strong></td>
              <td class="muted mono nowrap">{sizeText(b.sizeBytes)}</td>
              <td class="muted">{profilesText(b)}</td>
              <td class="muted nowrap">{b.live.length === 0 ? 'no session' : b.live.length === 1 ? '1 session' : `${b.live.length} sessions`}</td>
              <td class="act">
                <button class="btn quiet sm" disabled={!!why || !!removing || installing} title={why || 'Delete this build from the data folder'} onclick={() => remove(b.version)}>
                  <Icon name="trash" size={13} />Remove
                </button>
                {#if why}<span class="why muted">{why}</span>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}

    <form onsubmit={install}>
      <label for="browser-version">Install a build</label>
      <div class="row">
        <input id="browser-version" class="field mono" type="text" bind:value={version} placeholder="stable, 131 or 131.0.6778.85" autocomplete="off" spellcheck="false" disabled={installing} />
        <button class="btn primary" disabled={!wanted || installing}><Icon name="download" size={13} />Install</button>
        {#if installing}<Spinner label="Downloading Chrome for Testing: about 200 MB" />{/if}
      </div>
      {#if installing}<p class="muted">Downloading about 200 MB: a minute or a few, as fast as your line. Stay on this page.</p>{/if}
      <p class="muted">Or in a terminal:</p>
      <CopyLine text="durablebrowsers browsers install" label="The command that installs a build" />
    </form>
  {/if}
</section>

<style>
  section {
    max-width: 860px;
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

  h3 {
    margin: 0;
    padding: 4px 18px 8px;
    font-size: 12px;
    font-weight: 600;
    color: var(--text-2);
  }

  .sub {
    margin-top: 2px;
    color: var(--text-3);
  }

  .pad {
    padding: 14px 18px 0;
  }

  dl {
    display: grid;
    grid-template-columns: 180px 1fr;
    gap: 10px 16px;
    margin: 0;
    padding: 14px 18px 12px;
  }

  dt {
    color: var(--text-2);
  }

  dd {
    margin: 0;
  }

  .path {
    margin-top: 2px;
    color: var(--text-3);
    word-break: break-all;
  }

  .explain {
    margin: 0;
    padding: 0 18px 12px;
  }

  .nowrap {
    white-space: nowrap;
  }

  .act {
    text-align: right;
  }

  .why {
    display: block;
    max-width: 260px;
    margin-left: auto;
    font-size: 11px;
  }

  form {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 14px 18px 16px;
    border-top: 1px solid var(--border);
  }

  label {
    color: var(--text-2);
  }

  .row {
    display: flex;
    align-items: center;
    gap: 10px;
  }

  .field {
    width: 260px;
  }

  p {
    margin: 0;
  }
</style>
