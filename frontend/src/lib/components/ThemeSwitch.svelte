<script lang="ts">

  import { currentTheme, type Theme } from '$lib/stores/theme';
  import { t } from '$lib/stores/i18n';

  const options: { id: Theme; label: 'theme_light' | 'theme_dark' | 'theme_system' }[] = [
    { id: 'light', label: 'theme_light' },
    { id: 'dark', label: 'theme_dark' },
    { id: 'system', label: 'theme_system' },
  ];
</script>

<div class="flex gap-1 rounded-control border border-line bg-surface p-1" role="group" aria-label={$t('theme_label')}>
  {#each options as o (o.id)}
    {@const active = $currentTheme === o.id}
    <button
      type="button"
      class="touch focus-inset grid place-items-center rounded-lg transition-colors {active ? 'bg-raised text-fg' : 'text-muted hover:text-fg'}"
      aria-pressed={active}
      aria-label={$t(o.label)}
      title={$t(o.label)}
      onclick={() => currentTheme.set(o.id)}
    >
      <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        {#if o.id === 'light'}
          <circle cx="12" cy="12" r="4" /><path d="M12 2v2" /><path d="M12 20v2" /><path d="m4.93 4.93 1.41 1.41" /><path d="m17.66 17.66 1.41 1.41" /><path d="M2 12h2" /><path d="M20 12h2" /><path d="m6.34 17.66-1.41 1.41" /><path d="m19.07 4.93-1.41 1.41" />
        {:else if o.id === 'dark'}
          <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z" />
        {:else}
          <rect width="20" height="14" x="2" y="3" rx="2" /><line x1="8" x2="16" y1="21" y2="21" /><line x1="12" x2="12" y1="17" y2="21" />
        {/if}
      </svg>
    </button>
  {/each}
</div>
