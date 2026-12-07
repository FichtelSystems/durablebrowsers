import { ApiError } from './client';
import type { Pack, Workflow } from './types';

type Shipped = Omit<Pack, 'on' | 'workflows'> & { workflows: Omit<Pack['workflows'][number], 'saved'>[] };

const loc = (role: string, name: string) => ({ v: 1, role, name, nth: 1, of: 1 });

const shipped: Shipped[] = [
  {
    id: 'npm', version: 1, title: 'npm', site: 'www.npmjs.com',
    about: 'Search the npm registry for packages, and sign in with a secret of the workspace.',
    workflows: [
      {
        name: 'search', about: 'Search packages for the query and show the results.',
        params: [{ name: 'query', kind: 'text', about: "what to search for: a package's name or words" }],
        steps: [
          { tool: 'browser_navigate', value: 'https://www.npmjs.com/' },
          { tool: 'browser_type', locator: loc('searchbox', 'Search packages'), param: 'query', options: { clear: true, submit: true }, expect: { url: 'https://www.npmjs.com/search' } },
        ],
      },
      {
        name: 'sign in', about: "Sign in with a user name and the workspace's secret for npm.",
        params: [
          { name: 'username', kind: 'text', about: 'the npm user name' },
          { name: 'password', kind: 'secret', default: 'npm', about: "the name of the workspace's secret that holds the password" },
        ],
        steps: [
          { tool: 'browser_navigate', value: 'https://www.npmjs.com/login' },
          { tool: 'browser_type', locator: loc('textbox', 'Username'), param: 'username', options: { clear: true } },
          { tool: 'browser_fill_secret', locator: loc('textbox', 'Password'), param: 'password' },
          { tool: 'browser_click', locator: loc('button', 'Sign In'), expect: { gone: loc('button', 'Sign In') } },
        ],
      },
    ],
  },
  {
    id: 'wikipedia', version: 1, title: 'Wikipedia', site: 'en.wikipedia.org',
    about: 'Search the English Wikipedia from its main page.',
    workflows: [
      {
        name: 'search', about: 'Search for the query: an article whose title it is, else the list of results.',
        params: [{ name: 'query', kind: 'text', about: 'what to search for' }],
        steps: [
          { tool: 'browser_navigate', value: 'https://en.wikipedia.org/wiki/Main_Page' },
          { tool: 'browser_type', locator: loc('searchbox', 'Search Wikipedia'), param: 'query', options: { clear: true, submit: true }, expect: { url: 'https://en.wikipedia.org/' } },
        ],
      },
    ],
  },
];

export function mockPacks(workflows: (workspace: string) => Promise<Workflow[]>) {
  const off: Record<string, Set<string>> = {};
  const out = async (ws: string, p: Shipped): Promise<Pack> => {
    const saved = new Set((await workflows(ws)).filter((w) => w.site === p.site).map((w) => w.name.toLowerCase()));
    return structuredClone({ ...p, on: !off[ws]?.has(p.id), workflows: p.workflows.map((w) => ({ ...w, saved: saved.has(w.name.toLowerCase()) })) });
  };
  return {
    counts(): Record<string, number> {
      const n: Record<string, number> = {};
      for (const p of shipped) n[p.site] = (n[p.site] ?? 0) + 1;
      return n;
    },
    async of(ws: string, site = ''): Promise<Pack[]> {
      return Promise.all(shipped.filter((p) => !site || p.site === site).map((p) => out(ws, p)));
    },
    async setOn(ws: string, id: string, on: boolean): Promise<Pack> {
      const p = shipped.find((x) => x.id === id);
      if (!p) throw new ApiError(404, 'not_found', 'no such pack');
      const set = (off[ws] ??= new Set());
      if (on) set.delete(id);
      else set.add(id);
      return out(ws, p);
    },
  };
}
