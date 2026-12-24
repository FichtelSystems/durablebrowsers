import type { Site } from '../pen.ts';

export const phone: Site = {
  width: 390,
  height: 844,
  device: 'iPhone 15',
  skins: [
    { brand: 'Fahrplan', host: 'app.fahrplan.example', accent: '#d6336c', on: '#fff', page: '#fff5f8', card: '#ffffff', line: '#f1d5df', ink: '#33131f', soft: '#96717e' },
    { brand: 'Hafen', host: 'm.hafen.example', accent: '#2dd4bf', on: '#022c26', page: '#0b1f24', card: '#12303a', line: '#1f4752', ink: '#e4f7f5', soft: '#86aab0' },
  ],
  views: {
    login: { title: 'Sign in', path: '/login' },
    mail: { title: 'Sign in', path: '/login' },
    secret: { title: 'Sign in', path: '/login' },
    wrong: { title: 'Sign in', path: '/login' },
    home: { title: 'Departures', path: '/home' },
  },
  acts: [
    { tool: 'browser_navigate', text: 'Open https://{host}/login', to: 'login', ms: 1700 },
    { tool: 'browser_type', text: 'Type into textbox "Email"', on: 'mail', to: 'mail', ms: 1500 },
    { tool: 'browser_fill_secret', text: 'Fill in textbox "Password"', on: 'secret', to: 'secret', ms: 700 },
    { tool: 'browser_click', text: 'Click button "Sign in"', on: 'go', to: 'wrong', ms: 5200, error: 'The page answered "This password is not right". Nothing else changed. The secret "fahrplan" may be out of date.' },
    { tool: 'browser_snapshot', text: 'Read the page', ms: 500 },
    { tool: 'browser_fill_secret', text: 'Fill in textbox "Password"', on: 'secret', to: 'secret', ms: 700 },
    { tool: 'browser_click', text: 'Click button "Sign in"', on: 'go', to: 'home', ms: 1600 },
    { tool: 'browser_wait', text: 'Wait for "Departures"', ms: 2600 },
    { tool: 'browser_screenshot', text: 'Take a picture', ms: 600 },
  ],
  draw(pen, view) {
    const { accent, card, line, soft, brand } = pen.skin;
    pen.text('9:41', 28, 34, { size: 15, weight: 600 });
    pen.box(334, 22, 26, 13, accent, 3);
    if (view === 'home') {
      pen.text('Departures', 24, 100, { size: 32, weight: 700 });
      pen.text('Hauptbahnhof, platform 1 to 8', 24, 128, { color: soft });
      const trains = [['RE 3', 'Lichtenau', '14:06', ''], ['S 5', 'Airport', '14:11', '+2'], ['ICE 91', 'Westkreuz', '14:18', ''], ['RB 20', 'Seehausen', '14:24', '+8'], ['S 1', 'Old town', '14:27', ''], ['RE 7', 'Bergheim', '14:39', '']];
      trains.forEach(([name, to, at, late], index) => {
        const y = 156 + index * 98;
        pen.box(20, y, 350, 86, card, 14, line);
        pen.box(36, y + 26, 66, 34, accent, 8);
        pen.text(name!, 69, y + 48, { align: 'center', weight: 700, color: pen.skin.on });
        pen.text(to!, 118, y + 40, { size: 18, weight: 600 });
        pen.text(`Platform ${index + 1}`, 118, y + 62, { size: 13, color: soft });
        pen.text(at!, 352, y + 40, { size: 18, weight: 600, align: 'right' });
        if (late) pen.text(`${late} min`, 352, y + 62, { size: 13, align: 'right', color: accent, weight: 600 });
      });
      pen.box(0, 764, 390, 80, card);
      pen.box(0, 764, 390, 1, line);
      ['Trains', 'Tickets', 'Me'].forEach((word, at) => pen.text(word, 65 + at * 130, 808, { align: 'center', weight: 600, color: at === 0 ? accent : soft }));
      return;
    }
    pen.box(155, 130, 80, 80, accent, 22);
    pen.curve([[175, 186], [190, 156], [203, 174], [216, 152]], pen.skin.on, 6);
    pen.text(brand, 195, 262, { size: 32, weight: 700, align: 'center' });
    pen.text('Sign in to see your trains', 195, 292, { align: 'center', color: soft });
    pen.text('Email', 24, 356, { size: 14, weight: 600 });
    pen.field('mail', view === 'login' ? '' : 'mara@fahrplan.example', 'name@mail.example', 24, 366, 342, view === 'mail');
    pen.text('Password', 24, 440, { size: 14, weight: 600 });
    pen.field('secret', view === 'secret' || view === 'wrong' ? '••••••••••••' : '', 'Your password', 24, 450, 342, view === 'secret');
    if (view === 'wrong') pen.text('This password is not right', 24, 516, { size: 14, weight: 600, color: '#e0245e' });
    pen.button('go', 'Sign in', 24, 536, 342, 52);
    pen.text('Forgot your password?', 195, 630, { align: 'center', color: accent, weight: 600 });
  },
};
