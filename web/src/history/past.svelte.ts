import type { HistoryClient, HistoryFilter } from '../daemon/client.ts';
import type { Past } from '../daemon/types.ts';
import { day } from '../kit/time.ts';

export interface Day {
  name: string;
  sessions: Past[];
}

/** The sessions that were found, page after page, the newest first. */
export class PastList {
  sessions = $state.raw<Past[]>([]);
  state = $state<'loading' | 'ready' | 'failed'>('loading');
  more = $state(false);
  readonly days = $derived(byDay(this.sessions, Date.now()));
  #client: HistoryClient;
  #filter: HistoryFilter = {};
  #next: string | null = null;
  #asked = 0;
  #reading = false;

  constructor(client: HistoryClient) {
    this.#client = client;
  }

  /** Begins anew; what was found before stays until the answer comes. */
  open(filter: HistoryFilter): Promise<void> {
    this.#filter = filter;
    return this.#read(null);
  }

  /** The page after the last; asked twice, it reads once. */
  async further(): Promise<void> {
    if (this.#reading || this.#next === null) return;
    await this.#read(this.#next);
  }

  async #read(before: string | null): Promise<void> {
    const asked = ++this.#asked;
    this.#reading = true;
    this.state = 'loading';
    try {
      const page = await this.#client.sessions({ ...this.#filter, before });
      if (asked !== this.#asked) return;
      const had = before === null ? [] : this.sessions;
      const known = new Set(had.map((session) => session.id));
      this.sessions = [...had, ...page.sessions.filter((session) => !known.has(session.id))];
      this.#next = page.next;
      this.more = page.next !== null;
      this.state = 'ready';
    } catch {
      if (asked === this.#asked) this.state = 'failed';
    } finally {
      if (asked === this.#asked) this.#reading = false;
    }
  }
}

export function byDay(sessions: Past[], now: number): Day[] {
  const days: Day[] = [];
  for (const session of sessions) {
    const name = day(session.opened, now);
    const last = days.at(-1);
    if (last?.name === name) last.sessions.push(session);
    else days.push({ name, sessions: [session] });
  }
  return days;
}
