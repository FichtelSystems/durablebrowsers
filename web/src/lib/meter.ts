export type MeterLevel = 'ok' | 'high' | 'over';

export function meterLevel(used: number, of: number): { share: number; level: MeterLevel } {
  if (!(of > 0) || !(used > 0)) return { share: 0, level: 'ok' };
  const raw = used / of;
  return { share: Math.min(raw, 1), level: raw > 1 ? 'over' : raw >= 0.9 ? 'high' : 'ok' };
}
