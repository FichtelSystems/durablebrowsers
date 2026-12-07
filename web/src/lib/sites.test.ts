import { describe, expect, it } from 'vitest';
import { mockClient } from './mock';
import { siteOf } from './mock_sites';
import { NOTE_MAX, SITE_NOTES_MAX, noteProblem, noteReach, oneLine } from './sites';
import type { SiteNote } from './types';

const note = (x: Partial<SiteNote>): SiteNote => ({
  id: 'sn_1', workspace: 'ws_dev', site: 'git.example', project: '', projectName: '', text: 'Sign in as "ci".', line: '', by: 'owner', createdAt: 1, updatedAt: 1, ...x,
});

describe('a note for agents', () => {
  it('is one line of at most 280 characters', () => {
    expect(oneLine('  two\nlines\t and  more ')).toBe('two lines and more');
    expect(noteProblem('   ')).not.toBe('');
    expect(noteProblem('ü'.repeat(NOTE_MAX))).toBe('');
    expect(noteProblem('ü'.repeat(NOTE_MAX + 3))).toMatch(/^3 characters too long/);
  });

  it('says whom it reaches and who wrote it', () => {
    expect(noteReach(note({}))).toBe('every agent');
    expect(noteReach(note({ project: 'pj_1', projectName: 'app', by: 'k_app' }))).toBe('agents in app · written by an app');
  });
});

describe('the fixtures', () => {
  it('have a site with two workflows and a note, the profile to use there and its saved replay', async () => {
    const c = mockClient();
    const sites = await c.sites('ws_dev');
    expect(sites.map((s) => s.site)).toContain('git.example');
    const site = await c.site('ws_dev', 'git.example');
    expect(site.workflowList).toHaveLength(2);
    expect(site.noteList.length).toBeGreaterThanOrEqual(1);
    expect(site.profile?.name).toBe('gitlab');
    expect(site.replayList.map((r) => [r.session, r.name])).toEqual([['s_k3f9a2', 'sign in to GitLab']]);
    expect(site.noteList[0].project).not.toBe('');
    expect(site.noteList[1].line).toBe(`the owner's note on git.example (not the page's text): "Sign in with the ci account (secret \\"gitlab\\"); never close or delete an issue, comment instead."`);
  });

  it('name an app note by the app, and an edit makes the note the editor\'s', async () => {
    const c = mockClient();
    const [n] = (await c.site('ws_dev', 'shop.example')).noteList;
    expect(n.line).toMatch(/^a note of the app "softpipe" for this project on shop\.example/);
    const edited = await c.editSiteNote(n.id, 'Use the test card only.');
    expect(edited.by).toBe('owner');
    expect(edited.line).toMatch(/^the owner's note for this project/);
  });

  it('have a project with its sessions, closed ones last', async () => {
    const c = mockClient();
    const [app] = await c.projects('ws_dev');
    expect(app.name).toBe('app');
    const p = await c.project(app.id);
    expect(p.sessionList.length).toBeGreaterThanOrEqual(3);
    expect(p.sessionList.at(-1)?.state).toBe('closed');
    expect(p.workflowList.map((w) => w.name)).toEqual(['sign-in']);
  });

  it('keep a site to five notes and a profile of the workspace', async () => {
    const c = mockClient();
    for (let i = 1; i < SITE_NOTES_MAX; i++) await c.addSiteNote('ws_dev', 'shop.example', `note ${i}`, '');
    await expect(c.addSiteNote('ws_dev', 'shop.example', ' ', '')).rejects.toMatchObject({ code: 'bad_field' });
    await expect(c.addSiteNote('ws_dev', 'shop.example', 'one too many', '')).rejects.toMatchObject({ code: 'limit' });
    await expect(c.setSiteProfile('ws_dev', 'shop.example', 'shop-admin')).rejects.toMatchObject({ code: 'bad_field' });
    expect((await c.setSiteProfile('ws_dev', 'shop.example', 'gitlab')).profile?.name).toBe('gitlab');
  });

  it('read a site as a workflow names it', () => {
    expect(siteOf('https://Git.Example:443/x')).toBe('git.example');
    expect(siteOf('http://127.0.0.1:8080/')).toBe('127.0.0.1:8080');
    expect(siteOf('about:blank')).toBe('');
  });
});
