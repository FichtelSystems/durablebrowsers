<script lang="ts" generics="T extends string">
  import Icon, { type IconName } from './Icon.svelte';

  type Option = { value: T; label: string; icon?: IconName; title?: string };
  let {
    options,
    value,
    label,
    iconsOnly = false,
    disabled = false,
    onchange,
  }: { options: Option[]; value: T; label: string; iconsOnly?: boolean; disabled?: boolean; onchange: (v: T) => void } = $props();
</script>

<div class="seg" role="group" aria-label={label}>
  {#each options as o (o.value)}
    <button
      type="button"
      class="opt"
      class:on={o.value === value}
      aria-pressed={o.value === value}
      aria-label={iconsOnly || o.icon ? o.label : undefined}
      title={o.title ?? o.label}
      {disabled}
      onclick={() => o.value !== value && onchange(o.value)}
    >
      {#if o.icon}<Icon name={o.icon} size={14} />{/if}
      {#if !iconsOnly}<span class="text" class:fold={!!o.icon}>{o.label}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .seg {
    display: inline-flex;
    flex: none;
    gap: 2px;
    padding: 2px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
  }

  .opt {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 8px;
    border: 0;
    border-radius: 4px;
    background: none;
    color: var(--text-3);
    font: inherit;
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
  }

  .opt:hover:not(:disabled):not(.on) {
    color: var(--text);
  }

  .opt.on {
    background: var(--surface-3);
    color: var(--text);
    box-shadow: var(--shadow);
  }

  .opt:disabled {
    opacity: 0.5;
    cursor: default;
  }

  @container (max-width: 460px) {
    .fold {
      display: none;
    }
  }
</style>
