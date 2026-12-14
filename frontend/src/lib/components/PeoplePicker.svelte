<script lang="ts">

  import { t } from '$lib/stores/i18n';

  let { people, selected = $bindable([]) }: { people: any[]; selected: string[] } = $props();

  function toggle(id: string, on: boolean) {
    selected = on ? [...selected, id] : selected.filter((x) => x !== id);
  }
</script>

{#if people.length === 0}
  <p class="text-sm text-muted">{$t('group_no_contacts')}</p>
{:else}
  <ul class="flex max-h-60 flex-col gap-1 overflow-y-auto rounded-control border border-line bg-canvas p-1">
    {#each people as p (p.peerId)}
      {@const blocked = p.trust === 'changed'}
      <li>
        <label class="touch flex items-center gap-3 rounded-control px-3 hover:bg-raised {blocked ? 'cursor-not-allowed opacity-60' : 'cursor-pointer'}">
          <input
            type="checkbox"
            class="size-5 shrink-0 accent-accent"
            checked={selected.includes(p.peerId)}
            disabled={blocked}
            onchange={(e) => toggle(p.peerId, (e.currentTarget as HTMLInputElement).checked)}
          />
          <span class="min-w-0 flex-1 truncate text-sm font-semibold">{p.peerName}</span>
          <span class="shrink-0 text-xs {blocked ? 'font-semibold text-warn' : 'text-muted'}">
            {blocked ? $t('group_needs_check') : p.online ? $t('online') : $t('offline')}
          </span>
        </label>
      </li>
    {/each}
  </ul>
{/if}
