<script lang="ts">
  import { tick } from 'svelte';
  import Note from './Note.svelte';
  import Spinner from './Spinner.svelte';
  import { ApiError, type Client } from '../lib/client';
  import type { Session, Tool, ToolResult } from '../lib/types';
  import { matchCommands, moveSelection, toolArgs, toolFields, type Command, type ToolField } from '../lib/palette';
  import { sessionLabel } from '../lib/shell';

  let {
    open = $bindable(false),
    commands,
    tools,
    target,
    client,
  }: { open?: boolean; commands: Command[]; tools: Tool[]; target: Session | null; client: Client } = $props();

  let dialog: HTMLDialogElement | undefined = $state();
  let input: HTMLInputElement | undefined = $state();
  let list: HTMLDivElement | undefined = $state();
  let query = $state('');
  let at = $state(0);
  let mode = $state<'list' | 'tool' | 'result'>('list');
  let tool = $state<Tool | null>(null);
  let fields = $state<ToolField[]>([]);
  let values = $state<Record<string, string | boolean>>({});
  let busy = $state(false);
  let error = $state('');
  let result = $state<ToolResult | null>(null);

  const toolCommands = $derived<Command[]>(
    tools.map((t) => ({
      id: `tool:${t.name}`,
      group: 'Tool',
      title: t.title || t.name,
      hint: target ? `${t.name} · on ${sessionLabel(target)}` : t.name,
      disabled: target ? undefined : 'no session in the focused pane',
      run: () => ask(t),
    })),
  );
  const all = $derived([...commands, ...toolCommands]);
  const found = $derived(matchCommands(all, query));

  $effect(() => {
    if (!dialog) return;
    if (open && !dialog.open) {
      query = '';
      at = 0;
      mode = 'list';
      error = '';
      result = null;
      dialog.showModal();
      void tick().then(() => input?.focus());
    } else if (!open && dialog.open) {
      dialog.close();
    }
  });

  $effect(() => {
    void at;
    void found;
    if (!open) return;
    list?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  });

  function ask(t: Tool) {
    tool = t;
    fields = toolFields(t.schema);
    values = Object.fromEntries(fields.map((f) => [f.name, f.kind === 'boolean' ? false : '']));
    error = '';
    if (fields.length === 0) return void call();
    mode = 'tool';
    void tick().then(() => dialog?.querySelector<HTMLInputElement>('.args input')?.focus());
  }

  async function call() {
    if (!tool || !target) return;
    const made = toolArgs(fields, values);
    if ('error' in made) return void (error = made.error);
    busy = true;
    error = '';
    try {
      result = await client.callTool(target.id, tool.name, made.args);
      mode = 'result';
    } catch (e) {
      error = e instanceof ApiError ? e.message : String(e);
    } finally {
      busy = false;
    }
  }

  function choose(c: Command | undefined) {
    if (!c || c.disabled) return;
    if (c.group === 'Tool') return c.run();
    open = false;
    c.run();
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      at = moveSelection(found.length, at, e.key === 'ArrowDown' ? 1 : -1);
    } else if (e.key === 'Enter') {
      e.preventDefault();
      choose(found[at]);
    }
  }

  function back() {
    mode = 'list';
    error = '';
    void tick().then(() => input?.focus());
  }
</script>

