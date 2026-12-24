<script lang="ts">
  import { setDaemon } from '../context.ts';
  import type { Daemon } from '../daemon/daemon.svelte.ts';
  import Session from './Session.svelte';

  let { daemon, id }: { daemon: Daemon; id: string } = $props();
  // svelte-ignore state_referenced_locally
  setDaemon(daemon);
</script>

<Session {id} project={() => undefined} />
