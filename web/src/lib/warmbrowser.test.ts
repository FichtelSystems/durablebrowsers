import { describe, expect, it } from 'vitest';
import { mockClient } from './mock';

describe('the warm browser', () => {
  it('is on until the owner turns it off, and comes back on', async () => {
    const c = mockClient();
    expect((await c.daemon())?.warmBrowser).toBe(true);
    expect((await c.setWarmBrowser(false)).warmBrowser).toBe(false);
    expect((await c.daemon())?.warmBrowser).toBe(false);
    expect((await c.setWarmBrowser(true)).warmBrowser).toBe(true);
  });
});
