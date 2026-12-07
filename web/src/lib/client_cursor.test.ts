import { describe, expect, it } from 'vitest';
import { httpClient, type Net } from './client';

class FakeSocket {
  binaryType = '';
  onmessage: ((ev: { data: unknown }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  readyState = 0;
  sent: string[] = [];
  constructor(public url: string) {}
  send(data: string) {
    this.sent.push(data);
  }
  close() {}
  receive(msg: unknown) {
    this.onmessage?.({ data: JSON.stringify(msg) });
  }
}

function net() {
  const sockets: FakeSocket[] = [];
  const n: Net = {
    origin: 'http://127.0.0.1:4330',
    keys: { load: async () => null, save: async () => {}, clear: async () => {} },
    socket: (url) => {
      const s = new FakeSocket(url);
      sockets.push(s);
      return s as unknown as WebSocket;
    },
    fetch: async () => new Response(JSON.stringify({ ticket: 'st1' }), { status: 200 }),
  };
  return { n, sockets };
}

const until = async (cond: () => boolean, ms = 3000) => {
  const end = Date.now() + ms;
  while (!cond()) {
    if (Date.now() > end) throw new Error('waited in vain');
    await new Promise((r) => setTimeout(r, 5));
  }
};

describe("the live socket's cursor", () => {
  it('asks for aims, hands them and the refs on, and sends the switch', async () => {
    const { n, sockets } = net();
    const aims: unknown[] = [];
    const refs: unknown[] = [];
    const live = httpClient(n).live(
      's_a',
      1280,
      () => {},
      () => {},
      undefined,
      { aim: (a) => aims.push(a), refs: (r) => refs.push(r), showRefs: true },
    );
    await until(() => sockets.length === 1);
    expect(sockets[0].url).toBe('ws://127.0.0.1:4330/api/v1/sessions/s_a/live?width=1280&aim=1&refs=1&ticket=st1');
    const one = {
      tab: 't1',
      ref: 'e5',
      tool: 'browser_click',
      client: 'claude-code',
      box: [0.1, 0.2, 0.3, 0.1],
      point: [0.25, 0.25],
    };
    sockets[0].receive({ aim: one });
    sockets[0].receive({
      refs: {
        tab: 't1',
        boxes: [
          { ref: 'e5', box: [0.1, 0.2, 0.3, 0.1] },
          { ref: 'bad', box: [1] },
        ],
      },
    });
    sockets[0].receive({ aim: { box: ['x'], point: [0, 0] } });
    expect(aims).toEqual([one]);
    expect(refs).toEqual([{ tab: 't1', boxes: [{ ref: 'e5', box: [0.1, 0.2, 0.3, 0.1] }] }]);
    live.showRefs(false);
    expect(sockets[0].sent).toEqual([]);
    sockets[0].readyState = 1;
    live.showRefs(false);
    expect(sockets[0].sent).toEqual(['{"refs":false}']);
  });

  it('asks for nothing of the kind without the hooks', async () => {
    const { n, sockets } = net();
    httpClient(n).live(
      's_a',
      480,
      () => {},
      () => {},
    );
    await until(() => sockets.length === 1);
    expect(sockets[0].url).toBe('ws://127.0.0.1:4330/api/v1/sessions/s_a/live?width=480&ticket=st1');
  });
});
