
export interface Command {
  id: string;
  group: string;
  title: string;
  hint?: string;
  keys?: string;
  disabled?: string;
  run: () => void;
}

const words = (q: string) => q.toLowerCase().split(/\s+/).filter(Boolean);

/*
 Every word of the query must be in the command's title, group or hint; a command whose title starts
 with the first word comes first, then one whose title has every word, then the rest, each in the
 order given.
 */
export function matchCommands(cmds: Command[], query: string): Command[] {
  const ws = words(query);
  if (ws.length === 0) return cmds;
  const scored: { c: Command; score: number; i: number }[] = [];
  cmds.forEach((c, i) => {
    const title = c.title.toLowerCase();
    const all = `${title} ${c.group.toLowerCase()} ${(c.hint ?? '').toLowerCase()}`;
    if (!ws.every((w) => all.includes(w))) return;
    let score = 2;
    if (ws.every((w) => title.includes(w))) score = 1;
    if (title.startsWith(ws[0]) || title.split(/\W+/).some((t) => t === ws[0])) score = 0;
    scored.push({ c, score, i });
  });
  return scored.sort((a, b) => a.score - b.score || a.i - b.i).map((x) => x.c);
}

export function moveSelection(count: number, at: number, step: number): number {
  if (count === 0) return 0;
  return (((at + step) % count) + count) % count;
}

export interface ToolField {
  name: string;
  kind: 'string' | 'number' | 'boolean' | 'json';
  required: boolean;
  description: string;
}

type Schema = { properties?: Record<string, { type?: unknown; description?: unknown }>; required?: unknown };

export function toolFields(schema: object): ToolField[] {
  const s = schema as Schema;
  const required = Array.isArray(s.required) ? (s.required as unknown[]).filter((r): r is string => typeof r === 'string') : [];
  return Object.entries(s.properties ?? {}).map(([name, p]) => {
    const t = p?.type;
    const kind: ToolField['kind'] = t === 'string' ? 'string' : t === 'number' || t === 'integer' ? 'number' : t === 'boolean' ? 'boolean' : 'json';
    return { name, kind, required: required.includes(name), description: typeof p?.description === 'string' ? p.description : '' };
  });
}

export function toolArgs(fields: ToolField[], values: Record<string, string | boolean>): { args: Record<string, unknown> } | { error: string } {
  const args: Record<string, unknown> = {};
  for (const f of fields) {
    const v = values[f.name];
    if (f.kind === 'boolean') {
      if (v === true) args[f.name] = true;
      else if (f.required) args[f.name] = false;
      continue;
    }
    const text = typeof v === 'string' ? v.trim() : '';
    if (!text) {
      if (f.required) return { error: `${f.name} is needed` };
      continue;
    }
    if (f.kind === 'string') args[f.name] = typeof v === 'string' ? v : '';
    else if (f.kind === 'number') {
      const n = Number(text);
      if (!Number.isFinite(n)) return { error: `${f.name} is not a number` };
      args[f.name] = n;
    } else {
      try {
        args[f.name] = JSON.parse(text);
      } catch {
        return { error: `${f.name} is not JSON` };
      }
    }
  }
  return { args };
}
