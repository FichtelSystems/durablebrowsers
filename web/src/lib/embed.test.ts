import { describe, expect, it } from 'vitest';
import { ENDED, GONE, MAX_FAILS, NOT_LIVE, afterClose, embedTarget, liveURL, stateText } from './embed';

describe('the embed address', () => {
  it('names a session and a view token', () => {
    expect(embedTarget({ pathname: '/embed/s_k3f9a2', search: '?t=dbv_abc_123' })).toEqual({ session: 's_k3f9a2', token: 'dbv_abc_123' });
  });

  it('is nothing without a view token, or for another path', () => {
    expect(embedTarget({ pathname: '/embed/s_k3f9a2', search: '' })).toBeNull();
    expect(embedTarget({ pathname: '/embed/s_k3f9a2', search: '?t=dbk_abc_123' })).toBeNull();
    expect(embedTarget({ pathname: '/embed/s_k3f9a2/x', search: '?t=dbv_abc_123' })).toBeNull();
    expect(embedTarget({ pathname: '/sessions/s_k3f9a2', search: '?t=dbv_abc_123' })).toBeNull();
  });
});

describe('the live socket of a view link', () => {
  const t = { session: 's_k3f9a2', token: 'dbv_abc_1+2' };

  it('opens with the view token and nothing else', () => {
    const u = liveURL({ protocol: 'http:', host: '127.0.0.1:4330' }, t, 800);
    expect(u).toBe('ws://127.0.0.1:4330/api/v1/sessions/s_k3f9a2/live?width=800&view=dbv_abc_1%2B2');
    expect(u).not.toContain('ticket');
  });

  it('asks for a width the daemon takes', () => {
    expect(liveURL({ protocol: 'http:', host: 'h' }, t, 20)).toContain('width=160');
    expect(liveURL({ protocol: 'http:', host: 'h' }, t, 5000)).toContain('width=1920');
  });
});

describe('after the socket closed', () => {
  it('ends for a token that ended and a session that closed', () => {
    expect(afterClose(ENDED, 1)).toEqual({ state: 'ended', retryIn: null });
    expect(afterClose(GONE, 1)).toEqual({ state: 'ended', retryIn: null });
  });

  it('waits for a session that sleeps', () => {
    expect(afterClose(NOT_LIVE, 1)).toEqual({ state: 'asleep', retryIn: 5000 });
  });

  it('tries again later, and gives up after a few refusals', () => {
    expect(afterClose(1006, 1)).toEqual({ state: 'waiting', retryIn: 500 });
    expect(afterClose(1006, 3)).toEqual({ state: 'waiting', retryIn: 2000 });
    expect(afterClose(1006, MAX_FAILS)).toEqual({ state: 'ended', retryIn: null });
  });

  it('says so', () => {
    expect(stateText('live')).toBe('');
    expect(stateText('ended')).toMatch(/ended/);
  });
});
