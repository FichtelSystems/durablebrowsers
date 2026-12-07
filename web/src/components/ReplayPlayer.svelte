<script lang="ts">
  // The owner keeps, names, exports and deletes it here; what is shown is what the daemon kept, which
  // never holds typed text.
  import { onDestroy } from 'svelte';
  import { ApiError, type Client } from '../lib/client';
  import { PictureCache } from '../lib/pictures';
  import {
    advance,
    buildTimeline,
    clock,
    cleanName,
    DEFAULT_SPEED,
    exportName,
    isKept,
    outlinesFor,
    playerKey,
    replayTitle,
    slotAt,
    SPEEDS,
    speedBy,
    speedText,
    spanText,
    startOf,
    stepAt,
    stepBy,
    stepText,
    upcoming,
    type Speed,
  } from '../lib/replay';
  import { isTyping } from '../lib/shell';
  import type { Replay, ReplayShot } from '../lib/types';
  import { ago } from '../lib/view';
  import { sizeText } from '../lib/profiles';
  import Empty from './Empty.svelte';
  import Icon from './Icon.svelte';
  import List from './List.svelte';
  import Note from './Note.svelte';
  import Page from './Page.svelte';
  import PageHead from './PageHead.svelte';
  import Segmented from './Segmented.svelte';
  import Spinner from './Spinner.svelte';

  let { client, id, now, onback, onchanged }: { client: Client; id: string; now: number; onback: () => void; onchanged: () => void } = $props();

  const say = (e: unknown) => (e instanceof ApiError ? e.message : String(e));

  let replay = $state<Replay | null>(null);
  let steps = $state<ReplayShot[]>([]);
  let more = $state(false);
  let error = $state('');
  let busy = $state(false);

  let t = $state(0);
  let playing = $state(false);
  let speed = $state<Speed>(DEFAULT_SPEED);

  const tl = $derived(buildTimeline(steps));
  const slot = $derived(slotAt(tl, t));
  const index = $derived(stepAt(tl, t));
  const step = $derived<ReplayShot | undefined>(steps[index]);
  const outlines = $derived(outlinesFor(step, slot));
  const ratio = $derived(step && step.width > 0 && step.height > 0 ? step.width / step.height : 1.6);
  const phaseWord = $derived.by(() => {
    if (!slot || !step) return '';
    if (slot.phase === 'clip') return `clip ${step.clip.indexOf(slot.picture) + 1}/${step.clip.length}`;
    return { before: 'before', after: 'after', still: 'no picture of its own' }[slot.phase];
  });

  const pictures = new PictureCache((a) => client.replayPicture(a));
  let shown = $state('');
  let missing = $state(false);

  async function load() {
    error = '';
    replay = null;
    steps = [];
    t = 0;
    playing = false;
    pictures.clear();
    shown = '';
    try {
      const got = await client.replay(id);
      replay = got.replay;
      steps = got.steps;
      more = got.more;
    } catch (e) {
      error = e instanceof ApiError && e.status === 404 ? 'This replay is not there: it was deleted, or it never existed.' : say(e);
    }
  }
  $effect(() => {
    void id;
    void load();
  });

  $effect(() => {
    const address = slot?.picture ?? '';
    if (!address) {
      shown = '';
      missing = false;
      return;
    }
    const have = pictures.peek(address);
    if (have) {
      shown = have;
      missing = false;
    } else {
      pictures.get(address).then(
        (u) => {
          if ((slot?.picture ?? '') === address) {
            shown = u;
            missing = false;
          }
        },
        () => {
          if ((slot?.picture ?? '') === address) missing = true;
        },
      );
    }
    // From the start of the slot, so that this runs when the slot changes and not at every tick of the
    // clock.
    if (slot) pictures.prefetch(upcoming(tl, slot.start, 4));
  });

  $effect(() => {
    if (!playing) return;
    let frame = 0;
    let last = performance.now();
    const tick = (at: number) => {
      const next = advance(t, at - last, speed, tl.total);
      last = at;
      t = next.t;
      if (next.ended) playing = false;
      else frame = requestAnimationFrame(tick);
    };
    frame = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(frame);
  });

  onDestroy(() => pictures.clear());

  function toggle() {
    if (tl.total === 0) return;
    if (!playing && t >= tl.total) t = 0;
    playing = !playing;
  }
  const goto = (to: number) => (t = Math.min(Math.max(to, 0), tl.total));
  const jump = (i: number) => goto(startOf(tl, i));

  function onkeydown(e: KeyboardEvent) {
    if (!replay || e.defaultPrevented || e.isComposing) return;
    const el = e.target instanceof HTMLElement ? e.target : null;
    const kind = el instanceof HTMLInputElement && el.type === 'range' ? 'range' : el instanceof HTMLButtonElement || el instanceof HTMLAnchorElement ? 'button' : 'other';
    const k = playerKey(e, { typing: isTyping(document.activeElement), target: kind });
    if (!k) return;
    e.preventDefault();
    if (k.type === 'toggle') toggle();
    else if (k.type === 'step') goto(stepBy(tl, t, k.by));
    else if (k.type === 'speed') speed = speedBy(speed, k.by);
    else goto(k.end === 'first' ? 0 : startOf(tl, steps.length - 1));
  }

  let listEl = $state<HTMLElement>();
  $effect(() => {
    void index;
    listEl?.querySelector('[aria-current="step"]')?.scrollIntoView({ block: 'nearest' });
  });

  async function change(patch: { name?: string; saved?: boolean }) {
    if (!replay) return;
    busy = true;
    error = '';
    try {
      replay = await client.patchReplay(replay.session, patch);
      onchanged();
    } catch (e) {
      error = say(e);
    } finally {
      busy = false;
    }
  }

  function rename() {
    if (!replay) return;
    const name = prompt('Name of the replay (naming one saves it):', replay.name);
    if (name === null) return;
    const next = cleanName(name);
    if (next === replay.name) return;
    void change({ name: next, ...(next && !isKept(replay) ? { saved: true } : {}) });
  }

  async function download() {
    if (!replay) return;
    busy = true;
    error = '';
    try {
      const blob = await client.exportReplay(replay.session);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = exportName(replay);
      document.body.append(a);
      a.click();
      a.remove();
      setTimeout(() => URL.revokeObjectURL(url), 10_000);
    } catch (e) {
      error = say(e);
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!replay || !confirm(`Delete ${replayTitle(replay)} with its ${replay.steps} steps and ${sizeText(replay.bytes)} of pictures? ${isKept(replay) ? 'It is saved: it will not come back.' : ''}`.trim())) return;
    busy = true;
    try {
      await client.deleteReplay(replay.session);
      onchanged();
      onback();
    } catch (e) {
      error = say(e);
      busy = false;
    }
  }
