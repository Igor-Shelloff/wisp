<script lang="ts">
  import { chatDraft } from '$lib/stores/drafts.svelte';
  import { onMount, tick, untrack } from 'svelte';
  import { api, events } from '$lib/services/api';
  import { get } from 'svelte/store';
  import { t, locale } from '$lib/stores/i18n';
  import { windowVisible } from '$lib/stores/windowState';
  import ImageViewer from './ImageViewer.svelte';
  import { Smile, Bell, BellOff, AtSign, Info } from '@lucide/svelte';
  import { SvelteMap } from 'svelte/reactivity';
  import Message from '$lib/components/Message.svelte';
  import Modal from '$lib/components/Modal.svelte';
  import KeyPattern from '$lib/components/KeyPattern.svelte';
  import WispHint from '$lib/components/WispHint.svelte';
  import VerifyDialog from '$lib/components/VerifyDialog.svelte';
  import GroupDialog from '$lib/components/GroupDialog.svelte';
  import ChannelDialog from '$lib/components/ChannelDialog.svelte';
  import DeleteMessagesDialog from '$lib/components/DeleteMessagesDialog.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import { peerState as peerStateOf } from '$lib/peerState';

  let {
    selectedPeer,
    conversations,
    connected,
    connecting = false,
    connectError = '',
    onConnect,
    myId = '',
    myCode = '',
    jumpTo = null,
    relayReady = false,
    onRead,
  }: {
    selectedPeer: string;
    conversations: any[];
    connected: boolean;
    connecting?: boolean;
    connectError?: string;
    onConnect: () => void;
    myId?: string;
    myCode?: string;
    jumpTo?: { peerId: string; messageId: string; nonce: number } | null;
    relayReady?: boolean;
    onRead: () => Promise<void>;
  } = $props();

  let messages = $state<any[]>([]);
  const previews = new SvelteMap<string,string>();
  let viewing = $state('');
  const images = $derived(messages.filter(m=>previews.has(m.id)).map(m=>({id:m.id,name:m.fileName,src:previews.get(m.id)!})));
  function onPreview(id:string,src:string){
    const pinned=scrollEl && scrollEl.scrollHeight-scrollEl.scrollTop-scrollEl.clientHeight<48 && !document.querySelector('[role=menu]:popover-open');
    previews.set(id,src);
    if(pinned)tick().then(scrollToBottom);
  }
  let typing = $state(false);
  let lastTyped=0;
  let emojis=$state<HTMLDivElement>();
  function shareTyping(){
    if(!isGroup&&!isChannel&&peer?.online&&Date.now()-lastTyped>2800){
      lastTyped=Date.now();
      void api.signalTyping(selectedPeer);
    }
  }
  function insertEmoji(value:string){
    if(!inputEl)return;
    const pos=inputEl.selectionStart;
    draft.text=draft.text.slice(0,pos)+value+draft.text.slice(inputEl.selectionEnd);
    emojis?.hidePopover();
    tick().then(()=>{inputEl?.focus();inputEl?.setSelectionRange(pos+value.length,pos+value.length)});
  }
  let firstUnread = $state('');
  let target = $state('');
  let loaded = false;
  let requireAck = $state(false);
  let notifications = $state('');
  let pin = $state('');
  let savingPreferences = $state(true);

  async function savePreferences(mode: string, nextPin: string) {
    if (savingPreferences) return;
    savingPreferences = true;
    try {
      await api.saveChatPreferences(selectedPeer, mode, nextPin);
      notifications = mode;
      pin = nextPin;
    } catch (e) { sendError = String(e); }
    finally { savingPreferences = false; }
  }

  async function markVisible() {
    if (!loaded || disposed || !get(windowVisible)) return;
    await api.markRead(selectedPeer);
    await onRead();
  }

  const draft = untrack(() => chatDraft(selectedPeer));
  let more = $state(false);
  let loading = $state(false);
  let disposed = false;
  let sending = $state(false);
  let scrollEl: HTMLDivElement | undefined = $state();
  let fileProgress = $state<{ sent: number; total: number } | null>(null);
  let showDeleteModal = $state(false);
  let showVerify = $state(false);
  let highlightId = $state('');
  let lastJumpNonce = 0;
  let inputEl: HTMLTextAreaElement | undefined = $state();
  let attesting = $state(false);
  let sendError = $state('');
  let attestError = $state('');
  let showGroup = $state(false);
  let showChannel = $state(false);

  let selectMode = $state(false);
  let selectedIds = $state<string[]>([]);
  let deleteIds = $state<string[]>([]);
  let showDelete = $state(false);

  function startSelect(m: any) { selectMode = true; selectedIds = [m.id]; }
  function toggleSelect(m: any) {
    selectedIds = selectedIds.includes(m.id) ? selectedIds.filter((x) => x !== m.id) : [...selectedIds, m.id];
    if (selectedIds.length === 0) selectMode = false;
  }
  function cancelSelect() { selectMode = false; selectedIds = []; }
  function askDelete(m: any) { deleteIds = [m.id]; showDelete = true; }
  function askDeleteSelected() { deleteIds = [...selectedIds]; showDelete = true; }
  function onWinKey(e: KeyboardEvent) {

    if (selectMode && !showDelete && !viewing && e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); cancelSelect(); }
  }

  const peer = $derived(conversations.find((c: any) => c.peerId === selectedPeer));
  const peerVisual = $derived(peerStateOf(peer));
  const isGroup = $derived(!!peer?.isGroup);
  const isChannel = $derived(!!peer?.isChannel);

  const trustView = $derived.by(() => {
    switch (peer?.trust) {
      case 'verified': return { cls: 'text-ok', text: $t('trust_verified') };
      case 'admin': return { cls: 'text-ok', text: $t('trust_admin') };
      case 'changed': return { cls: 'text-warn', text: $t('trust_changed') };
      default: return { cls: 'text-warn', text: $t('trust_unverified') };
    }
  });

  async function load(older = false) {
    if (loading || disposed) return;
    loading = true;
    const before = older ? messages[0]?.id : '';
    try {
      const page = await api.getMessagesPage(selectedPeer, before);
      if (disposed) return;
      const seen = new Set(messages.map(m => m.id));
      const height = scrollEl?.scrollHeight ?? 0;
      messages = [...page.messages.filter(m => !seen.has(m.id)), ...messages];
      more = page.more;
      await tick();
      if (older && scrollEl) scrollEl.scrollTop += scrollEl.scrollHeight - height;
      else {
        firstUnread = page.firstUnread ?? '';
        loaded = true;
        scrollToBottom();
        void markVisible();
      }
    } catch(e) { sendError = String(e); more = false; }
    finally { loading = false; }
  }

  function scrollToBottom() {
    queueMicrotask(() => { if (scrollEl) scrollEl.scrollTop = scrollEl.scrollHeight; });
  }

  onMount(() => {
    load();
    let timer:ReturnType<typeof setTimeout>;
    const stopTyping=events.onTyping(id=>{
      if(id===selectedPeer && !isGroup && !isChannel){
        typing=true;
        clearTimeout(timer);
        timer=setTimeout(()=>typing=false,4500);
      }
    });
    api.chatPreferences(selectedPeer).then(p => {
      if (!disposed) { notifications = p.notifications; pin = p.pin; savingPreferences = false; }
    }).catch(e => { sendError = String(e); });
    api.setActiveChat(selectedPeer);
    const u1 = events.onMessageReceived((msg: any) => {

      if (msg.peerId === selectedPeer) { typing=false; if (!messages.some(m => m.id === msg.id)) messages = [...messages, msg]; if (!get(windowVisible) && !firstUnread) firstUnread = msg.id; scrollToBottom(); void markVisible(); }
    });
    const u2 = events.onMessageSent((msg: any) => {
      if (msg.peerId === selectedPeer) { if (!messages.some(m => m.id === msg.id)) messages = [...messages, msg]; scrollToBottom(); }
    });
    const u3 = events.onFileProgress((d: any) => {
      if (d.peerId === selectedPeer) fileProgress = d.sent < d.total ? { sent: d.sent, total: d.total } : null;
    });
    const u4 = events.onChatDeleted((peerId: string) => { if (peerId === selectedPeer) { messages = []; previews.clear(); pin = firstUnread = ''; } });
    const u5 = events.onMessageUpdated((msg: any) => {
      if (msg.peerId === selectedPeer) messages = messages.map((m) => (m.id === msg.id ? msg : m));
    });
    const uDeleted = events.onMessageDeleted((d: any) => {
      if (d.peerId !== selectedPeer) return;
      const gone: string[] = d.ids ?? [];
      for(const id of gone) previews.delete(id);
      if (gone.includes(pin)) pin = '';
      if (gone.includes(firstUnread)) firstUnread = '';
      messages = messages.filter((m) => !gone.includes(m.id));
      selectedIds = selectedIds.filter((x) => !gone.includes(x));
      if (selectedIds.length === 0) selectMode = false;
    });
    const uVisible = windowVisible.subscribe((v) => { if (v) void markVisible(); });
    return () => { disposed = true; stopTyping(); clearTimeout(timer); u1(); u2(); u3(); u4(); u5(); uDeleted(); uVisible(); api.setActiveChat(''); };
  });

  function dayLabel(ts: number) {
    const d = new Date(ts * 1000);
    const now = new Date();
    const startOf = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
    const diff = Math.round((startOf(now) - startOf(d)) / 86400000);
    if (diff === 0) return $t('today');
    if (diff === 1) return $t('yesterday');
    return d.toLocaleDateString($locale, {
      day: 'numeric',
      month: 'long',
      ...(d.getFullYear() !== now.getFullYear() ? { year: 'numeric' as const } : {}),
    });
  }

  type Row = { type: 'day'; key: string; label: string } | { type: 'msg'; key: string; m: any };
  const rows = $derived.by((): Row[] => {
    const out: Row[] = [];
    let lastDay = '';
    for (const m of messages) {
      const d = new Date(m.timestamp * 1000);
      const dayKey = `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
      if (dayKey !== lastDay) {
        out.push({ type: 'day', key: 'd-' + out.length, label: dayLabel(m.timestamp) });
        lastDay = dayKey;
      }
      out.push({ type: 'msg', key: m.id, m });
    }
    return out;
  });

  function applyJump() {
    if (jumpTo && jumpTo.peerId === selectedPeer && jumpTo.nonce !== lastJumpNonce) {
      target = jumpTo.messageId;
      lastJumpNonce = jumpTo.nonce;
    }
    if (!target || loading) return;
    const id = target;
    if (!messages.some(m => m.id === id)) {
      if (more) void load(true);
      else target = '';
      return;
    }
    target = '';
    highlightId = id;
    tick().then(() => document.getElementById('msg-' + id)?.scrollIntoView({ block: 'center' }));
    setTimeout(() => { if (highlightId === id) highlightId = ''; }, 2500);
  }
  $effect(() => { jumpTo; messages; applyJump(); });

  async function send() {
    if (!draft.text.trim() || sending) return;
    sending = true;
    sendError = '';
    const sentText = draft.text;
    const sentReply = draft.reply;
    const rId = draft.reply?.id || '';
    const rText = draft.reply?.text || draft.reply?.fileName || '';
    draft.text = ''; draft.reply = null;
    try {
      if (isChannel && requireAck) {
        await api.publishNotice(selectedPeer, sentText, rId, rText);
        requireAck = false;
      } else await api.sendMessage(selectedPeer, sentText, rId, rText);
    }
    catch (e: any) { console.error(e); if (!draft.text) { draft.text = sentText; draft.reply = sentReply; } sendError = String(e?.message ?? e); }
    finally { sending = false; }
  }

  let review = $state<Awaited<ReturnType<typeof api.pickFile>> | null>(null);
  async function pickAndSendFile() {
    try {
      const file = await api.pickFile(selectedPeer);
      if (!disposed && file.token) review = file;
    } catch(e) {sendError=String(e)}
  }
  async function confirmFile(){
    if(!review || sending) return;
    sending=true;
    sendError='';
    try {
      await api.sendReviewedFile(selectedPeer,review.token,draft.reply?.id || '',draft.reply?.text || draft.reply?.fileName || '');
      draft.reply=null;
    } catch(e) { sendError=String(e) }
    finally { sending=false; review=null; fileProgress=null }
  }

  async function confirmDelete() { showDeleteModal = false; await api.deleteChat(selectedPeer); }

  function onKeydown(e: KeyboardEvent) {

    if (e.key === 'Escape' && draft.reply) { e.preventDefault(); e.stopPropagation(); draft.reply = null; return; }
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); }
  }

  function setReply(msg: any) {
    draft.reply = msg;
    tick().then(() => inputEl?.focus());
  }

  async function attest() {
    if (attesting || !peer) return;
    attesting = true;
    attestError = '';
    try { await api.attestPeer(peer.peerId, peer.code); }
    catch (e: any) { attestError = String(e?.message ?? e); }
    finally { attesting = false; }
  }

  const gradientBtn = 'bg-gradient-to-r from-mine-from to-mine-to text-on-mine';
  const iconBtn = 'touch grid shrink-0 place-items-center rounded-full text-muted transition-colors hover:bg-raised hover:text-accent';
</script>

<svelte:window onkeydowncapture={onWinKey} />

<div class="chat flex h-full min-h-0 flex-col bg-canvas text-fg">
  {#if viewing}<ImageViewer {images} bind:id={viewing}/>{/if}

  <header class="flex items-center justify-between gap-3 border-b border-line px-gutter py-3">
    <div class="flex min-w-0 items-center gap-3">
      {#if isChannel}
        <span class="grid size-12 shrink-0 place-items-center rounded-xl border-2 border-accent bg-raised text-accent"><svg xmlns="http://www.w3.org/2000/svg" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m3 11 18-5v12L3 14v-3z"/><path d="M11.6 16.8a3 3 0 1 1-5.8-1.6"/></svg></span>
        <div class="min-w-0">
          <h2 class="truncate text-base font-bold tracking-tight">{peer?.peerName}</h2>
          <p class="mt-0.5 text-xs font-medium {peer?.inactive ? 'text-warn' : 'text-muted'}">
            {peer?.inactive ? $t('channel_deleted_short') : peer?.canPost ? $t('channel_you_post') : $t('channel_read_only')}
          </p>
        </div>
      {:else if isGroup}
        <span class="grid size-12 shrink-0 place-items-center rounded-xl border-2 border-line-strong bg-raised"><svg xmlns="http://www.w3.org/2000/svg" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg></span>
        <div class="min-w-0">
          <h2 class="truncate text-base font-bold tracking-tight">{peer?.peerName}</h2>
          <p class="mt-0.5 text-xs font-medium {peer?.inactive ? 'text-warn' : 'text-muted'}">
            {peer?.inactive ? $t('group_inactive') : $t('group_members', { n: peer?.members ?? 0 })}
          </p>
        </div>
      {:else}
      {#if peer}
        <KeyPattern hash={peer.fingerprint} size="size-12" state={peerVisual} />
      {/if}
      <div class="min-w-0">
        <h2 class="truncate text-base font-bold tracking-tight">{peer?.peerName || selectedPeer}</h2>
        <p class="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-xs font-medium">
          <span class="flex items-center gap-1 whitespace-nowrap {trustView.cls}">
            <svg xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
              {#if peer?.trust === 'verified'}
                <polyline points="20 6 9 17 4 12"/>
              {:else if peer?.trust === 'admin'}
                <path d="M20 13c0 5-3.5 7.5-7.66 8.95a1 1 0 0 1-.67-.01C7.5 20.5 4 18 4 13V6a1 1 0 0 1 1-1c2 0 4.5-1.2 6.24-2.72a1.17 1.17 0 0 1 1.52 0C14.51 3.81 17 5 19 5a1 1 0 0 1 1 1z"/><path d="m9 12 2 2 4-4"/>
              {:else if peer?.trust === 'changed'}
                <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3"/><path d="M12 9v4"/><path d="M12 17h.01"/>
              {:else}
                <circle cx="12" cy="12" r="10"/><path d="M9.09 9a3 3 0 0 1 5.83 1c0 2-3 3-3 3"/><path d="M12 17h.01"/>
              {/if}
            </svg>
            {trustView.text}
          </span>
          <span class="whitespace-nowrap text-muted">· {typing ? $t('typing') : $t(peer?.online ? 'online' : 'offline')}</span>
        </p>
      </div>
      {/if}
    </div>

    <div class="flex shrink-0 items-center gap-1">
      <label class="relative grid size-10 place-items-center rounded-xl text-muted hover:bg-raised focus-within:ring-2 focus-within:ring-accent" title={$t(notifications==='mute'?'notify_none':notifications==='mentions'?'notify_mentions':'notify_all')}>
        {#if notifications==='mute'}<BellOff size={18}/>{:else if notifications==='mentions'}<AtSign size={18}/>{:else}<Bell size={18}/>{/if}
        <select aria-label={$t('alerts')} class="absolute inset-0 size-full bg-surface text-sm text-fg opacity-0" value={notifications}
          disabled={savingPreferences} onchange={(e) => savePreferences(e.currentTarget.value, pin)}>
          <option value="">{$t('notify_all')}</option>
          <option value="mentions">{$t('notify_mentions')}</option>
          <option value="mute">{$t('notify_none')}</option>
        </select>
      </label>
      {#if isChannel}
        <button type="button" onclick={() => (showChannel = true)} class="touch rounded-control border border-line bg-surface px-4 text-sm font-semibold transition-colors hover:bg-raised">
          {$t('ch_about')}
        </button>
      {:else if isGroup}
        <button type="button" onclick={() => (showGroup = true)} class="touch rounded-control border border-line bg-surface px-4 text-sm font-semibold transition-colors hover:bg-raised">
          {$t('gd_members')}
        </button>
      {:else}
        <button type="button" onclick={() => (showVerify = true)} class="grid size-10 place-items-center rounded-xl text-muted hover:bg-raised" title={$t('verify_how')} aria-label={$t('verify_how')}>
          <Info size={19}/>
        </button>
      {/if}
      <button
        type="button"
        onclick={() => (showDeleteModal = true)}
        class="touch grid place-items-center rounded-control text-muted transition-colors hover:bg-danger-soft hover:text-danger"
        aria-label={$t('delete_chat_aria')}
        title={$t('delete_chat_aria')}
      >
        <svg xmlns="http://www.w3.org/2000/svg" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/><line x1="10" x2="10" y1="11" y2="17"/><line x1="14" x2="14" y1="11" y2="17"/></svg>
      </button>
    </div>
  </header>

  {#if selectMode}
    <div class="flex items-center justify-between gap-3 border-b border-line bg-surface px-gutter py-2" role="toolbar" aria-label={$t('sel_count', { n: selectedIds.length })}>
      <span class="text-sm font-bold" aria-live="polite">{$t('sel_count', { n: selectedIds.length })}</span>
      <div class="flex gap-2">
        <button type="button" onclick={cancelSelect} class="touch rounded-control border border-line bg-surface px-4 text-sm font-semibold transition-colors hover:bg-raised">{$t('sel_cancel')}</button>
        <button type="button" onclick={askDeleteSelected} disabled={selectedIds.length === 0} class="touch rounded-control bg-danger px-4 text-sm font-bold text-canvas transition-opacity hover:opacity-90 disabled:opacity-50">{$t('sel_delete')}</button>
      </div>
    </div>
  {/if}

  {#if firstUnread || pin}
  <div class="flex flex-wrap items-center gap-x-4 gap-y-1 border-b border-line px-gutter py-1 text-xs text-muted">
    {#if firstUnread}
      <button type="button" class="py-2 font-semibold text-accent" onclick={() => target = firstUnread}>{$t('first_unread')}</button>
    {/if}
    {#if pin}
      <button type="button" class="max-w-56 truncate py-2 font-semibold text-accent" onclick={() => target = pin}>
        {$t('pinned_here')} · {messages.find(m => m.id === pin)?.text || messages.find(m => m.id === pin)?.fileName || $t('open_pin')}
      </button>
      <button type="button" onclick={() => savePreferences(notifications, '')}>{$t('unpin_here')}</button>
    {/if}
  </div>
  {/if}

  <div bind:this={scrollEl} class="min-h-0 flex-1 overflow-y-auto" data-thread>
    <div class="mx-auto flex min-h-full max-w-4xl flex-col justify-end gap-stack px-gutter py-gutter">
      {#if more}<button type="button" disabled={loading} class="touch self-center text-sm text-accent" onclick={() => load(true)}>{$t('older_messages')}</button>{/if}
      {#each rows as r (r.key)}
        {#if r.type === 'day'}
          <div class="flex justify-center" role="separator" aria-label={r.label}>
            <span class="rounded-pill border border-line bg-surface px-3 py-1 text-xs font-semibold text-muted">{r.label}</span>
          </div>
        {:else}
          {#if r.m.id === firstUnread}
            <div class="border-t border-accent pt-2 text-center text-xs font-semibold text-accent">{$t('first_unread')}</div>
          {/if}
          <Message m={r.m} {myId} {onPreview} onView={()=>viewing=r.m.id} canReply={!peer?.inactive && (!isChannel||!!peer?.canPost)} canReact={!peer?.inactive && !r.m.pending && !(isChannel && r.m.fromMe) && peer?.trust!=='changed'} {conversations} pinned={pin === r.m.id} onPin={() => savePreferences(notifications, pin === r.m.id ? '' : r.m.id)} onReply={setReply} highlight={r.m.id === highlightId} showAuthor={isGroup || isChannel} onDelete={askDelete} onSelect={startSelect} {selectMode} selected={selectedIds.includes(r.m.id)} onToggle={toggleSelect} />
        {/if}
      {/each}
    </div>
  </div>

  {#if fileProgress}
    <div class="flex items-center gap-3 border-t border-line bg-surface px-gutter py-2">
      <div class="h-1 flex-1 overflow-hidden rounded-full bg-raised">
        <div class="h-full bg-accent transition-all" style="width: {Math.round((fileProgress.sent / fileProgress.total) * 100)}%"></div>
      </div>
      <span class="text-xs font-bold text-muted">{Math.round((fileProgress.sent / fileProgress.total) * 100)}%</span>
    </div>
  {/if}

  {#if peer?.canAttest}

    <div class="px-gutter pb-3">
      <WispHint tone={peer.trust === 'changed' ? 'warn' : 'info'}>
        {peer.trust === 'changed' ? $t('wisp_attest_changed', { name: peer.inviteName }) : $t('wisp_attest', { name: peer.inviteName })}
        {#snippet action()}
          <button
            type="button"
            onclick={attest}
            disabled={attesting}
            class="touch rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-60"
          >
            {$t('attest_btn')}
          </button>
        {/snippet}
      </WispHint>
      {#if attestError}
        <div class="mx-auto mt-2 max-w-4xl"><ErrorNote raw={attestError} title={$t('attest_failed')} /></div>
      {/if}
    </div>
  {:else if peer?.trust === 'changed'}
    <div class="px-gutter pb-3">
      <WispHint>
        <strong class="font-bold">{$t('wisp_hint_label')}</strong>
        {$t('wisp_key_changed', { name: peer.peerName })}
        {#snippet action()}
          <button type="button" onclick={() => (showVerify = true)} class="touch rounded-control bg-warn px-5 text-sm font-bold text-canvas transition-opacity hover:opacity-90">
            {$t('verify_action')}
          </button>
        {/snippet}
      </WispHint>
    </div>
  {:else if peer?.trust === 'unverified' && messages.length === 0}

    <div class="px-gutter pb-3">
      <WispHint tone="info">
        {$t('wisp_new_contact', { name: peer.peerName })}
        {#snippet action()}
          <button type="button" onclick={() => (showVerify = true)} class="touch rounded-control border border-line bg-canvas px-5 text-sm font-semibold transition-colors hover:bg-raised">
            {$t('verify_action')}
          </button>
        {/snippet}
      </WispHint>
    </div>
  {/if}

  <footer class="px-gutter pb-4 pt-1.5">
    {#if !connected}
      <div class="mx-auto flex max-w-4xl flex-wrap items-center justify-between gap-3 rounded-card border border-line bg-surface p-3">
        <div class="min-w-0">
          <p class="text-sm font-semibold">{$t('chat_offline_title')}</p>
          <p class="text-xs text-muted">{$t('chat_offline_hint')}</p>
          {#if connectError}
            <ErrorNote raw={connectError} title={$t('connect_failed')} class="mt-2" />
          {/if}
        </div>
        <button type="button" onclick={onConnect} disabled={connecting} class="touch rounded-control px-5 text-sm font-bold disabled:opacity-60 {gradientBtn}">
          {connecting ? $t('connecting') : $t('connect')}
        </button>
      </div>
    {/if}
    {#if peer?.isChannel && (peer.inactive || !peer.canPost)}
      <p class="mx-auto max-w-4xl rounded-card border border-line bg-surface p-3 text-sm text-muted" role="status">{peer.inactive ? $t('channel_inactive_note') : $t('channel_readonly_note')}</p>
    {:else if peer?.isGroup && peer.inactive}
      <p class="mx-auto max-w-4xl rounded-card border border-line bg-surface p-3 text-sm text-muted" role="status">{$t('group_inactive_note')}</p>
    {:else}
      {#if isChannel && peer?.canPost}
        <label class="mx-auto mb-2 flex max-w-4xl items-center gap-2 text-sm text-muted">
          <input type="checkbox" disabled={sending} bind:checked={requireAck} />{$t('request_ack')}
        </label>
      {/if}
      {#if draft.reply}
        <div class="mx-auto mb-3 flex max-w-4xl items-center justify-between rounded-control bg-surface px-4 py-2">
          <div class="flex min-w-0 flex-col border-l-2 border-accent pl-2">
            <span class="mb-0.5 text-xs font-bold tracking-wider text-accent uppercase">{$t('reply_to')}</span>
            <span class="truncate text-xs text-muted">{draft.reply.text || draft.reply.fileName || $t('file_word')}</span>
          </div>
          <button type="button" onclick={() => (draft.reply = null)} class="touch grid shrink-0 place-items-center rounded-full text-muted hover:text-danger" aria-label={$t('cancel')}>
            <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><line x1="18" x2="6" y1="6" y2="18"/><line x1="6" x2="18" y1="6" y2="18"/></svg>
          </button>
        </div>
      {/if}

      {#if sendError}
        <div class="mx-auto mb-2 max-w-4xl"><ErrorNote raw={sendError} title={$t('send_failed')} /></div>
      {/if}
      {#if connected && peer && !peer.online && !peer.isGroup && !peer.isChannel}
        <p class="mx-auto mb-2 max-w-4xl text-xs text-muted">{relayReady ? $t('offline_mail_hint') : $t('offline_wait_hint')}</p>
      {/if}

      <div class="mx-auto flex max-w-4xl items-end gap-1 rounded-[22px] border border-line bg-surface p-1.5 focus-within:border-accent">
        <button type="button" class={iconBtn} disabled={requireAck} onclick={pickAndSendFile} title={$t('attach_file')} aria-label={$t('attach_file')}>
          <svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m21.44 11.05-9.19 9.19a6 6 0 0 1-8.49-8.49l8.57-8.57A4 4 0 1 1 18 8.84l-8.59 8.57a2 2 0 0 1-2.83-2.83l8.49-8.48"/></svg>
        </button>

        <div class="min-w-0 flex-1">
          <textarea
            bind:this={inputEl}
            bind:value={draft.text}
            oninput={shareTyping}
            onkeydown={onKeydown}
            placeholder={$t('type_message')}
            aria-label={$t('type_message')}
            rows="1"
            class="block field-sizing-content max-h-32 min-h-11 w-full resize-none bg-transparent px-1 py-2.5 text-sm text-fg outline-none placeholder:text-muted"
          ></textarea>
        </div>

        <button type="button" class={iconBtn} popovertarget="composer-emoji" aria-label={$t('emojis')}><Smile size={19}/></button>
        <div popover="auto" bind:this={emojis} id="composer-emoji" class="fixed inset-auto right-8 bottom-24 m-0 rounded-card border border-line bg-surface p-2 text-fg shadow-xl">
          {#each ['🔥','👍','❤️','😂','✅','🎉','👋','😊','💡','🙏','👀','🚀'] as emoji}
            <button type="button" class="size-10 rounded-xl text-xl hover:bg-raised" onclick={()=>insertEmoji(emoji)}>{emoji}</button>
          {/each}
        </div>
        <button
          type="button"
          onclick={send}
          disabled={sending || !draft.text.trim()}
          class="grid size-11 shrink-0 place-items-center rounded-2xl transition-opacity disabled:opacity-50 {gradientBtn}"
          title={$t('send')}
          aria-label={$t('send')}
        >
          <svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m22 2-7 20-4-9-9-4Z"/><path d="M22 2 11 13"/></svg>
        </button>
      </div>
    {/if}
  </footer>

  <Modal show={!!review} title={$t('file_audience')} message={review?.name || ''} confirmText={$t('send')} onConfirm={confirmFile} onClose={()=>{if(!sending)review=null}} confirmDisabled={sending || !review?.audience.members?.length}>
    <ul class="max-h-64 overflow-auto text-sm">
      {#each review?.audience.members ?? [] as member}
        <li class="py-1">{member.name} · {member.id.slice(-8)} · {member.trust==='verified' || member.trust==='admin' ? $t('audience_verified') : $t('audience_unverified')}</li>
      {/each}
    </ul>
  </Modal>
  <VerifyDialog open={showVerify} {peer} {myCode} onClose={() => (showVerify = false)} />
  {#if isGroup}
    <GroupDialog open={showGroup} groupId={selectedPeer} {conversations} onClose={() => (showGroup = false)} />
  {/if}
  <DeleteMessagesDialog open={showDelete} peerId={selectedPeer} ids={deleteIds} {isGroup} {isChannel} onClose={() => (showDelete = false)} onDone={cancelSelect} />
  {#if isChannel}
    <ChannelDialog open={showChannel} channelId={selectedPeer} {conversations} {myId} onClose={() => (showChannel = false)} />
  {/if}

  <Modal
    show={showDeleteModal}
    title={isChannel ? $t('channel_delete_history_title') : isGroup ? $t('group_delete_history_title') : $t('delete_chat_title')}
    message={isChannel ? $t('channel_delete_history_msg') : isGroup ? $t('group_delete_history_msg') : $t('delete_chat_msg')}
    confirmText={$t('delete_chat_confirm')}
    onConfirm={confirmDelete}
    onClose={() => (showDeleteModal = false)}
    isDestructive={true}
  />
</div>
<style>
  #composer-emoji:popover-open{display:grid;grid-template-columns:repeat(6,1fr)}
  .chat{background:radial-gradient(ellipse at 70% 40%,color-mix(in srgb,var(--mine-to) 6%,transparent),transparent 74%)}
  @media(max-height:680px){header{padding-block:7px}footer{padding-bottom:9px}}
</style>
