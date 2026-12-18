import type { Locator, ReplayStep, Workflow, WorkflowParam, WorkflowPick, WorkflowStep, WorkflowTool } from './types';

export const MASKED = '••••';

const TOOLS: Record<WorkflowTool, { locator: 'needed' | 'none' | 'optional'; value: 'needed' | 'none' | 'optional' }> = {
  browser_navigate: { locator: 'none', value: 'needed' },
  browser_click: { locator: 'needed', value: 'none' },
  browser_type: { locator: 'needed', value: 'needed' },
  browser_fill: { locator: 'needed', value: 'needed' },
  browser_select: { locator: 'needed', value: 'needed' },
  browser_press: { locator: 'optional', value: 'needed' },
  browser_hover: { locator: 'needed', value: 'none' },
  browser_fill_secret: { locator: 'needed', value: 'none' },
  browser_dialog: { locator: 'none', value: 'optional' },
};

export const isWorkflowTool = (tool: string): tool is WorkflowTool => tool in TOOLS;

export const takesValue = (tool: WorkflowTool) => TOOLS[tool].value !== 'none';
export const takesLocator = (tool: WorkflowTool) => TOOLS[tool].locator !== 'none';

/* A tool's name as a step shows it: `browser_fill_secret` is "fill secret". */
export const toolWord = (tool: string) => tool.replace(/^browser_/, '').replace(/_/g, ' ');

const quoted = (s: string) => JSON.stringify(s);

export function locatorText(l: Locator | undefined): string {
  if (!l) return '';
  let s = l.role + (l.name ? ` ${quoted(l.name)}` : '');
  if (l.of > 1) s += ` (${l.nth} of ${l.of})`;
  if (l.near) s += l.near.role === 'heading' ? ` under heading ${quoted(l.near.name ?? '')}` : ` in ${l.near.role}${l.near.name ? ` ${quoted(l.near.name)}` : ''}`;
  for (const f of l.frames ?? []) s += ` in iframe${f.name ? ` ${quoted(f.name)}` : ''}${f.nth > 1 ? ` (${f.nth})` : ''}`;
  return s;
}

export function editLocator(l: Locator | undefined, role: string, name: string, nth: number): Locator {
  const n = Math.max(1, Math.floor(nth) || 1);
  const out: Locator = { ...(l ?? { v: 1, nth: 1, of: 1 }), v: l?.v ?? 1, role: role.trim(), nth: n, of: Math.max(n, l?.of ?? 1) };
  if (name.trim()) out.name = name.trim();
  else delete out.name;
  return out;
}

/* Where a step's value comes from, in a few words: {user}, secret "shop", "Enter". */
export function valueText(s: WorkflowStep): string {
  if (s.param) return `{${s.param}}`;
  if (s.secret) return `secret ${quoted(s.secret)}`;
  if (s.value) return s.tool === 'browser_navigate' ? s.value : quoted(s.value);
  return '';
}

export function expectText(s: WorkflowStep): string {
  const e = s.expect;
  if (!e) return '';
  const parts: string[] = [];
  if (e.url) parts.push(`address ${e.url}`);
  if (e.shows) parts.push(`shows ${locatorText(e.shows)}`);
  if (e.gone) parts.push(`no more ${locatorText(e.gone)}`);
  return parts.join(' · ');
}

export function replayArg(args: string, name: string): string {
  for (const part of args.split(' ')) {
    const i = part.indexOf('=');
    if (i > 0 && part.slice(0, i) === name) return part.slice(i + 1);
  }
  return '';
}

export interface Pickable {
  ok: boolean;
  why: string;
  needsValue: boolean; // the replay kept no value: a parameter or a value must be given
  fields: number; // a browser_fill's fields, each picked on its own; 1 otherwise
  password: boolean[]; // per field: it took a password, so it takes a parameter and never a value
}

export function pickable(rs: ReplayStep): Pickable {
  const fields = rs.tool === 'browser_fill' ? Math.max(1, rs.elements.length) : 1;
  const password = Array.from({ length: fields }, (_, i) => !!rs.elements[i]?.password);
  const no = (why: string): Pickable => ({ ok: false, why, needsValue: false, fields, password });
  if (!isWorkflowTool(rs.tool)) return no(`a workflow does not call ${toolWord(rs.tool)}`);
  if (rs.failed) return no('it failed');
  if (TOOLS[rs.tool].locator === 'needed' && !rs.elements.some((e) => e.locator)) return no('its element was not found again');
  if (rs.tool === 'browser_select' && replayArg(rs.args, 'values').startsWith(`${MASKED}(`)) return no('it chose several options: a workflow takes one');
  if (replayArg(rs.args, 'x') || replayArg(rs.args, 'y')) return no('it acted at a point in its element: a workflow acts on the middle');
  let needsValue = false;
  if (rs.tool === 'browser_type' || rs.tool === 'browser_fill' || rs.tool === 'browser_select') needsValue = true;
  if (rs.tool === 'browser_press') needsValue = replayArg(rs.args, 'key') === MASKED || replayArg(rs.args, 'key') === '';
  if (rs.tool === 'browser_dialog') needsValue = replayArg(rs.args, 'text') === MASKED;
  return { ok: true, why: '', needsValue, fields, password };
}

