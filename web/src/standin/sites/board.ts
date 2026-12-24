import { dice, type Site } from '../pen.ts';

export const board: Site = {
  width: 1440,
  height: 900,
  ticks: 1000,
  skins: [
    { brand: 'Relay', host: 'metrics.relay.example', accent: '#38bdf8', on: '#04202e', page: '#0c1220', card: '#141c2e', line: '#24304a', ink: '#e6edf9', soft: '#8595b4' },
    { brand: 'Pegel', host: 'localhost:3000', accent: '#7c5cff', on: '#fff', page: '#f5f5fa', card: '#fff', line: '#e2e2ee', ink: '#1d1b2e', soft: '#7d7a94' },
    { brand: 'Gridwatch', host: 'gridwatch.example', accent: '#a3e635', on: '#1a2600', page: '#10130d', card: '#191d14', line: '#2d3325', ink: '#eef2e6', soft: '#929a83' },
  ],
  views: {
    day: { title: 'Overview', path: '/overview' },
    week: { title: 'Overview, 7 days', path: '/overview?range=7d' },
    alert: { title: 'Alert rules', path: '/alerts' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/overview', to: 'day', ms: 2400 },
    { tool: 'browser_snapshot', text: 'Read the page', ms: 800 },
    { tool: 'browser_click', text: 'Click tab "7 days"', on: 'week', to: 'week', ms: 1000 },
    { tool: 'browser_wait', text: 'Wait until the chart stands still', ms: 5200 },
    { tool: 'browser_screenshot', text: 'Take a picture', ms: 700 },
    { tool: 'browser_click', text: 'Click link "Alerts"', on: 'alerts', to: 'alert', ms: 1300 },
    { tool: 'browser_read', text: 'Read the text of the page', ms: 900 },
    { tool: 'browser_click', text: 'Click link "Overview"', on: 'overview', to: 'day', ms: 1000 },
    { tool: 'browser_console', text: 'Read the console', ms: 400 },
  ],
  draw(pen, view, tick) {
    const { accent, card, line, ink, soft, brand, on } = pen.skin;
    pen.box(0, 0, 220, 900, card);
    pen.box(219, 0, 1, 900, line);
    pen.box(24, 24, 28, 28, accent, 7);
    pen.text(brand, 64, 45, { size: 19, weight: 700 });
    ['Overview', 'Services', 'Traffic', 'Alerts', 'Settings'].forEach((word, at) => {
      const here = (view === 'alert') === (word === 'Alerts') && (word === 'Overview' || word === 'Alerts');
      if (here) pen.box(12, 86 + at * 44, 196, 36, line, 6);
      pen.text(word, 28, 110 + at * 44, { color: here ? ink : soft, weight: here ? 600 : 400 });
      pen.spot(word.toLowerCase(), 12, 86 + at * 44, 196, 36);
    });
    pen.text(view === 'alert' ? 'Alert rules' : 'Overview', 260, 62, { size: 28, weight: 700 });
    if (view === 'alert') {
      const rows = [['High error rate', 'api-gateway', 'Firing'], ['Disk above 80 %', 'db-2', 'Pending'], ['Certificate ends soon', 'edge', 'Normal'], ['Queue is growing', 'mailer', 'Normal'], ['Latency p95 above 400 ms', 'checkout', 'Normal'], ['No heartbeat', 'worker-7', 'Normal']];
      rows.forEach(([name, service, state], at) => {
        pen.box(260, 96 + at * 76, 1140, 64, card, 8, line);
        pen.box(280, 122 + at * 76, 12, 12, state === 'Firing' ? '#ef4444' : state === 'Pending' ? '#f59e0b' : '#22c55e', 6);
        pen.text(name!, 312, 134 + at * 76, { size: 17, weight: 600 });
        pen.text(service!, 760, 134 + at * 76, { color: soft });
        pen.text(state!, 1376, 134 + at * 76, { align: 'right', color: state === 'Firing' ? '#ef4444' : soft, weight: 600 });
      });
      return;
    }
    ['24 hours', '7 days', '30 days'].forEach((word, at) => {
      const here = (view === 'week' ? 1 : 0) === at;
      pen.box(1088 + at * 106, 34, 100, 36, here ? accent : card, 6, line);
      pen.text(word, 1138 + at * 106, 58, { align: 'center', color: here ? on : soft, weight: 600 });
    });
    pen.spot('week', 1194, 34, 100, 36);
    const roll = dice(view === 'week' ? 77 : 12);
    const live = (at: number) => Math.sin((tick + at * 7) / 6);
    [['Requests', `${(12.4 + live(1) * 0.3).toFixed(1)} k/s`], ['Errors', `${(0.42 + live(2) * 0.05).toFixed(2)} %`], ['Latency p95', `${Math.round(212 + live(3) * 9)} ms`], ['Uptime', '99.98 %']].forEach(([name, value], at) => {
      const x = 260 + at * 288;
      pen.box(x, 96, 276, 116, card, 8, line);
      pen.text(name!, x + 20, 128, { color: soft });
      pen.text(value!, x + 20, 178, { size: 32, weight: 700 });
    });
    pen.box(260, 228, 1140, 390, card, 8, line);
    pen.text('Requests by region', 284, 264, { size: 17, weight: 600 });
    for (let at = 0; at < 5; at++) pen.box(284, 300 + at * 70, 1092, 1, line);
    const shift = view === 'week' ? 0 : tick * 0.35;
    [accent, '#f472b6', '#fbbf24'].forEach((color, series) => {
      const start = roll() * 9;
      const points = Array.from({ length: 80 }, (_, at): [number, number] => [284 + at * 13.8, 470 + series * 40 - Math.sin(start + (at + shift) / 7) * 46 - Math.sin(start * 2 + (at + shift) / 2.6) * (view === 'week' ? 34 : 15)]);
      pen.curve(points, color, 2.5, series === 0 ? { to: 590, color: `${color}22` } : undefined);
    });
    pen.box(260, 634, 562, 236, card, 8, line);
    pen.text('Slowest routes', 284, 670, { size: 17, weight: 600 });
    ['/checkout', '/search', '/login', '/orders/export'].forEach((route, at) => {
      pen.text(route, 284, 712 + at * 40, { face: 'Consolas, monospace', size: 14 });
      pen.box(480, 700 + at * 40, 300 - at * 62, 14, accent, 3);
    });
    pen.box(838, 634, 562, 236, card, 8, line);
    pen.text('Deploys', 862, 670, { size: 17, weight: 600 });
    ['api-gateway 4.18.2', 'checkout 2.0.9', 'mailer 1.7.0', 'edge 9.3.1'].forEach((name, at) => {
      pen.box(862, 700 + at * 40, 12, 12, at === 1 ? '#ef4444' : '#22c55e', 6);
      pen.text(name, 890, 712 + at * 40);
      pen.text(`${at * 17 + 4} min ago`, 1376, 712 + at * 40, { align: 'right', color: soft });
    });
  },
};
