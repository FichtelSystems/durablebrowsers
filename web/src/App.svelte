<script lang="ts">
  import { onMount } from 'svelte';
  import Activity from './components/Activity.svelte';
  import BrowsersCard from './components/BrowsersCard.svelte';
  import Connect from './components/Connect.svelte';
  import Keys from './components/Keys.svelte';
  import { appKeys } from './lib/keys';
  import Empty from './components/Empty.svelte';
  import Icon from './components/Icon.svelte';
  import Mark from './components/Mark.svelte';
  import NeedsYouView from './components/NeedsYou.svelte';
  import Page from './components/Page.svelte';
  import PageHead from './components/PageHead.svelte';
  import Palette from './components/Palette.svelte';
  import Filmstrip from './components/Filmstrip.svelte';
  import LiveGrid from './components/LiveGrid.svelte';
  import Pane from './components/Pane.svelte';
  import Profiles from './components/Profiles.svelte';
  import ProjectChips from './components/ProjectChips.svelte';
  import ProjectHead from './components/ProjectHead.svelte';
  import Replays from './components/Replays.svelte';
  import Workflows from './components/Workflows.svelte';
  import Sites from './components/Sites.svelte';
  import Projects from './components/Projects.svelte';
  import Spinner from './components/Spinner.svelte';
  import Tabs from './components/Tabs.svelte';
  import TopBar from './components/TopBar.svelte';
  import WorkspacesView from './components/Workspaces.svelte';
  import { applyTheme, asTheme } from './components/theme';
  import SettingsView from './components/Settings.svelte';
  import { ApiError, signIn, type Client } from './lib/client';
  import type { Command } from './lib/palette';
  import { chips, groupKey, groupSessions, type Group } from './lib/projects';
  import { isTyping, keyAction, liveMembers, needsBySession, sessionLabel } from './lib/shell';
  import { needsCount, noNeeds } from './lib/needs';
  import { covered, SessionLists, type Listed } from './lib/state';
  import type { PagePatch, PageSettings, Session, State, Tool } from './lib/types';
  import { ALL, ofOneWorkspace, openSessions, parseRoute, pickWorkspace, placeOf, places, routeHash, sessionsOf, shortUrl, tabOf, type Route } from './lib/view';
  import NewSessionIn from './components/NewSessionIn.svelte';

  let { client }: { client: Client } = $props();

  let status = $state<'loading' | 'signed-out' | 'ready' | 'down'>('loading');
  let data = $state<State | null>(null);
  let lost = $state(false);
  let restarted = $state(false);
  let route = $state<Route>(parseRoute(location.hash));
  // The workspace the views of one workspace (most of Setup and Library) show. Live shows every workspace.
  let chosen = $state('');
  let asking = $state(false);
  let now = $state(Date.now());
  let adding = $state(false);
  let error = $state('');
  let light = $state(false);
  // Where the grid was scrolled to, for the way back from an enlarged session.
  const grid = { top: 0 };
  // The project chosen on Live, kept while a session of it is enlarged.
  let lastProject = $state('');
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
  const workspaceId = $derived(data ? pickWorkspace(data, chosen) : '');
  const workspace = $derived(data?.workspaces.find((w) => w.id === workspaceId));
  const multi = $derived((data?.workspaces.length ?? 0) > 1);
  const oneList = $derived(`ws:${workspaceId}`);
  const rowsOf = (name: string): Session[] =>
    !data ? [] : covered(data, name) || !listed[name] ? (name === ALL ? openSessions(data) : sessionsOf(data, name.slice(3))) : listed[name].rows;
  const oneSessions = $derived(rowsOf(oneList));
  const sessions = $derived(rowsOf(ALL));
  const names = $derived(new Map((data?.workspaces ?? []).map((w) => [w.id, w.name])));
  const failedList = $derived(!data || covered(data, 'failed') ? undefined : listed['failed']?.rows);
  const asks = $derived(needsBySession(needs));

  // The projects: every group of the open sessions, and the chips of those with something running.
  const groups = $derived(groupSessions(sessions, data?.workspaces ?? [], asks));
  // The order chips were first seen in, and every group seen, for as long as the page is open.
  const seen = new Map<string, number>();
  const known = new Map<string, Group>();
  let fetched = $state<Record<string, Group>>({});
  const projectKey = $derived(route.view === 'live' ? (route.project ?? '') : route.view === 'session' ? lastProject : '');
  const chipList = $derived(chips(groups, projectKey, seen));
  const chosenGroup = $derived.by((): Group | undefined => {
    if (!projectKey) return undefined;
    const g = groups.get(projectKey) ?? known.get(projectKey) ?? fetched[projectKey];
    if (g) return g.running || groups.has(projectKey) ? g : { ...g, running: 0, waiting: 0 };
    return { key: projectKey, kind: projectKey.startsWith('pj_') ? 'project' : 'client', name: 'this project', qualifier: '', workspaceId: '', workspaceName: '', project: null, running: 0, waiting: 0, since: 0 };
  });
  const inProject = $derived(projectKey ? (s: Session) => groupKey(s) === projectKey : () => true);
  const running = $derived(sessions.filter((s) => s.state === 'live' || s.state === 'starting').length);
  const members = $derived(liveMembers(projectKey ? sessions.filter(inProject) : sessions));
  const wsName = (s: Session) => (multi && !projectKey ? (names.get(s.workspaceId) ?? '') : '');
  const groupOf = (s: Session) => (projectKey ? undefined : groups.get(groupKey(s)));

  $effect(() => {
    for (const g of groups.values()) known.set(g.key, g);
  });

  /* A project named by an address but with nothing open: its name is asked for once. */
  $effect(() => {
    const key = projectKey;
    if (status !== 'ready' || !key.startsWith('pj_') || groups.has(key) || known.has(key) || fetched[key]) return;
    client.project(key).then(
      (d) => {
        const p = d.project;
        fetched[key] = { key, kind: 'project', name: p.name, qualifier: '', workspaceId: p.workspace, workspaceName: names.get(p.workspace) ?? '', project: p, running: 0, waiting: 0, since: 0 };
      },
      () => {},
    );
  });

  $effect(() => {
    if (route.view === 'live') lastProject = route.project ?? '';
  });

  const findSession = (id: string): Session | undefined =>
    data?.sessions.find((x) => x.id === id) ?? Object.values(listed).flatMap((l) => l.rows).find((x) => x.id === id);
  // The session enlarged, when the route names one that is open.
  const focused = $derived(route.view === 'session' ? (findSession(route.id) ?? null) : null);
  const place = $derived(placeOf(route));
  const ofOne = $derived(ofOneWorkspace(route));
  const onLive = $derived(route.view === 'live' || route.view === 'session');

  /* The page's settings are kept by the daemon (the page's origin is new at every start). Best effort: a
     failed write leaves the page as it is now and is tried again by the next change. */
  function remember(patch: PagePatch) {
    client.setPage(patch).catch(() => {});
  }

  function restore(p: PageSettings | undefined) {
    if (!p) return;
    light = asTheme(p.theme) === 'light';
    // An earlier page kept All workspaces here: Live shows every workspace now, the other views the first.
    if (typeof p.workspace === 'string' && p.workspace !== ALL) chosen = p.workspace;
  }

  $effect(() => {
    if (status !== 'ready' || !data) return;
    if (!covered(data, ALL)) lists.want(ALL);
    if (ofOne && workspaceId && !covered(data, oneList)) lists.want(oneList);
    if (route.view === 'needs' && !covered(data, 'failed')) lists.want('failed');
  });

  /* A session's log or replay is shown in its own workspace. */
  $effect(() => {
    if (!data) return;
    const id = route.view === 'replays' || (route.view === 'activity' && route.scope === 'session') ? route.id : '';
    const s = id ? findSession(id) : undefined;
    if (s && s.workspaceId !== chosen) chosen = s.workspaceId;
  });

  function go(r: Route, replace = false) {
    if (replace) {
      history.replaceState(null, '', location.pathname + location.search + routeHash(r));
      route = r;
    } else location.hash = routeHash(r);
  }

  /* A new session opens in the chosen project's workspace, or the only one; otherwise it asks where. */
  const opensIn = $derived(!data ? '' : chosenGroup?.workspaceId || (multi ? '' : workspaceId));
  function newSession() {
    if (!workspaceId || opening) return;
    if (opensIn) return void openIn(opensIn);
    asking = true;
  }

  /* One the owner opens is for the owner's hands: it opens enlarged. */
  async function openIn(ws: string) {
    if (opening) return;
    opening = true;
    error = '';
    try {
      const s = await client.openSession(ws, {});
      go({ view: 'session', id: s.id });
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

  async function wake(id: string) {
    error = '';
    try {
      const res = await client.callTool(id, 'browser_tabs', { action: 'list' });
      if (res.isError) error = res.text;
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    }
  }

  const showSession = (id: string) => go({ view: 'session', id });
  const backToGrid = () => go({ view: 'live', project: lastProject || undefined });
  const showProject = (key: string) => go({ view: 'live', project: key || undefined });

  function onkeydown(e: KeyboardEvent) {
    if (status !== 'ready' || palette || asking || e.defaultPrevented || e.isComposing) return;
    const a = keyAction(e, isTyping(document.activeElement));
    if (!a) return;
    if (a.type === 'back') {
      if (route.view !== 'session') return;
      e.preventDefault();
      return backToGrid();
    }
    e.preventDefault();
    if (a.type === 'palette') palette = true;
    else if (a.type === 'new') void newSession();
    else if (a.type === 'open' && members[a.index]) showSession(members[a.index].id);
  }

  const commands = $derived.by<Command[]>(() => {
    if (!data) return [];
    const hint = (p: 'setup' | 'library', id: string) => `${places[p].label} · ${places[p].tabs.find((t) => t.id === id)?.hint ?? ''}`;
    const out: Command[] = [
      { id: 'go:live', group: 'Go', title: 'Live', hint: 'every running session as a tile', keys: route.view === 'session' ? 'Esc' : undefined, run: backToGrid },
      { id: 'go:needs', group: 'Go', title: 'Needs you', hint: 'hand-offs, failed sessions, limits reached', run: () => go({ view: 'needs' }) },
      { id: 'go:connect', group: 'Go', title: 'Connect', hint: hint('setup', 'connect'), run: () => go({ view: 'connect' }) },
      { id: 'go:keys', group: 'Go', title: 'Keys', hint: hint('setup', 'keys'), run: () => go({ view: 'keys' }) },
      { id: 'go:profiles', group: 'Go', title: 'Profiles', hint: hint('setup', 'profiles'), run: () => go({ view: 'profiles' }) },
      { id: 'go:workspaces', group: 'Go', title: 'Workspaces', hint: hint('setup', 'workspaces'), run: () => go({ view: 'workspaces' }) },
      { id: 'go:browsers', group: 'Go', title: 'Browsers', hint: hint('setup', 'browsers'), run: () => go({ view: 'browsers' }) },
      { id: 'go:settings', group: 'Go', title: 'Settings', hint: hint('setup', 'settings'), run: () => go({ view: 'settings' }) },
      { id: 'go:workflows', group: 'Go', title: 'Workflows', hint: hint('library', 'workflows'), run: () => go({ view: 'workflows', id: '' }) },
      { id: 'go:sites', group: 'Go', title: 'Sites', hint: hint('library', 'sites'), run: () => go({ view: 'sites', id: '' }) },
      { id: 'go:replays', group: 'Go', title: 'Replays', hint: hint('library', 'replays'), run: () => go({ view: 'replays', id: '' }) },
      { id: 'go:projects', group: 'Go', title: 'Projects', hint: hint('library', 'projects'), run: () => go({ view: 'projects', id: '' }) },
      { id: 'go:activity', group: 'Go', title: 'Activity', hint: hint('library', 'activity'), run: () => go({ view: 'activity', scope: 'workspace', id: '' }) },
    ];
    if (projectKey) out.push({ id: 'project:all', group: 'Project', title: 'Show all projects', hint: 'every running session', run: () => showProject('') });
    for (const g of chipList) {
      if (g.key !== projectKey) out.push({ id: `project:${g.key}`, group: 'Project', title: `Show ${g.name}${g.qualifier ? ` (${g.qualifier})` : ''}`, hint: `${g.running} running${g.workspaceName ? ` · ${g.workspaceName}` : ''}`, run: () => showProject(g.key) });
    }
    // Live shows every workspace; a workspace chosen here is the one the views of one workspace show.
    out.push({ id: 'ws:all', group: 'Workspace', title: 'All workspaces', hint: 'Live: the sessions of every workspace', run: () => showProject('') });
    for (const ws of data.workspaces) {
      if (ws.id !== workspaceId) out.push({ id: `ws:${ws.id}`, group: 'Workspace', title: `Switch to ${ws.name}`, hint: 'in Setup and Library', run: () => choose(ws.id) });
    }
    out.push({ id: 'ws:new', group: 'Workspace', title: 'New workspace', run: newWorkspace });
    out.push({ id: 'session:new', group: 'Session', title: 'New session', hint: 'opens enlarged, for your hands', keys: 'n', run: () => void newSession() });
    if (focused) {
      const f = focused;
      if (f.profile && f.state === 'live') out.push({ id: 'session:sleep', group: 'Session', title: `Hibernate ${sessionLabel(f)}`, hint: f.id, run: () => void endSession(f.id, true) });
      if (f.state === 'hibernated') out.push({ id: 'session:wake', group: 'Session', title: `Wake ${sessionLabel(f)}`, hint: f.id, run: () => void wake(f.id) });
      out.push({ id: 'session:activity', group: 'Session', title: `Activity of ${sessionLabel(f)}`, hint: f.id, run: () => go({ view: 'activity', scope: 'session', id: f.id }) });
      out.push({ id: 'session:replay', group: 'Session', title: `Replay of ${sessionLabel(f)}`, hint: f.id, run: () => go({ view: 'replays', id: f.id }) });
      out.push({ id: 'session:close', group: 'Session', title: `Close ${sessionLabel(f)}`, hint: f.id, run: () => void endSession(f.id, false).then(backToGrid) });
    }
    members.forEach((s, i) => {
      out.push({ id: `show:${s.id}`, group: 'Session', title: `Show ${sessionLabel(s)}`, hint: `${s.id} · ${s.state}${s.url ? ' · ' + shortUrl(s.url) : ''}`, keys: i < 9 ? String(i + 1) : undefined, run: () => showSession(s.id) });
    });
    out.push({ id: 'look:theme', group: 'Look', title: light ? 'Dark theme' : 'Light theme', run: () => setLight(!light) });
    return out;
  });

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

  function choose(id: string) {
    chosen = id;
    remember({ workspace: id });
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
    <TopBar {route} waiting={nc} limits={data.limits} version={data.version} {lost} {light} ontheme={() => setLight(!light)} onpalette={() => (palette = true)} />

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
      {#if onLive && workspace}
        <ProjectChips groups={chipList} chosen={projectKey} {running}>
          <button
            class="btn sm new"
            title={opensIn ? `Open a session yourself in ${names.get(opensIn) ?? 'its workspace'} (n)` : 'Open a session yourself: asks which workspace (n)'}
            aria-label="New session"
            data-asks={!opensIn}
            disabled={opening}
            onclick={() => void newSession()}
          >
            <Icon name="plus" size={14} />New session<kbd>N</kbd>
          </button>
        </ProjectChips>
      {/if}
      {#if workspace && (place === 'setup' || place === 'library')}
        <Tabs label={places[place].label} current={tabOf(route)} tabs={places[place].tabs.map((t) => ({ id: t.id, label: t.label, href: routeHash(t.route), title: t.hint }))}>
          {#snippet end()}
            {#if ofOne && multi}
              <label class="wspick">
                <span>Workspace</span>
                <select class="field" aria-label="The workspace this view shows" value={workspaceId} onchange={(e) => choose(e.currentTarget.value)}>
                  {#each data?.workspaces ?? [] as w (w.id)}<option value={w.id}>{w.name}</option>{/each}
                </select>
              </label>
            {/if}
          {/snippet}
        </Tabs>
      {/if}
      {#if route.view === 'workspaces'}
        <WorkspacesView {client} workspaces={data.workspaces} counts={data.counts.workspaces} keys={data.keys} current={workspaceId} {now} bind:adding onchoose={(id) => choose(id)} />
      {:else if route.view === 'browsers'}
        <Page>
          <PageHead title="Browsers" sub="The Chrome the daemon runs, and the Chrome for Testing builds a profile can pin" />
          <BrowsersCard {client} />
        </Page>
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
        <NeedsYouView {client} snapshot={data} {failedList} {needs} {now} onshow={(id) => go({ view: 'session', id })} onsettings={(id) => (choose(id), go({ view: 'settings' }))} />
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
        <Projects {client} {workspace} {now} id={route.id} onopen={(id) => go({ view: 'projects', id })} onworkspace={(ws) => (chosen = ws)} />
      {:else if route.view === 'connect'}
        <Connect {client} {workspace} workspaces={data.workspaces} />
      {:else if route.view === 'keys'}
        <Keys {client} {workspace} keys={data.keys.filter((k) => k.workspaceId === workspaceId)} appKeys={appKeys(data)} workspaces={data.workspaces} {now} />
      {:else if route.view === 'session'}
        {#if focused}
          {@const strip = members.some((s) => s.id === focused.id) ? members : liveMembers(sessions)}
          <div class="focus">
            {#key focused.id}
              <Pane {client} session={focused} keys={data.keys} {now} wsName={(s) => (multi ? (names.get(s.workspaceId) ?? '') : '')} onback={backToGrid} onclosed={backToGrid} />
            {/key}
            {#if strip.length > 1 || (strip.length === 1 && strip[0].id !== focused.id)}
              <Filmstrip {client} sessions={strip} current={focused.id} {asks} />
            {/if}
          </div>
        {:else if !covered(data, ALL) && !listed[ALL]}
          <div class="center"><Spinner label="Reading the sessions" /></div>
        {:else}
          <Page>
            <Empty icon="browser" title="This session is not open">
              It was closed, or it is not in the workspaces shown.
              {#snippet actions()}
                <button class="btn" onclick={backToGrid}><Icon name="prev" size={14} />Back to Live</button>
              {/snippet}
            </Empty>
          </Page>
        {/if}
      {:else}
        {#if chosenGroup}<ProjectHead group={chosenGroup} />{/if}
        <LiveGrid
          {client}
          {sessions}
          filter={inProject}
          scope={chosenGroup?.name ?? ''}
          {needs}
          {now}
          busy={opening}
          setUp={data.keys.length > 0}
          {wsName}
          {groupOf}
          top={grid.top}
          onscrolled={(t) => (grid.top = t)}
          onproject={showProject}
          onnew={() => void newSession()}
          onwake={(id) => void wake(id)}
        />
      {/if}
    </main>
  </div>
  <Palette bind:open={palette} {commands} {tools} target={focused} {client} />
  <NewSessionIn bind:open={asking} workspaces={data.workspaces} initial={workspaceId} onpick={(ws) => void openIn(ws)} />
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
    grid-template-rows: auto minmax(0, 1fr);
    height: 100%;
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

  .new kbd {
    height: 16px;
    margin: 0 -2px 0 4px;
    font-size: 10px;
  }

  .wspick {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }

  .wspick select {
    width: auto;
    max-width: 200px;
    height: 26px;
  }

  .focus {
    display: flex;
    flex: 1;
    flex-direction: column;
    min-height: 0;
  }

  .focus > :global(.pane) {
    flex: 1;
    margin: 10px 12px;
  }
</style>
