import type { SiteNote } from './types';

export const NOTE_MAX = 280;
export const SITE_NOTES_MAX = 5;

export function oneLine(text: string): string {
  return text.replace(/\s+/g, ' ').trim();
}

export function noteProblem(text: string): string {
  const t = oneLine(text);
  if (!t) return 'Write what agents should know on this site.';
  const n = [...t].length;
  if (n > NOTE_MAX) return `${n - NOTE_MAX} characters too long: a note is at most ${NOTE_MAX}.`;
  return '';
}

export function noteReach(n: SiteNote): string {
  const reach = n.project ? `agents in ${n.projectName || 'one project'}` : 'every agent';
  return n.by === 'owner' ? reach : `${reach} · written by an app`;
}
