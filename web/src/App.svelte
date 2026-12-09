<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import Activity from './components/Activity.svelte';
  import Badge from './components/Badge.svelte';
  import Connect from './components/Connect.svelte';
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
  import Tabs from './components/Tabs.svelte';
  import WorkspacesView from './components/Workspaces.svelte';
  import WorkspaceSwitcher from './components/WorkspaceSwitcher.svelte';
  import { applyTheme, asTheme } from './components/theme';
  import { sizeText } from './lib/profiles';
  import Sessions from './components/Sessions.svelte';
  import SettingsView from './components/Settings.svelte';
  import { ApiError, signIn, type Client } from './lib/client';
  import type { Command } from './lib/palette';
  import {
    arrive,
    choiceOf,
    clearPane,
    defaultLayout,
    focusPane,
    isTyping,
    keyAction,
    layoutKinds,
    layoutNames,
    leave,
    paneOf,
    paneCount,
    parseLayout,
    sessionLabel,
    show,
    shownPanes,
    stripOrder,
    withChoice,
    type Layout,
    type LayoutChoice,
  } from './lib/shell';
  import { needsCount, noNeeds } from './lib/needs';
  import { covered, SessionLists, type Listed } from './lib/state';
  import type { PagePatch, PageSettings, Session, State, Tool } from './lib/types';
  import { ALL, entryOf, openSessions, parseRoute, pickWorkspace, placeOf, places, routeHash, sessionsOf, shortUrl, tabOf, type Place, type Route } from './lib/view';
  import NewSessionIn from './components/NewSessionIn.svelte';

  let { client }: { client: Client } = $props();

  let status = $state<'loading' | 'signed-out' | 'ready' | 'down'>('loading');
  let data = $state<State | null>(null);
  let lost = $state(false);
  let restarted = $state(false);
  let route = $state<Route>(parseRoute(location.hash));
  let chosen = $state(''); // a workspace's id, or ALL
  let lastOne = $state(''); // the last workspace chosen on its own: what a view of one workspace shows on All
  let asking = $state(false);
  let askAt = 0;
  let now = $state(Date.now());
  let adding = $state(false);
  let error = $state('');
  let light = $state(false);
  let layouts = $state<Record<string, Layout>>({});
  let tools = $state<Tool[]>([]);
  let palette = $state(false);
  let opening = $state(false);
  let listed = $state<Record<string, Listed>>({});
  const lists = new SessionLists(
    (name, cursor) =>
      client.sessions(name === 'failed' ? { state: 'failed', limit: 200, cursor } : name === ALL ? { limit: 200, cursor } : { workspace: name.slice(3), limit: 200, cursor }),
    (name, l) => {
      if (l) listed[name] = l;
      else delete listed[name];
    },
  );

  $effect(() => applyTheme(document.documentElement, light ? 'light' : 'dark'));

  const needs = $derived(data?.needsYou ?? noNeeds);
  const all = $derived(chosen === ALL && !!data?.workspaces.length);
  const workspaceId = $derived(data ? pickWorkspace(data, all ? lastOne : chosen) : '');
  const workspace = $derived(data?.workspaces.find((w) => w.id === workspaceId));
  // On All the panes are their own: their layout is kept under ALL, and they hold every workspace's sessions.
  const paneKey = $derived(all ? ALL : workspaceId);
  const oneList = $derived(`ws:${workspaceId}`);
  const listName = $derived(all ? ALL : oneList);
  const rowsOf = (name: string): Session[] =>
    !data ? [] : covered(data, name) || !listed[name] ? (name === ALL ? openSessions(data) : sessionsOf(data, name.slice(3))) : listed[name].rows;
  const oneSessions = $derived(rowsOf(oneList));
  const sessions = $derived(all ? rowsOf(ALL) : oneSessions);
  const names = $derived(new Map((data?.workspaces ?? []).map((w) => [w.id, w.name])));
  const wsName = (s: Session) => (all ? (names.get(s.workspaceId) ?? '') : '');
  const failedList = $derived(!data || covered(data, 'failed') ? undefined : listed['failed']?.rows);
  const strip = $derived(stripOrder(sessions));
  const layout = $derived(layouts[paneKey] ?? defaultLayout(strip.map((s) => s.id)));
  // The views of one workspace by nature; on All they show the last workspace chosen, and say so.
  const ofOne = $derived(all && !['sessions', 'overview', 'needs', 'session', 'workspaces'].includes(route.view));
  const panes = $derived(shownPanes(layout, sessions));
  const shownIds = $derived(new Set(panes.filter((s) => s !== null).map((s) => s.id)));
  const focused = $derived(panes[layout.focus] ?? null);
  const candidates = $derived(strip.filter((s) => !shownIds.has(s.id)));
  const place = $derived(placeOf(route));
  const last = $state<Partial<Record<Place, Route>>>({});
  const entry = (p: Place) => routeHash(entryOf(p, route, last));
  $effect(() => {
    last[placeOf(route)] = route;
  });
  const tabTitles: Partial<Record<string, string>> = { sessions: 'The sessions in panes (O)', overview: 'Every session as a tile (O)', needs: 'What waits for you, in every workspace' };

  /* The page's settings are kept by the daemon (the page's origin is new at every start). Best effort: a
     failed write leaves the page as it is now and is tried again by the next change. */
  function remember(patch: PagePatch) {
    client.setPage(patch).catch(() => {});
  }

  function restore(p: PageSettings | undefined) {
    if (!p) return;
    light = asTheme(p.theme) === 'light';
    if (typeof p.workspace === 'string') chosen = p.workspace;
    if (chosen !== ALL) lastOne = chosen;
    for (const [id, l] of Object.entries(p.layouts ?? {})) {
      const parsed = parseLayout(JSON.stringify(l));
      if (parsed) layouts[id] = parsed;
    }
  }

  /* A change of the layout is kept at once, so that it survives a reload and a start of the daemon. */
  function update(l: Layout) {
    updateIn(paneKey, l);
  }

  function updateIn(ws: string, l: Layout) {
    if (!ws) return;
    layouts[ws] = l;
    remember({ layouts: { [ws]: l } });
  }

  const idsIn = (key: string): Set<string> =>
    new Set((key === paneKey || !data ? sessions : key === ALL ? openSessions(data) : sessionsOf(data, key)).map((s) => s.id));

  /* A session that starts goes into a free pane of its workspace on its own. What the page knew when it
     came is no arrival, nor is an old session that comes back into the first page of the state. */
  let known: Set<string> | null = null;
  let since = 0;
  $effect(() => {
    if (status !== 'ready' || !data) return;
    const all = [...data.sessions, ...Object.values(listed).flatMap((l) => l.rows)];
    untrack(() => {
      if (!known) {
        known = new Set(all.map((s) => s.id));
        since = Date.now();
        return;
      }
      for (const s of all) {
        if (known.has(s.id)) continue;
        known.add(s.id);
        if (s.state === 'closed' || s.createdAt < since - 5000) continue;
        for (const key of [s.workspaceId, ALL]) {
          const base = key === paneKey ? layout : layouts[key];
          if (!base) continue;
          const next = arrive(base, s.id, idsIn(key));
          if (next !== base) updateIn(key, next);
        }
      }
    });
  });

  /* On Auto a session that ends leaves its pane and the grid shrinks. */
  let before = { ws: '', ids: new Set<string>() };
  $effect(() => {
    const ws = paneKey;
    const ids = new Set(sessions.map((s) => s.id));
    untrack(() => {
      const ended = before.ws === ws && [...before.ids].some((id) => !ids.has(id));
      before = { ws, ids };
      if (status !== 'ready' || !ended || !layout.auto) return;
      const next = leave(layout, ids);
      if (next !== layout) update(next);
    });
  });

  $effect(() => {
    if (status !== 'ready' || !data) return;
    if (workspaceId && !covered(data, listName)) lists.want(listName);
    if (all && ofOne && workspaceId && !covered(data, oneList)) lists.want(oneList);
    if (route.view === 'needs' && !covered(data, 'failed')) lists.want('failed');
  });

  $effect(() => {
    if (status === 'ready' && paneKey && !layouts[paneKey] && sessions.length > 0) update($state.snapshot(layout));
  });

  $effect(() => {
    if (status !== 'ready' || !data || route.view !== 'session') return;
    const id = route.id;
    const s = data.sessions.find((x) => x.id === id) ?? Object.values(listed).flatMap((l) => l.rows).find((x) => x.id === id);
    if (s && !all && s.workspaceId !== workspaceId) return choose(s.workspaceId, false);
    update(show(layout, id));
    go({ view: 'sessions' }, true);
  });

  /* On All, a session's log or replay is shown in its own workspace. */
  $effect(() => {
    if (!all || !data) return;
    const id = route.view === 'replays' || (route.view === 'activity' && route.scope === 'session') ? route.id : '';
    if (!id) return;
    const s = data.sessions.find((x) => x.id === id) ?? Object.values(listed).flatMap((l) => l.rows).find((x) => x.id === id);
    if (s && s.workspaceId !== untrack(() => lastOne)) lastOne = s.workspaceId;
  });

  function go(r: Route, replace = false) {
    if (replace) {
      history.replaceState(null, '', location.pathname + location.search + routeHash(r));
      route = r;
    } else location.hash = routeHash(r);
  }

  /* On All a new session asks which workspace it opens in. */
  function newSession(at: number = layout.focus) {
    if (!workspaceId || opening) return;
    if (!all) return void openIn(workspaceId, at);
    askAt = at;
    asking = true;
  }

  async function openIn(ws: string, at: number) {
    if (opening) return;
    if (all) lastOne = ws;
    opening = true;
    error = '';
    try {
      const s = await client.openSession(ws, {});
      const l = layout.auto ? arrive(layout, s.id, new Set([...idsIn(paneKey), s.id])) : layout;
      const there = paneOf(l, s.id);
      update(there >= 0 ? focusPane(l, there) : show(l, s.id, at));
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
    if (status !== 'ready' || palette || asking || e.defaultPrevented || e.isComposing) return;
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
      { id: 'go:overview', group: 'Go', title: 'Overview', hint: 'Panes · every session as a tile', keys: 'o', run: () => go({ view: 'overview' }) },
      { id: 'go:activity', group: 'Go', title: 'Activity', hint: 'Panes · every call and step of this workspace', run: () => go({ view: 'activity', scope: 'workspace', id: '' }) },
      { id: 'go:projects', group: 'Go', title: 'Projects', hint: 'Panes · the folders clients work in, with their sessions', run: () => go({ view: 'projects', id: '' }) },
      { id: 'go:replays', group: 'Go', title: 'Replays', hint: 'Panes · what each session did, played back; export and import', run: () => go({ view: 'replays', id: '' }) },
      { id: 'go:profiles', group: 'Go', title: 'Profiles', hint: 'Panes · logins kept between sessions; open one to sign in', run: () => go({ view: 'profiles' }) },
      { id: 'go:needs', group: 'Go', title: 'Needs you', hint: 'Panes · hand-offs, failed sessions, limits reached', run: () => go({ view: 'needs' }) },
      { id: 'go:workflows', group: 'Go', title: 'Workflows', hint: 'Workflows & Sites · steps saved per site from a replay, in versions', run: () => go({ view: 'workflows', id: '' }) },
      { id: 'go:sites', group: 'Go', title: 'Sites', hint: 'Workflows & Sites · per website: workflows, saved replays, notes for agents, the profile to use', run: () => go({ view: 'sites', id: '' }) },
      { id: 'go:workspaces', group: 'Go', title: 'Workspaces', hint: 'make, rename and delete workspaces', run: () => go({ view: 'workspaces' }) },
      { id: 'go:keys', group: 'Go', title: 'Keys', hint: 'Workspaces · API keys of this workspace, and app keys', run: () => go({ view: 'keys' }) },
      { id: 'go:connect', group: 'Go', title: 'Connect', hint: 'Workspaces · set up Claude Code, Cursor or another client', run: () => go({ view: 'connect' }) },
      { id: 'go:settings', group: 'Go', title: 'Settings', hint: 'limits and retention of this workspace, and the daemon', run: () => go({ view: 'settings' }) },
    ];
    if (!all && data.workspaces.length) out.push({ id: 'ws:all', group: 'Workspace', title: 'Switch to All workspaces', hint: 'the sessions of every workspace', run: () => choose(ALL) });
    for (const ws of data.workspaces) {
      if (all || ws.id !== workspaceId) out.push({ id: `ws:${ws.id}`, group: 'Workspace', title: `Switch to ${ws.name}`, run: () => choose(ws.id) });
    }
    out.push({ id: 'ws:new', group: 'Workspace', title: 'New workspace', run: newWorkspace });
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
    out.push({ id: 'layout:auto', group: 'Layout', title: 'Layout: Auto, a pane per session', hint: layout.auto ? 'in use' : undefined, run: () => setChoice('auto') });
    for (const k of layoutKinds) {
      out.push({ id: `layout:${k}`, group: 'Layout', title: `Layout: ${layoutNames[k]}`, hint: !layout.auto && k === layout.kind ? 'in use' : undefined, run: () => setChoice(k) });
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

  function setChoice(c: LayoutChoice) {
    update(withChoice(layout, c));
    if (route.view !== 'sessions') go({ view: 'sessions' });
  }

  function newWorkspace() {
    adding = true;
    go({ view: 'workspaces' });
  }

  function setLight(on: boolean) {
    light = on;
    remember({ theme: on ? 'light' : 'dark' });
  }

  onMount(() => {
    let stop = () => {};
    signIn(client).then(
      async (first) => {
        if (!first) return void (status = 'signed-out');
        restore(await client.daemon().then((d) => d?.page, () => undefined));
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
          () => {
            restarted = true;
            status = 'signed-out';
          },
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

  /* A view that needs one workspace shows it: on All without leaving All. */
  function seeIn(ws: string) {
    if (all) lastOne = ws;
    else choose(ws, false);
  }

  function choose(id: string, leave = true) {
    chosen = id;
    if (id !== ALL) lastOne = id;
    remember({ workspace: id });
    if (leave && route.view === 'session') go({ view: 'sessions' });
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
      {#if restarted}
        <p class="lead">The daemon started again, and this page belongs to its earlier start.</p>
      {:else}
        <p class="lead">Browsers for your agents, kept and watched.</p>
      {/if}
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

      <WorkspaceSwitcher workspaces={data.workspaces} counts={data.counts.workspaces} current={all ? ALL : workspaceId} onchoose={(id) => choose(id)} onnew={newWorkspace} />
      <a class="item" class:on={place === 'workspaces'} href={entry('workspaces')} title="Make, rename and delete workspaces; their keys and Connect">
        <Icon name="layers" /><span class="ellipsis">Workspaces</span>
      </a>

      {#if workspace}
        <div class="label caps"><span class="ellipsis" title="The workspace shown">{all ? 'All workspaces' : workspace.name}</span></div>
        <a class="item" class:on={place === 'panes'} href={entry('panes')} title="Sessions, overview, activity, projects, replays, profiles, needs you">
          <Icon name="panes" /><span class="ellipsis">Panes</span>
          {#if nc}<Badge count={nc} tone="warn" title="{nc} waiting for you, in every workspace" />{/if}
        </a>
        <a class="item" class:on={place === 'library'} href={entry('library')}><Icon name="workflow" /><span class="ellipsis">Workflows & Sites</span></a>
        <a class="item" class:on={place === 'settings'} href={entry('settings')}><Icon name="settings" /><span class="ellipsis">Settings</span></a>
      {/if}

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
      {#if workspace && places[place].tabs.length > 1}
        <Tabs
          label={places[place].label}
          current={tabOf(route)}
          tabs={places[place].tabs.map((t) => ({ id: t.id, label: t.label, href: routeHash(t.route), title: tabTitles[t.id], count: t.id === 'needs' ? nc : 0 }))}
        />
      {/if}
      {#if ofOne && workspace}
        <div class="banner info" role="status">
          <Icon name="layers" size={14} />
          <span class="ellipsis">All workspaces is chosen; this view is of one workspace:</span>
          <select class="field one" aria-label="The workspace this view shows" value={workspaceId} onchange={(e) => (lastOne = e.currentTarget.value)}>
            {#each data.workspaces as w (w.id)}<option value={w.id}>{w.name}</option>{/each}
          </select>
        </div>
      {/if}
      {#if route.view === 'workspaces'}
        <WorkspacesView {client} workspaces={data.workspaces} counts={data.counts.workspaces} keys={data.keys} current={workspaceId} {now} bind:adding onchoose={(id) => choose(id)} />
      {:else if !workspace}
        <Page>
          <Empty icon="layers" title="No workspace yet">
            A workspace holds sessions, profiles and keys. Make one to start.
            {#snippet actions()}
              <button class="btn primary" onclick={newWorkspace}><Icon name="plus" size={14} />New workspace</button>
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
          onshow={(id, ws) => (seeIn(ws), go({ view: 'session', id }))}
          onsettings={(id) => (seeIn(id), go({ view: 'settings' }))}
        />
      {:else if route.view === 'activity'}
        <Activity {client} {workspace} snapshot={data} kind={route.scope} id={route.scope === 'workspace' ? workspaceId : route.id} />
      {:else if route.view === 'settings'}
        <SettingsView {client} {workspace} snapshot={data} />
      {:else if route.view === 'profiles'}
        <Profiles {client} {workspace} sessions={oneSessions} {now} onshow={(id) => go({ view: 'session', id })} />
      {:else if route.view === 'workflows'}
        <Workflows {client} {workspace} sessions={oneSessions} {now} id={route.id} onopen={(id) => go({ view: 'workflows', id })} />
      {:else if route.view === 'replays'}
        <Replays {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'replays', id })} />
      {:else if route.view === 'sites'}
        <Sites {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'sites', id })} />
      {:else if route.view === 'projects'}
        <Projects {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'projects', id })} />
      {:else if route.view === 'connect'}
        <Connect {client} {workspace} workspaces={data.workspaces} />
      {:else if route.view === 'keys'}
        <Keys {client} {workspace} keys={data.keys.filter((k) => k.workspaceId === workspaceId)} appKeys={appKeys(data)} workspaces={data.workspaces} {now} />
      {:else}
        <Strip
          sessions={strip}
          shown={shownIds}
          focused={focused?.id ?? null}
          choice={choiceOf(layout)}
          overview={route.view === 'overview'}
          busy={opening}
          {wsName}
          newTitle={all ? 'A new session in the focused pane: asks which workspace (n)' : undefined}
          onshow={(id) => showSession(id)}
          onnew={() => void newSession()}
          onchoice={setChoice}
        />
        {#if route.view === 'overview'}
          <Sessions {client} {workspace} {sessions} limits={data.limits} {now} every={all ? data.workspaces : null} {wsName} />
        {:else}
          <Panes
            {client}
            kind={layout.kind}
            {panes}
            focus={layout.focus}
            {candidates}
            keys={data.keys}
            {now}
            {wsName}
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
  <NewSessionIn bind:open={asking} workspaces={data.workspaces} initial={workspaceId} onpick={(ws) => void openIn(ws, askAt)} />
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

  .banner.info {
    background: var(--surface);
    color: var(--text-2);
  }

  .banner.info .ellipsis {
    flex: 0 1 auto;
  }

  .banner .one {
    width: auto;
    height: 26px;
  }

  .banner.bad {
    background: color-mix(in srgb, var(--failed) 10%, var(--surface));
    color: var(--failed);
  }
</style>
