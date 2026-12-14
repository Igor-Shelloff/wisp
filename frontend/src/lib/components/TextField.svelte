<script lang="ts">

  import type { FullAutoFill } from 'svelte/elements';

  let {
    id,
    label,
    value = $bindable(''),
    type = 'text',
    placeholder = '',
    hint = '',
    error = '',
    maxlength = undefined,
    required = false,
    autocomplete = 'off',
    disabled = false,
  }: {
    id: string;
    label: string;
    value?: string;
    type?: 'text' | 'password';
    placeholder?: string;
    hint?: string;
    error?: string;
    maxlength?: number;
    required?: boolean;
    autocomplete?: FullAutoFill;
    disabled?: boolean;
  } = $props();

  const field =
    'touch w-full rounded-control border bg-surface px-4 text-sm text-fg outline-none transition-colors placeholder:text-muted focus:ring-2 focus:ring-accent/30 disabled:opacity-60';
  const tone = $derived(error ? 'border-danger' : 'border-line focus:border-accent');
</script>

<div class="flex flex-col gap-1.5">
  <label for={id} class="text-sm font-semibold">{label}</label>
  {#if type === 'password'}
    <input {id} type="password" bind:value {placeholder} {autocomplete} {disabled} {required} {maxlength} spellcheck="false" aria-invalid={error ? 'true' : undefined} aria-describedby={error ? id + '-err' : undefined} class="{field} {tone}" />
  {:else}
    <input {id} type="text" bind:value {placeholder} {autocomplete} {disabled} {required} {maxlength} spellcheck="false" aria-invalid={error ? 'true' : undefined} aria-describedby={error ? id + '-err' : undefined} class="{field} {tone}" />
  {/if}
  {#if error}
    <p id="{id}-err" class="text-xs font-semibold text-danger" role="alert">{error}</p>
  {:else if hint}
    <p class="text-xs text-muted">{hint}</p>
  {/if}
</div>
