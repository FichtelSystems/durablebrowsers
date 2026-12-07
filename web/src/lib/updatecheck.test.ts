import { describe, expect, it } from 'vitest';
import { mockClient } from './mock';

describe('the check for a newer release', () => {
  it('is off until the owner turns it on, and shows a release only while on', async () => {
    const c = mockClient();
    const first = await c.daemon();
    expect(first?.updateCheck).toBe(false);
    expect(first?.latest).toBeUndefined();
    const on = await c.setUpdateCheck(true);
    expect(on.updateCheck).toBe(true);
    expect(on.latest?.version).toBe('99.0.0');
    expect((await c.setUpdateCheck(false)).latest).toBeUndefined();
  });
});
