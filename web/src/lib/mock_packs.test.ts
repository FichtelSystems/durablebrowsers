import { describe, expect, it } from 'vitest';
import { mockPacks } from './mock_packs';
import type { Workflow } from './types';

const saved = (name: string, site: string): Workflow => ({
  id: 'w_1', workspace: 'ws_dev', name, site, project: '', projectName: '', version: 1, steps: 1, params: [], createdAt: 0, updatedAt: 0,
});

describe('the fixtures’ site packs', () => {
  it('are the two the daemon ships, on until turned off, per workspace', async () => {
    const p = mockPacks(async () => []);
    const all = await p.of('ws_dev');
    expect(all.map((x) => [x.id, x.site, x.on])).toEqual([
      ['npm', 'www.npmjs.com', true],
      ['wikipedia', 'en.wikipedia.org', true],
    ]);
    expect(p.counts()).toEqual({ 'www.npmjs.com': 1, 'en.wikipedia.org': 1 });
    expect((await p.setOn('ws_dev', 'npm', false)).on).toBe(false);
    expect((await p.of('ws_dev', 'www.npmjs.com'))[0].on).toBe(false);
    expect((await p.of('ws_shop', 'www.npmjs.com'))[0].on).toBe(true);
    await expect(p.setOn('ws_dev', 'nothing', true)).rejects.toMatchObject({ status: 404 });
  });

  it('say which workflow a saved one of the same name takes the place of', async () => {
    const p = mockPacks(async () => [saved('Search', 'en.wikipedia.org')]);
    const [wiki] = await p.of('ws_dev', 'en.wikipedia.org');
    expect(wiki.workflows.map((w) => [w.name, w.saved])).toEqual([['search', true]]);
    const [npm] = await p.of('ws_dev', 'www.npmjs.com');
    expect(npm.workflows.every((w) => !w.saved)).toBe(true);
    // A secret is named by a parameter, never kept.
    expect(JSON.stringify(npm)).not.toContain('"secret":');
  });
});
