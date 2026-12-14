<script lang="ts">

  import { onMount, untrack } from 'svelte';
  import { api, events } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';
  import Modal from '$lib/components/Modal.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import PeoplePicker from '$lib/components/PeoplePicker.svelte';

  let { open, channelId, conversations, myId, onClose }: {
    open: boolean;
    channelId: string;
    conversations: any[];
    myId: string;
    onClose: () => void;
  } = $props();

  let detail = $state<any>(null);
  let failed = $state('');
  let busy = $state(false);
  let newName = $state('');
  let toEditors = $state<string[]>([]);
  let newOwner = $state('');
  let confirm = $state<'' | 'transfer' | 'disband'>('');
  let dialogEl: HTMLDivElement | undefined = $state();

  const people = $derived(conversations.filter((c) => !c.isGroup && !c.isChannel));
  const editorCandidates = $derived(people.filter((c) => c.peerId !== detail?.ownerId));
  const ownerCandidates = $derived(people.filter((c) => c.peerId !== detail?.ownerId && c.trust !== 'changed'));
  const canEdit = $derived(!!detail?.canManage);
  const newOwnerName = $derived(
    newOwner === myId ? $t('ch_me_admin') : people.find((c) => c.peerId === newOwner)?.peerName ?? ''
  );

  async function load(resetForm: boolean) {
    try {
      detail = await api.getChannel(channelId);
      if (resetForm) {
        newName = detail.name;
        toEditors = (detail.editors ?? []).map((e: any) => e.id);
        newOwner = '';
      }
    } catch (e: any) {
      failed = String(e?.message ?? e);
    }
  }

  $effect(() => {
    if (open) {
      untrack(() => { detail = null; failed = ''; busy = false; confirm = ''; });
      load(true);
      queueMicrotask(() => dialogEl?.focus());
    }
  });

  onMount(() => events.onChannelsUpdated(() => { if (open) load(false); }));

  async function run(action: () => Promise<unknown>, after?: () => void) {
    if (busy) return;
    busy = true;
    failed = '';
    try {
      await action();
      after?.();
    } catch (e: any) {
      failed = String(e?.message ?? e);
    } finally {
      busy = false;
      confirm = '';
    }
  }

  const rename = () => run(() => api.renameChannel(channelId, newName), () => load(false));
  const saveEditors = () => run(() => api.setChannelEditors(channelId, toEditors), () => load(false));
  const transfer = () => run(() => api.transferChannel(channelId, newOwner), () => load(true));
  const disband = () => run(() => api.disbandChannel(channelId), onClose);

  function onKey(e: KeyboardEvent) {
    if (open && !confirm && e.key === 'Escape') { e.preventDefault(); onClose(); }
  }

  const ghostBtn = 'touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60';
  const primaryBtn = 'touch rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-50';
  const dangerBtn = 'touch rounded-control border border-danger px-5 text-sm font-semibold text-danger transition-colors hover:bg-danger-soft disabled:opacity-60';
</script>

<svelte:window onkeydown={onKey} />

