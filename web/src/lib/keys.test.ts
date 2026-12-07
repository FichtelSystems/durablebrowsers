import { describe, expect, it } from 'vitest';
import { accessText, appKeys, choiceOf, endAt, endsText, graceText, limitsText, localInput, managedWorkspaces, noEnd, revokeWords, toolSetOf, toolsText } from './keys';
import { mockClient } from './mock';

describe('app keys on the fixtures', () => {
  it('lists an app key with its workspaces, and a revoke removes it and frees them', async () => {
    const client = mockClient();
    let state = await client.state();
    const softpipe = appKeys(state).find((k) => k.name === 'softpipe')!;
    expect(softpipe.kind).toBe('app');
    expect(managedWorkspaces(state, softpipe.id).map((w) => w.name)).toEqual(['softpipe-112', 'softpipe-113']);
    // The workspace keys never show among the app keys.
    expect(appKeys(state).every((k) => k.workspaceId === '')).toBe(true);

    await client.revokeKey(softpipe.id);
    state = await client.state();
    expect(appKeys(state).map((k) => k.name)).not.toContain('softpipe');
    expect(state.workspaces.filter((w) => w.name.startsWith('softpipe-')).every((w) => w.managedBy === null)).toBe(true);
    expect(state.keys.some((k) => k.workspaceId === 'ws_p112')).toBe(true);
  });

  it('makes an app key with the limits given and the defaults for the rest', async () => {
    const client = mockClient();
    const made = await client.createAppKey('ci', { maxLive: 2 });
    expect(made.secret).toMatch(/^dbk_/);
    expect(made.key.limits).toEqual({ maxWorkspaces: 20, maxSessions: 30, maxLive: 2 });
    expect(made.key.tools).toBe('full');
    expect(appKeys(await client.state()).map((k) => k.name)).toContain('ci');
    // The secret is in the answer only, never in the state.
    expect(JSON.stringify(await client.state())).not.toContain(made.secret);
  });
});

describe('the words of the Keys view', () => {
  it('says what stays with the owner before a revoke', async () => {
    const state = await mockClient().state();
    const key = appKeys(state).find((k) => k.name === 'softpipe')!;
    const words = revokeWords(key, managedWorkspaces(state, key.id));
    expect(words).toContain('softpipe-112, softpipe-113');
    expect(words).toContain('stay with you, with their keys and sessions');
    expect(revokeWords(key, [])).toContain('manages no workspace');
  });

  it('writes limits and tool sets for a table', () => {
    expect(limitsText({ maxWorkspaces: 5, maxSessions: 0, maxLive: 2 })).toBe('5 workspaces, no cap sessions, 2 live');
    expect(limitsText(null)).toBe('-');
    expect(toolsText(['a', 'b'])).toBe('a, b');
    expect(toolsText('core')).toBe('core');
  });

  it('says a key role and when it ends', () => {
    expect(accessText({ role: 'view', tools: 'core' })).toBe('view only');
    expect(accessText({ role: 'control', tools: ['a', 'b'] })).toBe('a, b');
    const now = 1_000_000_000;
    expect(endsText(0, now)).toBe('never');
    expect(endsText(now - 1, now)).toBe('ended');
    expect(endsText(now + 90_000, now)).toBe('in 1 min');
    expect(endsText(now + 5 * 3600_000, now)).toBe('in 5 h');
    expect(endsText(now + 3 * 86400_000, now)).toBe('in 3 d');
  });
});

describe('choosing a tool set and an end', () => {
  const now = Date.UTC(2026, 0, 1);

  it('turns a tool choice into a set, and refuses an empty list', () => {
    expect(toolSetOf({ kind: 'core', picked: ['x'] })).toEqual({ tools: 'core' });
    expect(toolSetOf({ kind: 'list', picked: ['browser_click'] })).toEqual({ tools: ['browser_click'] });
    expect(toolSetOf({ kind: 'list', picked: [] })).toHaveProperty('error');
    expect(choiceOf(['a'])).toEqual({ kind: 'list', picked: ['a'] });
    expect(choiceOf('full')).toEqual({ kind: 'full', picked: [] });
  });

  it('turns an end into Unix milliseconds: none, a span, or a date', () => {
    expect(endAt(noEnd(), now)).toEqual({ at: 0 });
    expect(endAt({ ...noEnd(), mode: 'span', amount: '2', unit: 'h' }, now)).toEqual({ at: now + 7_200_000 });
    expect(endAt({ ...noEnd(), mode: 'span', amount: '1', unit: 'd' }, now)).toEqual({ at: now + 86_400_000 });
    expect(endAt({ ...noEnd(), mode: 'span', amount: '0' }, now)).toHaveProperty('error');
    expect(endAt({ ...noEnd(), mode: 'span', amount: '1.5' }, now)).toHaveProperty('error');
    expect(endAt({ ...noEnd(), mode: 'date', date: '' }, now)).toHaveProperty('error');
    expect(endAt({ ...noEnd(), mode: 'date', date: '2000-01-01T00:00' }, now)).toHaveProperty('error');
    const at = Date.now() + 86_400_000;
    expect(endAt({ ...noEnd(), mode: 'date', date: localInput(at) })).toEqual({ at: Math.floor(at / 60_000) * 60_000 });
  });

  it('says while an old secret still works', () => {
    expect(graceText(0, now)).toBe('');
    expect(graceText(now - 1, now)).toBe('');
    expect(graceText(now + 600_000, now)).toBe('old secret works in 10 min');
  });
});

describe('changing and rotating a key on the fixtures', () => {
  it('changes the tools and the end, and a view key takes no tool set', async () => {
    const client = mockClient();
    const at = Date.now() + 86_400_000;
    const key = await client.patchKey('k_claude', { tools: ['browser_click'], expiresAt: at });
    expect(key.tools).toEqual(['browser_click']);
    expect(key.expiresAt).toBe(at);
    expect((await client.patchKey('k_claude', { expiresAt: 0 })).expiresAt).toBe(0);
    await expect(client.patchKey('k_reader', { tools: 'full' })).rejects.toThrow();
    await expect(client.createKey('ws_dev', 'v', 'core', { role: 'view' })).rejects.toThrow();
  });

  it('rotates with a grace and shows the new secret only in the answer', async () => {
    const client = mockClient();
    const out = await client.rotateKey('k_claude', '30m');
    expect(out.secret).toMatch(/^dbk_claude_/);
    expect(out.key.oldSecretUntil).toBeGreaterThan(Date.now());
    expect((await client.rotateKey('k_claude', '0s')).key.oldSecretUntil).toBe(0);
    await expect(client.rotateKey('k_claude', 'never')).rejects.toThrow();
    expect(JSON.stringify(await client.state())).not.toContain(out.secret);
  });
});
