import { describe, expect, it } from 'vitest';
import { clickInput, fraction, keyChord, keyInput, textInput, wheelInput } from './input';

const key = (k: string, mods: Partial<Record<'ctrlKey' | 'altKey' | 'metaKey' | 'shiftKey', boolean>> = {}) =>
  keyChord({ key: k, ctrlKey: false, altKey: false, metaKey: false, shiftKey: false, ...mods });

describe('keys', () => {
  it('sends characters as they are, shifted ones without a Shift of their own', () => {
    expect(key('a')).toBe('a');
    expect(key('A', { shiftKey: true })).toBe('A');
    expect(key('!', { shiftKey: true })).toBe('!');
    expect(key('é')).toBe('é');
  });

  it('names a space and the keys the daemon knows', () => {
    expect(key(' ')).toBe('Space');
    expect(key('Enter')).toBe('Enter');
    expect(key('Tab', { shiftKey: true })).toBe('Shift+Tab');
    expect(key('ArrowDown')).toBe('ArrowDown');
    expect(key('F5')).toBe('F5');
  });

  it('puts the modifiers in front', () => {
    expect(key('a', { ctrlKey: true })).toBe('Control+a');
    expect(key('Backspace', { ctrlKey: true, shiftKey: true })).toBe('Control+Shift+Backspace');
  });

  it('leaves out a modifier alone, an unknown key and a paste', () => {
    expect(key('Shift', { shiftKey: true })).toBeNull();
    expect(key('CapsLock')).toBeNull();
    expect(key('Dead')).toBeNull();
    expect(key('v', { ctrlKey: true })).toBeNull();
    expect(key('V', { metaKey: true })).toBeNull();
  });
});

describe('AltGr', () => {
  const alt = (k: string, mods: Partial<Record<'ctrlKey' | 'altKey' | 'altGraph', boolean>>) =>
    keyInput({ key: k, ctrlKey: false, altKey: false, metaKey: false, shiftKey: false, ...mods });

  it('sends a character typed with AltGr as text, however the browser reports it', () => {
    expect(alt('@', { altGraph: true })).toEqual({ kind: 'text', text: '@' });
    expect(alt('€', { ctrlKey: true, altKey: true })).toEqual({ kind: 'text', text: '€' });
    expect(alt('\\', { ctrlKey: true, altKey: true, altGraph: true })).toEqual({ kind: 'text', text: '\\' });
  });

  it('leaves Ctrl+Alt with a named key, and a plain Alt, as chords', () => {
    expect(alt('Delete', { ctrlKey: true, altKey: true })).toEqual({ kind: 'key', key: 'Control+Alt+Delete' });
    expect(alt('a', { altKey: true })).toEqual({ kind: 'key', key: 'Alt+a' });
    expect(alt('a', { ctrlKey: true })).toEqual({ kind: 'key', key: 'Control+a' });
  });
});

describe('the pointer', () => {
  const rect = { left: 100, top: 50, width: 200, height: 100 };

  it('is a fraction of the picture, and nothing outside it', () => {
    expect(fraction(rect, 200, 100)).toEqual({ x: 0.5, y: 0.5 });
    expect(fraction(rect, 99, 100)).toBeNull();
    expect(fraction(rect, 200, 151)).toBeNull();
    expect(fraction({ ...rect, width: 0 }, 100, 50)).toBeNull();
  });

  it('clicks with the button that was pressed, twice on a double click', () => {
    expect(clickInput(rect, { clientX: 300, clientY: 150, button: 0, detail: 1 })).toEqual({ kind: 'click', x: 1, y: 1, button: 'left', double: undefined });
    expect(clickInput(rect, { clientX: 100, clientY: 50, button: 0, detail: 2 })).toMatchObject({ double: true });
    expect(clickInput(rect, { clientX: 100, clientY: 50, button: 2 })).toMatchObject({ button: 'right' });
    expect(clickInput(rect, { clientX: 100, clientY: 50, button: 4 })).toBeNull();
  });

  it('turns the wheel in pixels, at most 5000', () => {
    expect(wheelInput(rect, { clientX: 200, clientY: 100, deltaX: 0, deltaY: 3, deltaMode: 1 })).toMatchObject({ dy: 48 });
    expect(wheelInput(rect, { clientX: 200, clientY: 100, deltaX: 0, deltaY: 90000, deltaMode: 0 })).toMatchObject({ dy: 5000 });
    expect(wheelInput(rect, { clientX: 0, clientY: 0, deltaX: 0, deltaY: 1, deltaMode: 0 })).toBeNull();
  });
});

describe('pasted text', () => {
  it('is cut to what one message takes, and empty text is not sent', () => {
    expect(textInput('')).toBeNull();
    expect(textInput('abc')).toEqual({ kind: 'text', text: 'abc' });
    const cut = textInput('😀'.repeat(3000));
    expect(cut && cut.kind === 'text' && [...cut.text].length).toBe(2000);
  });
});
