<script lang="ts">
  import { onMount } from 'svelte';
  import Activity from './components/Activity.svelte';
  import Keys from './components/Keys.svelte';
  import { appKeys } from './lib/keys';
  import Empty from './components/Empty.svelte';
  import Icon from './components/Icon.svelte';
  import Mark from './components/Mark.svelte';
  import Meter from './components/Meter.svelte';
  import NeedsYouView from './components/NeedsYou.svelte';
  import Page from './components/Page.svelte';
  import Palette from './components/Palette.svelte';
  import Panes from './components/Panes.svelte';
  import Profiles from './components/Profiles.svelte';
  import Replays from './components/Replays.svelte';
  import Workflows from './components/Workflows.svelte';
  import Sites from './components/Sites.svelte';
  import Projects from './components/Projects.svelte';
  import Spinner from './components/Spinner.svelte';
  import StateDot from './components/StateDot.svelte';
  import Strip from './components/Strip.svelte';
  import { applyTheme, readTheme, saveTheme } from './components/theme';
  import { sizeText } from './lib/profiles';
  import Sessions from './components/Sessions.svelte';
  import SettingsView from './components/Settings.svelte';
  import { ApiError, signIn, type Client } from './lib/client';
  import type { Command } from './lib/palette';
  import {
    clearPane,
    defaultLayout,
    focusPane,
    isTyping,
    keyAction,
    layoutKinds,
    layoutNames,
    loadLayout,
    paneCount,
    saveLayout,
    sessionLabel,
    show,
    shownPanes,
    stripOrder,
    withKind,
    type Layout,
    type LayoutKind,
  } from './lib/shell';
  import { needsCount, noNeeds } from './lib/needs';
  import { covered, SessionLists, type Listed } from './lib/state';
  import type { State, Tool } from './lib/types';
  import { parseRoute, pickWorkspace, routeHash, sessionsOf, shortUrl, type Route } from './lib/view';

  let { client }: { client: Client } = $props();

  let status = $state<'loading' | 'signed-out' | 'ready' | 'down'>('loading');
  let data = $state<State | null>(null);
  let lost = $state(false);
  let route = $state<Route>(parseRoute(location.hash));
  let chosen = $state(localStorage.getItem('workspace') ?? '');
  let now = $state(Date.now());
  let adding = $state(false);
  let newName = $state('');
  let error = $state('');
  let light = $state(readTheme(localStorage) === 'light');
  let layouts = $state<Record<string, Layout>>({});
  let tools = $state<Tool[]>([]);
  let palette = $state(false);
  let opening = $state(false);
  let listed = $state<Record<string, Listed>>({});
  const lists = new SessionLists(
    (name, cursor) => client.sessions(name === 'failed' ? { state: 'failed', limit: 200, cursor } : { workspace: name.slice(3), limit: 200, cursor }),
    (name, l) => {
      if (l) listed[name] = l;
      else delete listed[name];
    },
  );

  $effect(() => applyTheme(document.documentElement, light ? 'light' : 'dark'));

  const needs = $derived(data?.needsYou ?? noNeeds);
  const workspaceId = $derived(data ? pickWorkspace(data, chosen) : '');
  const workspace = $derived(data?.workspaces.find((w) => w.id === workspaceId));
  const listName = $derived(`ws:${workspaceId}`);
  const sessions = $derived(!data ? [] : covered(data, listName) || !listed[listName] ? sessionsOf(data, workspaceId) : listed[listName].rows);
  const failedList = $derived(!data || covered(data, 'failed') ? undefined : listed['failed']?.rows);
  const strip = $derived(stripOrder(sessions));
  const layout = $derived(layouts[workspaceId] ?? loadLayout(localStorage, workspaceId) ?? defaultLayout(strip.map((s) => s.id)));
  const panes = $derived(shownPanes(layout, sessions));
  const shownIds = $derived(new Set(panes.filter((s) => s !== null).map((s) => s.id)));
  const focused = $derived(panes[layout.focus] ?? null);
  const candidates = $derived(strip.filter((s) => !shownIds.has(s.id)));

  /* A change of the layout is kept at once, so that it survives a reload. */
  function update(l: Layout) {
    if (!workspaceId) return;
    layouts[workspaceId] = l;
    saveLayout(localStorage, workspaceId, l);
  }

  $effect(() => {
    if (status !== 'ready' || !data) return;
    if (workspaceId && !covered(data, listName)) lists.want(listName);
    if (route.view === 'needs' && !covered(data, 'failed')) lists.want('failed');
  });

  $effect(() => {
    if (status === 'ready' && workspaceId && !layouts[workspaceId] && sessions.length > 0) update($state.snapshot(layout));
  });

  $effect(() => {
    if (status !== 'ready' || !data || route.view !== 'session') return;
    const id = route.id;
    const s = data.sessions.find((x) => x.id === id) ?? Object.values(listed).flatMap((l) => l.rows).find((x) => x.id === id);
    if (s && s.workspaceId !== workspaceId) return choose(s.workspaceId, false);
    update(show(layout, id));
    go({ view: 'sessions' }, true);
  });

  function go(r: Route, replace = false) {
    if (replace) {
      history.replaceState(null, '', location.pathname + location.search + routeHash(r));
      route = r;
    } else location.hash = routeHash(r);
  }

  async function newSession(at: number = layout.focus) {
    if (!workspaceId || opening) return;
    opening = true;
    error = '';
    try {
      const s = await client.openSession(workspaceId, {});
      update(show(layout, s.id, at));
      if (route.view !== 'sessions') go({ view: 'sessions' });
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    } finally {
      opening = false;
    }
  }

  async function endSession(id: string, keep: boolean) {
    error = '';
    try {
      await client.closeSession(id, keep);
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    }
  }

  function showSession(id: string, at?: number) {
    update(show(layout, id, at));
    if (route.view !== 'sessions') go({ view: 'sessions' });
  }

  function onkeydown(e: KeyboardEvent) {
    if (status !== 'ready' || palette || e.defaultPrevented || e.isComposing) return;
    const a = keyAction(e, isTyping(document.activeElement));
    if (!a) return;
    e.preventDefault();
    if (a.type === 'palette') palette = true;
    else if (a.type === 'overview') go({ view: route.view === 'overview' ? 'sessions' : 'overview' });
    else if (a.type === 'new') void newSession();
    else if (a.type === 'focus') {
      if (a.pane >= paneCount(layout.kind)) return;
      update(focusPane(layout, a.pane));
      if (route.view !== 'sessions') go({ view: 'sessions' });
    }
  }

  const commands = $derived.by<Command[]>(() => {
    if (!data) return [];
    const out: Command[] = [
      { id: 'go:panes', group: 'Go', title: 'Panes', keys: route.view === 'overview' ? 'o' : undefined, run: () => go({ view: 'sessions' }) },
      { id: 'go:overview', group: 'Go', title: 'Overview', hint: 'every session as a tile', keys: 'o', run: () => go({ view: 'overview' }) },
      { id: 'go:activity', group: 'Go', title: 'Activity', hint: 'every call and step of this workspace', run: () => go({ view: 'activity', scope: 'workspace', id: '' }) },
      { id: 'go:needs', group: 'Go', title: 'Needs you', hint: 'hand-offs, failed sessions, limits reached', run: () => go({ view: 'needs' }) },
      { id: 'go:settings', group: 'Go', title: 'Settings', hint: 'limits and retention of this workspace', run: () => go({ view: 'settings' }) },
      { id: 'go:profiles', group: 'Go', title: 'Profiles', hint: 'logins kept between sessions; open one to sign in', run: () => go({ view: 'profiles' }) },
      { id: 'go:workflows', group: 'Go', title: 'Workflows', hint: 'steps saved per site from a replay, in versions', run: () => go({ view: 'workflows', id: '' }) },
      { id: 'go:replays', group: 'Go', title: 'Replays', hint: 'what each session did, played back; export and import', run: () => go({ view: 'replays', id: '' }) },
      { id: 'go:sites', group: 'Go', title: 'Sites', hint: 'per website: workflows, saved replays, notes for agents, the profile to use', run: () => go({ view: 'sites', id: '' }) },
      { id: 'go:projects', group: 'Go', title: 'Projects', hint: 'the folders clients work in, with their sessions', run: () => go({ view: 'projects', id: '' }) },
      { id: 'go:keys', group: 'Go', title: 'Keys', hint: 'API keys of this workspace', run: () => go({ view: 'keys' }) },
    ];
    for (const ws of data.workspaces) {
      if (ws.id !== workspaceId) out.push({ id: `ws:${ws.id}`, group: 'Workspace', title: `Switch to ${ws.name}`, run: () => choose(ws.id) });
    }
    out.push({ id: 'ws:new', group: 'Workspace', title: 'New workspace', run: () => (adding = true) });
    out.push({ id: 'session:new', group: 'Session', title: 'New session in the focused pane', keys: 'n', run: () => void newSession() });
    if (focused) {
      const f = focused;
      if (f.profile && f.state === 'live') out.push({ id: 'session:sleep', group: 'Session', title: `Hibernate ${sessionLabel(f)}`, hint: f.id, run: () => void endSession(f.id, true) });
      out.push({ id: 'session:activity', group: 'Session', title: `Activity of ${sessionLabel(f)}`, hint: f.id, run: () => go({ view: 'activity', scope: 'session', id: f.id }) });
      out.push({ id: 'session:replay', group: 'Session', title: `Replay of ${sessionLabel(f)}`, hint: f.id, run: () => go({ view: 'replays', id: f.id }) });
      out.push({ id: 'session:close', group: 'Session', title: `Close ${sessionLabel(f)}`, hint: f.id, run: () => void endSession(f.id, false) });
      out.push({ id: 'pane:clear', group: 'Pane', title: 'Empty the focused pane', hint: 'the session goes on', run: () => update(clearPane(layout, layout.focus)) });
    }
    for (let i = 0; i < paneCount(layout.kind); i++) {
      const s = panes[i];
      out.push({ id: `pane:${i}`, group: 'Pane', title: `Focus pane ${i + 1}`, hint: s ? sessionLabel(s) : 'empty', keys: String(i + 1), run: () => showPane(i) });
    }
    for (const k of layoutKinds) {
      out.push({ id: `layout:${k}`, group: 'Layout', title: `Layout: ${layoutNames[k]}`, hint: k === layout.kind ? 'in use' : undefined, run: () => setKind(k) });
    }
    for (const s of strip) {
      out.push({ id: `show:${s.id}`, group: 'Session', title: `Show ${sessionLabel(s)}`, hint: `${s.id} · ${s.state}${s.url ? ' · ' + shortUrl(s.url) : ''}`, run: () => showSession(s.id) });
    }
    out.push({ id: 'look:theme', group: 'Look', title: light ? 'Dark theme' : 'Light theme', run: () => setLight(!light) });
    return out;
  });

  function showPane(i: number) {
    update(focusPane(layout, i));
    if (route.view !== 'sessions') go({ view: 'sessions' });
  }

  function setKind(k: LayoutKind) {
    update(withKind(layout, k));
    if (route.view !== 'sessions') go({ view: 'sessions' });
  }

  function setLight(on: boolean) {
    light = on;
    saveTheme(localStorage, on ? 'light' : 'dark');
  }

  onMount(() => {
    let stop = () => {};
    signIn(client).then(
      (first) => {
        if (!first) return void (status = 'signed-out');
        data = first;
        status = 'ready';
        stop = client.watchState(
          (s, changes) => {
            data = s;
            if (changes) lists.apply(changes);
            else lists.reset();
          },
          (isLost) => (lost = isLost),
          () => (status = 'signed-out'),
        );
        client.tools().then(
          (t) => (tools = t),
          () => {},
        );
      },
      (e) => {
        error = e instanceof ApiError ? e.message : String(e);
        status = 'down';
      },
    );
    const onHash = () => (route = parseRoute(location.hash));
    addEventListener('hashchange', onHash);
    const clock = setInterval(() => (now = Date.now()), 5000);
    return () => {
      stop();
      removeEventListener('hashchange', onHash);
      clearInterval(clock);
    };
  });

  function choose(id: string, leave = true) {
    chosen = id;
    localStorage.setItem('workspace', id);
    if (leave && route.view === 'session') go({ view: 'sessions' });
  }

  async function addWorkspace(e: SubmitEvent) {
    e.preventDefault();
    if (!newName.trim()) return;
    error = '';
    try {
      const ws = await client.createWorkspace(newName.trim());
      newName = '';
      adding = false;
      choose(ws.id);
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    }
  }
