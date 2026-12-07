import { ApiError, type Client } from './client';
import type { Project, ReplayStep, Workflow, WorkflowDetail, WorkflowParam, WorkflowStep, WorkflowVersion } from './types';
import { MASKED, isWorkflowTool, replayArg, syncParams } from './workflows';

type Stored = { workflow: Workflow; versions: Array<{ v: WorkflowVersion; params: WorkflowParam[]; steps: WorkflowStep[] }> };

const minute = 60_000;
const day = 24 * 60 * minute;

export function mockWorkflows(app: Project): Pick<
  Client,
  'workflows' | 'workflow' | 'workflowVersions' | 'createWorkflow' | 'saveWorkflowVersion' | 'renameWorkflow' | 'deleteWorkflow' | 'replaySteps'
> {
  const now = Date.now();
  const user = { v: 1, role: 'textbox', name: 'Username or primary email', nth: 1, of: 1, near: { role: 'form', name: 'Sign in' } };
  const pass = { v: 1, role: 'textbox', name: 'Password', nth: 1, of: 1, near: { role: 'form', name: 'Sign in' } };
  const signInButton = { v: 1, role: 'button', name: 'Sign in', nth: 1, of: 1 };
  const v1: WorkflowStep[] = [
    { tool: 'browser_navigate', value: 'https://git.example/users/sign_in', from: 1 },
    { tool: 'browser_type', locator: user, param: 'user', line: 'textbox "Username or primary email"', from: 3 },
    { tool: 'browser_fill_secret', locator: pass, secret: 'gitlab', line: 'textbox "Password"', from: 4 },
    { tool: 'browser_click', locator: signInButton, line: 'button "Sign in"', expect: { url: 'https://git.example/' }, from: 5 },
  ];
  const v2 = structuredClone(v1);
  v2[3].expect = { url: 'https://git.example/', shows: { v: 1, role: 'link', name: 'Projects', nth: 1, of: 1, near: { role: 'navigation' } } };
  const params: WorkflowParam[] = [{ name: 'user', kind: 'text', about: 'the GitLab user name', default: 'alice' }];
  const wf = (x: Partial<Workflow> & Pick<Workflow, 'id' | 'name' | 'site'>): Workflow => ({
    workspace: 'ws_dev', project: '', projectName: '', version: 1, steps: 0, params: [], createdAt: now - 3 * day, updatedAt: now - 3 * day, ...x,
  });
  const ver = (version: number, at: number, client: string, note: string, steps: number, fromSession = ''): WorkflowVersion => ({
    version, createdAt: at, client, key: client === 'owner' ? '' : 'k_softpipe', note, fromSession, steps,
  });
  const store: Stored[] = [
    {
      workflow: wf({ id: 'w_signin01', name: 'sign-in', site: 'git.example', project: app.id, projectName: app.name, version: 2, steps: 4, params: ['user'], updatedAt: now - day }),
      versions: [
        { v: ver(1, now - 3 * day, 'softpipe/w-112', 'saved after signing in by hand', 4, 's_k3f9a2'), params, steps: v1 },
        { v: ver(2, now - day, 'owner', 'expects the Projects link', 4), params, steps: v2 },
      ],
    },
    {
      workflow: wf({ id: 'w_search01', name: 'search issues', site: 'git.example', steps: 3, params: ['query'] }),
      versions: [
        {
          v: ver(1, now - 3 * day, 'owner', '', 3),
          params: [{ name: 'query', kind: 'text', about: 'what to look for' }],
          steps: [
            { tool: 'browser_navigate', value: 'https://git.example/dw/app/-/issues' },
            { tool: 'browser_type', locator: { v: 1, role: 'searchbox', name: 'Search or filter results', nth: 1, of: 1 }, param: 'query', options: { submit: true } },
            { tool: 'browser_press', value: 'Escape' },
          ],
        },
      ],
    },
  ];

  const replay: ReplayStep[] = [
    { n: 1, tool: 'browser_navigate', args: 'url=https://git.example', elements: [], urlBefore: 'about:blank', urlAfter: 'https://git.example/users/sign_in', at: now - 9 * minute, failed: false },
    { n: 2, tool: 'browser_click', args: 'ref=e9', elements: [{ ref: 'e9', line: 'link "Help"', locator: { v: 1, role: 'link', name: 'Help', nth: 1, of: 1 } }], urlBefore: 'https://git.example/users/sign_in', urlAfter: 'https://git.example/users/sign_in', at: now - 8.8 * minute, failed: true },
    { n: 3, tool: 'browser_type', args: 'clear=true ref=e4 text=••••', elements: [{ ref: 'e4', line: 'textbox "Username or primary email"', locator: user }], urlBefore: 'https://git.example/users/sign_in', urlAfter: 'https://git.example/users/sign_in', at: now - 8.5 * minute, failed: false },
    { n: 4, tool: 'browser_fill_secret', args: 'ref=e5 secret=gitlab', elements: [{ ref: 'e5', line: 'textbox "Password"', locator: pass }], urlBefore: 'https://git.example/users/sign_in', urlAfter: 'https://git.example/users/sign_in', at: now - 8.4 * minute, failed: false },
    { n: 5, tool: 'browser_click', args: 'ref=e6', elements: [{ ref: 'e6', line: 'button "Sign in"', locator: signInButton }], urlBefore: 'https://git.example/users/sign_in', urlAfter: 'https://git.example/', at: now - 8.2 * minute, failed: false },
    { n: 6, tool: 'browser_evaluate', args: 'code=••••', elements: [], urlBefore: 'https://git.example/', urlAfter: 'https://git.example/', at: now - 8 * minute, failed: false },
    { n: 7, tool: 'browser_press', args: 'key=Escape', elements: [], urlBefore: 'https://git.example/', urlAfter: 'https://git.example/', at: now - 7.9 * minute, failed: false },
    { n: 8, tool: 'browser_type', args: 'ref=e5 text=••••', elements: [{ ref: 'e5', line: 'textbox "Password"', locator: pass, password: true }], urlBefore: 'https://git.example/-/profile/password/edit', urlAfter: 'https://git.example/-/profile/password/edit', at: now - 7 * minute, failed: false },
  ];

  const find = (id: string) => {
    const s = store.find((x) => x.workflow.id === id);
    if (!s) throw new ApiError(404, 'not_found', 'no such workflow');
    return s;
  };
  const detail = (s: Stored, version = 0): WorkflowDetail => {
    const v = version ? s.versions.find((x) => x.v.version === version) : s.versions.at(-1);
    if (!v) throw new ApiError(404, 'not_found', `version ${version} of workflow ${s.workflow.id}: not found`);
    return structuredClone({ format: 1, workflow: s.workflow, version: v.v, params: v.params, steps: v.steps });
  };
  const taken = (ws: string, site: string, project: string, name: string, but = '') => {
    if (store.some((x) => x.workflow.id !== but && x.workflow.workspace === ws && x.workflow.site === site && x.workflow.project === project && x.workflow.name.toLowerCase() === name.toLowerCase())) {
      throw new ApiError(409, 'exists', `workflow "${name}" on ${site}: already exists`);
    }
  };
  let serial = 0;

  return {
    async workflows(ws) {
      return structuredClone(store.filter((x) => x.workflow.workspace === ws).map((x) => x.workflow).sort((a, b) => a.site.localeCompare(b.site) || Number(!a.project) - Number(!b.project) || a.name.localeCompare(b.name)));
    },
    workflow: async (id, version) => detail(find(id), version),
    workflowVersions: async (id) => structuredClone(find(id).versions.map((x) => x.v).reverse()),
    async createWorkflow(ws, what) {
      if (!what.name.trim()) throw new ApiError(400, 'bad_field', 'name: 1 to 80 letters, digits, spaces, ".", "_" or "-"', 'name');
      if (!('from' in what)) {
        taken(ws, what.site, what.project ?? '', what.name);
        const id = `w_new${(++serial).toString().padStart(5, '0')}`;
        const params = structuredClone(what.params ?? []);
        const s: Stored = {
          workflow: wf({ id, workspace: ws, name: what.name, site: what.site, project: what.project ?? '', steps: what.steps.length, params: params.map((p) => p.name), createdAt: Date.now(), updatedAt: Date.now() }),
          versions: [{ v: ver(1, Date.now(), 'owner', what.note ?? '', what.steps.length), params, steps: structuredClone(what.steps) }],
        };
        store.push(s);
        return detail(s);
      }
      const steps: WorkflowStep[] = [];
      what.from.steps.forEach((pk, i) => {
        const rs = replay.find((r) => r.n === pk.step);
        const f = `from.steps.${i}`;
        if (!rs) throw new ApiError(400, 'bad_field', `${f}.step: step ${pk.step} is not in the replay`, `${f}.step`);
        if (!isWorkflowTool(rs.tool)) throw new ApiError(400, 'bad_field', `${f}.step: step ${pk.step} calls ${rs.tool}, which a workflow does not`, `${f}.step`);
        if (rs.failed) throw new ApiError(400, 'bad_field', `${f}.step: step ${pk.step} failed in the replay`, `${f}.step`);
        const el = rs.elements[(pk.field ?? 1) - 1];
        const s: WorkflowStep = { tool: rs.tool, from: rs.n, ...(el?.locator ? { locator: el.locator, line: el.line } : {}) };
        if (el?.password && pk.value) throw new ApiError(400, 'bad_field', `${f}.value: this field took a password: use browser_fill_secret with a secret's name`, `${f}.value`);
        if (pk.param) s.param = pk.param;
        else if (pk.value) s.value = pk.value;
        else if (rs.tool === 'browser_navigate') s.value = rs.urlAfter;
        else if (rs.tool === 'browser_press' && replayArg(rs.args, 'key') !== MASKED) s.value = replayArg(rs.args, 'key');
        if (rs.tool === 'browser_fill_secret' && !s.param) s.secret = replayArg(rs.args, 'secret');
        if (['browser_type', 'browser_fill', 'browser_select', 'browser_press'].includes(rs.tool) && !s.param && !s.value) {
          throw new ApiError(400, 'bad_field', `${f}.value: step ${pk.step} typed what the replay does not keep: mark it as a parameter, or give its value`, `${f}.value`);
        }
        if (rs.tool !== 'browser_navigate' && !s.param && rs.urlAfter !== rs.urlBefore) s.expect = { url: rs.urlAfter.replace(/[?#].*$/, '') };
        steps.push(s);
      });
      const site = 'git.example';
      taken(ws, site, what.project ?? '', what.name);
      const made = syncParams(what.params ?? [], steps).map((p) => {
        const said = what.params?.find((x) => x.name === p.name);
        const fill = steps.find((s) => s.param === p.name && s.tool === 'browser_fill_secret');
        return { ...p, ...(said?.about ? { about: said.about } : {}), ...(fill ? { default: replayArg(replay.find((r) => r.n === fill.from)!.args, 'secret') } : {}) };
      });
      const id = `w_new${(++serial).toString().padStart(5, '0')}`;
      const s: Stored = {
        workflow: wf({ id, workspace: ws, name: what.name, site, project: what.project ?? '', projectName: what.project === app.id ? app.name : '', steps: steps.length, params: made.map((p) => p.name), createdAt: Date.now(), updatedAt: Date.now() }),
        versions: [{ v: ver(1, Date.now(), 'owner', what.note ?? '', steps.length, 's_k3f9a2'), params: made, steps }],
      };
      store.push(s);
      return detail(s);
    },
    async saveWorkflowVersion(id, version) {
      const s = find(id);
      if (version.base !== s.workflow.version) {
        throw new ApiError(409, 'stale', `version ${version.base} is not the newest, ${s.workflow.version} is: the workflow has a newer version: read it and save again`);
      }
      const n = s.workflow.version + 1;
      s.versions.push({ v: ver(n, Date.now(), 'owner', version.note ?? '', version.steps.length), params: structuredClone(version.params), steps: structuredClone(version.steps) });
      Object.assign(s.workflow, { version: n, steps: version.steps.length, params: version.params.map((p) => p.name), updatedAt: Date.now() });
      return detail(s);
    },
    async renameWorkflow(id, name) {
      const s = find(id);
      taken(s.workflow.workspace, s.workflow.site, s.workflow.project, name, id);
      s.workflow.name = name;
      return structuredClone(s.workflow);
    },
    async deleteWorkflow(id) {
      store.splice(store.indexOf(find(id)), 1);
    },
    async replaySteps(session) {
      if (session !== 's_k3f9a2') throw new ApiError(404, 'not_found', 'this session has no replay');
      return { steps: structuredClone(replay), more: false };
    },
  };
}
