<script lang="ts">
  import { onMount } from 'svelte';
  import Sidebar from '$lib/components/Sidebar.svelte';
  import Chat from '$lib/components/Chat.svelte';
  import Setup from '$lib/components/Setup.svelte';
  import Mascot from '$lib/components/Mascot.svelte';
  import SearchPalette from '$lib/components/SearchPalette.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import { api, events } from '$lib/services/api';
  import { initTheme, currentTheme, applyTheme } from '$lib/stores/theme';
  import { initLocale, t, locale } from '$lib/stores/i18n';
  import { windowVisible } from '$lib/stores/windowState';
  import NewGroupDialog from '$lib/components/NewGroupDialog.svelte';
  import NewChannelDialog from '$lib/components/NewChannelDialog.svelte';

  let connected = $state(false);
  let configured = $state(false);
  let myId = $state('');
  let myCode = $state('');
  let dataError = $state('');
  let health = $state('off');
  let reconnecting = $state(false);
  let relayReady = $state(false);
  let newGroupOpen = $state(false);
  let newChannelOpen = $state(false);
  let isAdmin = $state(false);
  let searchOpen = $state(false);
  let setup:Setup | undefined = $state();
  let setupMode = $state<'deploy' | 'invite' | 'token' | 'security' | 'app' | 'alerts'>('deploy');
  let jumpTo = $state<{ peerId: string; messageId: string; nonce: number } | null>(null);
  let conversations = $state<any[]>([]);
  let selectedPeer = $state<string | null>(null);
  let view = $state<'chat' | 'setup'>('chat');
  let logs = $state<string[]>([]);
  let showLogs = $state(false);
  let notificationFailed = $state(false);
  let hidden = false;
  let focused = true;
  let focusQueue=Promise.resolve();
  let focusVersion=0;
  let previousActive:boolean|undefined;
  function syncFocus(){
    const active=focused && !hidden && !document.hidden;
    if(previousActive===active)return;
    previousActive=active;
    const version=++focusVersion;
    if(!active)windowVisible.set(false);
    focusQueue=focusQueue.then(()=>api.setWindowFocused(active)).then(()=>{
      if(active && version===focusVersion)windowVisible.set(true);
    }).catch(()=>{previousActive=undefined});
  }
  async function toggleLogs(){
    await api.setDiagnostics(!showLogs);
    showLogs=!showLogs;
    if(!showLogs)logs=[];
  }
  let connecting = $state(false);
  let connectError = $state('');

  currentTheme.subscribe(val => applyTheme(val));

  async function refresh() {
    const s = await api.getStatus();
    if(previousActive===undefined){hidden=!!s.hidden;syncFocus()}
    connected = s.connected;
    configured = s.configured;
    myId = s.id || '';
    myCode = s.myCode || '';
    dataError = s.dataError || '';
    health = s.health || 'off';
    reconnecting = !!s.reconnecting;
    relayReady = !!s.relayReady;
    isAdmin = !!s.isAdmin;
    conversations = await api.getConversations();
  }

  onMount(() => {
    initTheme();
    initLocale();
    const onVisibility=()=>syncFocus();
    document.addEventListener('visibilitychange',onVisibility);
    refresh().then(autoConnect);
    const unsubs = [

      currentTheme.subscribe((v) => { api.setWindowTheme(v)?.catch?.(() => {}); }),
      events.onVpnStatus((d: any) => { connected = d.connected; refresh(); }),

      events.onVpnHealth(() => { refresh(); }),

      events.onVpnError((m: string) => { connectError = m; }),
      events.onWindowVisible((v: boolean) => {hidden=!v;focused=v;syncFocus()}),
      events.onOpenNotification(peer=>{searchOpen=false;handleSelect(peer)}),
      events.onNotificationError(()=>{notificationFailed=true}),
      ()=>document.removeEventListener('visibilitychange',onVisibility),

      locale.subscribe((l) => { Promise.resolve(api.setLanguage(l)).catch(() => {}); }),
      events.onPeersUpdated(() => { api.getConversations().then(c => conversations = c); }),
      events.onMessageSent(() => { api.getConversations().then(c => conversations = c); }),
      events.onMessageReceived(() => { api.getConversations().then(c => conversations = c); }),
      events.onGroupsUpdated(() => { api.getConversations().then(c => conversations = c); }),
      events.onChannelsUpdated(() => { api.getConversations().then(c => conversations = c); }),
      events.onMessageDeleted(() => { api.getConversations().then(c => conversations = c); }),
      events.onChatDeleted((peerId: string) => {
        if (selectedPeer === peerId) selectedPeer = null;
        api.getConversations().then(c => conversations = c);
      }),
      events.onLogLine((line: string) => { if(showLogs)logs = [...logs.slice(-199), line]; }),
    ];
    return () => unsubs.forEach(u => u());
  });

  async function autoConnect() {
    try {
      const s = await api.getAppSettings();
      if (s?.AutoConnect && configured && !connected) await handleConnect();
    } catch (e) {
      console.error(e);
    }
  }

  function openSetup(mode?: typeof setupMode) {
    setupMode = mode ?? (configured ? 'app' : 'deploy');
    setup?.selectTab(setupMode);
    view = 'setup';
  }

  async function handleSelect(peerId: string) {

    if (!peerId) { selectedPeer = null; view='chat'; return; }
    selectedPeer = peerId;
    view = 'chat';

  }

  async function handleConnect() {
    if (connecting) return;
    connecting = true;
    connectError = '';
    try {
      await api.connect();
    } catch (e: any) {
      connectError = String(e?.message ?? e);
    } finally {
      connecting = false;
    }
    await refresh();
  }

  async function handleDisconnect() {
    await api.disconnect();
    await refresh();
  }

  function pickFromSearch(peerId: string, messageId?: string) {
    searchOpen = false;
    handleSelect(peerId);
    if (messageId) jumpTo = { peerId, messageId, nonce: Date.now() };
  }

  function onWindowKey(e: KeyboardEvent) {
    if(e.defaultPrevented || document.querySelector('dialog[open], :popover-open'))return;
    if ((e.ctrlKey || e.metaKey) && e.code === 'KeyK') {
      e.preventDefault();
      searchOpen = !searchOpen;
      return;
    }
    if (e.key !== 'Escape' || document.querySelector('[role="dialog"]')) return;
    const target = e.target as HTMLElement | null;
    const tag = target?.tagName;
    if (tag === 'INPUT' || tag === 'SELECT') return;

    if (tag === 'TEXTAREA' && (target as HTMLTextAreaElement).value !== '') return;
    if (view === 'setup') { view = 'chat'; return; }
    if (selectedPeer) selectedPeer = null;
  }
