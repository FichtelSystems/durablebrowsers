import { ApiError, type Client } from './client';
import { mockPacks } from './mock_packs';
import { NOTE_MAX, SITE_NOTES_MAX, oneLine } from './sites';
import type { Key, Profile, Project, ProjectSummary, SavedReplay, Session, Site, SiteDetail, SiteNote, Workflow } from './types';

const minute = 60_000;
const day = 24 * 60 * minute;

export type SiteDeps = {
  sessions: () => Session[];
  profiles: () => Profile[];
  keys: () => Key[];
  workflows: (workspace: string) => Promise<Workflow[]>;
  replays: Client['replays'];
  replay: Client['replay'];
  app: Project;
};

export function siteOf(address: string): string {
  try {
    const u = new URL(address);
    return u.protocol === 'http:' || u.protocol === 'https:' ? u.host : '';
  } catch {
    return '';
  }
}

const quote = (s: string) => `"${s.replace(/[\\"]/g, (c) => `\\${c}`)}"`;

export function mockSites(
  deps: SiteDeps,
): Pick<Client, 'sites' | 'site' | 'setSiteProfile' | 'addSiteNote' | 'editSiteNote' | 'deleteSiteNote' | 'packs' | 'setPackOn' | 'projects' | 'project'> {
  const now = Date.now();
  const packs = mockPacks(deps.workflows);
  const { app } = deps;
  const tests: Project = { id: 'pj_s3h0p1', name: 'shop-tests', path: '/home/dw/src/shop-tests', remote: '' };
  const projects: Array<Project & { workspace: string; createdAt: number }> = [
    { ...app, workspace: 'ws_dev', createdAt: now - 30 * day },
    { ...tests, workspace: 'ws_dev', createdAt: now - 6 * day },
  ];
  // Sessions the state no longer holds: closed, kept for the history.
  const closed: Session[] = [
    {
      id: 's_q1w8z0', workspaceId: 'ws_dev', state: 'closed', name: '', profile: '', forkOf: '', kind: 'tab', reason: 'closed by k_claude claude', client: 'claude', keyId: 'k_claude', project: app, agent: 'claude-code',
      url: 'https://git.example/dw/app/-/merge_requests/41', title: 'Draft: sites and projects', createdAt: now - 2 * day, lastUsedAt: now - 2 * day + 40 * minute, lastAction: 'browser_snapshot',
    },
    {
      id: 's_t5y2u4', workspaceId: 'ws_dev', state: 'closed', name: '', profile: '', forkOf: '', kind: 'tab', reason: 'idle for 30 min', client: 'ci-smoke', keyId: 'k_ci', project: tests, agent: 'claude-code',
      url: 'https://shop.example/cart', title: 'Cart', createdAt: now - 4 * day, lastUsedAt: now - 4 * day + 12 * minute, lastAction: 'browser_click e4',
    },
  ];
  // The other projects the sessions name are known too, in the workspace of their first session.
  for (const s of deps.sessions()) {
    if (s.project && !projects.some((p) => p.id === s.project!.id)) projects.push({ ...s.project, workspace: s.workspaceId, createdAt: s.createdAt });
  }
  const projectName = (id: string) => projects.find((p) => p.id === id)?.name ?? '';
  // The line an agent reads: whose words, the site, the text quoted.
  const lineOf = (n: SiteNote) => {
    let who = "the owner's note";
    if (n.by !== 'owner') {
      const k = deps.keys().find((x) => x.id === n.by);
      who = `a note of ${k?.name ? `the app ${quote(k.name)}` : 'an app'}`;
    }
    return `${who}${n.project ? ' for this project' : ''} on ${n.site} (not the page's text): ${quote(n.text)}`;
  };
  let serial = 0;
  const note = (x: Partial<SiteNote> & Pick<SiteNote, 'site' | 'text'>): SiteNote => {
    const n: SiteNote = { id: `sn_mock${(++serial).toString().padStart(4, '0')}`, workspace: 'ws_dev', project: '', projectName: '', by: 'owner', line: '', createdAt: now - 2 * day, updatedAt: now - 2 * day, ...x };
    n.projectName = projectName(n.project);
    n.line = lineOf(n);
    return n;
  };
  const notes: SiteNote[] = [
    note({ site: 'git.example', text: 'Sign in with the ci account (secret "gitlab"); never close or delete an issue, comment instead.' }),
    note({ site: 'git.example', project: app.id, text: 'Issues of this project are under dw/app; label new ones "triage".', createdAt: now - day, updatedAt: now - day }),
    note({ site: 'shop.example', project: tests.id, text: 'Use the test card 4242 4242 4242 4242; never press "Pay now" on the live shop.', by: 'k_spapp' }),
  ];
  // The profile to use per workspace and site, by the profile's id.
  const profileOf: Record<string, Record<string, string>> = { ws_dev: { 'git.example': 'p_gitlab01', 'developer.mozilla.org': 'p_docs0001' } };

  // The saved replays of a workspace, each with the site its first step began on (or went to) and its session's project.
  async function savedReplays(ws: string): Promise<SavedReplay[]> {
    const out: SavedReplay[] = [];
    for (const r of await deps.replays(ws)) {
      if (!r.savedAt) continue;
      const first = (await deps.replay(r.session)).steps[0];
      const site = siteOf(first?.urlBefore ?? '') || siteOf(first?.urlAfter ?? '');
      const session = [...deps.sessions(), ...closed].find((s) => s.id === r.session);
      out.push({ session: r.session, site, project: session?.project?.id ?? '', name: r.name, savedAt: r.savedAt, steps: r.steps, lastAt: r.lastAt });
    }
    return out.sort((a, b) => b.savedAt - a.savedAt);
  }
  const profileOut = (ws: string, site: string): Site['profile'] => {
    const id = profileOf[ws]?.[site];
    const p = id ? deps.profiles().find((x) => x.id === id) : undefined;
    return p ? { id: p.id, name: p.name, trashed: !!p.trashedAt } : null;
  };
  const detail = async (ws: string, site: string): Promise<SiteDetail> => {
    const wfs = (await deps.workflows(ws)).filter((w) => w.site === site);
    // Those for one project first, then those for every caller; each oldest first.
    const ns = notes.filter((n) => n.workspace === ws && n.site === site).sort((a, b) => Number(!a.project) - Number(!b.project) || a.createdAt - b.createdAt);
    const rs = (await savedReplays(ws)).filter((r) => r.site === site);
    const ps = await packs.of(ws, site);
    return structuredClone({
      site, profile: profileOut(ws, site), notes: ns.length, workflows: wfs.length, replays: rs.length, packs: ps.length,
      noteList: ns, workflowList: wfs, replayList: rs, packList: ps,
    });
  };
  const noteOf = (id: string) => {
    const n = notes.find((x) => x.id === id);
    if (!n) throw new ApiError(404, 'not_found', 'no such note');
    return n;
  };
  const checked = (text: string) => {
    const t = oneLine(text);
    if (!t || [...t].length > NOTE_MAX) throw new ApiError(400, 'bad_field', `text: one line of 1 to ${NOTE_MAX} characters`, 'text');
    return t;
  };
  const sessionsOf = (id: string) => [...deps.sessions().filter((s) => s.project?.id === id), ...closed.filter((s) => s.project?.id === id)];
  async function projectList(ws: string): Promise<ProjectSummary[]> {
    const wfs = await deps.workflows(ws);
    return projects
      .filter((p) => p.workspace === ws)
      .map((p): ProjectSummary => {
        const xs = sessionsOf(p.id);
        return {
          id: p.id, name: p.name, path: p.path, remote: p.remote, workspace: p.workspace, createdAt: p.createdAt,
          open: xs.filter((s) => s.state !== 'closed').length, sessions: xs.length,
          workflows: wfs.filter((w) => w.project === p.id).length, notes: notes.filter((n) => n.project === p.id).length,
          lastUsed: Math.max(0, ...xs.map((s) => s.lastUsedAt)),
        };
      })
      .sort((a, b) => b.lastUsed - a.lastUsed || a.name.localeCompare(b.name));
  }

  return {
    async sites(ws) {
      const wfs = await deps.workflows(ws);
      const names = new Set<string>([
        ...wfs.map((w) => w.site),
        ...notes.filter((n) => n.workspace === ws).map((n) => n.site),
        ...Object.keys(profileOf[ws] ?? {}).filter((s) => profileOut(ws, s)),
        ...(await savedReplays(ws)).map((r) => r.site).filter(Boolean),
        ...Object.keys(packs.counts()),
      ]);
      const out: Site[] = [];
      for (const site of [...names].sort()) {
        const { noteList: _n, workflowList: _w, replayList: _r, packList: _p, ...s } = await detail(ws, site);
        out.push(s);
      }
      return out;
    },
    site: (ws, site) => detail(ws, site),
    async setSiteProfile(ws, site, name) {
      const map = (profileOf[ws] ??= {});
      if (!name) delete map[site];
      else {
        const p = deps.profiles().find((x) => x.workspaceId === ws && x.name === name && !x.trashedAt);
        if (!p) throw new ApiError(400, 'bad_field', 'profile: a profile of this workspace that is not in the trash', 'profile');
        map[site] = p.id;
      }
      return detail(ws, site);
    },
    async addSiteNote(ws, site, text, project) {
      const t = checked(text);
      if (notes.filter((n) => n.workspace === ws && n.site === site).length >= SITE_NOTES_MAX) {
        throw new ApiError(409, 'limit', `a site has at most ${SITE_NOTES_MAX} notes: delete one first`);
      }
      const n = note({ workspace: ws, site, text: t, project, createdAt: Date.now(), updatedAt: Date.now() });
      notes.push(n);
      return structuredClone(n);
    },
    async editSiteNote(id, text) {
      // The page is the owner's: an edit makes the note the owner's words.
      const n = noteOf(id);
      Object.assign(n, { text: checked(text), by: 'owner', updatedAt: Date.now() });
      n.line = lineOf(n);
      return structuredClone(n);
    },
    async deleteSiteNote(id) {
      notes.splice(notes.indexOf(noteOf(id)), 1);
    },
    packs: (ws) => packs.of(ws),
    setPackOn: (ws, id, on) => packs.setOn(ws, id, on),
    projects: projectList,
    async project(id) {
      const p = projects.find((x) => x.id === id);
      if (!p) throw new ApiError(404, 'not_found', 'no such project');
      const summary = (await projectList(p.workspace)).find((x) => x.id === id)!;
      const xs = sessionsOf(id).sort((a, b) => Number(a.state === 'closed') - Number(b.state === 'closed') || b.lastUsedAt - a.lastUsedAt);
      return structuredClone({
        project: summary,
        sessionList: xs,
        workflowList: (await deps.workflows(p.workspace)).filter((w) => w.project === id),
        noteList: notes.filter((n) => n.project === id).sort((a, b) => a.site.localeCompare(b.site) || a.createdAt - b.createdAt),
        replayList: (await savedReplays(p.workspace)).filter((r) => r.project === id),
      });
    },
  };
}
