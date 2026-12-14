<script lang="ts">

  import { onMount, untrack } from 'svelte';
  import { api, events } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';
  import Modal from '$lib/components/Modal.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import PeoplePicker from '$lib/components/PeoplePicker.svelte';

  let { open, groupId, conversations, onClose }: {
    open: boolean;
    groupId: string;
    conversations: any[];
    onClose: () => void;
  } = $props();

  let detail = $state<any>(null);
  let failed = $state('');
  let busy = $state(false);
  let newName = $state('');
  let deadline = $state('');
  let toAdd = $state<string[]>([]);
  let confirm = $state<'' | 'leave' | 'disband' | 'remove'>('');
  let removeTarget = $state<any>(null);
  let dialogEl: HTMLDivElement | undefined = $state();

  const memberIds = $derived(new Set<string>((detail?.members ?? []).map((m: any) => m.id)));
  const candidates = $derived(conversations.filter((c) => !c.isGroup && !c.isChannel && !memberIds.has(c.peerId)));
  const canEdit = $derived(!!detail?.isCreator && !!detail?.active);

  async function load() {
    try {
      detail = await api.getGroup(groupId);
      newName = detail.name;
    } catch (e: any) {
      failed = String(e?.message ?? e);
    }
  }

  $effect(() => {
    if (open) {
      untrack(() => {
        detail = null;
        failed = '';
        busy = false;
        toAdd = [];
        deadline = '';
        confirm = '';
        removeTarget = null;
      });
      load();
      queueMicrotask(() => dialogEl?.focus());
    }
  });

  onMount(() => events.onGroupsUpdated(() => { if (open) load(); }));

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

  const rename = () => run(() => api.renameGroup(groupId, newName));
  function addMembers() {
    const until = deadline ? Math.floor(new Date(deadline).getTime() / 1000) : 0;
    if (deadline && (!Number.isFinite(until) || until * 1000 <= Date.now())) {
      failed = $t('future_required');
      return;
    }
    run(() => api.addGroupMembersUntil(groupId, toAdd, until), () => { toAdd = []; deadline = ''; load(); });
  }
  const removeMember = () => run(() => api.removeGroupMember(groupId, removeTarget.id), load);
  const leave = () => run(() => api.leaveGroup(groupId), onClose);
  const disband = () => run(() => api.disbandGroup(groupId), onClose);

  function onKey(e: KeyboardEvent) {
    if (open && !confirm && e.key === 'Escape') { e.preventDefault(); onClose(); }
  }

  const ghostBtn = 'touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60';
  const primaryBtn = 'touch rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-50';
  const dangerBtn = 'touch rounded-control border border-danger px-5 text-sm font-semibold text-danger transition-colors hover:bg-danger-soft disabled:opacity-60';
</script>

<svelte:window onkeydown={onKey} />

