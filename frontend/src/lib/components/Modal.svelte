<script lang="ts">
  import type { Snippet } from 'svelte';
  import { fade, scale } from 'svelte/transition';
  import { t } from '$lib/stores/i18n';

  let { show, title, message, confirmText, cancelText, onConfirm, onClose, isDestructive = false, confirmDisabled = false, children }: {
    show: boolean;
    title: string;
    message: string;
    confirmText: string;
    cancelText?: string;
    onConfirm: () => void;
    onClose: () => void;
    isDestructive?: boolean;
    confirmDisabled?: boolean;
    children?: Snippet;
  } = $props();

  let cancelBtn: HTMLButtonElement | undefined = $state();

  $effect(() => {
    if (show) queueMicrotask(() => cancelBtn?.focus());
  });

  function onKey(e: KeyboardEvent) {
    if (show && e.key === 'Escape') {
      e.preventDefault();
      onClose();
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#if show}
  <div class="fixed inset-0 z-50 grid place-items-center p-4" role="dialog" aria-modal="true" aria-labelledby="modal-title">
    <button
      type="button"
      tabindex="-1"
      class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm"
      onclick={onClose}
      aria-label={$t('cancel')}
      transition:fade={{ duration: 150 }}
    ></button>

    <div
      class="relative w-full max-w-sm rounded-card border border-line bg-surface p-6 text-fg shadow-2xl"
      transition:scale={{ start: 0.95, duration: 150 }}
    >
      <h3 id="modal-title" class="mb-2 text-lg font-bold">{title}</h3>
      <p class="{children ? 'mb-4' : 'mb-6'} text-sm leading-relaxed text-muted">{message}</p>
      {#if children}<div class="mb-6">{@render children()}</div>{/if}

      <div class="flex justify-end gap-3">
        <button
          bind:this={cancelBtn}
          type="button"
          onclick={onClose}
          class="touch rounded-control px-5 text-sm font-semibold text-muted transition-colors hover:bg-raised hover:text-fg"
        >
          {cancelText || $t('cancel')}
        </button>
        <button
          type="button"
          onclick={onConfirm}
          disabled={confirmDisabled}
          class="touch rounded-control px-5 text-sm font-bold transition-opacity hover:opacity-90 disabled:cursor-not-allowed disabled:opacity-50 {isDestructive ? 'bg-danger text-canvas' : 'bg-gradient-to-r from-mine-from to-mine-to text-on-mine'}"
        >
          {confirmText}
        </button>
      </div>
    </div>
  </div>
{/if}
