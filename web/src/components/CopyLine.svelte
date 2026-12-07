<script lang="ts">
  // One block of text with a copy button. A secret passed in stays in memory: nothing here stores it.
  import Icon from './Icon.svelte';
  let { text, label = '', wrap = true }: { text: string; label?: string; wrap?: boolean } = $props();
  let copied = $state(false);

  async function copy() {
    await navigator.clipboard.writeText(text);
    copied = true;
  }

  $effect(() => {
    text;
    copied = false;
  });
</script>

<div class="line">
  <pre class="mono" class:wrap aria-label={label || undefined}>{text}</pre>
  <button type="button" class="btn sm" onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={13} />{copied ? 'Copied' : 'Copy'}</button>
</div>

<style>
  .line {
    display: flex;
    align-items: flex-start;
    gap: 8px;
  }

  pre {
    flex: 1;
    min-width: 0;
    margin: 0;
    padding: 7px 10px;
    border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    background: var(--bg);
    overflow-x: auto;
    user-select: all;
  }

  pre.wrap {
    white-space: pre-wrap;
    word-break: break-all;
  }
</style>