{#if open}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="chd-title">
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('gd_close')} onclick={onClose}></button>

    <div bind:this={dialogEl} tabindex="-1" class="relative flex max-h-full w-full max-w-lg flex-col gap-5 overflow-y-auto rounded-card border border-line bg-surface p-6 text-fg shadow-2xl outline-none">
      <h3 id="chd-title" class="text-lg font-bold">{detail?.name ?? $t('ch_about')}</h3>

      {#if failed}<ErrorNote raw={failed} title={$t('gd_failed')} />{/if}

      {#if detail}
        {#if detail.disbanded}
          <p class="rounded-control border border-warn-line bg-warn-soft p-3 text-sm" role="status">{$t('channel_inactive_note')}</p>
        {/if}

        <div class="rounded-control border border-line bg-canvas p-3 text-sm">
          <div><span class="text-muted">{$t('ch_owner')}:</span> <span class="font-bold">{detail.ownerName}</span>{#if detail.isOwner} <span class="rounded-pill border border-line px-2 text-xs font-semibold text-muted">{$t('gd_you')}</span>{/if}</div>
          <div class="mt-1">
            <span class="text-muted">{$t('ch_editors')}:</span>
            {#if detail.editors?.length}
              <span class="font-semibold">{detail.editors.map((e: any) => e.name).join(', ')}</span>
            {:else}
              <span class="text-muted">{$t('ch_no_editors')}</span>
            {/if}
          </div>
          <p class="mt-2 text-xs text-muted">{detail.canPost ? $t('ch_you_publish') : $t('ch_readonly')}</p>
        </div>

        {#if canEdit}
          <div>
            <label for="chd-name" class="mb-1 block text-sm font-semibold">{$t('gd_rename')}</label>
            <div class="flex gap-2">
              <input id="chd-name" bind:value={newName} maxlength="64" autocomplete="off" class="touch min-w-0 flex-1 rounded-control border border-line bg-canvas px-4 text-sm outline-none focus:border-accent focus:ring-2 focus:ring-accent/30" />
              <button type="button" class={ghostBtn} disabled={busy || !newName.trim() || newName.trim() === detail.name} onclick={rename}>{$t('gd_save')}</button>
            </div>
          </div>

          <div>
            <h4 class="mb-1 text-sm font-bold">{$t('ch_editors_title')}</h4>
            <p class="mb-2 text-xs text-muted">{$t('ch_editors_desc')}</p>
            <PeoplePicker people={editorCandidates} bind:selected={toEditors} />
            {#if editorCandidates.length > 0}
              <div class="mt-3 flex justify-end">
                <button type="button" class={primaryBtn} disabled={busy} onclick={saveEditors}>{$t('ch_editors_save')}</button>
              </div>
            {/if}
          </div>
        {/if}

        {#if detail.isAdmin && !detail.disbanded}
          <fieldset class="border-t border-line pt-4">
            <legend class="mb-1 text-sm font-bold">{$t('ch_transfer')}</legend>
            <p class="mb-2 text-xs text-muted">{$t('ch_transfer_desc')}</p>
            <ul class="flex max-h-48 flex-col gap-1 overflow-y-auto rounded-control border border-line bg-canvas p-1">
              {#if detail.ownerId !== myId}
                <li>
                  <label class="touch flex cursor-pointer items-center gap-3 rounded-control px-3 hover:bg-raised">
                    <input type="radio" name="ch-owner" value={myId} bind:group={newOwner} class="size-5 shrink-0 accent-accent" />
                    <span class="min-w-0 flex-1 truncate text-sm font-semibold">{$t('ch_me_admin')}</span>
                  </label>
                </li>
              {/if}
              {#each ownerCandidates as p (p.peerId)}
                <li>
                  <label class="touch flex cursor-pointer items-center gap-3 rounded-control px-3 hover:bg-raised">
                    <input type="radio" name="ch-owner" value={p.peerId} bind:group={newOwner} class="size-5 shrink-0 accent-accent" />
                    <span class="min-w-0 flex-1 truncate text-sm font-semibold">{p.peerName}</span>
                    <span class="shrink-0 text-xs text-muted">{p.online ? $t('online') : $t('offline')}</span>
                  </label>
                </li>
              {/each}
            </ul>
            <div class="mt-3 flex justify-end">
              <button type="button" class={ghostBtn} disabled={busy || !newOwner} onclick={() => (confirm = 'transfer')}>{$t('ch_transfer_btn')}</button>
            </div>
          </fieldset>
        {/if}

        <div class="flex flex-wrap justify-between gap-3 border-t border-line pt-4">
          <button type="button" class={ghostBtn} onclick={onClose}>{$t('gd_close')}</button>
          {#if detail.isAdmin && !detail.disbanded}
            <button type="button" class={dangerBtn} disabled={busy} onclick={() => (confirm = 'disband')}>{$t('ch_disband')}</button>
          {/if}
        </div>
      {:else if !failed}
        <p class="text-sm text-muted" role="status">{$t('gd_loading')}</p>
      {/if}
    </div>
  </div>

  <Modal
    show={confirm === 'transfer'}
    title={$t('ch_transfer_title', { name: newOwnerName })}
    message={$t('ch_transfer_msg')}
    confirmText={$t('ch_transfer_btn')}
    onConfirm={transfer}
    onClose={() => (confirm = '')}
  />
  <Modal
    show={confirm === 'disband'}
    title={$t('ch_disband_title')}
    message={$t('ch_disband_msg')}
    confirmText={$t('ch_disband')}
    onConfirm={disband}
    onClose={() => (confirm = '')}
    isDestructive={true}
  />
{/if}
