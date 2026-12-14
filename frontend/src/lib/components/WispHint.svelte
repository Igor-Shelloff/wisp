<script lang="ts">

  import type { Snippet } from 'svelte';
  import Mascot from '$lib/components/Mascot.svelte';

  let { children, action, tone = 'warn' }: {
    children: Snippet;
    action?: Snippet;
    tone?: 'warn' | 'info';
  } = $props();
</script>

<div
  role="status"
  class="mx-auto flex w-full max-w-3xl flex-wrap items-center gap-3 rounded-card border p-3 text-sm leading-snug text-fg {tone === 'warn' ? 'border-warn-line bg-warn-soft' : 'border-line bg-surface'}"
>
  <Mascot emotion="default" size="size-12 shrink-0" />
  <p class="min-w-0 flex-1">{@render children()}</p>
  {#if action}
    <div class="shrink-0">{@render action()}</div>
  {/if}
</div>
