import type { Client } from './client';
import type { Event, EventScope, Project, State } from './types';

export const ROW_HEIGHT = 32;
export const PAGE = 50;
/* Rows drawn beyond the visible ones, above and below, so that a scroll shows no gap. */
export const OVERSCAN = 8;
export const NEAR_END = 20;
const HEAD_PAGES = 4;

export function newer(a: string, b: string): boolean {
  return a.length !== b.length ? a.length > b.length : a > b;
}

export function newestEvent(state: State, scope: EventScope): string {
  let top = '';
  for (const s of state.sessions) {
    const mine = scope.kind === 'session' ? s.id === scope.id : scope.kind === 'project' ? s.project?.id === scope.id : s.workspaceId === scope.id;
    const id = s.lastEvent?.id ?? '';
    if (mine && id && (!top || newer(id, top))) top = id;
  }
  return top;
}

export function projectsOf(state: State, workspace: string): Project[] {
  const seen = new Map<string, Project>();
  for (const s of state.sessions) if (s.workspaceId === workspace && s.project) seen.set(s.project.id, s.project);
  return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name));
}

export function windowOf(scrollTop: number, viewport: number, count: number, rowHeight = ROW_HEIGHT, overscan = OVERSCAN): { start: number; end: number } {
  const clamp = (n: number) => Math.min(count, Math.max(0, n));
  return {
    start: clamp(Math.floor(scrollTop / rowHeight) - overscan),
    end: clamp(Math.ceil((scrollTop + viewport) / rowHeight) + overscan),
  };
}

export function maxRows(viewport: number, rowHeight = ROW_HEIGHT, overscan = OVERSCAN): number {
  return Math.ceil(viewport / rowHeight) + 1 + 2 * overscan;
}

export const nearEnd = (end: number, count: number): boolean => end >= count - NEAR_END;

export class Feed {
  events: Event[] = [];
  next = '';
  loaded = false;
  error = '';
  private paging = false;
  private refreshing = false;
  private again = false;
  private gone = false;

  constructor(
    private client: Client,
    readonly scope: EventScope,
    private onchange: () => void = () => {},
    private limit = PAGE,
  ) {}

  dispose() {
    this.gone = true;
  }

  private fail(e: unknown) {
    this.error = e instanceof Error ? e.message : String(e);
  }

  async start() {
    try {
      const page = await this.client.events(this.scope, { limit: this.limit });
      if (this.gone) return;
      this.events = page.events;
      this.next = page.next;
      this.error = '';
    } catch (e) {
      if (this.gone) return;
      this.fail(e);
    }
    this.loaded = true;
    this.onchange();
  }

  async more() {
    if (!this.loaded || !this.next || this.paging) return;
    this.paging = true;
    try {
      const page = await this.client.events(this.scope, { limit: this.limit, cursor: this.next });
      if (this.gone) return;
      const last = this.events.at(-1)?.id;
      // Never repeat a line, whatever the daemon answered.
      this.events = [...this.events, ...page.events.filter((e) => !last || newer(last, e.id))];
      this.next = page.next;
      this.error = '';
    } catch (e) {
      if (this.gone) return;
      this.fail(e);
    } finally {
      this.paging = false;
    }
    this.onchange();
  }

  async head() {
    if (!this.loaded) return;
    if (this.refreshing) {
      this.again = true;
      return;
    }
    this.refreshing = true;
    try {
      do {
        this.again = false;
        await this.refresh();
      } while (this.again && !this.gone);
    } finally {
      this.refreshing = false;
    }
  }

  private async refresh() {
    const top = this.events[0]?.id;
    const fresh: Event[] = [];
    let cursor = '';
    let reached = false;
    let next = '';
    try {
      for (let i = 0; i < HEAD_PAGES && !reached; i++) {
        const page = await this.client.events(this.scope, { limit: this.limit, cursor: cursor || undefined });
        if (this.gone) return;
        for (const e of page.events) {
          if (top && !newer(e.id, top)) {
            reached = true;
            break;
          }
          fresh.push(e);
        }
        next = page.next;
        if (!page.next) break;
        cursor = page.next;
      }
    } catch (e) {
      if (!this.gone) {
        this.fail(e);
        this.onchange();
      }
      return;
    }
    this.error = '';
    if (top && reached) {
      if (!fresh.length) return;
      this.events = [...fresh, ...this.events];
    } else {
      this.events = fresh;
      this.next = next;
    }
    this.onchange();
  }
}

export interface Row {
  id: string;
  time: string;
  title: string;
  who: string;
  what: string;
  args: string;
  origin: string;
  size: string;
  took: string;
  reason: string; // why a call failed, '' otherwise
  kind: Event['kind'];
}

const two = (n: number) => String(n).padStart(2, '0');

export function bytes(n: number): string {
  if (n <= 0) return '';
  if (n < 1000) return `${n} B`;
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 1 : 0)} kB`;
  return `${(n / 1_000_000).toFixed(1)} MB`;
}

export function eventRow(e: Event): Row {
  const d = new Date(e.at);
  const call = e.kind === 'call';
  const who = [e.client || e.actor, e.agent, e.project?.name].filter(Boolean).join(' · ');
  return {
    id: e.id,
    time: `${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`,
    title: d.toLocaleString(),
    who,
    what: call ? e.tool : e.kind === 'janitor' ? `janitor${e.rule ? ' ' + e.rule : ''}` : 'session',
    args: call ? e.args : e.text,
    origin: call && !e.failed ? e.text : '',
    size: call ? bytes(e.size) : '',
    took: call ? `${e.millis} ms` : '',
    reason: e.failed ? e.text || 'failed' : '',
    kind: e.kind,
  };
}
