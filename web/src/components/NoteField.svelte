<script lang="ts">
  import { NOTE_MAX } from '../lib/sites';

  let {
    value = $bindable(''),
    label,
    placeholder = '',
    focus = false,
    onescape,
  }: { value: string; label: string; placeholder?: string; focus?: boolean; onescape?: () => void } = $props();

  const used = $derived([...value.replace(/\s+/g, ' ').trim()].length);

  function focused(node: HTMLInputElement) {
    if (focus) node.focus();
  }
</script>

<input class="field grow" bind:value {placeholder} aria-label={label} maxlength={NOTE_MAX * 2} use:focused onkeydown={(e) => e.key === 'Escape' && onescape?.()} />
<span class="muted mono" class:over={used > NOTE_MAX}>{used}/{NOTE_MAX}</span>

<style>
  .grow {
    flex: 1;
    min-width: 220px;
  }

  .over {
    color: var(--failed);
  }
</style>
