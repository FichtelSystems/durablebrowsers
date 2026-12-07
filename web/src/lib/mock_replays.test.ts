import { describe, expect, it } from 'vitest';
import { mockReplays } from './mock_replays';
import { buildTimeline, outlinesFor, slotAt } from './replay';

const base = { replaySteps: async () => ({ steps: [{ n: 1, tool: 'browser_navigate', args: '', elements: [], urlBefore: '', urlAfter: 'https://git.example/', at: 5, failed: false }], more: false }) };

describe('the fixtures’ replays', () => {
  it('have a replay of twenty steps with pictures that read, a clip, outlines and a held step', async () => {
    const c = mockReplays('ws_dev', base);
    const { replay, steps } = await c.replay('s_b7m2q4');
    expect(steps).toHaveLength(20);
    expect(replay.steps).toBe(20);
    const tl = buildTimeline(steps);
    expect(tl.total).toBeGreaterThan(20_000);
    expect(steps.filter((s) => s.clip.length > 0).length).toBeGreaterThanOrEqual(2);
    expect(steps.some((s) => s.held)).toBe(true);
    expect(steps.some((s) => s.failed)).toBe(true);
    const outlined = steps.filter((s, i) => outlinesFor(s, slotAt(tl, tl.starts[i])).length > 0);
    expect(outlined.length).toBeGreaterThan(10);
    const addresses = [...new Set(steps.flatMap((s) => [s.before, s.after, ...s.clip]).filter(Boolean))];
    expect(addresses.length).toBeGreaterThan(30);
    for (const a of addresses.slice(0, 10)) {
      const b = await c.replayPicture(a);
      expect(b.type).toBe('image/svg+xml');
      expect(await b.text()).toContain('<svg');
    }
    await expect(c.replayPicture('/api/v1/state')).rejects.toMatchObject({ status: 400 });
  });

  it('lists, keeps, names and deletes a replay, and exports one that imports as a replay of its own', async () => {
    const c = mockReplays('ws_dev', base);
    expect((await c.replays('ws_dev')).map((r) => r.session).sort()).toEqual(['s_b7m2q4', 's_k3f9a2']);
    expect(await c.replays('ws_shop')).toEqual([]);
    const named = await c.patchReplay('s_b7m2q4', { name: 'checkout', saved: true });
    expect(named).toMatchObject({ name: 'checkout' });
    expect(named.savedAt).toBeGreaterThan(0);
    await expect(c.patchReplay('s_b7m2q4', {})).rejects.toMatchObject({ status: 400 });
    await expect(c.patchReplay('s_b7m2q4', { name: ' x' })).rejects.toMatchObject({ code: 'bad_field' });

    const made = await c.importReplay('ws_dev', await c.exportReplay('s_b7m2q4'));
    expect(made.session).toMatch(/^r_/);
    expect(made).toMatchObject({ name: 'checkout', workspace: 'ws_dev', steps: 20 });
    const copy = await c.replay(made.session);
    expect(copy.steps[1].before).toContain(`/sessions/${made.session}/`);
    expect((await c.replayPicture(copy.steps[1].before)).size).toBeGreaterThan(0);

    await c.deleteReplay('s_b7m2q4');
    await expect(c.replay('s_b7m2q4')).rejects.toMatchObject({ status: 404 });
    await expect(c.importReplay('ws_dev', new Blob(['MZ nope']))).rejects.toMatchObject({ status: 400, code: 'bad_file' });
  });
});
