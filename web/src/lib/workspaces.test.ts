import { describe, expect, it } from 'vitest';
import { deleteWords } from './workspaces';

const ws = { id: 'ws_a', name: 'shop', createdAt: 1, managedBy: null };

describe('deleting a workspace', () => {
  it('says what goes with it', () => {
    expect(deleteWords(ws, 2, 1)).toBe('Delete the workspace "shop"? Its 2 sessions are closed, its 1 key is revoked, its profiles go to the trash. Its name is free again.');
    expect(deleteWords(ws, 0, 0)).toBe('Delete the workspace "shop"? Its profiles go to the trash. Its name is free again.');
    expect(deleteWords({ ...ws, managedBy: { id: 'k_app', name: 'softpipe' } }, 1, 3)).toBe(
      'Delete the workspace "shop"? Its 1 session is closed, its 3 keys are revoked, its profiles go to the trash. It was made by the app softpipe. Its name is free again.',
    );
  });
});
