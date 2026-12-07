<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon, { type IconName } from './Icon.svelte';
  let { href, icon, children }: { href: string; icon: IconName; children: Snippet } = $props();
</script>

<a class="link" {href}><Icon name={icon} size={13} />{@render children()}</a>

<style>
  .link {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: inherit;
    font-weight: 500;
    text-decoration: none;
  }

  .link:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }

  .link :global(.icon) {
    color: var(--text-3);
  }
</style>
