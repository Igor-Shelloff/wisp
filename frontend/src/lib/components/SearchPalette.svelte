<script lang="ts">

  import { untrack } from 'svelte';
  import { api } from '$lib/services/api';
  import { t, locale } from '$lib/stores/i18n';
  import KeyPattern from '$lib/components/KeyPattern.svelte';
  import { peerState } from '$lib/peerState';

  type Item =
    | { kind: 'contact'; key: string; peerId: string; c: any }
    | { kind: 'message'; key: string; peerId: string; h: any };

  let { open, conversations, onClose, onPick }: {
    open: boolean;
    conversations: any[];
    onClose: () => void;
    onPick: (peerId: string, messageId?: string) => void;
  } = $props();

  let query = $state('');
  let files = $state(false);
  let author = $state('');
  let after = $state('');
  let before = $state('');
  const filtered = $derived(!!(files || author || after || before));
  function dateBound(value: string, nextDay = false) {
    if (!value) return 0;
    const date = new Date(value + 'T00:00:00');
    if (nextDay) date.setDate(date.getDate() + 1);
    return Math.floor(date.getTime() / 1000);
  }
  let hits = $state<any[]>([]);
  let active = $state(0);
  let inputEl: HTMLInputElement | undefined = $state();
  let prevFocus: HTMLElement | null = null;
  let seq = 0;

  $effect(() => {
    if (open) {
      untrack(() => {
        prevFocus = document.activeElement as HTMLElement | null;
        query = author = after = before = '';
        files = false;
        hits = [];
        active = 0;
      });
      queueMicrotask(() => inputEl?.focus());
    } else if (prevFocus) {
      prevFocus.focus?.();
      prevFocus = null;
    }
  });

  $effect(() => {
    const q = query.trim();
    const mine = ++seq;
    const args = [q, files, author, dateBound(after), dateBound(before, true)] as const;
    hits = [];
    active = 0;
    if (!open || (!filtered && q.length < 2)) return;
    const timer = setTimeout(async () => {
      try {
        const r = await api.searchHistory(...args);
        if (mine === seq) { hits = r ?? []; active = 0; }
      } catch {
        if (mine === seq) hits = [];
      }
    }, 150);
    return () => clearTimeout(timer);
  });

  const contacts = $derived.by(() => {
    const q = query.trim().toLowerCase();
    if (filtered) return [];
    return conversations.filter((c) => !q || c.peerName.toLowerCase().includes(q)).slice(0, 8);
  });

  const items = $derived<Item[]>([
    ...contacts.map((c): Item => ({ kind: 'contact', key: 'c-' + c.peerId, peerId: c.peerId, c })),
    ...hits.map((h): Item => ({ kind: 'message', key: 'm-' + h.messageId, peerId: h.peerId, h })),
  ]);

  $effect(() => {
    active;
    document.getElementById('sr-' + active)?.scrollIntoView({ block: 'nearest' });
  });

  const stateOf = (c: any) => peerState(c);

  function formatTime(ts: number) {
    return new Date(ts * 1000).toLocaleDateString($locale, { day: 'numeric', month: 'short' });
  }

  function pick(i: number) {
    const it = items[i];
    if (it) onPick(it.peerId, it.kind === 'message' ? it.h.messageId : undefined);
  }

  function onInputKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') { e.preventDefault(); if (items.length) active = (active + 1) % items.length; }
    else if (e.key === 'ArrowUp') { e.preventDefault(); if (items.length) active = (active - 1 + items.length) % items.length; }
    else if (e.key === 'Enter') { e.preventDefault(); pick(active); }
  }

  function onKey(e: KeyboardEvent) {
    if (open && e.key === 'Escape') { e.preventDefault(); onClose(); }
  }

  const contactCount = $derived(contacts.length);
</script>

<svelte:window onkeydown={onKey} />

