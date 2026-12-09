import type { Session } from './types';

export const layoutKinds = ['1', '2', '3', '4', '6', '9'] as const;
export type LayoutKind = (typeof layoutKinds)[number];

export const layoutNames: Record<LayoutKind, string> = {
  '1': 'one pane',
  '2': 'two panes side by side',
  '3': 'one large pane and two',
  '4': 'four panes',
  '6': 'six panes',
  '9': 'nine panes',
};

export const maxPanes = 9;

export interface Layout {
  kind: LayoutKind;
  panes: (string | null)[];
  focus: number;
  /* The grid follows the sessions (1, 2, 3, 4, 6, 9 panes); kind is its size now. */
  auto?: boolean;
}

export const paneCount = (kind: LayoutKind): number => Number(kind);

const slots = (ids: (string | null)[]): (string | null)[] => {
  const out = ids.slice(0, maxPanes);
  while (out.length < maxPanes) out.push(null);
  return out;
};

/* A workspace without a kept layout starts on Auto. */
export function defaultLayout(ids: string[]): Layout {
  return fitAuto({ kind: '1', panes: slots(ids), focus: 0, auto: true });
}

/* The smallest grid that holds n panes. */
export function autoKind(n: number): LayoutKind {
  return layoutKinds.find((k) => paneCount(k) >= n) ?? '9';
}

/*
 On Auto the panes are the sessions shown, in order with no gap, and the grid is the smallest that holds
 them; the focus stays on its session. A fixed layout is left as it is.
 */
export function fitAuto(l: Layout): Layout {
  if (!l.auto) return l;
  const focused = l.panes[l.focus] ?? null;
  const ids = l.panes.filter((p): p is string => p !== null);
  const kind = autoKind(ids.length);
  const at = focused ? ids.indexOf(focused) : -1;
  return { kind, panes: slots(ids), focus: at >= 0 ? at : Math.min(l.focus, paneCount(kind) - 1), auto: true };
}

export type LayoutChoice = LayoutKind | 'auto';

export const choiceOf = (l: Layout): LayoutChoice => (l.auto ? 'auto' : l.kind);

/* Auto starts from the panes shown; a fixed split keeps the hidden ones for when it grows again. */
export function withChoice(l: Layout, c: LayoutChoice): Layout {
  if (c !== 'auto') return withKind(l, c);
  if (l.auto) return l;
  return fitAuto({ ...l, panes: slots(l.panes.slice(0, paneCount(l.kind))), auto: true });
}

const free = (p: string | null, present: ReadonlySet<string>) => p === null || !present.has(p);

/*
 A session that started goes into the first free pane (empty, or showing a session that is gone), on
 Auto into a grown grid. Without one in a fixed layout nothing moves. The focus stays where it is.
 */
export function arrive(l: Layout, id: string, present: ReadonlySet<string>): Layout {
  if (paneOf(l, id) >= 0) return l;
  const room = l.auto ? maxPanes : paneCount(l.kind);
  const panes = [...l.panes];
  const from = panes.indexOf(id);
  if (from >= 0) panes[from] = null;
  const at = panes.slice(0, room).findIndex((p) => free(p, present));
  if (at < 0) return l;
  panes[at] = id;
  return fitAuto({ ...l, panes });
}

/* On Auto a session that ended leaves its pane and the grid shrinks; a fixed layout keeps the pane. */
export function leave(l: Layout, present: ReadonlySet<string>): Layout {
  if (!l.auto || l.panes.every((p) => p === null || present.has(p))) return l;
  return fitAuto({ ...l, panes: l.panes.map((p) => (p !== null && present.has(p) ? p : null)) });
}

export function withKind(l: Layout, kind: LayoutKind): Layout {
  const n = paneCount(kind);
  const panes = [...l.panes];
  let focus = l.focus;
  if (focus >= n) {
    [panes[n - 1], panes[focus]] = [panes[focus], panes[n - 1]];
    focus = n - 1;
  }
  return { kind, panes, focus };
}

export function paneOf(l: Layout, id: string): number {
  const i = l.panes.indexOf(id);
  return i >= 0 && i < paneCount(l.kind) ? i : -1;
}

