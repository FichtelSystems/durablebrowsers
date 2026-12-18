import { describe, expect, it } from 'vitest';
import type { ReplayStep, WorkflowStep } from './types';
import { bySite, cleanStep, editLocator, expectText, locatorText, mayDropEdits, missing, pickable, picksOf, syncParams, valueText, type Choice } from './workflows';

const button = { v: 1, role: 'button', name: 'Sign in', nth: 1, of: 1 };
const field = { v: 1, role: 'textbox', name: 'User', nth: 1, of: 1 };
const rs = (n: number, tool: string, args: string, extra: Partial<ReplayStep> = {}): ReplayStep => ({
  n,
  tool,
  args,
  elements: [],
  urlBefore: 'https://shop.test/login',
  urlAfter: 'https://shop.test/login',
  at: n,
  failed: false,
  ...extra,
});

const signIn: ReplayStep[] = [
  rs(1, 'browser_navigate', 'url=https://shop.test', { urlBefore: 'about:blank' }),
  rs(2, 'browser_type', 'ref=e1 text=••••', { elements: [{ ref: 'e1', line: 'textbox "User" [ref=e1]', locator: field }] }),
  rs(3, 'browser_fill_secret', 'ref=e2 secret=shop', { elements: [{ ref: 'e2', locator: { ...field, name: 'Password' } }] }),
  rs(4, 'browser_click', 'ref=e3', { elements: [{ ref: 'e3', locator: button }], urlAfter: 'https://shop.test/home' }),
  rs(5, 'browser_evaluate', 'code=••••'),
];

describe('locators', () => {
  it('reads as the daemon says it', () => {
    expect(locatorText(button)).toBe('button "Sign in"');
    expect(locatorText({ v: 1, role: 'button', name: 'Delete', nth: 2, of: 3, near: { role: 'heading', name: 'Row 2' }, frames: [{ name: 'Shop', nth: 1 }] })).toBe(
      'button "Delete" (2 of 3) under heading "Row 2" in iframe "Shop"',
    );
    expect(locatorText({ v: 1, role: 'link', nth: 1, of: 1, near: { role: 'navigation' } })).toBe('link in navigation');
  });

  it('is edited by role, name and place, and keeps the rest', () => {
    const l = editLocator({ ...button, near: { role: 'form', name: 'Login' } }, 'button', ' Log in ', 2);
    expect(l).toEqual({ v: 1, role: 'button', name: 'Log in', nth: 2, of: 2, near: { role: 'form', name: 'Login' } });
    expect(editLocator(undefined, 'link', '', 0)).toEqual({ v: 1, role: 'link', nth: 1, of: 1 });
  });
});

describe('steps', () => {
  it('say where their value comes from and what they expect', () => {
    expect(valueText({ tool: 'browser_type', param: 'user' })).toBe('{user}');
    expect(valueText({ tool: 'browser_fill_secret', secret: 'shop' })).toBe('secret "shop"');
    expect(valueText({ tool: 'browser_press', value: 'Enter' })).toBe('"Enter"');
    expect(valueText({ tool: 'browser_navigate', value: 'https://shop.test/' })).toBe('https://shop.test/');
    expect(expectText({ tool: 'browser_click', expect: { url: 'https://shop.test/home', shows: button } })).toBe('address https://shop.test/home · shows button "Sign in"');
  });

  it('are sent without empty members', () => {
    const s: WorkflowStep = { tool: 'browser_type', locator: field, value: '', param: 'user', options: { clear: true, submit: false }, expect: { url: ' ' }, from: 2 };
    expect(cleanStep(s)).toEqual({ tool: 'browser_type', locator: field, param: 'user', options: { clear: true }, from: 2 });
    // A fill of a secret never sends a value.
    expect(cleanStep({ tool: 'browser_fill_secret', locator: field, secret: 'shop', value: 'hunter2' })).toEqual({ tool: 'browser_fill_secret', locator: field, secret: 'shop' });
  });
});

