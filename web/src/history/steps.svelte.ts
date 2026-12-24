import type { HistoryClient } from '../daemon/client.ts';
import type { Past, Step } from '../daemon/types.ts';

const PAGE = 100;

/** The steps of one session, in order, growing at the end while it is open. */
export class SessionSteps {
  session = $state.raw<Past | null>(null);
  steps = $state.raw<Step[]>([]);
  state = $state<'loading' | 'ready' | 'failed'>('loading');
  #client: HistoryClient;
  #id: string;
  #ended = false;
  #reading = false;
  /** The newest step told of while older ones were still read. */
  #ahead: Step | null = null;

  constructor(client: HistoryClient, id: string) {
    this.#client = client;
    this.#id = id;
  }

  /** `tail`: only its last steps; else all, page after page. */
  load(tail: boolean): Promise<void> {
    this.state = 'loading';
    return this.#read(async () => {
      const first = await this.#client.steps(this.#id);
      if (this.#ended) return;
      this.session = first.session;
      if (tail && first.next !== null) return this.#from(Math.max(1, first.session.steps - PAGE + 1));
      this.#add(first.steps);
      if (first.next !== null) await this.#from(first.next);
    });
  }

  /** What the live view told of this session's last step. */
  grew(step: Step): void {
    if (this.#reading) {
      this.#ahead = step;
      return;
    }
    const last = this.steps.at(-1)?.n ?? 0;
    if (step.n === last + 1) this.#add([step]);
    else if (step.n > last) void this.#read(() => this.#from(last + 1));
  }

  end(): void {
    this.#ended = true;
  }

  async #from(n: number): Promise<void> {
    for (let next: number | null = n; next !== null && !this.#ended; ) {
      const page = await this.#client.steps(this.#id, next);
      if (this.#ended) return;
      this.session = page.session;
      this.#add(page.steps);
      this.state = 'ready';
      next = page.next;
    }
  }

  #add(more: Step[]): void {
    const last = this.steps.at(-1)?.n ?? 0;
    const fresh = more.filter((step) => step.n > last);
    if (fresh.length > 0) this.steps = [...this.steps, ...fresh];
  }

  async #read(work: () => Promise<void>): Promise<void> {
    this.#reading = true;
    let done = true;
    await work().catch(() => (done = false));
    this.#reading = false;
    if (this.#ended) return;
    this.state = done || this.steps.length > 0 ? 'ready' : 'failed';
    const ahead = this.#ahead;
    this.#ahead = null;
    if (ahead && done) this.grew(ahead);
  }
}
