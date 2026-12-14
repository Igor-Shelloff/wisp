<script lang="ts">

  import { untrack } from 'svelte';
  import { api } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';
  import ErrorNote from '$lib/components/ErrorNote.svelte';

  let { open, peerId, ids, isGroup = false, isChannel = false, onClose, onDone }: {
    open: boolean;
    peerId: string;
    ids: string[];
    isGroup?: boolean;
    isChannel?: boolean;
    onClose: () => void;
    onDone: () => void;
  } = $props();

  let canAll = $state(false);
  let checked = $state(false);
  let busy = $state(false);
  let failed = $state('');
  let dialogEl: HTMLDivElement | undefined = $state();

  $effect(() => {
    if (open) {
      const current = ids.slice();
      untrack(() => { canAll = false; checked = false; busy = false; failed = ''; });
      Promise.resolve(api.canDeleteForAll(peerId, current))
        .then((v: boolean) => { canAll = !!v; })
        .catch(() => { canAll = false; });
      queueMicrotask(() => dialogEl?.focus());
    }
  });

  async function run(forEveryone: boolean) {
    if (busy) return;
    busy = true;
    failed = '';
    try {
      await api.deleteMessages(peerId, ids, forEveryone);
      onDone();
      onClose();
    } catch (e: any) {
      failed = String(e?.message ?? e);
    } finally {
      busy = false;
    }
  }

  function onKey(e: KeyboardEvent) {
    if (open && e.key === 'Escape') { e.preventDefault(); onClose(); }
  }

  const ghostBtn = 'touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60';
  const dangerBtn = 'touch rounded-control bg-danger px-5 text-sm font-bold text-canvas transition-opacity hover:opacity-90 disabled:opacity-60';
</script>

<svelte:window onkeydown={onKey} />

{#if open}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="del-title">
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('cancel')} onclick={onClose}></button>

    <div bind:this={dialogEl} tabindex="-1" class="relative flex w-full max-w-md flex-col gap-4 rounded-card border border-line bg-surface p-6 text-fg shadow-2xl outline-none">
      <h3 id="del-title" class="text-lg font-bold">
        {ids.length === 1 ? $t('del_title_one') : $t('del_title_many', { n: ids.length })}
      </h3>

      <ul class="flex flex-col gap-2 text-sm leading-snug text-muted">
        <li><span class="font-semibold text-fg">{$t('del_for_me')}:</span> {$t('del_note_me')}</li>
        {#if canAll}
          <li><span class="font-semibold text-fg">{$t('del_for_all')}:</span> {$t('del_note_all')}</li>
        {:else if isChannel}
          <li>{$t('del_noall_channel')}</li>
        {:else if isGroup}
          <li>{$t('del_noall_group')}</li>
        {/if}
        <li class="text-xs">{$t('del_note_files')}</li>
      </ul>

      {#if failed}<ErrorNote raw={failed} title={$t('del_failed')} />{/if}

      <div class="flex flex-wrap justify-end gap-3">
        <button type="button" class={ghostBtn} onclick={onClose}>{$t('cancel')}</button>
        <button type="button" class={ghostBtn} disabled={busy} onclick={() => run(false)}>{$t('del_for_me')}</button>
        {#if canAll}
          <button type="button" class={dangerBtn} disabled={busy} onclick={() => run(true)}>{$t('del_for_all')}</button>
        {/if}
      </div>
    </div>
  </div>
{/if}