describe('a replay chosen for a workflow', () => {
  it('says which steps a workflow can take and what they need', () => {
    expect(pickable(signIn[0])).toEqual({ ok: true, why: '', needsValue: false, fields: 1, password: [false] });
    expect(pickable(rs(9, 'browser_select', 'ref=e1 values=••••(2)', { elements: [{ ref: 'e1', locator: field }] })).why).toBe('it chose several options: a workflow takes one');
    expect(pickable(rs(12, 'browser_click', 'ref=e1 x=•••• y=••••', { elements: [{ ref: 'e1', locator: field }] })).why).toBe('it acted at a point in its element: a workflow acts on the middle');
    expect(pickable(rs(10, 'browser_dialog', 'accept=true text=••••')).needsValue).toBe(true);
    expect(pickable(rs(11, 'browser_dialog', 'accept=false')).needsValue).toBe(false);
    expect(pickable(signIn[1]).needsValue).toBe(true);
    expect(pickable(signIn[2]).needsValue).toBe(false);
    expect(pickable(signIn[4]).ok).toBe(false);
    expect(pickable({ ...signIn[3], failed: true }).why).toBe('it failed');
    expect(pickable({ ...signIn[3], elements: [{ ref: 'e3' }] }).why).toBe('its element was not found again');
    expect(pickable(rs(6, 'browser_press', 'key=Enter')).needsValue).toBe(false);
    expect(pickable(rs(7, 'browser_press', 'key=••••')).needsValue).toBe(true);
  });

  it('makes one parameter of the user name and none of the password', () => {
    const chosen = new Map<number, Choice>([
      [1, { fields: [{ param: '', value: '' }] }],
      [2, { fields: [{ param: 'user', value: '' }] }],
      [3, { fields: [{ param: '', value: '' }] }],
      [4, { fields: [{ param: '', value: '' }] }],
    ]);
    expect(picksOf(signIn, chosen)).toEqual([{ step: 1 }, { step: 2, param: 'user' }, { step: 3 }, { step: 4 }]);
    expect(missing(signIn, chosen)).toEqual([]);
    chosen.set(2, { fields: [{ param: '', value: '' }] });
    expect(missing(signIn, chosen)).toEqual([2]);
  });

  it('takes a parameter for a field that took a password, never a value', () => {
    const typed = rs(12, 'browser_type', 'ref=e2 text=••••', { elements: [{ ref: 'e2', locator: field, password: true }] });
    expect(pickable(typed).password).toEqual([true]);
    const chosen = new Map<number, Choice>([[12, { fields: [{ param: '', value: 'hunter2' }] }]]);
    expect(missing([typed], chosen)).toEqual([12]);
    expect(picksOf([typed], chosen)).toEqual([{ step: 12 }]);
    chosen.set(12, { fields: [{ param: 'pw', value: '' }] });
    expect(missing([typed], chosen)).toEqual([]);
    expect(picksOf([typed], chosen)).toEqual([{ step: 12, param: 'pw' }]);
  });

  it('picks each field of a fill of several', () => {
    const fill = rs(8, 'browser_fill', 'fields=••••', { elements: [{ ref: 'e1', locator: field }, { ref: 'e2', locator: field }] });
    expect(pickable(fill).fields).toBe(2);
    const chosen = new Map<number, Choice>([[8, { fields: [{ param: 'a', value: '' }, { param: '', value: 'fixed' }] }]]);
    expect(picksOf([fill], chosen)).toEqual([
      { step: 8, field: 1, param: 'a' },
      { step: 8, field: 2, value: 'fixed' },
    ]);
  });
});

describe('parameters', () => {
  it('follow the steps: kept, made of the kind a step needs, dropped when unused', () => {
    const params = syncParams(
      [
        { name: 'user', kind: 'text', about: 'who' },
        { name: 'old', kind: 'text' },
      ],
      [
        { tool: 'browser_type', locator: field, param: 'user' },
        { tool: 'browser_fill_secret', locator: field, param: 'account' },
        { tool: 'browser_type', locator: field, param: 'user' },
      ],
    );
    expect(params).toEqual([
      { name: 'user', kind: 'text', about: 'who' },
      { name: 'account', kind: 'secret' },
    ]);
  });
});

it('asks before dropping edits, and only when there are some', () => {
  const asked: string[] = [];
  const say = (answer: boolean) => (q: string) => (asked.push(q), answer);
  expect(mayDropEdits(false, say(false))).toBe(true);
  expect(asked).toEqual([]);
  expect(mayDropEdits(true, say(false))).toBe(false);
  expect(mayDropEdits(true, say(true))).toBe(true);
  expect(asked.length).toBe(2);
});

it('groups workflows by site', () => {
  const w = (id: string, site: string) => ({ id, workspace: 'ws', name: id, site, project: '', projectName: '', version: 1, steps: 1, params: [], createdAt: 0, updatedAt: 0 });
  expect(bySite([w('a', 'shop.test'), w('b', 'git.test'), w('c', 'shop.test')]).map((g) => [g.site, g.workflows.map((x) => x.id)])).toEqual([
    ['git.test', ['b']],
    ['shop.test', ['a', 'c']],
  ]);
});
