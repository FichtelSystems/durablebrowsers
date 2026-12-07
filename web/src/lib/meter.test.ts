import { describe, expect, it } from 'vitest';
import { meterLevel } from './meter';

describe('meterLevel', () => {
  it('is empty without a budget or a use', () => {
    expect(meterLevel(0, 10)).toEqual({ share: 0, level: 'ok' });
    expect(meterLevel(5, 0)).toEqual({ share: 0, level: 'ok' });
    expect(meterLevel(Number.NaN, 10)).toEqual({ share: 0, level: 'ok' });
  });

  it('is high from 90 % and over above the budget, never more than full', () => {
    expect(meterLevel(4, 20)).toEqual({ share: 0.2, level: 'ok' });
    expect(meterLevel(9, 10)).toEqual({ share: 0.9, level: 'high' });
    expect(meterLevel(10, 10)).toEqual({ share: 1, level: 'high' });
    expect(meterLevel(12, 10)).toEqual({ share: 1, level: 'over' });
  });
});