{#if open}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="gd-title">
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('gd_close')} onclick={onClose}></button>

    <div bind:this={dialogEl} tabindex="-1" class="relative flex max-h-full w-full max-w-lg flex-col gap-5 overflow-y-auto rounded-card border border-line bg-surface p-6 text-fg shadow-2xl outline-none">
      <h3 id="gd-title" class="text-lg font-bold">{detail?.name ?? $t('gd_members')}</h3>

      {#if failed}<ErrorNote raw={failed} title={$t('gd_failed')} />{/if}

      {#if detail}
        {#if !detail.active}
          <p class="rounded-control border border-warn-line bg-warn-soft p-3 text-sm" role="status">{$t('group_inactive_note')}</p>
        {/if}

        {#if canEdit}
          <div>
            <label for="gd-name" class="mb-1 block text-sm font-semibold">{$t('gd_rename')}</label>
            <div class="flex gap-2">
              <input id="gd-name" bind:value={newName} maxlength="64" autocomplete="off" class="touch min-w-0 flex-1 rounded-control border border-line bg-canvas px-4 text-sm outline-none focus:border-accent focus:ring-2 focus:ring-accent/30" />
              <button type="button" class={ghostBtn} disabled={busy || !newName.trim() || newName.trim() === detail.name} onclick={rename}>{$t('gd_save')}</button>
            </div>
          </div>
        {/if}

        <div>
          <h4 class="mb-2 text-sm font-bold">{$t('gd_members')} ({detail.members.length})</h4>
          <ul class="flex flex-col gap-1">
            {#each detail.members as m (m.id)}
              <li class="flex min-h-12 items-center gap-3 rounded-control border border-line bg-canvas px-3 py-1.5">
                <div class="min-w-0 flex-1">
                  <div class="flex flex-wrap items-center gap-x-2">
                    <span class="truncate text-sm font-bold">{m.name}</span>
                    {#if m.until}
                      <span class="text-xs text-muted">{$t('until_date')} {new Date(m.until * 1000).toLocaleString()}</span>
                    {/if}
                    {#if m.isMe}<span class="rounded-pill border border-line px-2 text-xs font-semibold text-muted">{$t('gd_you')}</span>{/if}
                    {#if m.isCreator}<span class="rounded-pill border border-accent px-2 text-xs font-semibold text-accent">{$t('gd_creator')}</span>{/if}
                  </div>
                  <div class="text-xs {m.trust === 'changed' ? 'font-semibold text-warn' : 'text-muted'}">
                    {m.trust === 'changed' ? $t('trust_changed') : m.online ? $t('online') : $t('offline')}
                  </div>
                </div>
                {#if canEdit && !m.isCreator && !m.isMe}
                  <button type="button" class="touch rounded-control px-3 text-sm font-semibold text-danger transition-colors hover:bg-danger-soft" onclick={() => { removeTarget = m; confirm = 'remove'; }} aria-label={$t('gd_remove') + ': ' + m.name}>
                    {$t('gd_remove')}
                  </button>
                {/if}
              </li>
            {/each}
          </ul>
        </div>

        {#if canEdit}
          <div>
            <h4 class="mb-2 text-sm font-bold">{$t('gd_add')}</h4>
            <PeoplePicker people={candidates} bind:selected={toAdd} />
            {#if candidates.length > 0}
              <label class="mt-3 flex flex-wrap items-center gap-2 text-sm text-muted">
                {$t('access_deadline')}
                <input type="datetime-local" bind:value={deadline} class="min-w-0 rounded-control border border-line bg-canvas p-2 text-fg" />
              </label>
              <div class="mt-3 flex justify-end">
                <button type="button" class={primaryBtn} disabled={busy || toAdd.length === 0} onclick={addMembers}>{$t('gd_add_btn')}</button>
              </div>
            {/if}
          </div>
        {:else if detail.active}
          <p class="text-xs text-muted">{$t('gd_creator_only')}</p>
        {/if}

        <div class="flex flex-wrap justify-between gap-3 border-t border-line pt-4">
          <button type="button" class={ghostBtn} onclick={onClose}>{$t('gd_close')}</button>
          {#if detail.active}
            {#if detail.isCreator}
              <button type="button" class={dangerBtn} disabled={busy} onclick={() => (confirm = 'disband')}>{$t('gd_disband')}</button>
            {:else}
              <button type="button" class={dangerBtn} disabled={busy} onclick={() => (confirm = 'leave')}>{$t('gd_leave')}</button>
            {/if}
          {/if}
        </div>
      {:else if !failed}
        <p class="text-sm text-muted" role="status">{$t('gd_loading')}</p>
      {/if}
    </div>
  </div>

  <Modal
    show={confirm === 'leave'}
    title={$t('gd_leave_title')}
    message={$t('gd_leave_msg')}
    confirmText={$t('gd_leave')}
    onConfirm={leave}
    onClose={() => (confirm = '')}
    isDestructive={true}
  />
  <Modal
    show={confirm === 'disband'}
    title={$t('gd_disband_title')}
    message={$t('gd_disband_msg')}
    confirmText={$t('gd_disband')}
    onConfirm={disband}
    onClose={() => (confirm = '')}
    isDestructive={true}
  />
  <Modal
    show={confirm === 'remove'}
    title={$t('gd_remove_title', { name: removeTarget?.name ?? '' })}
    message={$t('gd_remove_msg')}
    confirmText={$t('gd_remove')}
    onConfirm={removeMember}
    onClose={() => (confirm = '')}
    isDestructive={true}
  />
{/if}
