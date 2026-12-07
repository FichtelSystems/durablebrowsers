import { describe, expect, it } from 'vitest';
import { mockClient } from './mock';
import { failedSessions, needsCount, waitLeft } from './needs';

describe('needs you, on the fixtures', () => {
  it('shows a hand-off, and Done removes it', async () => {
    const c = mockClient();
    const before = (await c.state()).needsYou!;
    expect(before.handoffs.map((h) => h.id)).toContain('h_login01');
    await c.handoffDone('s_k3f9a2');
    const after = (await c.state()).needsYou!;
    expect(after.handoffs.map((h) => h.id)).not.toContain('h_login01');
    expect(after.handoffs).toHaveLength(before.handoffs.length - 1);
  });

  it('refuses Done on a hand-off that is gone', async () => {
    const c = mockClient();
    await c.handoffDone('s_k3f9a2');
    await expect(c.handoffDone('s_k3f9a2')).rejects.toMatchObject({ status: 404 });
  });

  it('Cancel removes a hand-off too', async () => {
    const c = mockClient();
    await c.handoffCancel('s_r9a5h8');
    expect((await c.state()).needsYou!.handoffs.map((h) => h.id)).not.toContain('h_captcha2');
  });

  it('shows a call that waits for approval, and approving or refusing removes it', async () => {
    const c = mockClient();
    expect((await c.state()).needsYou!.approvals.map((a) => a.id)).toEqual(['a_buy00001']);
    await c.approvalRefuse('s_r9a5h8', 'a_buy00001', 'too dear');
    expect((await c.state()).needsYou!.approvals).toHaveLength(0);
    await expect(c.approvalApprove('s_r9a5h8', 'a_buy00001')).rejects.toMatchObject({ status: 404 });
  });

  it('answers 409 to an approval id that is not the one waiting', async () => {
    const c = mockClient();
    await expect(c.approvalApprove('s_r9a5h8', 'a_gone0000')).rejects.toMatchObject({ status: 409 });
    expect((await c.state()).needsYou!.approvals).toHaveLength(1);
  });

  it('counts hand-offs, approvals, failed sessions and quotas', async () => {
    const c = mockClient();
    const state = await c.state();
    const needs = state.needsYou!;
    expect(failedSessions(state).map((s) => s.id)).toEqual(['s_x2v6t9']);
    expect(needsCount(state, needs)).toBe(1 + needs.handoffs.length + needs.approvals.length + needs.quotas.length);
  });
});

describe('a wait', () => {
  it('is told in what is left of it', () => {
    expect(waitLeft(0, 1000)).toBe('waits without end');
    expect(waitLeft(1000, 5000)).toBe('the call gave up');
    expect(waitLeft(31_000, 1000)).toBe('30 s left');
    expect(waitLeft(1000 + 8 * 60_000, 1000)).toBe('8 min left');
  });
});
