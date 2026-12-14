<script lang="ts">

  import type { Snippet } from 'svelte';
  import { friendlyError } from '$lib/friendlyError';
  import { t } from '$lib/stores/i18n';

  let { raw, title = '', class: cls = '', action }: { raw: string; title?: string; class?: string; action?: Snippet } = $props();

  const view = $derived(friendlyError(raw, $t));
</script>

{#if raw}
  <div role="alert" class="rounded-control border border-danger/40 bg-danger-soft p-3 text-left text-sm leading-snug {cls}">
    {#if title}<p class="font-bold text-danger">{title}</p>{/if}
    <p class="text-fg">{view.text}</p>
    {#if view.detail}
      <details class="mt-1">
        <summary class="cursor-pointer text-xs text-muted">{$t('details')}</summary>
        <p class="mt-1 font-mono text-xs break-words text-muted">{view.detail}</p>
      </details>
    {/if}
    {#if action}{@render action()}{/if}
  </div>
{/if}
