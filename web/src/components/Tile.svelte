<script lang="ts">
  import Icon from './Icon.svelte';
  import Live from './Live.svelte';
  import Shutter from './Shutter.svelte';
  import Spinner from './Spinner.svelte';
  import { TILE_MAX } from '../lib/live';
  import StateDot from './StateDot.svelte';
  import WorkspaceChip from './WorkspaceChip.svelte';
  import type { Client } from '../lib/client';
  import type { Session } from '../lib/types';
  import { sessionBrowserText } from '../lib/browsers';
  import { sizeText } from '../lib/profiles';
  import { ago, lightWhy, lightWords, routeHash, shortUrl } from '../lib/view';

  let { client, session, now, wsName = '' }: { client: Client; session: Session; now: number; wsName?: string } = $props();
</script>

<a class="tile {session.state}" href={routeHash({ view: 'session', id: session.id })}>
  <div class="picture">
    {#if session.state === 'live'}
      <Live {client} session={session.id} max={TILE_MAX} />
    {:else if session.state === 'starting'}
      <div class="still"><Spinner label="Starting" /><span>Starting a browser…</span></div>
    {:else}
      <div class="still">
        <span class="glyph"><Icon name={session.state === 'hibernated' ? 'moon' : session.state === 'failed' ? 'alert' : 'power'} size={18} /></span>
        <span class="ellipsis-2">{session.state === 'hibernated' ? 'Asleep: the next call wakes it' : session.reason || session.state}</span>
      </div>
    {/if}
    {#if session.light}
      <span class="light chip" title={lightWhy(session.light)}><Icon name="light" size={11} />Light · {lightWords(session.light)}</span>
    {/if}
    <Shutter event={session.lastEvent} />
    <span class="profile chip" title={session.profile ? 'Profile: its logins are kept' : 'No profile: nothing is kept when it closes'}>
      {#if session.profile}<Icon name="profile" size={11} />{/if}{session.profile || 'ephemeral'}
    </span>
  </div>
  <div class="body">
    <div class="line">
      <StateDot state={session.state} word={false} />
      <span class="ellipsis title">{session.title || session.name || 'No page yet'}</span>
      <WorkspaceChip name={wsName} />
    </div>
    <div class="ellipsis url mono">{session.url && session.url !== 'about:blank' ? shortUrl(session.url) : session.id}</div>
    <div class="line meta">
      <span class="ellipsis who">{session.client || (session.keyId ? session.keyId : 'you')}</span>
      {#if session.memory}<span class="mono" title="What its browser's processes hold: private memory">{sizeText(session.memory)}</span>{/if}
      <span class="when">{ago(session.lastUsedAt, now)}</span>
    </div>
    {#if session.browser}<div class="ellipsis browser" title="The browser it runs on">{sessionBrowserText(session.browser)}</div>{/if}
    {#if session.lastAction}<div class="ellipsis mono action">{session.lastAction}</div>{/if}
  </div>
</a>

<style>
  .tile {
    display: flex;
    flex-direction: column;
    min-width: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    color: inherit;
    text-decoration: none;
    box-shadow: var(--shadow);
    overflow: hidden;
    transition:
      border-color 0.12s,
      transform 0.12s,
      box-shadow 0.12s;
  }

  .tile:hover {
    border-color: var(--border-strong);
    box-shadow: var(--shadow-lg);
    transform: translateY(-1px);
  }

  .picture {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    aspect-ratio: 16 / 10;
    border-bottom: 1px solid var(--border);
    background: var(--bg);
  }

  .profile,
  .light {
    position: absolute;
    top: 8px;
    border-color: var(--border-strong);
    background: color-mix(in srgb, var(--surface) 88%, transparent);
    backdrop-filter: blur(6px);
  }

  .profile {
    right: 8px;
  }

  .light {
    left: 8px;
  }

  .still {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    max-width: 80%;
    color: var(--text-3);
    font-size: 12px;
    text-align: center;
  }

  .ellipsis-2 {
    display: -webkit-box;
    overflow: hidden;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
  }

  .glyph {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 38px;
    height: 38px;
    border-radius: var(--radius-lg);
    background: color-mix(in srgb, var(--closed) 14%, transparent);
    color: var(--closed);
  }

  .hibernated .glyph {
    background: color-mix(in srgb, var(--hibernated) 14%, transparent);
    color: var(--hibernated);
  }

  .failed .glyph {
    background: color-mix(in srgb, var(--failed) 14%, transparent);
    color: var(--failed);
  }

  .failed .picture {
    background: color-mix(in srgb, var(--failed) 4%, var(--bg));
  }

  .body {
    display: flex;
    flex-direction: column;
    gap: 3px;
    padding: 10px 12px 11px;
  }

  .line {
    display: flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
  }

  .title {
    flex: 1;
    font-weight: 600;
  }

  .url {
    color: var(--text-3);
    font-size: 11.5px;
  }

  .meta {
    margin-top: 4px;
    color: var(--text-3);
    font-size: 12px;
  }

  .meta .mono {
    font-size: 11px;
  }

  .who {
    flex: 1;
    color: var(--text-2);
  }

  .when {
    flex: none;
  }

  .browser,
  .action {
    color: var(--text-3);
    font-size: 11px;
  }
</style>
