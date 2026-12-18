import type { NeedsYou, Project, Session, Workspace } from './types';

/*
 What the owner tells sessions apart by: the project an agent works in, else its client in its workspace,
 else the workspace. A group's key is what the address carries (#/live/<key>), so it holds only
 [\w%.~:-]: a project's id, or a workspace's id with an encoded client label.
 */
export type GroupKind = 'project' | 'client' | 'workspace';

export interface Group {
  key: string;
  kind: GroupKind;
  name: string;
  // Tells apart two groups of one name: the workspace, else the parent folder; '' when the name is alone.
  qualifier: string;
  workspaceId: string;
  workspaceName: string;
  project: Project | null;
  // Live and starting sessions.
  running: number;
  // Sessions that wait for the owner (a hand-off or an approval).
  waiting: number;
  // When its first running session was opened; 0 when none runs.
  since: number;
}

const encode = (s: string) => encodeURIComponent(s).replace(/[!'()*]/g, (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());

// The owner's own sessions carry no key.
const YOU = '~you';

export function groupKey(s: Session): string {
  if (s.project) return s.project.id;
  if (!s.keyId) return `${s.workspaceId}:${YOU}`;
  const label = s.client || s.agent;
  return label ? `${s.workspaceId}:${encode(label)}` : s.workspaceId;
}

function groupName(s: Session, wsName: string): { kind: GroupKind; name: string } {
  if (s.project) return { kind: 'project', name: s.project.name || s.project.id };
  if (!s.keyId) return { kind: 'client', name: 'You' };
  const label = s.client || s.agent;
  return label ? { kind: 'client', name: label } : { kind: 'workspace', name: wsName || s.workspaceId };
}

export const parentFolder = (path: string) => path.split(/[\\/]+/).filter(Boolean).slice(-2, -1)[0] ?? '';

/*
 Every group of the sessions that are not closed, keyed. Equal names are told apart by their workspace,
 and within one workspace by the project's parent folder.
 */
export function groupSessions(sessions: Session[], workspaces: Workspace[], needs?: Map<string, unknown>): Map<string, Group> {
  const names = new Map(workspaces.map((w) => [w.id, w.name]));
  const out = new Map<string, Group>();
  for (const s of sessions) {
    if (s.state === 'closed') continue;
    const key = groupKey(s);
    let g = out.get(key);
    if (!g) {
      const wsName = names.get(s.workspaceId) ?? '';
      g = { key, ...groupName(s, wsName), qualifier: '', workspaceId: s.workspaceId, workspaceName: wsName, project: s.project, running: 0, waiting: 0, since: 0 };
      out.set(key, g);
    }
    if (s.state === 'live' || s.state === 'starting') {
      g.running++;
      if (!g.since || s.createdAt < g.since) g.since = s.createdAt;
    }
    if (needs?.has(s.id)) g.waiting++;
  }
  const byName = new Map<string, Group[]>();
  for (const g of out.values()) {
    const n = g.name.toLowerCase();
    byName.set(n, [...(byName.get(n) ?? []), g]);
  }
  for (const same of byName.values()) {
    if (same.length < 2) continue;
    for (const g of same) {
      const inWs = same.filter((o) => o.workspaceId === g.workspaceId);
      if (inWs.length === 1) g.qualifier = g.workspaceName;
      else if (g.project) g.qualifier = parentFolder(g.project.path) || g.workspaceName;
      else g.qualifier = g.kind === 'client' ? 'client' : g.workspaceName;
    }
  }
  return out;
}

/*
 The chips' order: first seen first, kept for as long as the page is open. `seen` is the page's memory of
 it; groups seen together for the first time go in the order their first session was opened.
 */
export function chipOrder(iter: Iterable<Group>, seen: Map<string, number>): Group[] {
  const groups = [...iter];
  const fresh = groups.filter((g) => !seen.has(g.key)).sort((a, b) => (a.since || Infinity) - (b.since || Infinity) || a.key.localeCompare(b.key));
  for (const g of fresh) seen.set(g.key, seen.size);
  return groups.sort((a, b) => seen.get(a.key)! - seen.get(b.key)!);
}

/* The chips shown: groups with something running or waiting, and the chosen one also when it sleeps. */
export function chips(groups: Map<string, Group>, chosen: string, seen: Map<string, number>): Group[] {
  return chipOrder(
    [...groups.values()].filter((g) => g.running > 0 || g.waiting > 0 || g.key === chosen),
    seen,
  );
}

export function sessionsWaiting(needs: NeedsYou): Set<string> {
  return new Set([...needs.handoffs.map((h) => h.sessionId), ...(needs.approvals ?? []).map((a) => a.sessionId)]);
}

/* Two letters for a name: the first of its first two words, else its first two letters ("shop-tests" ST, "app" Ap). */
export function monogram(name: string): string {
  const words = name
    .replace(/([a-z])([A-Z])/g, '$1 $2')
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean);
  if (words.length >= 2) return (first(words[0]) + first(words[1])).toUpperCase();
  const w = [...(words[0] ?? '?')];
  return w.length >= 2 ? w[0].toUpperCase() + w[1].toLowerCase() : w.join('').toUpperCase();
}

const first = (w: string) => [...w][0] ?? '';

export const SHAPES = ['circle', 'square', 'hexagon', 'notch'] as const;
export const FILLS = ['solid', 'soft', 'line'] as const;
export type Shape = (typeof SHAPES)[number];
export type Fill = (typeof FILLS)[number];

/* A mark's shape and fill from its key: the same project looks the same on every start of the page. */
export function markStyle(key: string): { shape: Shape; fill: Fill } {
  let h = 2166136261;
  for (const c of key) h = Math.imul(h ^ c.charCodeAt(0), 16777619) >>> 0;
  return { shape: SHAPES[h % SHAPES.length], fill: FILLS[Math.floor(h / SHAPES.length) % FILLS.length] };
}
