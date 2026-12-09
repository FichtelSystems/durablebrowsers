<script lang="ts">
  // The split is a class per layout, never a style attribute: the page runs under a policy that refuses
  // those.
  import Pane from './Pane.svelte';
  import type { Client } from '../lib/client';
  import type { Key, Session } from '../lib/types';
  import type { LayoutKind } from '../lib/shell';

  let {
    client,
    kind,
    panes,
    focus,
    candidates,
    keys,
    now,
    wsName = () => '',
    onfocus,
    onshow,
    onclear,
    onnew,
  }: {
    wsName?: (s: Session) => string;
    client: Client;
    kind: LayoutKind;
    panes: (Session | null)[];
    focus: number;
    candidates: Session[];
    keys: Key[];
    now: number;
    onfocus: (i: number) => void;
    onshow: (id: string, at: number) => void;
    onclear: (i: number) => void;
    onnew: (at: number) => void;
  } = $props();
</script>

<div class="panes l{kind}">
  {#each panes as session, i (i)}
    {#key session?.id}
      <Pane
        {client}
        {session}
        {keys}
        index={i}
        focused={i === focus}
        {candidates}
        {now}
        {wsName}
        onfocus={() => onfocus(i)}
        onshow={(id) => onshow(id, i)}
        onclear={() => onclear(i)}
        onnew={() => onnew(i)}
      />
    {/key}
  {/each}
</div>

<style>
  .panes {
    display: grid;
    flex: 1;
    gap: 8px;
    min-height: 0;
    padding: 8px;
  }

  .l1 {
    grid-template: 1fr / 1fr;
  }

  .l2 {
    grid-template: 1fr / 1fr 1fr;
  }

  .l3 {
    grid-template: 1fr 1fr / 3fr 2fr;
  }

  .l3 > :global(:first-child) {
    grid-row: span 2;
  }

  .l4 {
    grid-template: 1fr 1fr / 1fr 1fr;
  }

  .l6 {
    grid-template: 1fr 1fr / 1fr 1fr 1fr;
  }

  .l9 {
    grid-template: 1fr 1fr 1fr / 1fr 1fr 1fr;
  }
</style>
