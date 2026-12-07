<script lang="ts">
  import Icon from './Icon.svelte';
  import Segmented from './Segmented.svelte';
  import { motions, type FieldSpec } from '../lib/settings';

  // A flag reads as what it does: kept or left out, never "true" and "false".
  const flagOptions: { value: 'false' | 'true'; label: string }[] = [
    { value: 'false', label: 'Kept' },
    { value: 'true', label: 'Left out' },
  ];

  let {
    spec,
    value = $bindable(''),
    error = '',
    reset = false,
    isSet = false,
    fallback,
    onreset,
  }: { spec: FieldSpec; value?: string; error?: string; reset?: boolean; isSet?: boolean; fallback: string; onreset: () => void } = $props();

  const id = $derived('setting-' + spec.path.replace('.', '-'));
</script>

<div class="row" class:changed={isSet || reset}>
  <div class="words">
    <label for={id}>{spec.label}{#if isSet && !reset}<span class="set" title="Set in this workspace">set</span>{/if}</label>
    <p id="{id}-note" class="note" class:bad={!!error} role={error ? 'alert' : undefined}>
      {#if error}{error}{:else if reset}Goes back to its default, {fallback}, when saved.{:else}{spec.hint}{isSet ? ` · the default is ${fallback}` : ''}{/if}
    </p>
  </div>
  <div class="control">
    {#if spec.kind === 'motion'}
      <select {id} class="field" bind:value disabled={reset} aria-invalid={error ? 'true' : undefined} aria-describedby="{id}-note">
        {#each motions as m (m)}<option value={m}>{m}</option>{/each}
      </select>
    {:else if spec.kind === 'flag'}
      <div class="flag">
        <Segmented options={flagOptions} value={value === 'true' ? 'true' : 'false'} label={spec.label} disabled={reset} onchange={(v) => (value = v)} />
      </div>
    {:else}
      <input {id} class="field mono" class:num={spec.kind === 'number'} bind:value disabled={reset} spellcheck="false" aria-invalid={error ? 'true' : undefined} aria-describedby="{id}-note" />
    {/if}
    <button type="button" class="btn quiet icon sm" onclick={onreset} disabled={!isSet && !reset} title={reset ? 'Keep the value set here' : 'Put the default back'} aria-label={reset ? 'Keep' : 'Default'}>
      <Icon name={reset ? 'x' : 'restore'} size={14} />
    </button>
  </div>
</div>

<style>
  .row {
    display: grid;
    grid-template-columns: 1fr auto;
    column-gap: 24px;
    align-items: center;
    padding: 12px 14px 12px 18px;
    border-bottom: 1px solid var(--border);
  }

  .row:last-child {
    border-bottom: 0;
  }

  .words {
    min-width: 0;
  }

  label {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
    font-weight: 500;
  }

  .set {
    padding: 0 6px;
    border: 1px solid var(--border-strong);
    border-radius: 8px;
    color: var(--text-2);
    font-size: 10.5px;
    font-weight: 500;
    line-height: 16px;
  }

  .control {
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .field {
    width: 200px;
  }

  .num {
    width: 200px;
  }

  .flag {
    display: flex;
    justify-content: flex-end;
    width: 200px;
  }

  .note {
    margin-top: 2px;
    color: var(--text-3);
    font-size: 12px;
  }

  .bad {
    color: var(--failed);
  }

  [aria-invalid='true'] {
    border-color: var(--failed);
  }
</style>
