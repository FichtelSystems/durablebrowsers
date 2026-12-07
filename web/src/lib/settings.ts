import type { Settings, SettingsPatch } from './types';

export type FieldKind = 'number' | 'time' | 'size' | 'device' | 'motion' | 'flag' | 'hosts';

export interface FieldSpec {
  path: string;
  label: string;
  hint: string;
  kind: FieldKind;
}

export interface Group {
  title: string;
  sub: string;
  fields: FieldSpec[];
}

export const groups: Group[] = [
  {
    title: 'Limits',
    sub: 'how many browsers, and when one may sleep to make room',
    fields: [
      { path: 'limits.maxSessions', label: 'Sessions', hint: 'that are not closed; 0 is no cap of its own', kind: 'number' },
      { path: 'limits.maxLive', label: 'Live browsers', hint: 'with a runtime; 0 is no cap of its own', kind: 'number' },
      { path: 'limits.evictAfterIdle', label: 'Idle before it may sleep', hint: 'a time such as 2m', kind: 'time' },
      { path: 'limits.memoryBudget', label: 'Memory budget', hint: 'a size such as 4GB, or none; above it idle sessions sleep', kind: 'size' },
      { path: 'limits.maxSessionMemory', label: 'Memory of one session', hint: 'a size such as 1GB, or none; above it its browser is replaced between calls', kind: 'size' },
      { path: 'limits.currentFor', label: 'A client’s current session lasts', hint: 'without a call; a time such as 30m', kind: 'time' },
    ],
  },
  {
    title: 'Retention',
    sub: 'the janitor’s rules: how long things are kept',
    fields: [
      { path: 'retention.idleHibernate', label: 'Idle session hibernates after', hint: 'a time; no call and no viewer', kind: 'time' },
      { path: 'retention.hibernatedClose', label: 'Hibernated session closes after', hint: 'a time, or never', kind: 'time' },
      { path: 'retention.closedDelete', label: 'Closed session is deleted after', hint: 'its record and events', kind: 'time' },
      { path: 'retention.profileUnusedTrash', label: 'Unused profile goes to the trash after', hint: 'a time, or never', kind: 'time' },
      { path: 'retention.trashPurge', label: 'Trash is emptied after', hint: 'a profile can be restored until then', kind: 'time' },
      { path: 'retention.downloadsDelete', label: 'Downloads are deleted after', hint: 'a time, or never', kind: 'time' },
      { path: 'retention.replayDelete', label: 'Replays nobody saved are deleted after', hint: 'a time, or never', kind: 'time' },
      { path: 'retention.profileCacheTrim', label: 'Cache trimmed above', hint: 'a size such as 500MB, or none', kind: 'size' },
      { path: 'retention.diskQuota', label: 'Disk quota', hint: 'a size such as 10GB, or none; above it new profiles stop', kind: 'size' },
    ],
  },
  {
    title: 'Sessions',
    sub: 'what a new session starts with',
    fields: [
      { path: 'recycleAfter', label: 'Browser is replaced after', hint: 'between two calls; a time such as 12h', kind: 'time' },
      { path: 'device', label: 'Default device', hint: 'a name of the catalogue or of the workspace’s devices', kind: 'device' },
      { path: 'motion', label: 'Motion', hint: 'page: as the site made it; reduced; off: animations end at once', kind: 'motion' },
    ],
  },
  {
    title: 'Light pages',
    sub: 'what a session’s pages leave out, to use less memory and load faster; a profile or a session may set its own',
    fields: [
      { path: 'light.images', label: 'Leave out images', hint: 'pictures are not fetched', kind: 'flag' },
      { path: 'light.media', label: 'Leave out sound and film', hint: 'audio and video are not fetched', kind: 'flag' },
      { path: 'light.fonts', label: 'Leave out fonts', hint: 'the page shows in the browser’s own fonts', kind: 'flag' },
      { path: 'light.block', label: 'Leave out these hosts', hint: 'host patterns, separated by commas: *.ads.example, cdn.example:8000-8999', kind: 'hosts' },
    ],
  },
];

export const fields: FieldSpec[] = groups.flatMap((g) => g.fields);
export const motions = ['page', 'reduced', 'off'] as const;

export function valueOf(s: Settings, path: string): string | number {
  let v: unknown = s;
  for (const k of path.split('.')) v = (v as Record<string, unknown>)[k];
  return v as string | number;
}

function sent(f: FieldSpec, text: string): unknown {
  if (f.kind === 'number' && /^\d+$/.test(text)) return Number(text);
  if (f.kind === 'flag' && (text === 'true' || text === 'false')) return text === 'true';
  if (f.kind === 'hosts')
    return text
      .split(',')
      .map((h) => h.trim())
      .filter(Boolean);
  return text;
}

export type Draft = Record<string, string>;

export function draftOf(s: Settings): Draft {
  return Object.fromEntries(fields.map((f) => [f.path, String(valueOf(s, f.path))]));
}

export function settingsPatch(before: Settings, draft: Draft, reset: ReadonlySet<string> = new Set()): SettingsPatch {
  const patch: SettingsPatch = {};
  const put = (path: string, value: unknown) => {
    const keys = path.split('.');
    let at = patch;
    for (const k of keys.slice(0, -1)) at = (at[k] ??= {}) as SettingsPatch;
    at[keys[keys.length - 1]] = value;
  };
  for (const f of fields) {
    if (reset.has(f.path)) {
      put(f.path, null);
      continue;
    }
    const text = (draft[f.path] ?? String(valueOf(before, f.path))).trim();
    if (text !== String(valueOf(before, f.path))) put(f.path, sent(f, text));
  }
  return patch;
}

export function isSet(set: SettingsPatch, path: string): boolean {
  let v: unknown = set;
  for (const k of path.split('.')) {
    if (!v || typeof v !== 'object' || !(k in v)) return false;
    v = (v as Record<string, unknown>)[k];
  }
  return true;
}

export const isEmpty = (patch: SettingsPatch): boolean => Object.keys(patch).length === 0;

export function fieldError(e: { code: string; field?: string; message: string }): { path: string; message: string } | null {
  if (e.code !== 'bad_field' || !e.field) return null;
  const path = e.field.replace(/^settings\.?/, '');
  if (!fields.some((f) => f.path === path)) return null;
  const message = e.message.startsWith(e.field + ': ') ? e.message.slice(e.field.length + 2) : e.message;
  return { path, message };
}
