import { dice, type Site } from '../pen.ts';

const NAMES = ['Brandt & Söhne', 'Café Linde', 'Druckerei Ohm', 'Elbe Logistik', 'Falk Metall', 'Gärtnerei Moos', 'Hotel Adler', 'Institut Kern', 'Jansen Bau', 'Klinik am See', 'Lager Nord', 'Möbel Prinz', 'Optik Sander'];
const STATES = [['Paid', '#15803d', '#15803d22'], ['Open', '#b45309', '#d9770622'], ['Late', '#dc2626', '#dc262622'], ['Sent', '#0369a1', '#0369a122']] as const;

export const orders: Site = {
  width: 1600,
  height: 900,
  skins: [
    { brand: 'Kontor', host: 'kontor.example', accent: '#0f766e', on: '#fff', page: '#f6f7f4', card: '#fff', line: '#e1e4dc', ink: '#1b211c', soft: '#6f7a70' },
    { brand: 'Faktura', host: '127.0.0.1:8080', accent: '#be185d', on: '#fff', page: '#faf6f8', card: '#fff', line: '#ecdfe6', ink: '#2a1721', soft: '#86707b' },
  ],
  views: {
    all: { title: 'Invoices', path: '/invoices' },
    late: { title: 'Late invoices', path: '/invoices?state=late' },
    one: { title: 'Invoice 2026-1187', path: '/invoices/1187' },
    reminded: { title: 'Invoice 2026-1187', path: '/invoices/1187' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/invoices', to: 'all', ms: 1300 },
    { tool: 'browser_select', text: 'Select "Late" in combobox "State"', on: 'state', to: 'late', ms: 900 },
    { tool: 'browser_snapshot', text: 'Read what changed', ms: 600 },
    { tool: 'browser_click', text: 'Click link "2026-1187"', on: 'row1', to: 'one', ms: 1200 },
    { tool: 'browser_hover', text: 'Hover over button "Send reminder"', on: 'remind', ms: 500 },
    { tool: 'browser_click', text: 'Click button "Send reminder"', on: 'remind', to: 'reminded', ms: 1400 },
    { tool: 'browser_downloads', text: 'Wait for the download "2026-1187.pdf"', ms: 2800 },
    { tool: 'browser_evaluate', text: 'Run a script in the page', ms: 300, error: 'ReferenceError: invoice is not defined, at line 1. The page keeps its data in window.__kontor.' },
  ],
  draw(pen, view) {
    const { accent, card, line, ink, soft, brand, on } = pen.skin;
    pen.box(0, 0, 1600, 64, accent);
    pen.text(brand, 40, 41, { size: 22, weight: 700, color: on });
    ['Invoices', 'Customers', 'Payments', 'Reports'].forEach((word, at) => pen.text(word, 210 + at * 120, 40, { color: on, weight: at === 0 ? 700 : 400 }));
    if (view === 'one' || view === 'reminded') {
      pen.text('Invoice 2026-1187', 40, 128, { size: 30, weight: 700 });
      pen.button('remind', view === 'reminded' ? 'Reminder sent' : 'Send reminder', 1390, 96, 170, 44, view === 'reminded');
      pen.button('pdf', 'Download PDF', 1220, 96, 156, 44, true);
      pen.box(40, 168, 1000, 690, card, 8, line);
      pen.text('Café Linde', 80, 230, { size: 22, weight: 700 });
      pen.lines(['Uferweg 12', '20457 Musterstadt'], 80, 262, 26, { color: soft });
      ['Beans, house blend 25 kg', 'Filter papers, box of 1,000', 'Service of the grinder', 'Delivery'].forEach((item, at) => {
        pen.text(item, 80, 380 + at * 48, { size: 16 });
        pen.text(['412.50', '38.00', '120.00', '9.90'][at]!, 1000, 380 + at * 48, { size: 16, align: 'right' });
        pen.box(80, 398 + at * 48, 920, 1, line);
      });
      pen.text('€ 580.40', 1000, 620, { size: 28, weight: 700, align: 'right' });
      pen.box(1072, 168, 488, 300, card, 8, line);
      pen.text('History', 1104, 212, { size: 18, weight: 700 });
      ['Written on 12 November', 'Sent on 12 November', 'Due on 26 November', ...(view === 'reminded' ? ['Reminder sent just now'] : [])].forEach((row, at) => {
        pen.box(1104, 238 + at * 44, 10, 10, at === 3 ? accent : line, 5);
        pen.text(row, 1130, 249 + at * 44);
      });
      return;
    }
    pen.text('Invoices', 40, 128, { size: 30, weight: 700 });
    pen.field('state', view === 'late' ? 'Late' : 'All states', '', 1360, 92, 200, view === 'late');
    pen.box(40, 156, 1520, 710, card, 8, line);
    ['Number', 'Customer', 'State', 'Due', 'Amount'].forEach((word, at) => pen.text(word, [64, 260, 760, 980, 1536][at]!, 190, { size: 14, color: soft, weight: 600, align: at === 4 ? 'right' : 'left' }));
    const roll = dice(5);
    NAMES.forEach((name, at) => {
      const y = 206 + at * 50;
      if (y > 830) return;
      const [state, dark, wash] = view === 'late' ? STATES[2] : STATES[Math.floor(roll() * 4)]!;
      if (view === 'late' && at > 4) return;
      pen.box(41, y, 1518, 1, line);
      pen.text(`2026-${1186 + at}`, 64, y + 31, { color: accent, weight: 600 });
      pen.text(NAMES[(at + (view === 'late' ? 1 : 0)) % NAMES.length] ?? name, 260, y + 31);
      pen.box(752, y + 12, 66, 26, wash, 13);
      pen.text(state, 785, y + 30, { size: 13, weight: 600, color: dark, align: 'center' });
      pen.text(`${(at * 7) % 27 + 1} December`, 980, y + 31, { color: soft });
      pen.text((roll() * 4000 + 60).toFixed(2), 1536, y + 31, { align: 'right', color: ink });
      pen.spot(`row${at}`, 56, y + 8, 110, 34);
    });
  },
};
