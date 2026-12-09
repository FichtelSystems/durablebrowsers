<script lang="ts">
  // A pointer or a focus inside focuses it.
  import Empty from './Empty.svelte';
  import Icon, { type IconName } from './Icon.svelte';
  import Live from './Live.svelte';
  import Segmented from './Segmented.svelte';
  import Shutter from './Shutter.svelte';
  import Spinner from './Spinner.svelte';
  import StateDot from './StateDot.svelte';
  import Switch from './Switch.svelte';
  import WorkspaceChip from './WorkspaceChip.svelte';
  import { ApiError, type Client } from '../lib/client';
  import type { Control, Key, LiveTab, Session } from '../lib/types';
  import { sessionBrowserText } from '../lib/browsers';
  import { sessionLabel } from '../lib/shell';
  import { ago, lightWhy, lightWords, routeHash, shortUrl } from '../lib/view';

  let {
    client,
    session,
    keys,
    index,
    focused,
    candidates,
    now,
    wsName = () => '',
    onfocus,
    onshow,
    onclear,
    onnew,
  }: {
    wsName?: (s: Session) => string;
    client: Client;
    session: Session | null;
    keys: Key[];
    index: number;
    focused: boolean;
    candidates: Session[];
    now: number;
    onfocus: () => void;
    onshow: (id: string) => void;
    onclear: () => void;
    onnew: () => void;
  } = $props();

  let address = $state('');
  let edited = $state(false);
  let busy = $state(false);
  let error = $state('');

  let showRefs = $state(false);

  // The session's tabs, from the pane's live socket. Every pane asks and shows them, so that the focus
  // changes only the pane's border, never its layout or its socket.
  let tabs = $state<LiveTab[]>([]);
  const selected = $derived(tabs.find((t) => t.selected));
  const ontabs = (t: LiveTab[]) => (tabs = t);

  $effect(() => {
    const url = selected?.url ?? session?.url ?? '';
    if (!edited) address = url === 'about:blank' ? '' : url;
  });

  function selectTab(id: string) {
    const s = session;
    if (!s || busy) return;
    void run(async () => {
      const res = await client.callTool(s.id, 'browser_tabs', { action: 'select', tab: id });
      if (res.isError) throw new ApiError(200, 'tool', res.text);
      edited = false;
    });
  }

  const owner = $derived.by(() => {
    if (!session) return '';
    if (!session.keyId) return 'you';
    const key = keys.find((k) => k.id === session.keyId);
    return [key?.name ?? session.keyId, session.client].filter(Boolean).join(' · ');
  });

  async function run(what: () => Promise<unknown>) {
    busy = true;
    error = '';
    try {
      await what();
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    } finally {
      busy = false;
    }
  }

  function go(e: SubmitEvent) {
    e.preventDefault();
    const s = session;
    if (!s || !address.trim()) return;
    void run(async () => {
      const res = await client.callTool(s.id, 'browser_navigate', { url: address.trim() });
      if (res.isError) throw new ApiError(200, 'tool', res.text);
      edited = false;
    });
  }

  // Who may work in the page: only the agent (the default: the pane is view only), both (each act in the
  // order it comes), or only the owner.
  const control = $derived<Control>(session?.control ?? 'agent');
  const controls: { value: Control; label: string; icon: IconName; title: string }[] = [
    { value: 'both', label: 'Both', icon: 'both', title: 'Both: you and the agent work together, each in the order it comes' },
    { value: 'you', label: 'You', icon: 'pointer', title: "You have control: the agent's calls wait until you give control back" },
    { value: 'agent', label: 'Agent', icon: 'eye', title: 'View only: the agent works, you only watch' },
  ];
  function setControl(want: Control) {
    const s = session;
    if (!s) return;
    void run(() => client.setControl(s.id, want));
  }

  function end(keep: boolean) {
    const s = session;
    if (!s) return;
    void run(() => client.closeSession(s.id, keep));
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<section class="pane" class:focused aria-label="Pane {index + 1}" onpointerdown={onfocus} onfocusin={onfocus}>
  <div class="head">
    <span class="num mono" title="Focus with {index + 1}">{index + 1}</span>
    {#if session}
      <StateDot state={session.state} word={false} />
      <span class="name ellipsis" title={session.id}>{sessionLabel(session)}</span>
      <WorkspaceChip name={wsName(session)} />
      <form class="bar" onsubmit={go}>
        <Icon name="globe" size={13} />
        <input class="addr mono" placeholder="Type an address" bind:value={address} oninput={() => (edited = true)} aria-label="Address of pane {index + 1}" spellcheck="false" />
      </form>
      {#if session.profile && session.state === 'live'}
        <button class="btn quiet sm" disabled={busy} onclick={() => end(true)} title="Pause: the browser ends and holds its place, the page and the logins stay; the next call wakes it" aria-label="Pause"><Icon name="pause" size={14} /><span class="fold">Pause</span></button>
      {/if}
      <a class="btn quiet sm" href={routeHash({ view: 'activity', scope: 'session', id: session.id })} title="Every call and step of this session" aria-label="Log"><Icon name="log" size={14} /><span class="fold">Log</span></a>
      <a class="btn quiet sm" href={routeHash({ view: 'replays', id: session.id })} title="Play back what this session did, step by step" aria-label="Replay"><Icon name="film" size={14} /><span class="fold">Replay</span></a>
      <button class="btn quiet sm" disabled={busy} onclick={() => end(false)} title="Close the session" aria-label="Close"><Icon name="power" size={14} /><span class="fold">Close</span></button>
    {:else}
      <span class="name muted">Empty pane</span>
      <span class="grow"></span>
    {/if}
    <button class="btn quiet icon sm" onclick={onclear} title="Empty this pane; the session goes on" aria-label="Empty pane {index + 1}"><Icon name="x" size={14} /></button>
  </div>
  {#if session && session.state !== 'closed'}
    <div class="toolbar">
      <Segmented label="Who works in pane {index + 1}" options={controls} value={control} disabled={busy} onchange={setControl} />
      {#if session.state === 'live'}
        <Switch bind:checked={showRefs} label="Show refs" />
      {/if}
      {#if session.light}
        <span class="chip light" title={lightWhy(session.light)}><Icon name="light" size={12} />Light: {lightWords(session.light)} left out</span>
      {/if}
      <span class="grow"></span>
      {#if session.profile}<span class="chip" title="Profile: its logins are kept">{session.profile}</span>{/if}
      <span class="owner ellipsis" title="Held by {owner}"><Icon name={session.keyId ? 'key' : 'profile'} size={12} />{owner}</span>
    </div>
  {/if}
  {#if session && session.state === 'live'}
    <div class="tabs" role="tablist" aria-label="Tabs of pane {index + 1}">
      {#each tabs as tab (tab.id)}
        <button
          class="tab"
          class:selected={tab.selected}
          role="tab"
          aria-selected={tab.selected}
          disabled={busy}
          title={[tab.title, tab.url].filter(Boolean).join('\n') || tab.id}
          onclick={() => !tab.selected && selectTab(tab.id)}
        >
          <span class="mono muted">{tab.id}</span>
          <span class="ellipsis">{tab.title || shortUrl(tab.url) || 'blank'}</span>
        </button>
      {/each}
    </div>
  {/if}
  {#if error}
    <p class="error" role="alert"><Icon name="alert" size={13} /><span class="ellipsis">{error}</span></p>
  {/if}

  <div class="stage">
    {#if !session}
      <div class="pick">
        {#if candidates.length}
          <span class="pick-head caps">Show a session here</span>
          {#each candidates as c (c.id)}
            <button class="row" onclick={() => onshow(c.id)}>
              <StateDot state={c.state} word={false} />
              <span class="ellipsis">{sessionLabel(c)}</span>
              <WorkspaceChip name={wsName(c)} />
              <span class="muted ellipsis">{c.url ? shortUrl(c.url) : ''}</span>
            </button>
          {/each}
        {:else}
          <Empty icon="panes" title="Every session is in a pane" small>Open another one here, or empty a pane.</Empty>
        {/if}
        <button class="btn" onclick={onnew}><Icon name="plus" size={14} />New session</button>
      </div>
    {:else if session.state === 'live'}
      <Live
        {client}
        session={session.id}
        {ontabs}
        cursor
        tab={selected?.id}
        {showRefs}
        interactive
        viewOnly={control === 'agent'}
      />
    {:else if session.state === 'starting'}
      <div class="still"><Spinner label="Starting" /><strong>Starting a browser…</strong></div>
    {:else}
      <div class="still">
        <span class="glyph {session.state}"><Icon name={session.state === 'hibernated' ? 'moon' : session.state === 'failed' ? 'alert' : 'power'} size={18} /></span>
        <strong>{session.state === 'hibernated' ? 'Asleep' : session.state === 'failed' ? 'Failed' : 'Closed'}</strong>
        <span class="muted">{session.state === 'hibernated' ? 'The next call wakes it, with its logins and on this page.' : session.reason || ''}</span>
      </div>
    {/if}
    {#if session}<Shutter event={session.lastEvent} />{/if}
  </div>

  {#if session}
    <div class="foot">
      <span class="mono ellipsis">{session.lastAction || 'no call yet'}</span>
      {#if session.browser}<span class="browser ellipsis" title="The browser it runs on">{sessionBrowserText(session.browser)}</span>{/if}
      {#if session.project}
        <a class="project ellipsis" href={routeHash({ view: 'activity', scope: 'project', id: session.project.id })} title="Activity of the project {session.project.path}"><Icon name="folder" size={11} />{session.project.name}</a>
      {/if}
      <span class="when">{ago(session.lastUsedAt, now)}</span>
    </div>
  {/if}
</section>

<style>
  .pane {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--surface);
    overflow: hidden;
    container-type: inline-size;
    transition: border-color 0.12s;
  }

  .pane.focused {
    border-color: var(--focus);
    box-shadow: 0 0 0 1px color-mix(in srgb, var(--focus) 35%, transparent);
  }

  .head {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    height: 38px;
    padding: 0 5px 0 8px;
    border-bottom: 1px solid var(--border);
  }

  .num {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 18px;
    height: 18px;
    border: 1px solid var(--border);
    border-radius: 4px;
    color: var(--text-3);
    font-size: 10.5px;
  }

  .focused .num {
    border-color: var(--text-2);
    background: var(--text);
    color: var(--bg);
  }

  .name {
    flex: 0 1 auto;
    max-width: 28%;
    font-weight: 600;
  }

  .grow {
    flex: 1;
  }

  .bar {
    display: flex;
    flex: 1;
    align-items: center;
    gap: 6px;
    min-width: 60px;
    height: 26px;
    margin: 0 4px;
    padding: 0 9px;
    border: 1px solid var(--border);
    border-radius: 13px;
    background: var(--bg);
    color: var(--text-3);
  }

  .bar:focus-within {
    border-color: var(--focus);
    box-shadow: 0 0 0 3px color-mix(in srgb, var(--focus) 22%, transparent);
  }

  .addr {
    flex: 1;
    min-width: 0;
    height: 100%;
    padding: 0;
    border: 0;
    background: none;
    color: var(--text);
    outline: none;
  }

  .addr::placeholder {
    color: var(--text-3);
  }

  .head .btn {
    flex: none;
  }

  .toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    height: 34px;
    padding: 0 8px;
    border-bottom: 1px solid var(--border);
    font-size: 12px;
  }

  .owner {
    display: inline-flex;
    flex: 0 1 auto;
    align-items: center;
    gap: 5px;
    min-width: 0;
    color: var(--text-3);
  }

  /* One height, with or without its tabs yet: the picture below never moves. */
  .tabs {
    display: flex;
    flex: none;
    gap: 2px;
    box-sizing: border-box;
    height: 31px;
    padding: 4px 6px 0;
    scrollbar-width: none;
    border-bottom: 1px solid var(--border);
    overflow-x: auto;
  }

  .tab {
    display: inline-flex;
    flex: 0 1 180px;
    align-items: center;
    gap: 6px;
    min-width: 70px;
    height: 26px;
    padding: 0 9px;
    border: 1px solid transparent;
    border-bottom: 0;
    border-radius: var(--radius-sm) var(--radius-sm) 0 0;
    background: transparent;
    color: var(--text-2);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
  }

  .tab:hover:not(:disabled) {
    background: var(--surface-2);
  }

  .tab.selected {
    border-color: var(--border);
    background: var(--bg);
    color: var(--text);
    cursor: default;
  }

  .tab .mono {
    flex: none;
    font-size: 11px;
  }

  .error {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 5px 10px;
    border-bottom: 1px solid var(--border);
    background: color-mix(in srgb, var(--failed) 8%, transparent);
    color: var(--failed);
    font-size: 12px;
  }

  .stage {
    position: relative;
    display: flex;
    flex: 1;
    align-items: center;
    justify-content: center;
    min-height: 0;
    background: var(--bg);
    overflow: hidden;
  }

  .still {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    max-width: 360px;
    padding: 0 20px;
    text-align: center;
  }

  .still strong {
    font-weight: 600;
  }

  .still .muted {
    font-size: 12px;
  }

  .glyph {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 40px;
    height: 40px;
    border-radius: var(--radius-lg);
    background: color-mix(in srgb, var(--closed) 14%, transparent);
    color: var(--closed);
  }

  .glyph.hibernated {
    background: color-mix(in srgb, var(--hibernated) 14%, transparent);
    color: var(--hibernated);
  }

  .glyph.failed {
    background: color-mix(in srgb, var(--failed) 14%, transparent);
    color: var(--failed);
  }

  .pick {
    display: flex;
    flex-direction: column;
    gap: 2px;
    width: min(380px, 90%);
    max-height: 100%;
    padding: 14px 0;
    overflow: auto;
  }

  .pick-head {
    padding: 0 10px 6px;
  }

  .pick > .btn {
    align-self: center;
    margin-top: 10px;
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 10px;
    border: 1px solid transparent;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .row:hover {
    border-color: var(--border);
    background: var(--surface-2);
  }

  .row .muted {
    margin-left: auto;
    font-size: 12px;
  }

  .foot {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 26px;
    padding: 0 10px;
    border-top: 1px solid var(--border);
    color: var(--text-3);
    font-size: 11px;
  }

  .foot .mono {
    flex: 1;
    font-size: 11px;
  }

  .browser {
    flex: none;
    max-width: 40%;
  }

  .project {
    display: inline-flex;
    flex: none;
    align-items: center;
    gap: 4px;
    max-width: 30%;
    color: var(--text-2);
    text-decoration: none;
  }

  .project:hover {
    color: var(--text);
  }

  .when {
    flex: none;
  }

  @container (max-width: 560px) {
    .fold {
      display: none;
    }

    .head .btn.sm {
      width: 26px;
      padding: 0;
    }
  }
</style>
