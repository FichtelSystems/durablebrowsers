<script lang="ts">
  import { ApiError, type Client } from '../lib/client';
  import { failedSessions, waitLeft } from '../lib/needs';
  import { sessionLabel } from '../lib/shell';
  import type { NeedsYou, Quota, Session, State } from '../lib/types';
  import { ago } from '../lib/view';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import StateDot from './StateDot.svelte';

  let {
    client,
    snapshot,
    failedList,
    needs,
    now,
    onshow,
    onsettings,
  }: {
    client: Client;
    snapshot: State;
    failedList?: Session[];
    needs: NeedsYou;
    now: number;
    onshow: (session: string, workspace: string) => void;
    onsettings: (workspace: string) => void;
  } = $props();

  let error = $state('');
  let reasons = $state<Record<string, string>>({});

  const failed = $derived(failedSessions(failedList ? { sessions: failedList } : snapshot));
  const empty = $derived(failed.length === 0 && needs.handoffs.length === 0 && needs.approvals.length === 0 && needs.quotas.length === 0);
  const wsName = (id: string) => snapshot.workspaces.find((w) => w.id === id)?.name ?? id;
  const quotaWords: Record<Quota['setting'], string> = {
    'limits.maxSessions': 'sessions',
    'limits.maxLive': 'live browsers',
    'retention.diskQuota': 'disk',
  };

  async function run(what: () => Promise<void>) {
    error = '';
    try {
      await what();
    } catch (err) {
      error = err instanceof ApiError ? err.message : String(err);
    }
  }
</script>


<Page>
  <PageHead title="Needs you" sub="What waits for you, in every workspace" />
  {#if error}<Note bad>{error}</Note>{/if}
  {#if empty}
    <Empty icon="done" title="Nothing waits for you">
      A hand-off an agent asks for, a call that an approval rule holds, a session that failed and a limit that was reached land here.
    </Empty>
  {/if}

  {#if needs.handoffs.length > 0}
    <h2><Icon name="handoff" size={15} />Hand-offs <span class="n">{needs.handoffs.length}</span></h2>
    <List box height="40vh">
      <ul>
        {#each needs.handoffs as h (h.id)}
          <li class="handoff" data-handoff={h.id}>
            <div class="what">
              <strong>{h.ask}</strong>
              <span class="muted">{wsName(h.workspaceId)} · {h.client || 'a key'} · asked {ago(h.createdAt, now)} · {waitLeft(h.waitEndsAt, now)}</span>
            </div>
            <button class="btn" onclick={() => onshow(h.sessionId, h.workspaceId)}><Icon name="browser" size={14} />Show the page</button>
            <button class="btn quiet" onclick={() => run(() => client.handoffCancel(h.sessionId))}>Cancel</button>
            <button class="btn primary" onclick={() => run(() => client.handoffDone(h.sessionId))}><Icon name="check" size={14} />Done</button>
          </li>
        {/each}
      </ul>
    </List>
  {/if}

  {#if needs.approvals.length > 0}
    <h2><Icon name="check" size={15} />Waiting for your approval <span class="n">{needs.approvals.length}</span></h2>
    <List box height="40vh">
      <ul>
        {#each needs.approvals as a (a.id)}
          <li class="approval" data-approval={a.id}>
            <div class="what">
              <strong><span class="mono">{a.tool}</span> on <span class="mono">{a.address}</span></strong>
              {#if a.what}<span class="mono">{a.what}</span>{/if}
              <span class="muted">{wsName(a.workspaceId)} · {a.client || 'a key'} · rule <span class="mono">{a.rule}</span> · asked {ago(a.createdAt, now)} · {waitLeft(a.waitEndsAt, now)}</span>
            </div>
            <input class="field why" placeholder="Reason, if you refuse" maxlength="200" bind:value={reasons[a.id]} aria-label="Reason for refusing" />
            <button class="btn" onclick={() => onshow(a.sessionId, a.workspaceId)}><Icon name="browser" size={14} />Show the page</button>
            <button class="btn danger" onclick={() => run(() => client.approvalRefuse(a.sessionId, a.id, reasons[a.id]?.trim()))}>Refuse</button>
            <button class="btn primary" onclick={() => run(() => client.approvalApprove(a.sessionId, a.id))}><Icon name="check" size={14} />Approve</button>
          </li>
        {/each}
      </ul>
    </List>
  {/if}

  {#if failed.length > 0}
    <h2><Icon name="alert" size={15} />Failed sessions <span class="n">{failed.length}</span></h2>
    <List box height="40vh">
      <ul>
        {#each failed as s (s.id)}
          <li class="failed" data-failed={s.id}>
            <div class="what">
              <strong><StateDot state="failed" word={false} label="failed" /> {sessionLabel(s)}</strong>
              <span class="muted">{wsName(s.workspaceId)} · {s.id}{s.profile ? ' · ' + s.profile : ''} · {ago(s.lastUsedAt, now)}</span>
              <span class="reason mono">{s.reason || 'no reason given'}</span>
            </div>
            <button class="btn danger" onclick={() => run(() => client.closeSession(s.id, false))}><Icon name="power" size={14} />Close</button>
          </li>
        {/each}
      </ul>
    </List>
  {/if}

  {#if needs.quotas.length > 0}
    <h2><Icon name="limit" size={15} />Limits reached <span class="n">{needs.quotas.length}</span></h2>
    <List box height="40vh">
      <ul>
        {#each needs.quotas as q (q.id)}
          <li class="quota" data-quota={q.id}>
            <div class="what">
              <strong>{wsName(q.workspaceId)}: {quotaWords[q.setting]} full</strong>
              <span class="muted">{q.used} of {q.limit} · since {ago(q.since, now)} · setting <span class="mono">{q.setting}</span></span>
            </div>
            <button class="btn" onclick={() => onsettings(q.workspaceId)}><Icon name="settings" size={14} />Settings</button>
          </li>
        {/each}
      </ul>
    </List>
  {/if}
</Page>

<style>
  h2 {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 22px 0 10px;
    color: var(--text-2);
    font-size: 13px;
    font-weight: 600;
  }

  h2:first-of-type {
    margin-top: 0;
  }

  .n {
    padding: 0 7px;
    border-radius: 9px;
    background: var(--surface-3);
    color: var(--text-2);
    font-size: 11px;
    line-height: 18px;
  }

  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 12px 14px 12px 12px;
    border-bottom: 1px solid var(--border);
    border-left: 3px solid transparent;
  }

  li:last-child {
    border-bottom: 0;
  }

  li.handoff {
    border-left-color: var(--starting);
  }

  li.approval {
    border-left-color: var(--starting);
  }

  .why {
    flex: 0 1 220px;
    min-width: 0;
  }

  li.failed {
    border-left-color: var(--failed);
  }

  li.quota {
    border-left-color: var(--starting);
  }

  .what {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }

  .what strong {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    font-weight: 600;
  }

  .reason {
    margin-top: 3px;
    color: var(--text-2);
    word-break: break-word;
  }
</style>
