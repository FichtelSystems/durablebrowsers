import { describe, expect, it } from 'vitest';
import { PictureCache } from './pictures';

function setup(max = 3) {
  const reads: string[] = [];
  const made: string[] = [];
  const revoked: string[] = [];
  let fail = new Set<string>();
  const cache = new PictureCache(
    async (a) => {
      reads.push(a);
      if (fail.has(a)) throw new Error('404 ' + a);
      return new Blob([a]);
    },
    { create: () => (made.push('u' + made.length), made.at(-1)!), revoke: (u) => void revoked.push(u) },
    max,
  );
  return { cache, reads, made, revoked, failing: (...a: string[]) => (fail = new Set(a)) };
}

describe('the picture cache', () => {
  it('reads a picture once however many ask at once, and then not again', async () => {
    const { cache, reads } = setup();
    const [a, b] = await Promise.all([cache.get('/a'), cache.get('/a')]);
    expect(a).toBe(b);
    expect(await cache.get('/a')).toBe(a);
    expect(reads).toEqual(['/a']);
    expect(cache.peek('/a')).toBe(a);
    expect(cache.peek('/b')).toBeUndefined();
  });

  it('drops the least recently used past its size and revokes its URL', async () => {
    const { cache, revoked } = setup(3);
    const u: Record<string, string> = {};
    for (const a of ['/1', '/2', '/3']) u[a] = await cache.get(a);
    cache.peek('/1');
    u['/4'] = await cache.get('/4');
    expect(cache.size).toBe(3);
    expect(revoked).toEqual([u['/2']]);
    expect(cache.peek('/2')).toBeUndefined();
    expect(cache.peek('/1')).toBe(u['/1']);
  });

  it('does not keep a failure: the next ask reads again', async () => {
    const { cache, reads, failing } = setup();
    failing('/x');
    await expect(cache.get('/x')).rejects.toThrow('404');
    failing();
    await expect(cache.get('/x')).resolves.toBeTruthy();
    expect(reads).toEqual(['/x', '/x']);
  });

  it('reads ahead without failing the caller', async () => {
    const { cache, failing } = setup();
    failing('/bad');
    cache.prefetch(['/ok', '/bad']);
    await new Promise((r) => setTimeout(r, 0));
    expect(cache.peek('/ok')).toBeTruthy();
    expect(cache.peek('/bad')).toBeUndefined();
  });

  it('revokes everything on clear, and drops a read that ends after it', async () => {
    const { cache, revoked } = setup();
    const a = await cache.get('/a');
    const late = cache.get('/late');
    cache.clear();
    expect(revoked).toEqual([a]);
    expect(cache.size).toBe(0);
    await expect(late).rejects.toThrow('cleared');
    expect(cache.size).toBe(0);
  });
});
