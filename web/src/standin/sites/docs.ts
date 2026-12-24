import type { Site } from '../pen.ts';

const CHAPTERS = ['Getting started', 'Install', 'Configuration', 'Routing', 'Middleware', 'Streaming', 'Testing', 'Deployment', 'Upgrading'];

export const docs: Site = {
  width: 1280,
  height: 800,
  skins: [
    { brand: 'tessel', host: 'docs.tessel.example', accent: '#0d7d74', on: '#fff', page: '#ffffff', card: '#f4f7f6', line: '#dfe7e5', ink: '#17211f', soft: '#6b7a77' },
    { brand: 'Quarry', host: 'quarry.example', accent: '#ff7a45', on: '#2b0f00', page: '#1b1a1f', card: '#26252b', line: '#38363f', ink: '#f0eef2', soft: '#9f9ba8' },
  ],
  views: {
    start: { title: 'Getting started', path: '/guide' },
    config: { title: 'Configuration', path: '/guide/configuration' },
    lower: { title: 'Configuration', path: '/guide/configuration#timeouts' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/guide', to: 'start', ms: 1500 },
    { tool: 'browser_find', text: 'Find "configuration"', ms: 400 },
    { tool: 'browser_click', text: 'Click link "Configuration"', on: 'config', to: 'config', ms: 1200 },
    { tool: 'browser_read', text: 'Read the text of the page', ms: 1100 },
    { tool: 'browser_scroll', text: 'Scroll to "Timeouts"', on: 'article', to: 'lower', ms: 600 },
    { tool: 'browser_find', text: 'Find "retry_after"', ms: 500, error: 'Nothing on the page has "retry_after" in its name. browser_read reads the whole text; the nearest is code "retryAfter".' },
    { tool: 'browser_read', text: 'Read the text of the page', ms: 900 },
  ],
  draw(pen, view) {
    const { accent, card, line, soft, brand } = pen.skin;
    pen.text(brand, 40, 46, { size: 24, weight: 700, color: accent });
    pen.field('search', '', 'Search the docs', 900, 12, 340);
    pen.box(0, 68, 1280, 1, line);
    CHAPTERS.forEach((chapter, at) => {
      const here = chapter === (view === 'start' ? 'Getting started' : 'Configuration');
      if (here) pen.box(24, 92 + at * 42, 230, 36, card, 6);
      pen.text(chapter, 40, 115 + at * 42, { color: here ? accent : soft, weight: here ? 600 : 400 });
    });
    pen.spot('config', 24, 176, 230, 36);
    pen.box(278, 69, 1, 731, line);
    pen.spot('article', 320, 90, 700, 690);
    const code = (y: number, rows: string[]) => {
      pen.box(326, y, 690, rows.length * 25 + 28, card, 8, line);
      rows.forEach((row, at) => pen.text(row, 348, y + 34 + at * 25, { face: 'Consolas, monospace', size: 14.5, color: row.startsWith('#') ? soft : at % 2 ? accent : undefined }));
    };
    if (view === 'start') {
      pen.text('Getting started', 326, 140, { size: 38, weight: 700 });
      pen.lines([`${brand} is a small server for things that must keep running.`, 'It reads one file, starts what stands in it, and tells you when', 'something ends. You need Node 24 or later, nothing else.'], 326, 186, 27, { size: 17 });
      code(280, ['npm create ' + brand.toLowerCase(), 'cd my-app', 'npm run dev']);
      pen.text('Your first service', 326, 440, { size: 26, weight: 700 });
      pen.lines(['A service is a name and a command. Give it a port and it is', 'reached under its name; leave it out and it runs quietly.'], 326, 478, 27, { size: 17 });
      code(520, ['services:', '  mailer:', '    run: node mailer.js', '    port: 4000', '    restart: always']);
    } else if (view === 'config') {
      pen.text('Configuration', 326, 140, { size: 38, weight: 700 });
      pen.lines(['Everything is in one file, and every value has a default. What', 'you write wins over the environment, which wins over the default.'], 326, 186, 27, { size: 17 });
      code(250, ['# the defaults', 'port: 3000', 'workers: auto', 'log: info', 'timeouts:', '  idle: 60s']);
      pen.text('Workers', 326, 500, { size: 26, weight: 700 });
      pen.lines(['One worker for each core, unless you say otherwise. A worker that', 'uses more than its share of memory is started again between two', 'requests, so nobody waits for it.'], 326, 540, 27, { size: 17 });
      pen.text('Logs', 326, 670, { size: 26, weight: 700 });
      pen.lines(['Lines of JSON on the standard output. Set log to debug to see', 'every request with its time.'], 326, 710, 27, { size: 17 });
    } else {
      pen.text('Timeouts', 326, 130, { size: 26, weight: 700 });
      pen.lines(['A request that takes longer than request is answered with 504.', 'The service hears of it and may finish what it began.'], 326, 170, 27, { size: 17 });
      code(222, ['timeouts:', '  request: 30s', '  idle: 60s', '  retryAfter: 5s']);
      pen.box(326, 380, 690, 86, card, 8);
      pen.box(326, 380, 4, 86, accent);
      pen.lines(['Behind a proxy, keep idle longer than the proxy’s own,', 'or it closes connections that are still in use.'], 350, 414, 27, { size: 16 });
      pen.text('Environment', 326, 520, { size: 26, weight: 700 });
      pen.lines(['Each value can be set from outside: upper case, with an', 'underscore for each level.'], 326, 560, 27, { size: 17 });
      code(620, ['TIMEOUTS_REQUEST=10s', 'WORKERS=4']);
    }
    ['On this page', 'File', 'Workers', 'Logs', 'Timeouts'].forEach((word, at) => pen.text(word, 1060, 130 + at * 30, { size: 14, color: at === 0 ? undefined : soft, weight: at === 0 ? 600 : 400 }));
  },
};
