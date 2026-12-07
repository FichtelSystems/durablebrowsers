import type { NeedsYou, Session, State } from './types';

export const noNeeds: NeedsYou = { handoffs: [], approvals: [], quotas: [] };

export function failedSessions(state: Pick<State, 'sessions'>): Session[] {
  return state.sessions.filter((s) => s.state === 'failed').sort((a, b) => b.lastUsedAt - a.lastUsedAt);
}

export function needsCount(state: State, needs: NeedsYou): number {
  return state.counts.failed + needs.handoffs.length + (needs.approvals?.length ?? 0) + needs.quotas.length;
}

export function waitLeft(waitEndsAt: number, now: number): string {
  if (!waitEndsAt) return 'waits without end';
  const s = Math.round((waitEndsAt - now) / 1000);
  if (s <= 0) return 'the call gave up';
  if (s < 60) return `${s} s left`;
  return `${Math.ceil(s / 60)} min left`;
}
