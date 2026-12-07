import type { Workspace } from './types';

const many = (n: number, one: string) => `${n} ${one}${n === 1 ? '' : 's'}`;

/* The question before a workspace is deleted: what goes with it (web/API.md, DELETE /api/v1/workspaces/{ws}). */
export function deleteWords(ws: Workspace, sessions: number, keys: number): string {
  const gone = [sessions ? `its ${many(sessions, 'session')} ${sessions === 1 ? 'is' : 'are'} closed` : '', keys ? `its ${many(keys, 'key')} ${keys === 1 ? 'is' : 'are'} revoked` : '', 'its profiles go to the trash'].filter(Boolean);
  const app = ws.managedBy ? ` It was made by the app ${ws.managedBy.name}.` : '';
  return `Delete the workspace "${ws.name}"? ${gone.join(', ').replace(/^./, (c) => c.toUpperCase())}.${app} Its name is free again.`;
}