<dialog bind:this={dialog} class="palette" aria-label="Palette" onclose={() => (open = false)}>
  {#if mode === 'list'}
    <input
      bind:this={input}
      class="query"
      placeholder="A command or a tool"
      bind:value={query}
      oninput={() => (at = 0)}
      {onkeydown}
      role="combobox"
      aria-expanded="true"
      aria-controls="palette-list"
      aria-activedescendant={found[at] ? `cmd-${found[at].id}` : undefined}
      aria-label="Command"
      spellcheck="false"
      autocomplete="off"
    />
    <div class="list" id="palette-list" role="listbox" bind:this={list}>
      {#each found as c, i (c.id)}
        <button
          id="cmd-{c.id}"
          class="item"
          class:on={i === at}
          class:off={!!c.disabled}
          role="option"
          aria-selected={i === at}
          aria-disabled={!!c.disabled}
          tabindex="-1"
          onpointermove={() => (at = i)}
          onclick={() => choose(c)}
        >
          <span class="group muted">{c.group}</span>
          <span class="title ellipsis">{c.title}</span>
          <span class="hint muted ellipsis">{c.disabled ?? c.hint ?? ''}</span>
          {#if c.keys}<kbd class="mono">{c.keys}</kbd>{/if}
        </button>
      {:else}
        <p class="none muted">Nothing is called that.</p>
      {/each}
    </div>
  {:else if mode === 'tool' && tool}
    <form
      class="args"
      onsubmit={(e) => {
        e.preventDefault();
        void call();
      }}
    >
      <div class="top">
        <button type="button" class="btn quiet" onclick={back}>‹</button>
        <span class="title">{tool.title || tool.name}</span>
        <span class="mono muted">{tool.name}</span>
        <span class="muted ellipsis">on {target ? sessionLabel(target) : 'no session'}</span>
      </div>
      {#if tool.description}<p class="muted desc">{tool.description}</p>{/if}
      {#each fields as f (f.name)}
        <label class="arg">
          <span class="mono">{f.name}{f.required ? '' : '?'}</span>
          {#if f.kind === 'boolean'}
            <input type="checkbox" checked={values[f.name] === true} onchange={(e) => (values[f.name] = e.currentTarget.checked)} />
          {:else}
            <input
              class="field mono"
              value={String(values[f.name] ?? '')}
              oninput={(e) => (values[f.name] = e.currentTarget.value)}
              placeholder={f.kind === 'json' ? 'JSON' : f.kind}
              spellcheck="false"
              autocomplete="off"
            />
          {/if}
          {#if f.description}<span class="muted">{f.description}</span>{/if}
        </label>
      {/each}
      {#if error}<Note bad>{error}</Note>{/if}
      <div class="run">
        {#if busy}<Spinner label="Running" />{/if}
        <button class="btn primary" disabled={busy || !target}>Run</button>
      </div>
    </form>
  {:else if mode === 'result' && tool && result}
    <div class="args">
      <div class="top">
        <button type="button" class="btn quiet" onclick={back}>‹</button>
        <span class="title">{tool.title || tool.name}</span>
        <span class="muted">{result.isError ? 'failed' : 'done'}</span>
      </div>
      {#if result.image}
        <img class="shot" alt="What the tool saw" src="data:{result.image.mime};base64,{result.image.data}" />
      {/if}
      <pre class="out mono" class:bad={result.isError}>{result.text}</pre>
    </div>
  {/if}
  {#if mode === 'list' && error}<Note bad>{error}</Note>{/if}
</dialog>

<style>
  .palette {
    width: min(640px, calc(100vw - 32px));
    max-height: min(560px, calc(100vh - 96px));
    margin: 12vh auto auto;
    padding: 0;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--surface);
    color: var(--text);
    box-shadow: var(--shadow-lg);
    overflow: hidden;
  }

  .palette[open] {
    display: flex;
    flex-direction: column;
  }

  .palette::backdrop {
    background: var(--backdrop);
    backdrop-filter: blur(2px);
  }

  .query {
    flex: none;
    height: 48px;
    padding: 0 16px;
    border: 0;
    border-bottom: 1px solid var(--border);
    background: none;
    color: var(--text);
    font: inherit;
    font-size: 14px;
    outline: none;
  }

  .list {
    flex: 1;
    min-height: 0;
    padding: 4px;
    overflow: auto;
  }

  .item {
    display: grid;
    grid-template-columns: 76px minmax(0, 1fr) minmax(0, auto) auto;
    align-items: center;
    gap: 10px;
    width: 100%;
    height: 30px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: none;
    color: var(--text-2);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }

  .item.on {
    background: var(--surface-3);
    color: var(--text);
  }

  .item.off {
    cursor: default;
  }

  .item.off .title {
    color: var(--text-3);
  }

  .group {
    font-size: 11px;
    letter-spacing: 0.04em;
    text-transform: uppercase;
  }

  .hint {
    max-width: 240px;
    font-size: 12px;
  }

  kbd {
    padding: 0 5px;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-sm);
    color: var(--text-3);
    font-size: 11px;
  }

  .none {
    padding: 10px;
  }

  .args {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-height: 0;
    padding: 10px 14px 14px;
    overflow: auto;
  }

  .top {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }

  .title {
    font-weight: 600;
  }

  .desc {
    font-size: 12px;
  }

  .arg {
    display: grid;
    grid-template-columns: 120px 1fr;
    align-items: center;
    gap: 4px 10px;
  }

  .arg > .muted {
    grid-column: 2;
    font-size: 12px;
  }

  .arg input[type='checkbox'] {
    justify-self: start;
  }

  .run {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 10px;
  }

  .out {
    margin: 0;
    padding: 8px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    white-space: pre-wrap;
    word-break: break-word;
  }

  .out.bad {
    color: var(--failed);
  }

  .shot {
    max-width: 100%;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
</style>