</script>

{#if status === 'loading'}
  <main class="center">
    <div class="splash">
      <Mark size={40} />
      <Spinner label="Connecting to the daemon" />
    </div>
  </main>
{:else if status === 'signed-out'}
  <main class="center">
    <div class="signin card">
      <Mark size={44} />
      <h1>durablebrowsers</h1>
      <p class="lead">Browsers for your agents, kept and watched.</p>
      <p>This page opens signed in from a terminal:</p>
      <pre class="mono"><span class="muted">&gt;</span> durablebrowsers open</pre>
      <p class="muted small">The link it opens works once. It proves that you are the user the daemon runs as. The app's window (<span class="mono">durablebrowsers window</span>) signs in by itself.</p>
    </div>
  </main>
{:else if status === 'down' || !data}
  <main class="center">
    <div class="signin card">
      <span class="down"><Icon name="alert" size={22} /></span>
      <h1>The daemon did not answer</h1>
      <p class="muted">{error}</p>
      <pre class="mono"><span class="muted">&gt;</span> durablebrowsers start</pre>
      <p class="muted small">starts it; then reload this page.</p>
    </div>
  </main>
{:else}
  {@const nc = needsCount(data, needs)}
  <div class="shell">
    <nav class="rail" aria-label="durablebrowsers">
      <div class="brand">
        <Mark size={22} />
        <span>durablebrowsers</span>
      </div>

      <button class="search" onclick={() => (palette = true)} title="Every command and every tool">
        <Icon name="search" size={14} />
        <span class="ellipsis">Search or run…</span>
        <kbd>Ctrl K</kbd>
      </button>

      <div class="label caps">
        <span>Workspaces</span>
        <button class="btn quiet icon sm" onclick={() => (adding = true)} title="New workspace" aria-label="New workspace"><Icon name="plus" size={14} /></button>
      </div>
      {#each data.workspaces as ws (ws.id)}
        {@const c = data.counts.workspaces[ws.id]}
        <button class="item ws" class:on={ws.id === workspaceId} onclick={() => choose(ws.id)} title={ws.managedBy ? `Managed by the app ${ws.managedBy.name}` : ws.name}>
          <span class="avatar" aria-hidden="true">{ws.name.slice(0, 1).toUpperCase()}</span>
          <span class="ellipsis">{ws.name}</span>
          {#if ws.managedBy}<span class="by ellipsis">{ws.managedBy.name}</span>{/if}
          {#if c?.failed}<span class="badge bad" title="{c.failed} failed">{c.failed}</span>{/if}
          <span class="count">{c?.sessions || ''}</span>
        </button>
      {/each}
      {#if adding}
        <form class="add" onsubmit={addWorkspace}>
          <!-- svelte-ignore a11y_autofocus -->
          <input class="field" placeholder="Name, then Enter" bind:value={newName} autofocus aria-label="Name of the workspace" onkeydown={(e) => e.key === 'Escape' && (adding = false)} onblur={() => !newName.trim() && (adding = false)} />
        </form>
      {/if}

      <div class="label caps"><span class="ellipsis">{workspace?.name ?? ''}</span></div>
      <a class="item" class:on={route.view === 'sessions' || route.view === 'session'} href={routeHash({ view: 'sessions' })}><Icon name="panes" /><span class="ellipsis">Panes</span></a>
      <a class="item" class:on={route.view === 'overview'} href={routeHash({ view: 'overview' })}><Icon name="overview" /><span class="ellipsis">Overview</span><kbd class="hint">O</kbd></a>
      <a class="item" class:on={route.view === 'activity'} href={routeHash({ view: 'activity', scope: 'workspace', id: '' })}><Icon name="activity" /><span class="ellipsis">Activity</span></a>
      <a class="item" class:on={route.view === 'projects'} href={routeHash({ view: 'projects', id: '' })}><Icon name="folder" /><span class="ellipsis">Projects</span></a>
      <a class="item" class:on={route.view === 'replays'} href={routeHash({ view: 'replays', id: '' })}><Icon name="film" /><span class="ellipsis">Replays</span></a>
      <a class="item" class:on={route.view === 'workflows'} href={routeHash({ view: 'workflows', id: '' })}><Icon name="workflow" /><span class="ellipsis">Workflows</span></a>
      <a class="item" class:on={route.view === 'sites'} href={routeHash({ view: 'sites', id: '' })}><Icon name="globe" /><span class="ellipsis">Sites</span></a>
      <a class="item" class:on={route.view === 'profiles'} href={routeHash({ view: 'profiles' })}><Icon name="profile" /><span class="ellipsis">Profiles</span></a>
      <a class="item" class:on={route.view === 'keys'} href={routeHash({ view: 'keys' })}><Icon name="key" /><span class="ellipsis">Keys</span></a>
      <a class="item" class:on={route.view === 'settings'} href={routeHash({ view: 'settings' })}><Icon name="settings" /><span class="ellipsis">Settings</span></a>

      <div class="label caps"><span>Everywhere</span></div>
      <a class="item" class:on={route.view === 'needs'} href={routeHash({ view: 'needs' })}>
        <Icon name="bell" />
        <span class="ellipsis">Needs you</span>
        {#if nc}<span class="badge warn">{nc}</span>{/if}
      </a>

      <div class="foot">
        <div class="use">
          <div class="use-line">
            <span>Browsers</span>
            <span class="mono">{data.limits.live} / {data.limits.maxLive}</span>
          </div>
          <Meter used={data.limits.live} of={data.limits.maxLive} label="Browsers running of the daemon's most" />
        </div>
        {#if data.limits.memory}
          <div class="use">
            <div class="use-line">
              <span>Memory</span>
              <span class="mono">{sizeText(data.limits.memory)}{data.limits.memoryBudget ? ` / ${sizeText(data.limits.memoryBudget)}` : ''}</span>
            </div>
            {#if data.limits.memoryBudget}<Meter used={data.limits.memory} of={data.limits.memoryBudget} label="Memory of the browsers of the budget" />{/if}
          </div>
        {/if}
        <div class="daemon">
          <StateDot state={lost ? 'starting' : 'live'} word={false} label={lost ? 'the daemon does not answer' : 'the daemon answers'} />
          <span class="ellipsis">daemon {data.version}</span>
          <button class="btn quiet icon sm" onclick={() => setLight(!light)} title={light ? 'Dark theme' : 'Light theme'} aria-label="Light theme" aria-pressed={light}>
            <Icon name={light ? 'moon' : 'sun'} size={14} />
          </button>
        </div>
      </div>
    </nav>

    <main>
      {#if lost}
        <div class="banner warn" role="status"><Icon name="alert" size={14} /><span class="ellipsis">The daemon does not answer. Trying again.</span></div>
      {/if}
      {#if error}
        <div class="banner bad" role="alert">
          <Icon name="alert" size={14} />
          <span class="ellipsis">{error}</span>
          <button class="btn quiet icon sm" onclick={() => (error = '')} aria-label="Dismiss" title="Dismiss"><Icon name="x" size={14} /></button>
        </div>
      {/if}
      {#if !workspace}
        <Page>
          <Empty icon="layers" title="No workspace yet">
            A workspace holds sessions, profiles and keys. Make one to start.
            {#snippet actions()}
              <button class="btn primary" onclick={() => (adding = true)}><Icon name="plus" size={14} />New workspace</button>
            {/snippet}
          </Empty>
        </Page>
      {:else if route.view === 'needs'}
        <NeedsYouView
          {client}
          snapshot={data}
          {failedList}
          {needs}
          {now}
          onshow={(id, ws) => (choose(ws, false), go({ view: 'session', id }))}
          onsettings={(id) => (choose(id, false), go({ view: 'settings' }))}
        />
      {:else if route.view === 'activity'}
        <Activity {client} {workspace} snapshot={data} kind={route.scope} id={route.scope === 'workspace' ? workspaceId : route.id} />
      {:else if route.view === 'settings'}
        <SettingsView {client} {workspace} snapshot={data} />
      {:else if route.view === 'profiles'}
        <Profiles {client} {workspace} {sessions} {now} onshow={(id) => go({ view: 'session', id })} />
      {:else if route.view === 'workflows'}
        <Workflows {client} {workspace} {sessions} {now} id={route.id} onopen={(id) => go({ view: 'workflows', id })} />
      {:else if route.view === 'replays'}
        <Replays {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'replays', id })} />
      {:else if route.view === 'sites'}
        <Sites {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'sites', id })} />
      {:else if route.view === 'projects'}
        <Projects {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'projects', id })} />
      {:else if route.view === 'keys'}
        <Keys {client} {workspace} keys={data.keys.filter((k) => k.workspaceId === workspaceId)} appKeys={appKeys(data)} workspaces={data.workspaces} {now} />
      {:else}
        <Strip
          sessions={strip}
          shown={shownIds}
          focused={focused?.id ?? null}
          kind={layout.kind}
          overview={route.view === 'overview'}
          busy={opening}
          onshow={(id) => showSession(id)}
          onnew={() => void newSession()}
          onkind={setKind}
        />
        {#if route.view === 'overview'}
          <Sessions {client} {workspace} {sessions} limits={data.limits} {now} />
        {:else}
          <Panes
            {client}
            kind={layout.kind}
            {panes}
            focus={layout.focus}
            {candidates}
            keys={data.keys}
            {now}
            onfocus={(i) => layout.focus !== i && update(focusPane(layout, i))}
            onshow={(id, at) => showSession(id, at)}
            onclear={(i) => update(clearPane(layout, i))}
            onnew={(at) => void newSession(at)}
          />
        {/if}
      {/if}
    </main>
  </div>
  <Palette bind:open={palette} {commands} {tools} target={focused} {client} />
{/if}

<svelte:window {onkeydown} />

<style>
  .center {
    display: flex;
    align-items: center;
    justify-content: center;
    height: 100%;
    padding: 24px;
  }

  .splash {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 18px;
  }

  .signin {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
    max-width: 440px;
    padding: 28px;
    box-shadow: var(--shadow-lg);
  }

  .signin h1 {
    margin-top: 6px;
    font-size: 18px;
    font-weight: 650;
    letter-spacing: -0.01em;
  }

  .lead {
    margin-bottom: 8px;
    color: var(--text-2);
  }

  .small {
    font-size: 12px;
  }

  .signin pre {
    align-self: stretch;
    margin: 4px 0;
    padding: 10px 12px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    user-select: all;
  }

  .down {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 44px;
    height: 44px;
    border-radius: var(--radius-lg);
    background: color-mix(in srgb, var(--failed) 14%, transparent);
    color: var(--failed);
  }

  .shell {
    display: grid;
    grid-template-columns: var(--rail-w) 1fr;
    height: 100%;
  }

  .rail {
    display: flex;
    flex-direction: column;
    gap: 1px;
    min-height: 0;
    padding: 12px 10px 10px;
    border-right: 1px solid var(--border);
    background: var(--rail);
    overflow: auto;
  }

  .brand {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 0 6px 12px;
    font-size: 14px;
    font-weight: 650;
    letter-spacing: -0.01em;
  }

  .search {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    margin-bottom: 6px;
    padding: 0 6px 0 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--surface);
    color: var(--text-3);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .search:hover {
    border-color: var(--border-strong);
    color: var(--text-2);
  }

  .search .ellipsis {
    flex: 1;
  }

  .label {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: 26px;
    padding: 12px 4px 4px 8px;
  }

  .label .btn {
    width: 22px;
    height: 22px;
    margin: -4px 0;
  }

  .item {
    display: flex;
    flex: none;
    align-items: center;
    gap: 9px;
    height: 30px;
    padding: 0 8px;
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text-2);
    font: inherit;
    text-align: left;
    text-decoration: none;
    cursor: pointer;
  }

  .item:hover {
    background: var(--surface-2);
    color: var(--text);
  }

  .item.on {
    background: var(--surface-3);
    color: var(--text);
    font-weight: 500;
  }

  .item .ellipsis {
    flex: 1;
  }

  .item .hint {
    opacity: 0;
  }

  .item:hover .hint {
    opacity: 1;
  }

  .avatar {
    display: inline-flex;
    flex: none;
    align-items: center;
    justify-content: center;
    width: 18px;
    height: 18px;
    border: 1px solid var(--border-strong);
    border-radius: 5px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: 10px;
    font-weight: 600;
  }

  .ws.on .avatar {
    border-color: var(--text-3);
    background: var(--text);
    color: var(--bg);
  }

  .by {
    flex: 0 1 auto;
    max-width: 40%;
    color: var(--text-3);
    font-size: 11px;
  }

  .count {
    min-width: 12px;
    color: var(--text-3);
    font-size: 11px;
    text-align: right;
  }

  .badge {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 18px;
    height: 17px;
    padding: 0 5px;
    border-radius: 9px;
    font-size: 10.5px;
    font-weight: 650;
  }

  .badge.warn {
    background: color-mix(in srgb, var(--starting) 20%, transparent);
    color: var(--starting);
  }

  .badge.bad {
    background: color-mix(in srgb, var(--failed) 18%, transparent);
    color: var(--failed);
  }

  .add {
    padding: 2px 0;
  }

  .add .field {
    width: 100%;
  }

  .foot {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-top: auto;
    padding: 14px 8px 0;
  }

  .use {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }

  .use-line {
    display: flex;
    justify-content: space-between;
    color: var(--text-3);
    font-size: 11px;
  }

  .use-line .mono {
    color: var(--text-2);
    font-size: 11px;
  }

  .daemon {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0 -4px 0 0;
    padding-top: 8px;
    border-top: 1px solid var(--border);
    color: var(--text-3);
    font-size: 11px;
  }

  .daemon .ellipsis {
    flex: 1;
  }

  main {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
  }

  .banner {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 34px;
    padding: 2px 8px 2px 16px;
    border-bottom: 1px solid var(--border);
  }

  .banner .ellipsis {
    flex: 1;
  }

  .banner.warn {
    background: color-mix(in srgb, var(--starting) 10%, var(--surface));
    color: var(--starting);
  }

  .banner.bad {
    background: color-mix(in srgb, var(--failed) 10%, var(--surface));
    color: var(--failed);
  }
</style>
