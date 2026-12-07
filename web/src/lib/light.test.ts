import { describe, expect, it } from 'vitest';
import { ApiError } from './client';
import { mockClient } from './mock';
import { draftOf, fieldError, isSet, settingsPatch } from './settings';
import { lightWhy, lightWords } from './view';

describe('a light session', () => {
  it('says what it leaves out', () => {
    expect(lightWords(null)).toBe('');
    expect(lightWords(undefined)).toBe('');
    expect(lightWords({ images: false, media: false, fonts: false, block: [] })).toBe('');
    expect(lightWords({ images: true, media: false, fonts: true, block: [] })).toBe('images, fonts');
    expect(lightWords({ images: true, media: true, fonts: true, block: ['a.example'] })).toBe('images, media, fonts, 1 host');
    expect(lightWords({ images: false, media: false, fonts: false, block: ['a.example', 'b.example'] })).toBe('2 hosts');
  });

  it('says why the picture lacks them', () => {
    expect(lightWhy(null)).toBe('');
    expect(lightWhy({ images: true, media: false, fonts: false, block: [] })).toContain('images are left out');
  });
});

describe('the light pages settings', () => {
  it('send a flag as a boolean and the hosts as a list', async () => {
    const { settings } = await mockClient().workspace('ws_dev');
    const draft = { ...draftOf(settings), 'light.images': 'true', 'light.block': ' *.ads.example, cdn.example:8000-8999 ,' };
    expect(settingsPatch(settings, draft)).toEqual({ light: { images: true, block: ['*.ads.example', 'cdn.example:8000-8999'] } });
  });

  it('read back what was saved, and refuse a wrong host at its field', async () => {
    const c = mockClient();
    const saved = await c.patchSettings('ws_dev', { light: { fonts: true, block: ['x.example'] } });
    expect(saved.settings.light).toEqual({ images: false, media: false, fonts: true, block: ['x.example'] });
    expect(isSet(saved.set, 'light.fonts')).toBe(true);
    const bad = await c.patchSettings('ws_dev', { light: { block: ['not a host'] } }).catch((e) => e);
    expect(bad).toBeInstanceOf(ApiError);
    expect(fieldError(bad)).toEqual({ path: 'light.block', message: expect.stringContaining('host patterns') });
  });
});
