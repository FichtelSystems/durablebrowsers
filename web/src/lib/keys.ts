import type { AppLimits, Key, State, ToolSet, Workspace } from './types';

export function appKeys(state: Pick<State, 'keys'>): Key[] {
  return state.keys.filter((k) => k.kind === 'app');
}

export function managedWorkspaces(state: Pick<State, 'workspaces'>, keyId: string): Workspace[] {
  return state.workspaces.filter((w) => w.managedBy?.id === keyId);
}

export function toolsText(tools: ToolSet): string {
  return Array.isArray(tools) ? tools.join(', ') : tools;
}

export function accessText(key: Pick<Key, 'role' | 'tools'>): string {
  return key.role === 'view' ? 'view only' : toolsText(key.tools);
}

/* When a key stops working, for a table cell; 0 is never. */
export function endsText(expiresAt: number, now: number = Date.now()): string {
  if (!expiresAt) return 'never';
  const s = Math.round((expiresAt - now) / 1000);
  if (s <= 0) return 'ended';
  if (s < 3600) return `in ${Math.max(1, Math.floor(s / 60))} min`;
  if (s < 86400) return `in ${Math.floor(s / 3600)} h`;
  return `in ${Math.floor(s / 86400)} d`;
}

export function limitsText(l: AppLimits | null): string {
  if (!l) return '-';
  const n = (v: number) => (v === 0 ? 'no cap' : String(v));
  return `${n(l.maxWorkspaces)} workspaces, ${n(l.maxSessions)} sessions, ${n(l.maxLive)} live`;
}

export function revokeWords(key: Key, workspaces: Workspace[]): string {
  const head = `Revoke the app key "${key.name}"? The app stops working at once.`;
  const names = workspaces.map((w) => w.name);
  const one = names.length === 1;
  const stays = names.length
    ? `Its ${one ? 'workspace stays' : `${names.length} workspaces stay`} with you, with their keys and sessions: ${names.join(', ')}. Nobody manages ${one ? 'it' : 'them'} then, and no limit of the app holds for ${one ? 'it' : 'them'}.`
    : 'It manages no workspace.';
  return `${head}\n\n${stays}`;
}

export interface EndChoice {
  mode: 'never' | 'span' | 'date';
  amount: string;
  unit: 'm' | 'h' | 'd';
  date: string;
}

export const noEnd = (): EndChoice => ({ mode: 'never', amount: '30', unit: 'd', date: '' });

const UNIT_MS = { m: 60_000, h: 3_600_000, d: 86_400_000 };

export function endAt(c: EndChoice, now: number = Date.now()): { at: number } | { error: string } {
  if (c.mode === 'never') return { at: 0 };
  let at: number;
  if (c.mode === 'span') {
    const n = Number(c.amount);
    if (c.amount.trim() === '' || !Number.isInteger(n) || n < 1) return { error: 'the end: a whole number of minutes, hours or days, 1 or more' };
    at = now + n * UNIT_MS[c.unit];
  } else {
    at = c.date ? new Date(c.date).getTime() : NaN;
    if (Number.isNaN(at)) return { error: 'the end: pick a date and a time' };
  }
  return at > now ? { at } : { error: 'the end must be after now' };
}

export interface ToolChoice {
  kind: 'core' | 'full' | 'list';
  picked: string[];
}

export function toolSetOf(c: ToolChoice): { tools: ToolSet } | { error: string } {
  if (c.kind !== 'list') return { tools: c.kind };
  return c.picked.length ? { tools: [...c.picked] } : { error: 'the tools: pick at least one' };
}

export function choiceOf(tools: ToolSet): ToolChoice {
  return Array.isArray(tools) ? { kind: 'list', picked: [...tools] } : { kind: tools, picked: [] };
}

export function localInput(ms: number): string {
  const d = new Date(ms - new Date(ms).getTimezoneOffset() * 60_000);
  return d.toISOString().slice(0, 16);
}

/* How long a rotated key's old secret still works, for a table cell; '' when it does not. */
export function graceText(oldSecretUntil: number, now: number = Date.now()): string {
  if (!oldSecretUntil || oldSecretUntil <= now) return '';
  return `old secret works ${endsText(oldSecretUntil, now)}`;
}
