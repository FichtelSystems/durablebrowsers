import type { Site } from '../pen.ts';

const DIFF = [
  [' ', 'export async function open(path: string) {'],
  ['-', '  const file = await read(path);'],
  ['-', '  return parse(file);'],
  ['+', '  const file = await read(path, { signal });'],
  ['+', '  if (!file) return null;'],
  ['+', '  return parse(file, { strict: true });'],
  [' ', '}'],
  [' ', ''],
  [' ', 'export function close(handle: Handle) {'],
  ['+', '  if (handle.closed) return;'],
  [' ', '  handle.end();'],
  [' ', '}'],
] as const;

export const forge: Site = {
  width: 1280,
  height: 800,
  skins: [
    { brand: 'Hammer', host: 'git.hammer.example', accent: '#e24329', on: '#fff', page: '#ffffff', card: '#f7f6f9', line: '#dfdce6', ink: '#1f1b2d', soft: '#716c83' },
    { brand: 'Amboss', host: 'amboss.example', accent: '#d2a8ff', on: '#1d0f33', page: '#0d1117', card: '#161b22', line: '#30363d', ink: '#e6edf3', soft: '#8d96a0' },
  ],
  views: {
    talk: { title: 'Close files that were never read (!214)', path: '/tools/files/-/merge_requests/214' },
    diff: { title: 'Changes of !214', path: '/tools/files/-/merge_requests/214/diffs' },
    comment: { title: 'Changes of !214', path: '/tools/files/-/merge_requests/214/diffs' },
    done: { title: 'Close files that were never read (!214)', path: '/tools/files/-/merge_requests/214' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/tools/files/-/merge_requests/214', to: 'talk', ms: 2100 },
    { tool: 'browser_snapshot', text: 'Read the page', ms: 900 },
    { tool: 'browser_click', text: 'Click tab "Changes 3"', on: 'changes', to: 'diff', ms: 1500 },
    { tool: 'browser_read', text: 'Read the text of the page', ms: 1300 },
    { tool: 'browser_type', text: 'Type into textbox "Reply"', on: 'reply', to: 'comment', ms: 3400 },
    { tool: 'browser_click', text: 'Click button "Comment"', on: 'send', to: 'done', ms: 1200 },
    { tool: 'browser_wait', text: 'Wait for "Pipeline passed"', ms: 7000 },
    { tool: 'browser_network', text: 'Read the requests', ms: 500 },
  ],
  draw(pen, view) {
    const { accent, card, line, soft, brand, on } = pen.skin;
    pen.box(0, 0, 1280, 56, card);
    pen.box(0, 55, 1280, 1, line);
    pen.box(24, 14, 28, 28, accent, 6);
    pen.text(brand, 64, 35, { size: 18, weight: 700 });
    pen.text('tools / files', 170, 35, { color: soft });
    pen.text('Close files that were never read', 64, 114, { size: 28, weight: 700 });
    const merged = view === 'done';
    pen.box(64, 132, 78, 28, merged ? '#7c4dff' : '#1f883d', 14);
    pen.text(merged ? 'Passed' : 'Open', 103, 151, { size: 14, weight: 600, color: '#fff', align: 'center' });
    pen.text('mara wants to merge 4 commits into main', 156, 152, { color: soft });
    const changes = view === 'diff' || view === 'comment';
    ['Overview', 'Commits 4', 'Pipelines', 'Changes 3'].forEach((word, at) => {
      const here = changes ? at === 3 : at === 0;
      pen.text(word, 64 + at * 120, 206, { weight: here ? 700 : 400, color: here ? undefined : soft });
      if (here) pen.box(60 + at * 120, 220, 92, 3, accent);
    });
    pen.spot('changes', 416, 184, 100, 38);
    pen.box(64, 222, 1152, 1, line);
    if (changes) {
      pen.box(64, 246, 1152, 38, card, 6, line);
      pen.text('src/files/open.ts', 84, 271, { face: 'Consolas, monospace', size: 14 });
      pen.text('+5  −2', 1196, 271, { align: 'right', color: soft, size: 14 });
      DIFF.forEach(([kind, code], at) => {
        const y = 288 + at * 26;
        if (kind !== ' ') pen.box(64, y, 1152, 26, kind === '+' ? '#2da04433' : '#f8514933');
        pen.text(String(at + 41), 92, y + 18, { size: 13, color: soft, align: 'right', face: 'Consolas, monospace' });
        pen.text(`${kind} ${code}`, 112, y + 18, { size: 14, face: 'Consolas, monospace' });
      });
      pen.box(64, 616, 1152, 160, card, 6, line);
      pen.field('reply', view === 'comment' ? 'close() may be called twice from here, so the guard is right.' : '', 'Reply', 84, 636, 1112, view === 'comment');
      pen.button('send', 'Comment', 84, 708, 130, 44);
      return;
    }
    const notes = [['mara', 'A file that was opened and never read kept its handle until the process ended.'], ['jonas', 'Checked with the import of last week: 1,200 handles before, 3 after.'], ...(merged ? [['agent', 'close() may be called twice from here, so the guard is right.']] : [])];
    pen.box(64, 246, 800, 62, card, 8, line);
    pen.box(84, 270, 14, 14, merged ? '#22a355' : '#d29922', 7);
    pen.text(merged ? 'Pipeline passed in 4 min' : 'Pipeline runs: 7 of 9 jobs', 112, 283, { weight: 600 });
    notes.forEach(([who, words], at) => {
      const y = 332 + at * 118;
      pen.box(64, y, 44, 44, ['#0ea5e9', '#f59e0b', accent][at % 3]!, 22);
      pen.text(who![0]!.toUpperCase(), 86, y + 28, { align: 'center', weight: 700, color: at === 2 ? on : '#fff', size: 17 });
      pen.box(124, y, 740, 94, pen.skin.page, 8, line);
      pen.text(who!, 144, y + 34, { weight: 700 });
      pen.text(words!, 144, y + 64);
    });
    pen.lines(['Reviewer', 'jonas', '', 'Labels', 'bug   files', '', 'Milestone', '3.2'], 920, 270, 30, { color: soft });
  },
};
