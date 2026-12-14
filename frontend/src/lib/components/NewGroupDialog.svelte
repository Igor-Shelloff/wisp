<script lang="ts">

  import { untrack } from 'svelte';
  import { api } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import PeoplePicker from '$lib/components/PeoplePicker.svelte';

  let { open, conversations, onClose, onCreated }: {
    open: boolean;
    conversations: any[];
    onClose: () => void;
    onCreated: (groupId: string) => void;
  } = $props();

  let name = $state('');
  let selected = $state<string[]>([]);
  let busy = $state(false);
  let failed = $state('');
  let submitted = $state(false);
  let nameEl: HTMLInputElement | undefined = $state();

  const people = $derived(conversations.filter((c) => !c.isGroup));

  $effect(() => {
    if (open) {
      untrack(() => {
        name = '';
        selected = [];
        busy = false;
        failed = '';
        submitted = false;
      });
      queueMicrotask(() => nameEl?.focus());
    }
  });

  async function create() {
    submitted = true;
    if (busy || !name.trim() || selected.length === 0) return;
    busy = true;
    failed = '';
    try {
      const id = await api.createGroup(name, selected);
      onCreated(id);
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

  const ghostBtn = 'touch rounded-control px-5 text-sm font-semibold text-muted transition-colors hover:bg-raised hover:text-fg';
  const primaryBtn = 'touch rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-50';
</script>

<svelte:window onkeydown={onKey} />

{#if open}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="ngd-title">
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('cancel')} onclick={onClose}></button>

    <form
      class="relative flex max-h-full w-full max-w-md flex-col gap-4 overflow-y-auto rounded-card border border-line bg-surface p-6 text-fg shadow-2xl"
      novalidate
      onsubmit={(e) => { e.preventDefault(); create(); }}
    >
      <h3 id="ngd-title" class="text-lg font-bold">{$t('ngd_title')}</h3>

      <div>
        <label for="ngd-name" class="mb-1 block text-sm font-semibold">{$t('ngd_name')}</label>
        <input
          id="ngd-name"
          bind:this={nameEl}
          bind:value={name}
          maxlength="64"
          autocomplete="off"
          placeholder={$t('ngd_name_ph')}
          aria-invalid={submitted && !name.trim() ? 'true' : undefined}
          class="touch w-full rounded-control border border-line bg-canvas px-4 text-sm text-fg outline-none placeholder:text-muted focus:border-accent focus:ring-2 focus:ring-accent/30"
        />
        {#if submitted && !name.trim()}
          <p class="mt-1 text-xs font-semibold text-danger" role="alert">{$t('ngd_name_required')}</p>
        {/if}
      </div>

      <div>
        <div class="mb-1 flex items-baseline justify-between gap-3">
          <span class="text-sm font-semibold">{$t('ngd_members')}</span>
          <span class="text-xs text-muted">{$t('ngd_selected', { n: selected.length })}</span>
        </div>
        <PeoplePicker {people} bind:selected />
        {#if submitted && selected.length === 0}
          <p class="mt-1 text-xs font-semibold text-danger" role="alert">{$t('ngd_members_required')}</p>
        {/if}
      </div>

      <p class="text-xs leading-snug text-muted">{$t('ngd_note')}</p>

      {#if failed}<ErrorNote raw={failed} title={$t('ngd_failed')} />{/if}

      <div class="flex justify-end gap-3">
        <button type="button" class={ghostBtn} onclick={onClose}>{$t('cancel')}</button>
        <button type="submit" class={primaryBtn} disabled={busy}>{busy ? $t('ngd_creating') : $t('ngd_create')}</button>
      </div>
    </form>
  </div>
{/if}
