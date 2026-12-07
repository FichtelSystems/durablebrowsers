<script lang="ts">
  import type { ToolChoice } from '../lib/keys';
  import type { Tool } from '../lib/types';

  let { choice = $bindable(), registry }: { choice: ToolChoice; registry: Tool[] | null } = $props();

  function toggle(name: string, on: boolean) {
    choice.picked = on ? [...choice.picked, name] : choice.picked.filter((n) => n !== name);
  }
</script>

<span class="tools">
  <select class="field" bind:value={choice.kind} aria-label="Tools of the key" title="core: the tools most agents need, a smaller list in every conversation. full: every tool. a list: only the tools you pick.">
    <option value="core">core tools</option>
    <option value="full">all tools</option>
    <option value="list">pick tools</option>
  </select>
  {#if choice.kind === 'list'}
    {#if registry === null}
      <span class="muted">the list of tools is not loaded</span>
    {:else}
      <span class="picks">
        {#each registry as tool (tool.name)}
          <label title={tool.description}>
            <input type="checkbox" checked={choice.picked.includes(tool.name)} onchange={(e) => toggle(tool.name, e.currentTarget.checked)} />
            <span class="mono">{tool.name}</span>
          </label>
        {/each}
      </span>
    {/if}
  {/if}
</span>

<style>
  .tools {
    display: inline-flex;
    align-items: flex-start;
    gap: 8px;
  }

  .picks {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    max-width: 520px;
    padding-top: 4px;
  }

  label {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--text-2);
  }
</style>
