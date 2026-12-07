import { describe, expect, it } from 'vitest';
import { ApiError, httpClient, type Net } from './client';
import { mockClient } from './mock';
import { draftOf, fieldError, isEmpty, isSet, settingsPatch } from './settings';

const client = () => mockClient();

describe('a settings patch', () => {
  it('is empty when nothing changed', async () => {
    const { settings } = await client().workspace('ws_dev');
    expect(isEmpty(settingsPatch(settings, draftOf(settings)))).toBe(true);
  });

  it('carries only the changed members, nested as the settings are', async () => {
    const { settings } = await client().workspace('ws_dev');
    const draft = { ...draftOf(settings), 'limits.maxLive': '3', 'retention.hibernatedClose': '14d' };
    expect(settingsPatch(settings, draft)).toEqual({ limits: { maxLive: 3 }, retention: { hibernatedClose: '14d' } });
  });

  it('puts a null for each field that is reset, and nothing else for it', async () => {
    const { settings } = await client().workspace('ws_dev');
    const draft = { ...draftOf(settings), 'limits.maxLive': '3', motion: 'off' };
    expect(settingsPatch(settings, draft, new Set(['motion', 'retention.diskQuota']))).toEqual({
      limits: { maxLive: 3 },
      motion: null,
      retention: { diskQuota: null },
    });
  });

  it('sends text that is no number as it is, for the daemon to refuse', async () => {
    const { settings } = await client().workspace('ws_dev');
    const draft = { ...draftOf(settings), 'limits.maxLive': '3x' };
    expect(settingsPatch(settings, draft)).toEqual({ limits: { maxLive: '3x' } });
  });

  it('is what the daemon takes: saved, then read back, and reset to the default', async () => {
    const c = client();
    const { settings } = await c.workspace('ws_dev');
    const saved = await c.patchSettings('ws_dev', settingsPatch(settings, { ...draftOf(settings), 'retention.trashPurge': '1d' }));
    expect(saved.settings.retention.trashPurge).toBe('1d');
    expect(saved.settings.retention.hibernatedClose).toBe('7d');
    const back = await c.patchSettings('ws_dev', settingsPatch(saved.settings, draftOf(saved.settings), new Set(['retention.trashPurge'])));
    expect(back.settings.retention.trashPurge).toBe('7d');
  });
});

describe('a refused field', () => {
  it('shows at its field, with the daemon’s words and without the path', async () => {
    const c = client();
    const err = await c.patchSettings('ws_dev', { limits: { maxLive: 'many' } }).catch((e) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(fieldError(err)).toEqual({ path: 'limits.maxLive', message: 'a whole number from 0 to 1000' });
  });

  it('changes nothing when one member of the patch is refused', async () => {
    const c = client();
    await c.patchSettings('ws_dev', { motion: 'off', retention: { trashPurge: 'soon' } }).catch(() => {});
    expect((await c.workspace('ws_dev')).settings.motion).toBe('page');
  });

  it('is read from the real answer: code, message and field', async () => {
    const body = { error: { code: 'bad_field', message: 'settings.retention.diskQuota: a size such as "500MB", "2GB", or "none"', field: 'settings.retention.diskQuota' } };
    const n: Net = {
      origin: 'http://127.0.0.1:4331',
      keys: { load: async () => null, save: async () => {}, clear: async () => {} },
      socket: () => {
        throw new Error('no socket');
      },
      fetch: async () => new Response(JSON.stringify(body), { status: 400 }),
    };
    const err = await httpClient(n)
      .patchSettings('ws_dev', { retention: { diskQuota: 'lots' } })
      .catch((e) => e);
    expect(err).toMatchObject({ status: 400, code: 'bad_field', field: 'settings.retention.diskQuota' });
    expect(fieldError(err)).toEqual({ path: 'retention.diskQuota', message: 'a size such as "500MB", "2GB", or "none"' });
  });

  it('is no field error when it is another error or a setting the form has no field for', () => {
    expect(fieldError({ code: 'not_found', message: 'no such workspace' })).toBeNull();
    expect(fieldError({ code: 'bad_field', message: 'settings.devices: x', field: 'settings.devices' })).toBeNull();
  });
});

describe('which values are set', () => {
  it('follows the stored settings, and a reset takes the member out', async () => {
    const c = client();
    const fresh = await c.workspace('ws_dev');
    expect(isSet(fresh.set, 'motion')).toBe(false);
    expect(fresh.defaults.motion).toBe('page');
    const saved = await c.patchSettings('ws_dev', { motion: 'off', limits: { maxLive: 3 } });
    expect(isSet(saved.set, 'motion')).toBe(true);
    expect(isSet(saved.set, 'limits.maxLive')).toBe(true);
    expect(isSet(saved.set, 'limits.maxSessions')).toBe(false);
    const back = await c.patchSettings('ws_dev', { motion: null });
    expect(isSet(back.set, 'motion')).toBe(false);
    expect(isSet(back.set, 'limits.maxLive')).toBe(true);
  });
});
