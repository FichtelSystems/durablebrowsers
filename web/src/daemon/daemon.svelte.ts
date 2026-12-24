import { HistoryClient, type Fetch } from './client.ts';
import { Door } from './door.ts';
import { Pictures } from './pictures.ts';
import { Sight } from './sight.ts';
import { LiveSocket, type Dial, type LinkState } from './socket.ts';
import type { Browser, Pointer, Project, Told, Update } from './types.ts';
import type { Shell } from './window.ts';

export type { LinkState };

/** The last place of an agent's pointer in one browser; `turn` counts the landings. */
export interface Landed extends Omit<Pointer, 'type' | 'id'> {
  turn: number;
}

/** What the page knows of the daemon, kept current by it. */
export class Daemon {
  link = $state<LinkState>('connecting');
  /** Whether the daemon ever said what is open. */
  known = $state(false);
  update = $state.raw<Update | null>(null);
  projects = $state.raw<ReadonlyMap<string, Project>>(new Map());
  browsers = $state.raw<ReadonlyMap<string, Browser>>(new Map());
  pointers = $state.raw<ReadonlyMap<string, Landed>>(new Map());
  readonly count = $derived(this.browsers.size);

  readonly shell: Shell;
  readonly history: HistoryClient;
  readonly pictures: Pictures;
  readonly sight: Sight;
  #socket: LiveSocket;

  constructor(shell: Shell, dial: Dial, fetch: Fetch) {
    const door = new Door(() => shell.daemon());
    this.shell = shell;
    this.history = new HistoryClient(door, fetch);
    this.pictures = new Pictures((id) => this.#socket.seen(id));
    this.sight = new Sight((browsers) => this.#socket.watch(browsers));
    this.#socket = new LiveSocket(door, dial, {
      told: (told) => this.#hear(told),
      picture: (frame) => void this.pictures.take(frame),
      state: (state) => (this.link = state),
    });
  }

  start(): void {
    this.#socket.start();
    this.shell.onUpdate((update) => (this.update = update));
    void this.shell.update().then(
      (update) => (this.update = update),
      () => {},
    );
  }

  #hear(told: Told): void {
    switch (told.type) {
      case 'state':
        this.projects = new Map(told.projects.map((project) => [project.id, project]));
        this.browsers = new Map(told.browsers.map((browser) => [browser.id, browser]));
        this.pointers = new Map([...this.pointers].filter(([id]) => this.browsers.has(id)));
        this.pictures.keepOnly(new Set(this.browsers.keys()));
        this.known = true;
        break;
      case 'project':
        this.projects = new Map(this.projects).set(told.project.id, told.project);
        break;
      case 'browser':
        this.browsers = new Map(this.browsers).set(told.browser.id, told.browser);
        break;
      case 'gone':
        this.browsers = without(this.browsers, told.id);
        this.pointers = without(this.pointers, told.id);
        this.pictures.forget(told.id);
        break;
      case 'pointer':
        this.pointers = new Map(this.pointers).set(told.id, { x: told.x, y: told.y, box: told.box, tool: told.tool, turn: (this.pointers.get(told.id)?.turn ?? 0) + 1 });
        return;
    }
  }
}

function without<T>(map: ReadonlyMap<string, T>, id: string): Map<string, T> {
  const left = new Map(map);
  left.delete(id);
  return left;
}
