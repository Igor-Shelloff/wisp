<script lang="ts">

  import { untrack } from 'svelte';
  import { api } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';
  import Mascot from '$lib/components/Mascot.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';

  let { open, peer, myCode, onClose }: {
    open: boolean;
    peer: any;
    myCode: string;
    onClose: () => void;
  } = $props();

  type Phase = 'check' | 'mismatch' | 'done';
  let phase = $state<Phase>('check');
  let busy = $state(false);
  let failed = $state('');
  let codeAtOpen = $state('');
  let dialogEl: HTMLDivElement | undefined = $state();

  $effect(() => {
    if (open) {
      untrack(() => {
        phase = 'check';
        busy = false;
        failed = '';
        codeAtOpen = peer?.code ?? '';
      });
      queueMicrotask(() => dialogEl?.focus());
    }
  });

  const name = $derived(peer?.peerName ?? '');
  const alreadyVerified = $derived(peer?.trust === 'verified');
  const keyChanged = $derived(peer?.trust === 'changed');
  const codeMoved = $derived(open && !!peer && codeAtOpen !== '' && peer.code !== codeAtOpen);

  async function confirm() {
    if (busy || codeMoved) return;
    busy = true;
    failed = '';
    try {
      await api.confirmPeer(peer.peerId, codeAtOpen);
      phase = 'done';
    } catch (e: any) {
      const raw = String(e?.message ?? e);
      failed = /code mismatch/i.test(raw) ? $t('verify_changed_again') : raw;
    } finally {
      busy = false;
    }
  }

  function reportMismatch() {

    Promise.resolve(api.reportCodeMismatch(peer.peerId)).catch(() => {});
    phase = 'mismatch';
  }

  function onKey(e: KeyboardEvent) {
    if (open && e.key === 'Escape') { e.preventDefault(); onClose(); }
  }

  const codeBox = 'rounded-control border border-line bg-canvas p-3';
  const codeText = 'mt-1 font-mono text-lg font-bold tracking-wider break-words';
  const ghostBtn = 'touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised';
  const primaryBtn = 'touch rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-50';
</script>

<svelte:window onkeydown={onKey} />

{#if open && peer}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="verify-title">
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('verify_close')} onclick={onClose}></button>

    <div bind:this={dialogEl} tabindex="-1" class="relative max-h-full w-full max-w-lg overflow-y-auto rounded-card border border-line bg-surface p-6 text-fg shadow-2xl outline-none">
      <h3 id="verify-title" class="mb-4 text-lg font-bold">{$t('verify_title', { name })}</h3>

      {#if phase === 'done'}
        <div class="flex flex-col items-center gap-4 py-2 text-center" aria-live="polite">
          <Mascot emotion="happy" size="size-24" />
          <p class="text-sm">{$t('verify_done', { name })}</p>
          <button type="button" class={primaryBtn} onclick={onClose}>{$t('verify_ok')}</button>
        </div>

      {:else if phase === 'mismatch'}
        <div class="flex flex-col gap-4">
          <div role="alert" class="flex items-center gap-3 rounded-card border border-warn-line bg-warn-soft p-3 text-sm leading-snug">
            <Mascot emotion="sad" size="size-14 shrink-0" />
            <p>
              <strong class="font-bold">{$t('wisp_hint_label')}</strong>
              {$t('verify_mismatch', { name })}
            </p>
          </div>
          <div class="flex justify-end">
            <button type="button" class={primaryBtn} onclick={onClose}>{$t('verify_ok')}</button>
          </div>
        </div>

      {:else}
        {#if keyChanged}
          <p class="mb-4 rounded-control border border-warn-line bg-warn-soft p-3 text-sm text-fg">{$t('verify_changed_note', { name })}</p>
        {:else if alreadyVerified}
          <p class="mb-4 text-sm text-muted">{$t('verify_already', { name })}</p>
        {/if}

        <ol class="mb-4 list-decimal space-y-2 pl-5 text-sm leading-snug">
          <li>{$t('verify_step1', { name })}</li>
          <li>{$t('verify_step2', { name })}</li>
          <li>{$t('verify_step3')}</li>
        </ol>

        <div class="mb-4 grid gap-3 sm:grid-cols-2">
          <div class={codeBox}>
            <div class="text-xs font-semibold text-muted">{$t('verify_code_of', { name })}</div>
            <div class={codeText}>{peer.code || '—'}</div>
          </div>
          <div class={codeBox}>
            <div class="text-xs font-semibold text-muted">{$t('verify_my_code')}</div>
            <div class={codeText}>{myCode || '—'}</div>
          </div>
        </div>

        {#if codeMoved}
          <p role="alert" class="mb-4 rounded-control border border-warn-line bg-warn-soft p-3 text-sm">{$t('verify_code_changed')}</p>
        {/if}
        {#if failed}
          <ErrorNote raw={failed} title={$t('verify_failed')} class="mb-4" />
        {/if}

        <div class="flex flex-wrap justify-end gap-3">
          <button type="button" class={ghostBtn} onclick={onClose}>{$t('verify_close')}</button>
          {#if !alreadyVerified}
            <button type="button" class={ghostBtn} onclick={reportMismatch}>{$t('verify_nomatch')}</button>
            <button type="button" class={primaryBtn} disabled={busy || codeMoved || !peer.code} onclick={confirm}>{$t('verify_match')}</button>
          {/if}
        </div>
      {/if}
    </div>
  </div>
{/if}