{#if open}
  <div class="fixed inset-0 z-50 flex items-start justify-center p-4 pt-[12vh]" role="dialog" aria-modal="true" aria-label={$t('search')}>
    <button type="button" tabindex="-1" class="absolute inset-0 h-full w-full cursor-default bg-canvas/70 backdrop-blur-sm" aria-label={$t('verify_close')} onclick={onClose}></button>

    <div class="relative flex max-h-[70vh] w-full max-w-xl flex-col overflow-hidden rounded-card border border-line bg-surface text-fg shadow-2xl">
      <div class="flex items-center gap-3 border-b border-line px-4">
        <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="shrink-0 text-muted" aria-hidden="true"><circle cx="11" cy="11" r="8" /><path d="m21 21-4.3-4.3" /></svg>
        <input
          bind:this={inputEl}
          bind:value={query}
          onkeydown={onInputKey}
          type="text"
          role="combobox"
          aria-expanded="true"
          aria-controls="sr-list"
          aria-activedescendant={items.length ? 'sr-' + active : undefined}
          aria-label={$t('search')}
          placeholder={$t('search_placeholder')}
          autocomplete="off"
          spellcheck="false"
          class="h-14 w-full bg-transparent text-base text-fg outline-none placeholder:text-muted"
        />
      </div>

      <div class="grid grid-cols-2 items-center gap-2 border-b border-line px-4 py-3 text-xs text-muted">
        <select bind:value={author} aria-label={$t('any_author')} class="rounded-control border border-line bg-canvas p-2 text-fg">
          <option value="">{$t('any_author')}</option>
          <option value="me">{$t('gd_you')}</option>
          {#each conversations.filter(c => !c.isGroup && !c.isChannel) as person}
            <option value={person.peerId}>{person.peerName}</option>
          {/each}
        </select>
        <label class="flex items-center gap-2"><input type="checkbox" bind:checked={files} />{$t('only_files')}</label>
        <label class="flex items-center gap-2">{$t('since_date')}<input type="date" bind:value={after} max={before} class="min-w-0 flex-1 rounded-control border border-line bg-canvas p-2 text-fg" /></label>
        <label class="flex items-center gap-2">{$t('until_date')}<input type="date" bind:value={before} min={after} class="min-w-0 flex-1 rounded-control border border-line bg-canvas p-2 text-fg" /></label>
      </div>
      <ul id="sr-list" role="listbox" aria-label={$t('search')} class="flex-1 overflow-y-auto p-2">
        {#if items.length === 0}
          <li class="px-3 py-6 text-center text-sm text-muted" role="presentation">{$t('search_empty')}</li>
        {/if}

        {#each items as it, i (it.key)}
          {#if i === 0 && it.kind === 'contact'}
            <li role="presentation" class="px-3 pt-1 pb-1 text-xs font-bold tracking-wider text-muted uppercase">{$t('search_contacts')}</li>
          {/if}
          {#if i === contactCount && it.kind === 'message'}
            <li role="presentation" class="px-3 pt-3 pb-1 text-xs font-bold tracking-wider text-muted uppercase">{$t('search_messages')}</li>
          {/if}

          <li
            id="sr-{i}"
            role="option"
            tabindex="-1"
            onkeydown={(e)=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();e.stopPropagation();pick(i)}}}
            aria-selected={i === active}
            class="flex min-h-12 cursor-pointer items-center gap-3 rounded-control px-3 py-2 {i === active ? 'bg-raised' : 'hover:bg-canvas'}"
            onclick={() => pick(i)}
            onmousemove={() => (active = i)}
          >
            {#if it.kind === 'contact'}
              {#if it.c.isChannel}
                <span class="grid size-9 shrink-0 place-items-center rounded-lg border-2 border-accent bg-raised text-accent"><svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m3 11 18-5v12L3 14v-3z"/><path d="M11.6 16.8a3 3 0 1 1-5.8-1.6"/></svg></span>
              {:else if it.c.isGroup}
                <span class="grid size-9 shrink-0 place-items-center rounded-lg border-2 border-line-strong bg-raised"><svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg></span>
              {:else}
                <KeyPattern hash={it.c.fingerprint} size="size-9" state={stateOf(it.c)} />
              {/if}
              <div class="min-w-0 flex-1">
                <div class="truncate text-sm font-bold">{it.c.peerName}</div>
                <div class="text-xs {it.c.trust === 'changed' ? 'text-warn' : 'text-muted'}">
                  {#if it.c.isChannel}
                    {$t('channel_label')}
                  {:else if it.c.isGroup}
                    {$t('group_members', { n: it.c.members ?? 0 })}
                  {:else}
                    {it.c.trust === 'changed' ? $t('trust_changed') : it.c.online ? $t('peer_online') : $t('offline')}
                  {/if}
                </div>
              </div>
            {:else}
              <div class="grid size-9 shrink-0 place-items-center rounded-full bg-canvas text-muted" aria-hidden="true">
                <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" /></svg>
              </div>
              <div class="min-w-0 flex-1">
                <div class="flex items-baseline justify-between gap-2">
                  <span class="truncate text-sm font-bold">{it.h.peerName}</span>
                  <span class="shrink-0 text-xs text-muted">{formatTime(it.h.timestamp)}</span>
                </div>
                <div class="truncate text-sm text-muted">{it.h.isFile ? $t('file_word') + ': ' : ''}{it.h.text}</div>
              </div>
            {/if}
          </li>
        {/each}
      </ul>

      <div class="border-t border-line px-4 py-2 text-xs text-muted">{$t('search_keys')}</div>
    </div>
  </div>
{/if}