/*
 When a shown pane holds it already, that pane gets the focus; else it goes into pane `at` (the
 focused one), and what was there takes the slot the session leaves, so nothing is shown twice.
 */
export function show(l: Layout, id: string, at: number = l.focus): Layout {
  const there = paneOf(l, id);
  if (there >= 0) return { ...l, focus: there };
  const target = Math.min(Math.max(at, 0), paneCount(l.kind) - 1);
  const panes = [...l.panes];
  const from = panes.indexOf(id);
  if (from >= 0) panes[from] = panes[target];
  panes[target] = id;
  return { ...l, panes, focus: target };
}

export function focusPane(l: Layout, i: number): Layout {
  return i >= 0 && i < paneCount(l.kind) ? { ...l, focus: i } : l;
}

export function clearPane(l: Layout, i: number): Layout {
  if (i < 0 || i >= maxPanes) return l;
  const panes = [...l.panes];
  panes[i] = null;
  return fitAuto({ ...l, panes });
}

export function shownPanes(l: Layout, sessions: Session[]): (Session | null)[] {
  const byId = new Map(sessions.map((s) => [s.id, s]));
  return l.panes.slice(0, paneCount(l.kind)).map((id) => (id ? (byId.get(id) ?? null) : null));
}

export function parseLayout(text: string | null): Layout | null {
  if (!text) return null;
  let v: unknown;
  try {
    v = JSON.parse(text);
  } catch {
    return null;
  }
  if (!v || typeof v !== 'object') return null;
  const o = v as { kind?: unknown; panes?: unknown; focus?: unknown; auto?: unknown };
  if (typeof o.kind !== 'string' || !(layoutKinds as readonly string[]).includes(o.kind)) return null;
  if (!Array.isArray(o.panes) || o.panes.length > maxPanes) return null;
  if (!o.panes.every((p) => p === null || (typeof p === 'string' && /^[\w-]+$/.test(p)))) return null;
  const kind = o.kind as LayoutKind;
  const focus = typeof o.focus === 'number' && Number.isInteger(o.focus) ? o.focus : 0;
  const panes = slots(o.panes as (string | null)[]);
  const seen = new Set<string>();
  for (let i = 0; i < panes.length; i++) {
    const p = panes[i];
    if (p === null) continue;
    if (seen.has(p)) panes[i] = null;
    else seen.add(p);
  }
  const l: Layout = { kind, panes, focus: Math.min(Math.max(focus, 0), paneCount(kind) - 1) };
  return o.auto === true ? fitAuto({ ...l, auto: true }) : l;
}

export function stripOrder(sessions: Session[]): Session[] {
  return [...sessions].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id));
}

export function sessionLabel(s: Session): string {
  return s.name || s.title || s.id;
}

export type KeyAction =
  | { type: 'palette' }
  | { type: 'focus'; pane: number }
  | { type: 'overview' }
  | { type: 'new' };

export interface KeyPress {
  key: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

/*
 Ctrl+K (⌘K) opens the palette from anywhere, also from a field; the others work only when no field
 has the keys: a digit focuses its pane, `o` switches between the panes and the overview, `n` opens a
 new session in the focused pane.
 */
export function keyAction(e: KeyPress, typing: boolean): KeyAction | null {
  const mod = e.ctrlKey || e.metaKey;
  if (mod && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') return { type: 'palette' };
  if (mod && e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') return { type: 'palette' };
  if (typing || mod || e.altKey) return null;
  if (/^[1-9]$/.test(e.key)) return { type: 'focus', pane: Number(e.key) - 1 };
  if (e.key === 'o') return { type: 'overview' };
  if (e.key === 'n') return { type: 'new' };
  return null;
}

export function isTyping(el: Element | null): boolean {
  if (!el) return false;
  const tag = el.tagName;
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true;
  if (tag === 'INPUT') {
    const type = (el as HTMLInputElement).type;
    return !['checkbox', 'radio', 'button', 'submit', 'reset', 'range', 'color'].includes(type);
  }
  return (el as HTMLElement).isContentEditable === true;
}