</script>

<svelte:window {onkeydown} />

<Page>
  <PageHead
    title={replay ? replayTitle(replay) : 'Replay'}
    sub={replay ? `${replay.steps} steps · ${spanText(replay)} · ${sizeText(replay.bytes)} · ${ago(replay.lastAt, now)}${isKept(replay) ? ' · saved' : ' · not saved'}` : id}
  >
    {#snippet actions()}
      <button class="btn quiet sm" onclick={onback}><Icon name="enter" size={13} />All replays</button>
      {#if replay}
        <button class="btn quiet sm" disabled={busy} onclick={() => change({ saved: !isKept(replay!) })} title={isKept(replay) ? 'Give it up to replayDelete again' : 'Keep it: replayDelete leaves a saved replay alone'}>
          <Icon name={isKept(replay) ? 'restore' : 'check'} size={13} />{isKept(replay) ? 'Unsave' : 'Save'}
        </button>
        <button class="btn quiet sm" disabled={busy} onclick={rename}><Icon name="edit" size={13} />Rename</button>
        <button class="btn quiet sm" disabled={busy} onclick={download} title="One file that another data folder imports"><Icon name="download" size={13} />Export</button>
        <button class="btn quiet icon sm del" disabled={busy} onclick={remove} aria-label="Delete" title="Delete the replay and its pictures"><Icon name="trash" size={13} /></button>
      {/if}
    {/snippet}
  </PageHead>
  {#if error}
    <Note bad>{error}</Note>
  {/if}

  {#if !replay}
    {#if !error}<Spinner label="Reading the replay" />{/if}
  {:else if steps.length === 0}
    <Empty icon="film" title="No steps">This replay has no steps to play.</Empty>
  {:else}
    {#if more}
      <Note>This replay is longer than the viewer reads: its first {steps.length} steps are shown.</Note>
    {/if}
    <div class="layout">
      <div class="main">
        <div class="stage card" style:aspect-ratio={ratio} style:max-width="calc(62vh * {ratio})">
          {#if shown && !missing}
            <img src={shown} alt="The page at step {index + 1}: {step ? stepText(step) : ''}" draggable="false" />
            {#each outlines as o, i (i)}
              <span class="box" style:left="{o.left}%" style:top="{o.top}%" style:width="{o.width}%" style:height="{o.height}%"></span>
            {/each}
          {:else}
            <div class="none muted">
              <Icon name="film" size={20} />
              <span>{missing ? 'This picture could not be read.' : step?.held || (slot?.picture ? 'Reading the picture' : 'This step has no picture.')}</span>
            </div>
          {/if}
          <span class="phase chip">{phaseWord}</span>
        </div>

        <div class="controls">
          <button class="btn quiet icon" onclick={() => goto(stepBy(tl, t, -1))} aria-label="Previous step" title="Previous step (←)"><Icon name="prev" size={15} /></button>
          <button class="btn primary icon" onclick={toggle} aria-label={playing ? 'Pause' : 'Play'} title="{playing ? 'Pause' : 'Play'} (Space)"><Icon name={playing ? 'pause' : 'play'} size={15} /></button>
          <button class="btn quiet icon" onclick={() => goto(stepBy(tl, t, 1))} aria-label="Next step" title="Next step (→)"><Icon name="next" size={15} /></button>
          <input
            class="scrub"
            type="range"
            min="0"
            max={tl.total}
            step="10"
            value={t}
            aria-label="Position in the replay"
            aria-valuetext="step {index + 1} of {steps.length}, {clock(t)}"
            oninput={(e) => goto(Number(e.currentTarget.value))}
          />
          <span class="time mono muted">{clock(t)} / {clock(tl.total)}</span>
          <Segmented label="Speed" options={SPEEDS.map((s) => ({ value: String(s), label: speedText(s) }))} value={String(speed)} onchange={(v) => (speed = Number(v) as Speed)} />
        </div>

        {#if step}
          <div class="detail card">
            <div class="line">
              <span class="strong">Step {step.n} of {replay.steps}</span>
              <span>{stepText(step)}</span>
              {#if step.failed}<span class="chip no">failed</span>{/if}
              {#if step.tab}<span class="chip">tab {step.tab}</span>{/if}
              <span class="muted">{step.millis} ms</span>
            </div>
            {#if step.args}<div class="line"><span class="label">Arguments</span><span class="mono">{step.args}</span></div>{/if}
            {#if step.elements[0]?.line}<div class="line"><span class="label">Element</span><span class="mono ellipsis">{step.elements.map((e) => e.line ?? e.ref).join(' · ')}</span></div>{/if}
            <div class="line">
              <span class="label">Address</span>
              <span class="mono ellipsis">{step.urlBefore || '—'}{step.urlAfter && step.urlAfter !== step.urlBefore ? ` → ${step.urlAfter}` : ''}</span>
            </div>
            {#if step.held}<div class="line"><span class="label">Pictures</span><span class="muted">{step.held}</span></div>{/if}
          </div>
        {/if}
      </div>

      <div class="side" bind:this={listEl}>
        <List box height="calc(100vh - 260px)" label="Steps">
          {#each steps as s, i (s.n)}
            <button class="row" class:on={i === index} class:failed={s.failed} aria-current={i === index ? 'step' : undefined} onclick={() => jump(i)}>
              <span class="n mono muted">{s.n}</span>
              <span class="what ellipsis">{stepText(s)}</span>
              {#if s.clip.length}<span class="chip" title="{s.clip.length} frames between its pictures">clip</span>{/if}
              {#if s.held}<span class="chip" title={s.held}>held</span>{/if}
            </button>
          {/each}
        </List>
      </div>
    </div>
  {/if}
</Page>

<style>
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: 16px;
    align-items: start;
  }

  @media (max-width: 900px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
    }
  }

  .main {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }

  .stage {
    position: relative;
    width: 100%;
    margin-inline: auto;
    padding: 0;
    overflow: hidden;
    background: var(--surface-2);
  }

  .stage img {
    display: block;
    width: 100%;
    height: 100%;
    object-fit: contain;
    user-select: none;
  }

  .box {
    position: absolute;
    border: 2px solid var(--agent);
    border-radius: 3px;
    background: color-mix(in srgb, var(--agent) 14%, transparent);
    pointer-events: none;
  }

  .none {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 8px;
    padding: 16px;
    text-align: center;
  }

  .phase {
    position: absolute;
    right: 8px;
    bottom: 8px;
    background: var(--surface);
  }

  .controls {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }

  .scrub {
    flex: 1;
    min-width: 140px;
    accent-color: var(--accent);
  }

  .time {
    min-width: 88px;
    text-align: right;
  }

  .detail {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px 14px;
  }

  .line {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 4px 10px;
    min-width: 0;
  }

  .strong {
    font-weight: 600;
  }

  .label {
    width: 72px;
    color: var(--text-3);
  }

  .row {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 6px 10px;
    border: 0;
    border-bottom: 1px solid var(--border);
    background: none;
    color: inherit;
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .row:hover {
    background: var(--surface-2);
  }

  .row.on {
    background: var(--surface-3);
  }

  .row.failed .what {
    color: var(--failed);
  }

  .n {
    width: 28px;
    text-align: right;
    flex: none;
  }

  .what {
    flex: 1;
    min-width: 0;
  }

  .chip.no {
    border-color: var(--failed);
    color: var(--failed);
  }

  .del:hover:not(:disabled) {
    color: var(--failed);
  }
</style>
