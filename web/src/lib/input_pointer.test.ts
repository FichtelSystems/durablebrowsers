import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { buttonInput, compositionInput, heldButton, modifiersOf, moveInput, rateLimited } from './input';

const rect = { left: 100, top: 50, width: 400, height: 200 };
const at = (clientX: number, clientY: number) => ({ clientX, clientY });

describe('pointer input', () => {
  it('scales a place on the picture to fractions, whatever size it is shown at', () => {
    expect(moveInput(rect, { ...at(300, 150), buttons: 0 })).toEqual({ kind: 'move', x: 0.5, y: 0.5, button: undefined, modifiers: undefined });
    const small = { left: 0, top: 0, width: 40, height: 20 };
    expect(moveInput(small, { ...at(20, 10), buttons: 0 })).toMatchObject({ x: 0.5, y: 0.5 });
  });

  it('sends a hover only over the picture, and a drag also outside it, at its edge', () => {
    expect(moveInput(rect, { ...at(600, 150), buttons: 0 })).toBeNull();
    expect(moveInput(rect, { ...at(600, 0), buttons: 1 }, true)).toMatchObject({ kind: 'move', x: 1, y: 0, button: 'left' });
  });

  it('names the button held', () => {
    expect(heldButton(0)).toBeUndefined();
    expect(heldButton(1)).toBe('left');
    expect(heldButton(2)).toBe('right');
    expect(heldButton(4)).toBe('middle');
    expect(heldButton(5)).toBe('left');
  });

  it('presses and releases with the button, the click count and the modifiers', () => {
    expect(buttonInput('down', rect, { ...at(200, 100), button: 2, detail: 1 })).toMatchObject({ kind: 'down', button: 'right', double: undefined });
    expect(buttonInput('down', rect, { ...at(200, 100), button: 0, detail: 2, shiftKey: true })).toMatchObject({ button: 'left', double: true, modifiers: ['Shift'] });
    expect(buttonInput('down', rect, { ...at(200, 100), button: 1 })).toMatchObject({ button: 'middle' });
    expect(buttonInput('down', rect, { ...at(200, 100), button: 3 })).toBeNull();
    expect(buttonInput('down', rect, { ...at(0, 0), button: 0 })).toBeNull();
    expect(buttonInput('up', rect, { ...at(0, 0), button: 0 })).toMatchObject({ kind: 'up', x: 0, y: 0 });
  });

  it('lists the modifiers held in the order the daemon reads them', () => {
    expect(modifiersOf({})).toBeUndefined();
    expect(modifiersOf({ shiftKey: true, ctrlKey: true, altKey: true, metaKey: true })).toEqual(['Control', 'Alt', 'Meta', 'Shift']);
  });

  it('sends what an input method composed as text, and nothing for a cancelled composition', () => {
    expect(compositionInput('日本語')).toEqual({ kind: 'text', text: '日本語' });
    expect(compositionInput('')).toBeNull();
  });
});

describe('rateLimited', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('sends the first at once and then the newest, at most once in the time', () => {
    const got: number[] = [];
    const r = rateLimited<number>((v) => got.push(v), 40);
    for (let i = 1; i <= 5; i++) r.push(i);
    expect(got).toEqual([1]);
    vi.advanceTimersByTime(40);
    expect(got).toEqual([1, 5]);
    vi.advanceTimersByTime(40);
    expect(got).toEqual([1, 5]);
    r.push(6);
    expect(got).toEqual([1, 5, 6]);
    r.push(7);
    expect(got).toEqual([1, 5, 6]);
  });

  it('flushes what waits, so that a press comes after the move before it, and cancels', () => {
    const got: number[] = [];
    const r = rateLimited<number>((v) => got.push(v), 40);
    r.push(1);
    r.push(2);
    r.flush();
    expect(got).toEqual([1, 2]);
    r.flush();
    expect(got).toEqual([1, 2]);
    r.push(3);
    r.cancel();
    vi.advanceTimersByTime(100);
    expect(got).toEqual([1, 2]);
  });
});