export type Choice = { fields: Array<{ param: string; value: string }> };

export function picksOf(steps: ReplayStep[], chosen: Map<number, Choice>): WorkflowPick[] {
  const out: WorkflowPick[] = [];
  for (const rs of steps) {
    const c = chosen.get(rs.n);
    if (!c) continue;
    const fields = rs.tool === 'browser_fill' ? c.fields : c.fields.slice(0, 1);
    fields.forEach((f, i) => {
      const p: WorkflowPick = { step: rs.n };
      if (rs.tool === 'browser_fill' && fields.length > 1) p.field = i + 1;
      if (f.param.trim()) p.param = f.param.trim();
      else if (f.value && !rs.elements[i]?.password) p.value = f.value;
      out.push(p);
    });
  }
  return out;
}

/*
 What is missing before the chosen steps can be saved: a step that typed and has neither a parameter
 nor a value; a field that took a password takes a parameter only.
 */
export function missing(steps: ReplayStep[], chosen: Map<number, Choice>): number[] {
  return steps.filter((rs) => {
    const c = chosen.get(rs.n);
    const p = pickable(rs);
    return c && p.needsValue && c.fields.some((f, i) => !f.param.trim() && (!f.value || p.password[i]));
  }).map((rs) => rs.n);
}

/* A fill of a secret takes a parameter of kind secret, whose default is the secret it named. */
export function syncParams(params: WorkflowParam[], steps: WorkflowStep[]): WorkflowParam[] {
  const out: WorkflowParam[] = [];
  for (const s of steps) {
    if (!s.param || out.some((p) => p.name === s.param)) continue;
    const kind = s.tool === 'browser_fill_secret' ? 'secret' : 'text';
    const had = params.find((p) => p.name === s.param && p.kind === kind);
    out.push(had ? { ...had } : { name: s.param, kind });
  }
  return out;
}

export function cleanStep(s: WorkflowStep): WorkflowStep {
  const out: WorkflowStep = { tool: s.tool };
  if (s.locator && takesLocator(s.tool)) out.locator = s.locator;
  if (s.param) out.param = s.param;
  else if (s.value && s.tool !== 'browser_fill_secret') out.value = s.value;
  if (s.secret && !s.param && s.tool === 'browser_fill_secret') out.secret = s.secret;
  const opts = Object.fromEntries(Object.entries(s.options ?? {}).filter(([, on]) => on));
  if (Object.keys(opts).length) out.options = opts;
  const e = s.expect ?? {};
  const expect = { ...(e.url?.trim() ? { url: e.url.trim() } : {}), ...(e.shows ? { shows: e.shows } : {}), ...(e.gone ? { gone: e.gone } : {}) };
  if (Object.keys(expect).length) out.expect = expect;
  if (s.line) out.line = s.line;
  if (s.from) out.from = s.from;
  return out;
}

export function mayDropEdits(changed: boolean, ask: (question: string) => boolean): boolean {
  return !changed || ask('Show another version? Your edits that are not saved are lost.');
}

export function bySite(list: Workflow[]): Array<{ site: string; workflows: Workflow[] }> {
  const out: Array<{ site: string; workflows: Workflow[] }> = [];
  for (const w of list) {
    const g = out.find((x) => x.site === w.site);
    if (g) g.workflows.push(w);
    else out.push({ site: w.site, workflows: [w] });
  }
  return out.sort((a, b) => a.site.localeCompare(b.site));
}

export function suggestName(steps: ReplayStep[]): string {
  const last = steps.at(-1);
  if (!last) return '';
  const host = (() => {
    try {
      return new URL(steps[0].urlBefore || steps[0].urlAfter).hostname.replace(/^www\./, '').split('.')[0];
    } catch {
      return '';
    }
  })();
  const what = steps.some((s) => s.tool === 'browser_fill_secret') ? 'sign-in' : toolWord(last.tool).replace(/ /g, '-');
  return [host, what].filter(Boolean).join(' ');
}
