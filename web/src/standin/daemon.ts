import { writeFrame } from '../daemon/frame.ts';
import type { Wire } from '../daemon/socket.ts';
import type { Asked, Told, UsedProject } from '../daemon/types.ts';
import { Actor, type Stage } from './actor.ts';
import { pastOf, threeWeeks, type Kept } from './past.ts';
import { PROJECTS, FORMER } from './projects.ts';
import { shoot, SITES, type Scene, type SiteName } from './sites/index.ts';

/** Which site each browser shows, in the order they opened, and in which project. */
const CAST: [SiteName, number, number][] = [
  ['shop', 0, 0], ['shop', 2, 0], ['orders', 0, 0], ['board', 0, 1], ['board', 2, 1], ['forge', 1, 1], ['docs', 0, 2],
  ['phone', 0, 3], ['docs', 1, 2], ['shop', 1, 0], ['board', 1, 1], ['phone', 1, 3], ['forge', 0, 2], ['orders', 1, 0],
];

interface Line {
  wire: Wire;
  watched: Map<string, number>;
  /** Pictures sent and not seen yet, and whether a newer one waits. */
  sent: Map<string, boolean>;
}

/** Plays the daemon inside the page: agents that work, a socket and a history. */
export class PlayedDaemon implements Stage {
  #actors = new Map<string, Actor>();
  #lines = new Set<Line>();
  #past: Kept[] = threeWeeks(Date.now());
  #opened = 0;
  #still: boolean;
  version = '2.0.0';

  constructor(count: number, changes: boolean, still: boolean) {
    this.#still = still;
    for (let at = 0; at < count; at++) this.#open(4 + ((at * 5) % 13));
    if (changes) this.#comeAndGo();
  }

  #open(begins: number): void {
    const [site, look, project] = CAST[this.#opened % CAST.length]!;
    const round = Math.floor(this.#opened / CAST.length);
    const scene: Scene = { site, look: look + round, view: Object.keys(SITES[site].views)[0]! };
    const id = `s_${(1_000_000 + this.#opened * 48_611).toString(36)}`;
    const actor = new Actor(this, id, PROJECTS[project]!.id, scene, begins, (this.#opened * 5) % 7);
    // Two of one moment keep their order.
    actor.browser.opened += this.#opened;
    this.#opened++;
    this.#actors.set(id, actor);
    this.#tell({ type: 'browser', browser: actor.browser });
    if (!this.#still) actor.start();
  }

  #comeAndGo(): void {
    setInterval(() => {
      const ids = [...this.#actors.keys()];
      if (ids.length < 14) return this.#open(0);
      const actor = this.#actors.get(ids[(this.#opened * 3) % 5]!)!;
      actor.stop();
      this.#actors.delete(actor.browser.id);
      this.#past.unshift(this.#kept(actor, 'closed'));
      this.#tell({ type: 'gone', id: actor.browser.id });
    }, 14_000);
  }

  #kept(actor: Actor, state: 'open' | 'closed'): Kept {
    const { id, project, opened } = actor.browser;
    return { session: pastOf(id, project, state, opened, actor.scene, actor.steps), steps: actor.steps };
  }

  changed(actor: Actor): void {
    this.#tell({ type: 'browser', browser: actor.browser });
    if (actor.steps.length === 0 && !actor.browser.doing) this.drew(actor);
  }

  points(pointer: Told & { type: 'pointer' }): void {
    this.#tell(pointer);
  }

  drew(actor: Actor): void {
    for (const line of this.#lines) this.#picture(line, actor.browser.id);
  }

  #tell(told: Told): void {
    for (const { wire } of this.#lines) wire.onmessage?.({ data: JSON.stringify(told) });
  }

  #picture(line: Line, id: string): void {
    const actor = this.#actors.get(id);
    const width = line.watched.get(id);
    if (!actor || !width || actor.browser.starting) return;
    if (line.sent.has(id)) {
      line.sent.set(id, true);
      return;
    }
    line.sent.set(id, false);
    void shoot(actor.scene, width, actor.tick)
      .then((jpeg) => jpeg.arrayBuffer())
      .then((jpeg) => {
        if (this.#lines.has(line)) line.wire.onmessage?.({ data: writeFrame(id, actor.browser.width, actor.browser.height, new Uint8Array(jpeg)) });
      });
  }

  dial(): Wire {
    const line: Line = {
      watched: new Map(),
      sent: new Map(),
      wire: { binaryType: '', onmessage: null, onclose: null, send: (text) => this.#hear(line, JSON.parse(text) as Asked), close: () => this.#hangUp(line) },
    };
    setTimeout(() => {
      this.#lines.add(line);
      line.wire.onmessage?.({
        data: JSON.stringify({ type: 'state', version: this.version, projects: PROJECTS, browsers: [...this.#actors.values()].map((actor) => actor.browser) } satisfies Told),
      });
    }, 60);
    return line.wire;
  }

  #hear(line: Line, asked: Asked): void {
    if (asked.type === 'seen') {
      const newer = line.sent.get(asked.id);
      line.sent.delete(asked.id);
      if (newer) this.#picture(line, asked.id);
      return;
    }
    const before = line.watched;
    line.watched = new Map(asked.browsers.map(({ id, width }) => [id, width]));
    for (const [id, width] of line.watched) if (before.get(id) !== width) this.#picture(line, id);
  }

  #hangUp(line: Line): void {
    this.#lines.delete(line);
    line.wire.onclose?.();
  }

  hangUp(): void {
    for (const line of [...this.#lines]) this.#hangUp(line);
  }

  async fetch(url: string): Promise<Response> {
    await new Promise((done) => setTimeout(done, 70));
    const { pathname, searchParams } = new URL(url);
    const id = decodeURIComponent(pathname.split('/')[3] ?? '');
    if (pathname.startsWith('/view/pictures/')) {
      const [site, look, view] = id.slice(2).split('-') as [SiteName, string, string];
      return new Response(await shoot({ site, look: Number(look), view }, 1280));
    }
    const all = [...[...this.#actors.values()].map((actor) => this.#kept(actor, 'open')), ...this.#past].sort((a, b) => b.session.opened - a.session.opened);
    if (pathname === '/view/projects') return Response.json({ projects: this.#projects(all) });
    if (id) return this.#steps(all, id, Number(searchParams.get('from') ?? 0));
    const project = searchParams.get('project');
    const find = searchParams.get('find')?.toLowerCase();
    const found = all.filter(({ session, steps }) => (!project || session.project === project) && (!find || [session.title, session.url, ...steps.map((step) => step.text)].some((words) => words.toLowerCase().includes(find))));
    const from = Number(searchParams.get('before') ?? 0);
    const end = from + 40;
    return Response.json({ sessions: found.slice(from, end).map(({ session }) => session), next: end < found.length ? String(end) : null });
  }

  #steps(all: Kept[], id: string, from: number): Response {
    const kept = all.find(({ session }) => session.id === id);
    if (!kept) return new Response(null, { status: 404 });
    const rest = kept.steps.filter((step) => step.n >= from);
    return Response.json({ session: kept.session, steps: rest.slice(0, 100), next: rest[100]?.n ?? null });
  }

  #projects(all: Kept[]): UsedProject[] {
    return [...PROJECTS, ...FORMER]
      .map((project) => {
        const own = all.filter(({ session }) => session.project === project.id);
        return { ...project, sessions: own.length, last: Math.max(0, ...own.map(({ session }) => session.used)) };
      })
      .sort((a, b) => b.last - a.last);
  }
}
