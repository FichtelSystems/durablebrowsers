
export interface Urls {
  create(b: Blob): string;
  revoke(u: string): void;
}

export class PictureCache {
  private ready = new Map<string, string>();
  private reading = new Map<string, Promise<string>>();
  private gen = 0;

  constructor(
    private fetch: (address: string) => Promise<Blob>,
    private urls: Urls = { create: (b) => URL.createObjectURL(b), revoke: (u) => URL.revokeObjectURL(u) },
    private max = 80,
  ) {}

  peek(address: string): string | undefined {
    const u = this.ready.get(address);
    if (u !== undefined) {
      this.ready.delete(address);
      this.ready.set(address, u);
    }
    return u;
  }

  get(address: string): Promise<string> {
    const have = this.peek(address);
    if (have !== undefined) return Promise.resolve(have);
    let p = this.reading.get(address);
    if (!p) {
      const gen = this.gen;
      p = this.fetch(address).then(
        (b) => {
          if (gen !== this.gen) throw new Error('the cache was cleared');
          this.reading.delete(address);
          const u = this.urls.create(b);
          this.ready.set(address, u);
          this.trim();
          return u;
        },
        (e) => {
          if (gen === this.gen) this.reading.delete(address);
          throw e;
        },
      );
      this.reading.set(address, p);
    }
    return p;
  }

  prefetch(addresses: string[]) {
    for (const a of addresses) this.get(a).catch(() => {});
  }

  get size() {
    return this.ready.size;
  }

  private trim() {
    for (const [a, u] of this.ready) {
      if (this.ready.size <= this.max) break;
      this.ready.delete(a);
      this.urls.revoke(u);
    }
  }

  clear() {
    this.gen++;
    for (const u of this.ready.values()) this.urls.revoke(u);
    this.ready.clear();
    this.reading.clear();
  }
}
