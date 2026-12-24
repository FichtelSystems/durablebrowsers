import type { Door } from './door.ts';
import type { PastPage, StepPage, UsedProject } from './types.ts';

export type Fetch = (url: string, init: { headers: Record<string, string> }) => Promise<Response>;

/** A picture never changes, so it is kept; so many of them, the ones used last. */
const KEPT = 80;

export interface HistoryFilter {
  project?: string | null;
  find?: string;
  before?: string | null;
}

/** Reads the History. */
export class HistoryClient {
  #door: Door;
  #fetch: Fetch;
  #pictures = new Map<string, Promise<Blob>>();

  constructor(door: Door, fetch: Fetch) {
    this.#door = door;
    this.#fetch = fetch;
  }

  sessions({ project, find, before }: HistoryFilter): Promise<PastPage> {
    const query = new URLSearchParams();
    if (project) query.set('project', project);
    if (find) query.set('find', find);
    if (before) query.set('before', before);
    return this.#json(`/view/history${query.size ? `?${query}` : ''}`);
  }

  steps(id: string, from = 0): Promise<StepPage> {
    return this.#json(`/view/history/${encodeURIComponent(id)}${from ? `?from=${from}` : ''}`);
  }

  async projects(): Promise<UsedProject[]> {
    return (await this.#json<{ projects: UsedProject[] }>('/view/projects')).projects;
  }

  picture(id: string): Promise<Blob> {
    const had = this.#pictures.get(id);
    this.#pictures.delete(id);
    const picture = had ?? this.#get(`/view/pictures/${encodeURIComponent(id)}`).then((answer) => answer.blob());
    this.#pictures.set(id, picture);
    if (!had) picture.catch(() => this.#pictures.delete(id));
    for (const old of this.#pictures.keys()) {
      if (this.#pictures.size <= KEPT) break;
      this.#pictures.delete(old);
    }
    return picture;
  }

  async #json<T>(path: string): Promise<T> {
    return (await this.#get(path)).json() as Promise<T>;
  }

  async #get(path: string, again = true): Promise<Response> {
    const access = await this.#door.get();
    const answer = await this.#fetch(access.url + path, { headers: { Authorization: `Bearer ${access.token}` } });
    if (answer.status === 401 && again) {
      await this.#door.end(access);
      return this.#get(path, false);
    }
    if (!answer.ok) throw new Error(`${answer.status} for ${path.split('?')[0]}`);
    return answer;
  }
}
