import { describe, expect, it } from 'vitest';
import { actions, byUse, cloneName, cookiesBySite, expiryText, heldText, modeChange, sitesText, sizeText, standing } from './profiles';
import type { Profile, ProfileCookie, Session } from './types';

const profile = (x: Partial<Profile> = {}): Profile => ({
  id: 'p_1', workspaceId: 'ws_1', name: 'shop', mode: 'full', createdAt: 100, lastUsedAt: 0, trashedAt: 0, heldBy: null, sizeBytes: 0, sites: [], ...x,
});
const session = (id: string, state: Session['state']): Session => ({
  id, workspaceId: 'ws_1', name: '', profile: 'shop', forkOf: '', kind: 'browser', state, reason: '', client: 'c', keyId: '', project: null, agent: '', url: '', title: '', createdAt: 0, lastUsedAt: 0, lastAction: '',
});
const held = (id: string) => ({ session: id, client: 'worker-1', agent: '', lastUsedAt: 0 });

describe('sizes', () => {
  it('are written to a tenth, in whole numbers where that reads better', () => {
    expect(sizeText(0)).toBe('0 B');
    expect(sizeText(1023)).toBe('1023 B');
    expect(sizeText(1024)).toBe('1 KB');
    expect(sizeText(1536)).toBe('1.5 KB');
    expect(sizeText(120 * 1024 * 1024)).toBe('120 MB');
    expect(sizeText(2.5 * 1024 ** 3)).toBe('2.5 GB');
  });
});

describe('sites', () => {
  it('show the first three and count the rest', () => {
    expect(sitesText([])).toBe('none');
    expect(sitesText(['a.test', 'b.test'])).toBe('a.test, b.test');
    expect(sitesText(['a', 'b', 'c', 'd', 'e'])).toBe('a, b, c and 2 more');
  });
});

describe('the list', () => {
  it('puts the newest use first, a never used profile by its creation', () => {
    const list = byUse([profile({ id: 'a', name: 'a', createdAt: 10, lastUsedAt: 50 }), profile({ id: 'b', name: 'b', createdAt: 90 }), profile({ id: 'c', name: 'c', createdAt: 90 })]);
    expect(list.map((p) => p.id)).toEqual(['b', 'c', 'a']);
  });
});

describe('what may be done', () => {
  it('lets a free profile be changed and shows no cookies', () => {
    expect(actions(profile(), [])).toEqual({ open: 'open', cookies: false, export: false, clone: true, reset: true, remove: true });
  });

  it('keeps a profile that a live session holds from being cloned, reset or deleted', () => {
    const p = profile({ heldBy: held('s_1') });
    expect(actions(p, [session('s_1', 'live')])).toEqual({ open: 'show', cookies: true, export: true, clone: false, reset: false, remove: false });
    expect(actions(p, [session('s_1', 'starting')]).reset).toBe(false);
  });

  it('treats a session that sleeps as no browser: the profile may be changed, but its cookies are not read', () => {
    const p = profile({ heldBy: held('s_1') });
    const a = actions(p, [session('s_1', 'hibernated')]);
    expect(a).toEqual({ open: 'open', cookies: false, export: false, clone: true, reset: true, remove: true });
    expect(heldText(p, [session('s_1', 'hibernated')])).toBe('asleep, worker-1');
  });

  it('takes a holder whose session is not in the list for a running one', () => {
    expect(standing(profile({ heldBy: held('s_9') }), []).running).toBe(true);
  });

  it('allows nothing on a profile in the trash', () => {
    expect(actions(profile({ trashedAt: 5 }), [])).toEqual({ open: 'open', cookies: false, export: false, clone: false, reset: false, remove: false });
  });

  it('says who holds a profile', () => {
    expect(heldText(profile(), [])).toBe('free');
    expect(heldText(profile({ heldBy: held('s_1') }), [session('s_1', 'live')])).toBe('worker-1');
  });
});

describe('a clone', () => {
  it('starts with a name no profile has', () => {
    expect(cloneName('shop', ['shop'])).toBe('shop copy');
    expect(cloneName('shop', ['shop', 'shop copy'])).toBe('shop copy 2');
    expect(cloneName('shop', ['shop copy', 'shop copy 2'])).toBe('shop copy 3');
  });
});

describe('cookies', () => {
  const c = (domain: string, name: string, expires = -1): ProfileCookie => ({ name, domain, path: '/', expires, secure: true, httpOnly: false, sameSite: 'Lax' });

  it('are grouped by site without the leading dot, sites in order', () => {
    const groups = cookiesBySite([c('.shop.test', 'a'), c('git.test', 'b'), c('shop.test', 'c')]);
    expect(groups.map((g) => [g.site, g.cookies.map((x) => x.name)])).toEqual([['git.test', ['b']], ['shop.test', ['a', 'c']]]);
  });

  it('show how long they last', () => {
    const now = Date.UTC(2026, 11, 1);
    expect(expiryText(c('a', 'x', -1), now)).toBe('session');
    expect(expiryText(c('a', 'x', now / 1000 + 10 * 86400), now)).toBe('10 d');
    expect(expiryText(c('a', 'x', now / 1000 - 5), now)).toBe('expired');
  });
});

describe('the mode', () => {
  it('offers the other mode and says what light does not keep', () => {
    const full = modeChange(profile(), []);
    expect(full.to).toBe('light');
    expect(full.label).toBe('Make light');
    expect(full.ask).toContain('Not kept: service workers, the cache, permissions');
    expect(full.ask).not.toContain('put to sleep');
    expect(modeChange(profile({ mode: 'light' }), []).to).toBe('full');
  });

  it('says that a running session is put to sleep', () => {
    const p = profile({ heldBy: held('s_1') });
    expect(modeChange(p, [session('s_1', 'live')]).ask).toContain('put to sleep now');
  });
});
