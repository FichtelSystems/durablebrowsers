import { describe, expect, it } from 'vitest';
import { applyTheme, asTheme } from './theme';

describe('theme', () => {
  it('is dark until light is chosen', () => {
    expect(asTheme(undefined)).toBe('dark');
    expect(asTheme('nonsense')).toBe('dark');
    expect(asTheme('light')).toBe('light');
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
