import type { Site } from '../pen.ts';

const GOODS = [
  ['Tour rope 60 m', '9.8 mm, dry treated', '184.00', '#d8692b', '#f0a23b'],
  ['Alpine harness', 'Four gear loops', '92.50', '#2f7d6d', '#7cc5a6'],
  ['Trail shoe Kar', 'Grippy, 280 g', '139.00', '#8a3b52', '#d98c9d'],
  ['Headlamp 400', 'Rechargeable', '64.90', '#c9a227', '#f5dd7a'],
  ['Down jacket Firn', '800 fill power', '269.00', '#34618f', '#92b8da'],
  ['Pack Scree 28', '28 litres, 890 g', '118.00', '#5d6b3a', '#b0bd7c'],
] as const;

export const shop: Site = {
  width: 1280,
  height: 800,
  skins: [
    { brand: 'Nordwand', host: 'shop.nordwand.example', accent: '#c4481c', on: '#fff', page: '#fbf7f0', card: '#fff', line: '#e6ddcf', ink: '#2a211b', soft: '#8b7f73' },
    { brand: 'Kaffeewerk', host: 'kaffeewerk.example', accent: '#1f6f54', on: '#fff', page: '#f3f6f1', card: '#fff', line: '#d8e0d5', ink: '#1c2620', soft: '#758277' },
    { brand: 'Lumen & Co', host: 'staging.lumen.example', accent: '#f0b429', on: '#231a00', page: '#17171c', card: '#22222a', line: '#35353f', ink: '#f3f1ec', soft: '#9a98a3' },
  ],
  views: {
    list: { title: 'New arrivals', path: '/' },
    typed: { title: 'New arrivals', path: '/' },
    results: { title: '3 results for "rope"', path: '/search?q=rope' },
    product: { title: 'Tour rope 60 m', path: '/p/tour-rope-60' },
    added: { title: 'Tour rope 60 m', path: '/p/tour-rope-60' },
    cart: { title: 'Your cart', path: '/cart' },
    refused: { title: 'Your cart', path: '/cart' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/', to: 'list', ms: 1900 },
    { tool: 'browser_snapshot', text: 'Read the page', ms: 700 },
    { tool: 'browser_type', text: 'Type into searchbox "Search"', on: 'search', to: 'typed', ms: 1300 },
    { tool: 'browser_press', text: 'Press Enter', to: 'results', ms: 1200 },
    { tool: 'browser_click', text: 'Click link "Tour rope 60 m"', on: 'good0', to: 'product', ms: 1400 },
    { tool: 'browser_click', text: 'Click button "Add to cart"', on: 'add', to: 'added', ms: 900 },
    { tool: 'browser_wait', text: 'Wait for "1 item in your cart"', ms: 3600 },
    { tool: 'browser_click', text: 'Click link "Cart"', on: 'cart', to: 'cart', ms: 1100 },
    { tool: 'browser_click', text: 'Click button "Check out"', on: 'pay', to: 'refused', ms: 6200, error: 'The click landed, but the page did not change within 5 s. "Choose a delivery address" is shown beside the button: fill textbox "Street" [ref=e41] first.' },
    { tool: 'browser_screenshot', text: 'Take a picture', ms: 600 },
  ],
  draw(pen, view) {
    const { accent, card, line, ink, soft, brand } = pen.skin;
    pen.box(0, 0, 1280, 72, card);
    pen.box(0, 71, 1280, 1, line);
    pen.text(brand, 48, 46, { size: 25, weight: 700 });
    ['Climbing', 'Trail', 'Winter', 'Sale'].forEach((word, at) => pen.text(word, 250 + at * 92, 44, { color: at === 3 ? accent : ink }));
    pen.field('search', view === 'typed' || view === 'results' ? 'rope' : '', 'Search', 780, 15, 300, view === 'typed');
    pen.text(`Cart (${['added', 'cart', 'refused'].includes(view) ? 1 : 0})`, 1140, 44, { weight: 600 });
    pen.spot('cart', 1130, 20, 90, 36);

    const card3 = (index: number, x: number, y: number, name: string) => {
      const [title, note, price, dark, light] = GOODS[index % GOODS.length]!;
      pen.box(x, y, 376, 300, card, 8, line);
      goods(pen, x + 1, y + 1, 374, 200, dark, light, index);
      pen.text(title, x + 18, y + 232, { size: 17, weight: 600 });
      pen.text(note, x + 18, y + 256, { size: 14, color: soft });
      pen.text(`€ ${price}`, x + 358, y + 232, { size: 17, weight: 600, align: 'right' });
      pen.spot(name, x, y, 376, 300);
    };
    if (view === 'list' || view === 'typed') {
      pen.text('New arrivals', 48, 130, { size: 32, weight: 700 });
      for (let at = 0; at < 6; at++) card3(at, 48 + (at % 3) * 404, 160 + Math.floor(at / 3) * 324, `item${at}`);
    } else if (view === 'results') {
      pen.text('3 results for “rope”', 48, 130, { size: 32, weight: 700 });
      [0, 1, 5].forEach((good, at) => card3(good, 48 + at * 404, 160, `good${at}`));
    } else if (view === 'product' || view === 'added') {
      goods(pen, 48, 112, 620, 560, GOODS[0][3], GOODS[0][4], 0);
      pen.text('Tour rope 60 m', 720, 160, { size: 38, weight: 700 });
      pen.text('€ 184.00', 720, 210, { size: 26, color: accent, weight: 600 });
      pen.lines(['A light single rope for long routes. The sheath is', 'dry treated, the middle is marked, and it feeds', 'cleanly through every common belay device.'], 720, 260, 26, { color: soft, size: 16 });
      ['50 m', '60 m', '70 m'].forEach((size, at) => {
        pen.box(720 + at * 92, 350, 80, 42, card, 6, at === 1 ? accent : line);
        pen.text(size, 760 + at * 92, 377, { align: 'center', weight: at === 1 ? 700 : 400 });
      });
      pen.button('add', view === 'added' ? '✓  In your cart' : 'Add to cart', 720, 424, 260, 52);
      if (view === 'added') pen.text('1 item in your cart', 720, 508, { color: soft });
    } else {
      pen.text('Your cart', 48, 130, { size: 32, weight: 700 });
      pen.box(48, 160, 740, 150, card, 8, line);
      goods(pen, 64, 176, 160, 118, GOODS[0][3], GOODS[0][4], 0);
      pen.text('Tour rope 60 m', 250, 214, { size: 18, weight: 600 });
      pen.text('1 × € 184.00', 250, 242, { color: soft });
      pen.box(828, 160, 404, 260, card, 8, line);
      pen.text('Goods', 852, 206);
      pen.text('€ 184.00', 1208, 206, { align: 'right' });
      pen.text('Delivery', 852, 240);
      pen.text('€ 4.90', 1208, 240, { align: 'right' });
      pen.text('Total', 852, 290, { size: 19, weight: 700 });
      pen.text('€ 188.90', 1208, 290, { size: 19, weight: 700, align: 'right' });
      pen.button('pay', 'Check out', 852, 320, 356, 50);
      if (view === 'refused') pen.text('Choose a delivery address', 852, 400, { color: '#c02617', weight: 600 });
    }
  },
};

function goods(pen: import('../pen.ts').Pen, x: number, y: number, width: number, height: number, dark: string, light: string, index: number): void {
  const { c } = pen;
  c.save();
  c.beginPath();
  c.rect(x, y, width, height);
  c.clip();
  const sky = c.createLinearGradient(x, y, x + width, y + height);
  sky.addColorStop(0, light);
  sky.addColorStop(1, dark);
  c.fillStyle = sky;
  c.fillRect(x, y, width, height);
  c.translate(x + width / 2, y + height / 2);
  const size = Math.min(width, height) * 0.3;
  c.strokeStyle = 'rgb(255 255 255 / 0.85)';
  c.lineWidth = size * 0.13;
  if (index % 3 === 0) {
    for (let ring = 0; ring < 5; ring++) {
      c.beginPath();
      c.ellipse(0, 0, size * (0.55 + ring * 0.16), size * (0.35 + ring * 0.16), ring * 0.12, 0, Math.PI * 2);
      c.stroke();
    }
  } else if (index % 3 === 1) {
    c.strokeRect(-size * 0.8, -size * 0.35, size * 1.6, size * 0.7);
    c.beginPath();
    c.arc(-size * 0.4, size * 0.6, size * 0.4, 0, Math.PI * 2);
    c.arc(size * 0.4, size * 0.6, size * 0.4, 0, Math.PI * 2);
    c.stroke();
  } else {
    c.beginPath();
    c.moveTo(-size, size * 0.5);
    c.quadraticCurveTo(-size * 0.2, -size * 1.2, size * 0.2, 0);
    c.lineTo(size, size * 0.5);
    c.closePath();
    c.stroke();
  }
  c.restore();
}
