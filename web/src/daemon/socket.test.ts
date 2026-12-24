import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { Door } from './door.ts';
import { readFrame, writeFrame, type Frame } from './frame.ts';
import { LiveSocket, type LinkState, type Wire } from './socket.ts';
import type { Access, Told } from './types.ts';

class FakeWire implements Wire {
  binaryType = '';
  onmessage: Wire['onmessage'] = null;
  onclose: Wire['onclose'] = null;
  sent: unknown[] = [];
  url: string;
  protocols: string[];
  constructor(url: string, protocols: string[]) {
    this.url = url;
    this.protocols = protocols;
  }
  send(text: string) {
    this.sent.push(JSON.parse(text));
  }
  close() {
    this.onclose?.();
  }
  tell(told: Told | ArrayBuffer) {
    this.onmessage?.({ data: told instanceof ArrayBuffer ? told : JSON.stringify(told) });
  }
}

const STATE: Told = { type: 'state', version: '2.0.0', projects: [], browsers: [] };

function setUp() {
  const wires: FakeWire[] = [];
  const told: Told[] = [];
  const frames: Frame[] = [];
  const states: LinkState[] = [];
  let tokens = 0;
  const ask = vi.fn(async (): Promise<Access> => ({ url: 'http://127.0.0.1:9', token: `dbv_${++tokens}` }));
  const door = new Door(ask);
  const socket = new LiveSocket(
    door,
    (url, protocols) => {
      const wire = new FakeWire(url, protocols);
      wires.push(wire);
      return wire;
    },
    { told: (one) => told.push(one), picture: (frame) => frames.push(frame), state: (state) => states.push(state) },
  );
  return { wires, told, frames, states, ask, door, socket, now: () => wires.at(-1)! };
}

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

test('it opens with the protocol and the token', async () => {
  const { socket, now, states } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  expect(now().url).toBe('ws://127.0.0.1:9/view/live');
  expect(now().protocols).toEqual(['durablebrowsers.view.1', 'dbv_1']);
  now().tell(STATE);
  expect(states).toEqual(['connecting', 'open']);
  await vi.advanceTimersByTimeAsync(5000);
  expect(states.at(-1)).toBe('open');
});

test('after a gap it comes back on a new token and watches the same again', async () => {
  const { socket, now, wires, told, states } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  now().tell(STATE);
  const browsers = [{ id: 's_a', width: 640, wait: 0 }];
  socket.watch(browsers);
  socket.watch(browsers);
  expect(now().sent).toEqual([{ type: 'watch', browsers }]);

  now().close();
  socket.watch([{ id: 's_b', width: 320, wait: 0 }]);
  await vi.advanceTimersByTimeAsync(200);
  expect(wires).toHaveLength(2);
  expect(now().protocols[1]).toBe('dbv_2');
  expect(now().sent).toEqual([]);
  now().tell(STATE);
  expect(now().sent).toEqual([{ type: 'watch', browsers: [{ id: 's_b', width: 320, wait: 0 }] }]);
  expect(told).toHaveLength(2);
  expect(states).not.toContain('away');
});

test('a state in between is a state, not a new beginning', async () => {
  const { socket, now, told, states } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  now().tell(STATE);
  socket.watch([{ id: 's_a', width: 640, wait: 0 }]);
  now().tell(STATE);
  expect(told).toHaveLength(2);
  expect(now().sent).toHaveLength(1);
  expect(states).toEqual(['connecting', 'open']);
});

test('a daemon that refuses is said to be away, and asked again less and less often', async () => {
  const { socket, now, wires, states } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  for (let tries = 0; tries < 4; tries++) {
    now().close();
    await vi.advanceTimersByTimeAsync(4100);
  }
  expect(states.at(-1)).toBe('away');
  expect(wires.length).toBeLessThan(8);
  now().tell(STATE);
  expect(states.at(-1)).toBe('open');
});

test('a socket that says nothing is given up', async () => {
  const { socket, wires } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(5200);
  expect(wires.length).toBeGreaterThan(1);
});

test('a stopped one does not come back', async () => {
  const { socket, now, wires } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  now().tell(STATE);
  socket.stop();
  await vi.advanceTimersByTimeAsync(20_000);
  expect(wires).toHaveLength(1);
});

test('a picture is told once and answered with seen', async () => {
  const { socket, now, frames } = setUp();
  socket.start();
  await vi.advanceTimersByTimeAsync(0);
  now().tell(STATE);
  now().tell(writeFrame('s_a', 1280, 800, new Uint8Array([255, 216, 9])));
  expect(frames).toHaveLength(1);
  expect(frames[0]).toMatchObject({ id: 's_a', width: 1280, height: 800 });
  expect([...frames[0]!.jpeg]).toEqual([255, 216, 9]);
  socket.seen('s_a');
  expect(now().sent).toEqual([{ type: 'seen', id: 's_a' }]);
});

test('what is no picture is none', () => {
  expect(readFrame(new ArrayBuffer(0))).toBeNull();
  expect(readFrame(new Uint8Array([2, 1, 65, 0, 1, 0, 1, 9]).buffer)).toBeNull();
  expect(readFrame(new Uint8Array([1, 200, 65]).buffer)).toBeNull();
});

test('a token that ended is asked for once, by whoever sees it first', async () => {
  const { door, ask } = setUp();
  const first = await door.get();
  await Promise.all([door.end(first), door.end(first)]);
  const second = await door.get();
  await door.end(first);
  expect(await door.get()).toBe(second);
  expect(ask).toHaveBeenCalledTimes(2);
});
