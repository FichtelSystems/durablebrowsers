import { describe, expect, it } from 'vitest';
import { applyTheme, readTheme, saveTheme } from './theme';

function store(initial?: string) {
  const m = new Map<string, string>(initial ? [['theme', initial]] : []);
  return { getItem: (k: string) => m.get(k) ?? null, setItem: (k: string, v: string) => void m.set(k, v) };
}

describe('theme', () => {
  it('is dark until light is chosen', () => {
    expect(readTheme(store())).toBe('dark');
    expect(readTheme(store('nonsense'))).toBe('dark');
    expect(readTheme(store('light'))).toBe('light');
  });

  it('remembers the choice', () => {
    const s = store();
    saveTheme(s, 'light');
    expect(readTheme(s)).toBe('light');
    saveTheme(s, 'dark');
    expect(readTheme(s)).toBe('dark');
  });

  it('survives a store that throws', () => {
    const broken = {
      getItem: () => {
        throw new Error('no');
      },
      setItem: () => {
        throw new Error('no');
      },
    };
    expect(readTheme(broken)).toBe('dark');
    expect(() => saveTheme(broken, 'light')).not.toThrow();
  });

  it('sets and clears data-theme', () => {
    const attrs = new Map<string, string>();
    const root = { setAttribute: (k: string, v: string) => attrs.set(k, v), removeAttribute: (k: string) => attrs.delete(k) } as unknown as HTMLElement;
    applyTheme(root, 'light');
    expect(attrs.get('data-theme')).toBe('light');
    applyTheme(root, 'dark');
    expect(attrs.has('data-theme')).toBe(false);
  });
});