</script>

<svelte:window onkeydown={onWindowKey} onfocus={()=>{focused=true;syncFocus()}} onblur={()=>{focused=false;syncFocus()}} />

{#snippet dataErrorAction()}
  <button type="button" onclick={() => openSetup('app')} class="touch mt-3 rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised">
    {$t('data_error_open')}
  </button>
{/snippet}

<div class="flex h-screen w-screen bg-canvas font-sans text-fg">
  <Sidebar
    {myId}
    onServer={()=>openSetup('deploy')}
    onAlerts={()=>{notificationFailed=false;openSetup('alerts')}}
    {connected} {configured} {conversations} {selectedPeer} {connecting} {connectError} {health} {reconnecting}
    onSelect={handleSelect}
    onSetup={() => openSetup()}
    onConnect={handleConnect}
    onDisconnect={handleDisconnect}
    onSearch={() => (searchOpen = true)}
    onNewGroup={() => (newGroupOpen = true)}
    {isAdmin}
    onNewChannel={() => (newChannelOpen = true)}
  />
  <main class="relative flex flex-1 flex-col overflow-hidden">
    {#if notificationFailed}
      <button class="bg-warn-soft px-4 py-2 text-sm text-warn" onclick={()=>{notificationFailed=false;openSetup('alerts')}}>{$t('notification_failed')}</button>
    {/if}
    {#if view === 'setup'}
      <Setup bind:this={setup}
        onDone={async () => { view = 'chat'; await refresh(); }}
        onCancel={() => view = 'chat'}
        initialMode={setupMode}
        {logs}
        {showLogs}
        {toggleLogs} {configured} {connected} {health} {relayReady} online={conversations.filter(c=>c.online&&!c.isGroup&&!c.isChannel).length}
      />
    {:else if selectedPeer}
      {#key selectedPeer}
        <Chat onRead={async () => { conversations = await api.getConversations(); }} {selectedPeer} {conversations} {myId} {myCode} {connected} {connecting} {connectError} {jumpTo} {relayReady} onConnect={handleConnect} />
      {/key}
    {:else}
      <div class="welcome flex flex-1 flex-col items-center justify-center gap-2 overflow-auto text-muted">

        <div class="mb-2">
          {#if !configured}
            <Mascot emotion="default" size="w-44 h-44" animate={true} />
          {:else if connected}
            <Mascot emotion="happy" size="w-44 h-44" animate={true} />
          {:else}
            <Mascot emotion="thinking" size="w-44 h-44" animate={true} />
          {/if}
        </div>

        <div class="bg-gradient-to-r from-sky-500 to-pink-500 bg-clip-text text-4xl font-extrabold tracking-tight text-transparent">
          Wisp
        </div>

        <div class="mt-1 max-w-md text-center text-sm font-medium">
          {#if !configured}
            {$t('onb_title')}
          {:else if !connected}
            {$t('connect_to_start')}
          {:else}
            {$t('select_chat_to_start')}
          {/if}
        </div>

        {#if dataError}

          <div class="mt-6 w-full max-w-md px-6">
            <ErrorNote raw={dataError} title={$t('data_error_title')} action={dataErrorAction} />
          </div>
        {/if}

        {#if !configured}

          <div class="mt-6 grid w-full max-w-xl gap-3 px-6 sm:grid-cols-2">
            <button type="button" onclick={() => openSetup('token')} class="touch rounded-card border border-line bg-surface p-4 text-left transition-colors hover:bg-raised">
              <span class="block text-sm font-bold text-fg">{$t('onb_have_invite')}</span>
              <span class="mt-1 block text-xs leading-snug text-muted">{$t('onb_have_invite_desc')}</span>
            </button>
            <button type="button" onclick={() => openSetup('deploy')} class="touch rounded-card border border-line bg-surface p-4 text-left transition-colors hover:bg-raised">
              <span class="block text-sm font-bold text-fg">{$t('onb_own_server')}</span>
              <span class="mt-1 block text-xs leading-snug text-muted">{$t('onb_own_server_desc')}</span>
            </button>
          </div>
        {:else if !connected}
          <button
            class="touch mt-6 flex items-center gap-3 rounded-3xl bg-gradient-to-r from-mine-from to-mine-to px-12 py-4 text-lg font-bold text-on-mine shadow-xl shadow-mine-from/30 transition-opacity hover:opacity-90 disabled:opacity-60"
            onclick={handleConnect}
            disabled={connecting}
          >
            <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M5 12h14"/><path d="m12 5 7 7-7 7"/></svg>
            {connecting ? $t('connecting') : $t('connect')}
          </button>
          {#if connectError}
            <ErrorNote raw={connectError} title={$t('connect_failed')} class="mt-3 w-full max-w-md" />
          {/if}
        {/if}
      </div>
    {/if}
  </main>
</div>

<NewChannelDialog open={newChannelOpen} onClose={() => (newChannelOpen = false)} onCreated={(id) => handleSelect(id)} />
  <NewGroupDialog open={newGroupOpen} {conversations} onClose={() => (newGroupOpen = false)} onCreated={(id) => handleSelect(id)} />

  <SearchPalette open={searchOpen} {conversations} onClose={() => (searchOpen = false)} onPick={pickFromSearch} />

<style>
  .welcome{background:radial-gradient(closest-side at 50% 43%,color-mix(in srgb,var(--accent) 10%,transparent),transparent)}
  @media(max-height:680px){.welcome :global(img){width:112px;height:112px}}
</style>
