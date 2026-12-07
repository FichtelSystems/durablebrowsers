<script lang="ts">
  let { checked = $bindable(false), label, onchange }: { checked?: boolean; label: string; onchange?: (on: boolean) => void } = $props();
</script>

<label class="switch">
  <input type="checkbox" role="switch" bind:checked onchange={() => onchange?.(checked)} />
  <span class="track" aria-hidden="true"></span>
  <span>{label}</span>
</label>

<style>
  .switch {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }

  input {
    position: absolute;
    opacity: 0;
    width: 1px;
    height: 1px;
  }

  .track {
    position: relative;
    flex: none;
    width: 26px;
    height: 14px;
    border: 1px solid var(--border-strong);
    border-radius: 7px;
    background: var(--surface-3);
    transition: background 0.12s;
  }

  .track::after {
    content: '';
    position: absolute;
    top: 2px;
    left: 2px;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--text-2);
    transition: transform 0.12s;
  }

  input:checked + .track {
    background: var(--accent);
    border-color: var(--accent);
  }

  input:checked + .track::after {
    background: var(--on-accent);
    transform: translateX(12px);
  }

  input:focus-visible + .track {
    outline: 2px solid var(--focus);
    outline-offset: 1px;
  }

  @media (prefers-reduced-motion: reduce) {
    .track,
    .track::after {
      transition: none;
    }
  }
</style>
