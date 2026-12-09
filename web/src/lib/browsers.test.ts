import { describe, expect, it } from 'vitest';
import { ApiError } from './client';
import { mockClient } from './mock';
import { pinChoices, profilesText, runsOn, sessionBrowserText, versionWanted, whyKept } from './browsers';
import type { BrowserBuild, Profile } from './types';

const profile = (x: Partial<Profile> = {}): Profile => ({
  id: 'p_1', workspaceId: 'ws_1', name: 'shop', mode: 'full', createdAt: 100, lastUsedAt: 0, trashedAt: 0, heldBy: null, sizeBytes: 0, sites: [], ...x,
});
const build = (x: Partial<BrowserBuild> = {}): BrowserBuild => ({ version: '131.0.6778.85', path: 'x', sizeBytes: 1, profiles: [], live: [], ...x });

describe('what runs on what', () => {
  it('says it for a session, a pinned one with its pin', () => {
    expect(sessionBrowserText(null)).toBe('');
    expect(sessionBrowserText({ name: 'Chrome', version: '158.0.8127.108', pinned: false })).toBe('Chrome 158.0.8127.108');
    expect(sessionBrowserText({ name: 'Chrome for Testing', version: '131.0.6778.85', pinned: true })).toBe('Chrome for Testing 131.0.6778.85 · pinned');
  });

  it('says it for a profile: pinned, installed or the shared browser of a light one', () => {
    expect(runsOn(profile({ settings: { browser: '131.0.6778.85' } }), null)).toBe('Chrome for Testing 131.0.6778.85');
    expect(runsOn(profile(), null)).toBe('Installed Chrome');
    expect(runsOn(profile(), { installed: { name: 'Chrome', path: 'p', version: '158.0.8127.108' }, builds: [], platform: 'win64' })).toBe('Installed Chrome 158.0.8127.108');
    expect(runsOn(profile({ mode: 'light' }), null)).toContain('light profiles run in the shared browser');
  });

  it('offers the installed Chrome and each build, and keeps a pin whose build is gone', () => {
    expect(pinChoices([build()], profile()).map((c) => c.value)).toEqual(['', '131.0.6778.85']);
    const gone = pinChoices([], profile({ settings: { browser: '130.0.1.2' } }));
    expect(gone.map((c) => c.value)).toEqual(['', '130.0.1.2']);
    expect(gone[1].label).toContain('not installed');
  });
});

describe('a build that stays', () => {
  it('has no reason to stay when nothing runs on it', () => {
    expect(whyKept(build())).toBe('');
    expect(profilesText(build())).toBe('none');
  });

  it('names the profiles and the running browsers', () => {
    const b = build({ profiles: [{ id: 'p_1', name: 'gitlab', workspaceId: 'w', trashed: false }, { id: 'p_2', name: 'old', workspaceId: 'w', trashed: true }], live: ['s_1'] });
    expect(whyKept(b)).toBe('The profiles gitlab, old (in the trash) run on it: pin another browser first; and a browser runs on it now: close or hibernate its session first');
    expect(profilesText(b)).toBe('gitlab, old (trash)');
    expect(whyKept(build({ live: ['a', 'b'] }))).toBe('2 browsers run on it now: close or hibernate their sessions first');
  });
});

describe('the version asked for', () => {
  it('is a channel, a major or a full version', () => {
    for (const v of ['stable', 'beta', 'dev', 'canary', '131', '131.0.6778.85', ' stable ']) expect(versionWanted(v)).toBe(true);
    for (const v of ['', 'latest', '131.', '131.0', '131.0.6778', '1.2.3.4.5', '0131', '12345', 'Stable']) expect(versionWanted(v)).toBe(false);
  });
});

describe('the mock daemon', () => {
  it('has the installed Chrome and a build one profile pins, with a live session on it', async () => {
    const c = mockClient();
    const b = await c.browsers();
    expect(b.installed?.version).toBe('158.0.8127.108');
    expect(b.builds).toHaveLength(1);
    expect(b.builds[0].profiles.map((p) => p.name)).toEqual(['gitlab']);
    expect(b.builds[0].live).toEqual(['s_k3f9a2']);
    const s = (await c.state()).sessions;
    expect(s.find((x) => x.id === 's_k3f9a2')?.browser).toEqual({ name: 'Chrome for Testing', version: '131.0.6778.85', pinned: true });
    expect(s.find((x) => x.id === 's_b7m2q4')?.browser).toEqual({ name: 'Chrome', version: '158.0.8127.108', pinned: false });
    expect(s.find((x) => x.id === 's_p8d1w5')?.browser).toBeNull();
  });

  it('installs a build, says when it was there already, and refuses what it cannot find', async () => {
    const c = mockClient();
    const got = await c.installBrowser('stable');
    expect(got).toMatchObject({ fresh: true, build: { version: '158.0.8127.108' } });
    expect((await c.browsers()).builds.map((x) => x.version)).toEqual(['158.0.8127.108', '131.0.6778.85']);
    expect((await c.installBrowser('158')).fresh).toBe(false);
    await expect(c.installBrowser('nonsense')).rejects.toMatchObject({ status: 400, field: 'version' });
    await expect(c.installBrowser('99')).rejects.toMatchObject({ status: 404 });
  });

  it('refuses to remove a build a profile pins or a browser runs on, and removes a free one', async () => {
    const c = mockClient();
    await expect(c.removeBrowser('131.0.6778.85')).rejects.toBeInstanceOf(ApiError);
    await expect(c.removeBrowser('131.0.6778.85')).rejects.toMatchObject({ status: 409, code: 'in_use' });
    await c.installBrowser('stable');
    await c.removeBrowser('158.0.8127.108');
    expect((await c.browsers()).builds.map((x) => x.version)).toEqual(['131.0.6778.85']);
    await expect(c.removeBrowser('158.0.8127.108')).rejects.toMatchObject({ status: 404 });
  });

  it('pins and unpins a full profile, moves its live session, and refuses a light profile or a build that is not there', async () => {
    const c = mockClient();
    const docs = (await c.profiles('ws_dev')).find((p) => p.name === 'docs')!;
    const light = (await c.profiles('ws_dev')).find((p) => p.mode === 'light')!;
    await expect(c.pinProfile(docs.id, '999.0.0.1')).rejects.toMatchObject({ status: 400, field: 'settings.browser' });
    await expect(c.pinProfile(light.id, '131.0.6778.85')).rejects.toMatchObject({ status: 400, field: 'settings.browser' });
    expect((await c.pinProfile(docs.id, '131.0.6778.85')).settings?.browser).toBe('131.0.6778.85');
    expect((await c.browsers()).builds[0].profiles.map((p) => p.name).sort()).toEqual(['docs', 'gitlab']);
    expect((await c.pinProfile(docs.id, null)).settings?.browser).toBe('');
    const gitlab = (await c.profiles('ws_dev')).find((p) => p.name === 'gitlab')!;
    await c.pinProfile(gitlab.id, null);
    expect((await c.state()).sessions.find((x) => x.id === 's_k3f9a2')?.browser?.pinned).toBe(false);
    await c.removeBrowser('131.0.6778.85');
  });
});
