import type { Access } from './types.ts';

/** The way to the daemon that the socket and the history share: asked for once, and again when it ended. */
export class Door {
  #ask: () => Promise<Access>;
  #now: Promise<Access> | null = null;

  constructor(ask: () => Promise<Access>) {
    this.#ask = ask;
  }

  get(): Promise<Access> {
    if (!this.#now) {
      const asked = this.#ask();
      this.#now = asked;
      asked.catch(() => {
        if (this.#now === asked) this.#now = null;
      });
    }
    return this.#now;
  }

  /** `ended` opened nothing any more. Somebody else may have asked for the next one already. */
  async end(ended: Access): Promise<void> {
    const now = this.#now;
    if (now && (await now.catch(() => ended)) === ended && this.#now === now) this.#now = null;
  }
}
