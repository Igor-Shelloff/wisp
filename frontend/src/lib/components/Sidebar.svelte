<script lang="ts">
  import { untrack } from 'svelte';
  import { t, locale, setLocale, languages } from '$lib/stores/i18n';
  import Mascot from '$lib/components/Mascot.svelte';
  import KeyPattern from '$lib/components/KeyPattern.svelte';
  import ThemeSwitch from '$lib/components/ThemeSwitch.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';
  import { peerState, type PeerState, type Trust } from '$lib/peerState';
  import { layoutNodes, CX, CY, MAP_LIMIT } from '$lib/mapLayout';

  import { Plus, Search, Orbit, List, Users, Megaphone, Settings, Power, ChevronLeft, ChevronRight, ZoomIn, ZoomOut, Bell, Server, ShieldCheck, CircleHelp, WifiOff, TriangleAlert, Check } from '@lucide/svelte';

  type IconName = 'check' | 'alert' | 'help' | 'offline' | 'shield';
  type Conv = {
    peerId: string;
    peerName: string;
    lastText: string;
    lastTs: number;
    unread: number;
    online: boolean;
    ip: string;
    fingerprint: string;
    trust: Trust;
    isGroup?: boolean;
    members?: number;
    participants?: string[];
    inactive?: boolean;
    isChannel?: boolean;
    canPost?: boolean;
  };

  let {
    myId, onServer, onAlerts, connected,
    configured,
    conversations = [],
    selectedPeer,
    connecting = false,
    connectError = '',
    health = 'off',
    reconnecting = false,
    onSelect,
    onSetup,
    onConnect,
    onDisconnect,
    onSearch,
    onNewGroup,
    isAdmin = false,
    onNewChannel,
  }: {
    myId: string;
    onServer: () => void;
    onAlerts: () => void;
    connected: boolean;
    configured: boolean;
    conversations?: Conv[];
    selectedPeer: string | null;
    connecting?: boolean;
    connectError?: string;
    health?: string;
    reconnecting?: boolean;
    onSelect: (peerId: string) => void;
    onSetup: () => void;
    onConnect: () => void;
    onDisconnect: () => void;
    onSearch: () => void;
    onNewGroup: () => void;
    isAdmin?: boolean;
    onNewChannel: () => void;
  } = $props();

  let viewMode = $state<'map' | 'list'>('map');

  const chats = $derived([...new Map(conversations.map(c => [c.peerId,c])).values()]);
  const people = $derived(chats.filter((c) => !c.isGroup && !c.isChannel));
  const channelList = $derived(chats.filter((c) => c.isChannel));
  const groupList = $derived(chats.filter((c) => c.isGroup && !c.isChannel));
  const total = $derived(people.length);
  const onlineCount = $derived(people.filter((c) => c.online).length);
  const needCheck = $derived(people.filter((c) => c.trust === 'changed').length);

  type Tone = 'ok' | 'warn' | 'idle';
  const summary = $derived.by((): { tone: Tone; icon: IconName; text: string } => {
    if (!configured) return { tone: 'idle', icon: 'offline', text: $t('net_not_configured') };
    if (!connected && reconnecting) return { tone: 'warn', icon: 'offline', text: $t('net_reconnecting') };
    if (!connected) return { tone: 'idle', icon: 'offline', text: $t('net_offline') };
    if (health === 'lost') return { tone: 'warn', icon: 'alert', text: $t('net_link_lost') };
    const params = { online: onlineCount, total };

    if (needCheck > 0) return { tone: 'warn', icon: 'alert', text: $t('net_need_check', params) };
    return { tone: 'ok', icon: 'shield', text: $t('net_all_safe', params) };
  });
  const toneText: Record<Tone, string> = { ok: 'text-ok', warn: 'text-warn', idle: 'text-muted' };

  const stateOf = (c: Conv): PeerState => peerState(c);

  function statusOf(c: Conv): { icon: IconName; text: string; cls: string } {
    if (c.trust === 'changed') return { icon: 'alert', text: $t('trust_changed'), cls: 'text-warn' };
    if (!c.online) return { icon: 'offline', text: $t('offline'), cls: 'text-muted' };
    if (c.trust === 'verified') return { icon: 'check', text: $t('trust_verified'), cls: 'text-ok' };
    if (c.trust === 'admin') return { icon: 'shield', text: $t('trust_admin'), cls: 'text-ok' };

    return { icon: 'help', text: $t('trust_unverified'), cls: 'text-warn' };
  }

  const lineStyle: Record<PeerState, { stroke: string; dash: string }> = {
    trusted: { stroke: 'var(--accent)', dash: '' },
    unverified: { stroke: 'var(--warn)', dash: '' },
    offline: { stroke: 'var(--line-strong)', dash: '5 5' },
    changed: { stroke: 'var(--warn)', dash: '5 5' },
  };

  const symbols = { shield: ShieldCheck, alert: TriangleAlert, check: Check, help: CircleHelp, offline: WifiOff };
  const SummaryIcon=$derived(symbols[summary.icon]);
  let createMenu = $state<HTMLDivElement>();
  let page = $state(0);
  let zoomed = $state(false);
  let scope = $state<'all' | 'people' | 'rooms'>('all');
  let viewport=$state<HTMLDivElement>();
  const byID = (a: Conv,b: Conv) => a.peerId.localeCompare(b.peerId);
  const rooms = $derived([...channelList,...groupList].sort(byID));
  const mapChats = $derived([...(scope === 'rooms' ? [] : [...people].sort(byID)), ...(scope === 'people' ? [] : rooms)]);
  const pages = $derived(Math.max(1, Math.ceil(mapChats.length/MAP_LIMIT)));
  const current = $derived(Math.min(page,pages-1));
  const visible = $derived(mapChats.slice(current*MAP_LIMIT,(current+1)*MAP_LIMIT));
  const nodes = $derived(layoutNodes(visible.length,visible.filter(c => !c.isChannel && !c.isGroup).length));
  const sections = $derived([
    {title:$t('channels_title'), items:channelList},
    {title:$t('groups_title'), items:groupList},
    {title:$t('direct_title'), items:people}
  ]);
  $effect(() => {
    if (chats.length <= MAP_LIMIT || !rooms.length || !people.length) scope = 'all';
  });
  $effect(() => {
    const selected = selectedPeer;
    if(!selected)return;
    const items=untrack(()=>mapChats);
    const index = items.findIndex(c => c.peerId === selected);
    if (index >= 0) page = Math.floor(index / MAP_LIMIT);
    else if(untrack(()=>scope)!=='all') {
      scope='all';
      page=Math.max(0,Math.floor(untrack(()=>mapChats).findIndex(c=>c.peerId===selected)/MAP_LIMIT));
    }
  });
  function details(c:Conv) {
    if (c.isChannel) return c.inactive ? $t('channel_deleted_short') : $t(c.canPost ? 'channel_you_post' : 'channel_read_only');
    if (c.isGroup) return c.inactive ? $t('group_inactive') : $t('group_members', {n:c.members ?? 0});
    return statusOf(c).text;
  }
  function title(c:Conv) {
    const names = c.participants?.map(id => id === myId ? $t('you') : people.find(p=>p.peerId===id)?.peerName).filter(Boolean);
    return [c.peerName,details(c),names?.length ? (c.isChannel ? $t('publishers')+' ' : '') + names.join(', ') : ''].filter(Boolean).join(' · ');
  }
  function formatTime(ts: number) {
    if (!ts) return '';
    return new Date(ts * 1000).toLocaleTimeString($locale, {
      hour: '2-digit',
      minute: '2-digit',
    });
  }

  function lastLine(c: Conv) {
    if (c.lastText === '@new_contact') return $t('new_contact');
    if (c.lastText === '@new_group') return $t('group_new_hint');
    if (c.lastText === '@new_channel') return $t('channel_new_hint');
    return c.lastText;
  }
</script>

{#snippet portrait(c:Conv)}
  {#if c.isChannel || c.isGroup}
    <span class="room" class:channel={c.isChannel}>
      {#if c.isChannel}<Megaphone size={22} />{:else}<Users size={22}/>{/if}
    </span>
  {:else}
    <KeyPattern hash={c.fingerprint} size="size-full" state={stateOf(c)} />
    {#if c.online}<span class="dot" class:warning={c.trust==='changed'}></span>{/if}
  {/if}
  {#if c.unread > 0}<span class="badge" title={$t('unread')}>{c.unread>99?'99+':c.unread}</span>{/if}
{/snippet}

<aside class="network flex shrink-0 flex-col border-r border-line bg-surface">
  <header class="flex items-center gap-1 px-inset pt-4 pb-3">
    <div class="min-w-0 flex-1">
      <h1 class="text-lg font-bold tracking-tight">{$t('your_network')}</h1>
      <p class="mt-1 flex items-center gap-1 text-xs font-medium {toneText[summary.tone]}"><SummaryIcon size={15} class="shrink-0"/>{summary.text}</p>
    </div>
    <button class="tool" aria-keyshortcuts="Control+K" aria-label={$t('search')} title="{$t('search')} · Ctrl+K" onclick={onSearch}><Search size={18}/></button>
    {#if configured && (people.length || isAdmin)}
      <button class="tool bg-raised" popovertarget="create-chat" title={$t('create_chat')} aria-label={$t('create_chat')}><Plus size={19}/></button>
      <div id="create-chat" popover="auto" bind:this={createMenu} class="rounded-card border border-line bg-surface p-1.5 text-fg shadow-xl">
        {#if people.length}<button onclick={()=>{createMenu?.hidePopover();onNewGroup()}}><Users size={17}/>{$t('group_new')}</button>{/if}
        {#if isAdmin}<button onclick={()=>{createMenu?.hidePopover();onNewChannel()}}><Megaphone size={17}/>{$t('channel_new')}</button>{/if}
      </div>
    {/if}
  </header>
  <div class="segments" role="group" aria-label={$t('your_network')}>
    <button aria-pressed={viewMode==='map'} onclick={()=>viewMode='map'}><Orbit size={16}/>{$t('view_map')}</button>
    <button aria-pressed={viewMode==='list'} onclick={()=>viewMode='list'}><List size={16}/>{$t('view_list')}</button>
  </div>
  {#if !chats.length}
    <div class="flex flex-1 flex-col items-center justify-center gap-3 px-inset text-center text-sm text-muted">
      <Mascot emotion={connected?'happy':'default'} size="size-24"/>{$t('no_chats')}
    </div>
  {:else if viewMode==='map'}
    {#if chats.length>MAP_LIMIT && people.length && rooms.length}
      <div class="flex justify-center gap-2 text-xs">
        {#each ['all','people','rooms'] as key}
          <button class="rounded-lg px-2 py-1 aria-pressed:bg-raised" aria-pressed={scope===key} onclick={()=>{scope=key as typeof scope;page=0}}>{$t(key==='all'?'map_all':key==='people'?'direct_title':'rooms')}</button>
        {/each}
      </div>
    {/if}
    <div class="flex min-h-0 flex-1 overflow-auto" bind:this={viewport}>
      <div class="sky" class:zoomed>
        <div class="rings"></div>
        <svg class="absolute inset-0 size-full" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          {#each visible as c,i (c.peerId)}
            {@const n = nodes[i]}
            {@const ls = c.isChannel || c.isGroup ? {stroke:c.isChannel?'var(--key)':'var(--accent)',dash:'3 5'} : lineStyle[stateOf(c)]}
            <path d="M{CX} {CY} Q{(n.x+CX)/2} {n.y*0.8+CY*0.2} {n.x} {n.y}" stroke={ls.stroke} stroke-dasharray={ls.dash || undefined} opacity={selectedPeer===c.peerId?1:0.65} fill="none" stroke-width="1.5" vector-effect="non-scaling-stroke" />
          {/each}
        </svg>
        <button class="node self" style:left="{CX}%" style:top="{CY}%" title={$t('go_home')} aria-label={$t('go_home')} onclick={()=>onSelect('')}>
          <Mascot emotion={connected?'happy':'default'} size="size-full"/>
          <span class="caption">{$t('you')}</span>
        </button>
        {#each visible as c,i (c.peerId)}
          {@const n = nodes[i]}
          {@const st = statusOf(c)}
          {@const StatusIcon = symbols[st.icon]}
          <button class="node" class:solo={n.solo} style:left="{n.x}%" style:top="{n.y}%" style:width="{n.width}%" title={title(c)} aria-label={title(c)} aria-current={selectedPeer===c.peerId?'true':undefined} onclick={()=>onSelect(c.peerId)} data-peer={c.peerId}>
            <span class="face">{@render portrait(c)}</span>
            {#each c.participants ?? [] as id,j}
              {@const person = people.find(p=>p.peerId===id)}
              <span class="satellite bg-surface" class:right={j>0}>
                {#if id===myId}<Mascot emotion="happy" size="size-full"/>
                {:else if person?.fingerprint}<KeyPattern hash={person.fingerprint} size="size-full" state={stateOf(person)}/>
                {:else}<Users size={13}/>{/if}
              </span>
            {/each}
            <span class="caption" class:text-warn={c.inactive}>
              <span class="truncate">{c.peerName}</span>
              {#if !c.isChannel && !c.isGroup}<StatusIcon size={13} class="shrink-0 {st.cls}"/>{/if}
            </span>
            {#if n.solo && (c.isChannel||c.isGroup)}<span class="kind">{c.inactive ? details(c) : $t(c.isChannel?'map_channel':'map_group')}</span>{/if}
          </button>
        {/each}
      </div>
    </div>
    <div class="map-tools">
      {#if pages>1}
        <button disabled={current===0} aria-label={$t('prev')} onclick={()=>page=current-1}><ChevronLeft size={16}/></button>
        <span aria-live="polite">{current+1} / {pages}</span>
        <button disabled={current+1===pages} aria-label={$t('next')} onclick={()=>page=current+1}><ChevronRight size={16}/></button>
      {/if}
      <button title={$t('zoom')} aria-label={$t('zoom')} aria-pressed={zoomed} onclick={()=>{zoomed=!zoomed;requestAnimationFrame(()=>viewport?.scrollTo((viewport.scrollWidth-viewport.clientWidth)/2,(viewport.scrollHeight-viewport.clientHeight)/2))}}>
        {#if zoomed}<ZoomOut size={15}/>{:else}<ZoomIn size={15}/>{/if}
      </button>
    </div>
  {:else}
    <div class="min-h-0 flex-1 overflow-y-auto px-3" data-chat-list>
      {#each sections as section}
        {#if section.items.length}
          <h2 class="px-2 pt-3 pb-1 text-xs font-semibold tracking-wide text-muted uppercase">{section.title}</h2>
          {#each section.items as c (c.peerId)}
            <button class="row" data-peer={c.peerId} title={title(c)} aria-current={selectedPeer===c.peerId?'true':undefined} onclick={()=>onSelect(c.peerId)}>
              <span class="relative size-10 shrink-0">{@render portrait(c)}</span>
              <span class="min-w-0 flex-1">
                <span class="flex items-center justify-between gap-2">
                  <span class="truncate font-semibold">{c.peerName}</span>
                  <span class="text-xs text-muted">{formatTime(c.lastTs)}</span>
                </span>
                <span class="block truncate text-xs {c.inactive || c.trust==='changed' ? 'text-warn' : 'text-muted'}">{c.inactive || c.trust==='changed' ? details(c) : lastLine(c) || details(c)}</span>
              </span>
            </button>
          {/each}
        {/if}
      {/each}
    </div>
  {/if}
  {#if connectError && !connected}<div class="max-h-32 overflow-auto px-3"><ErrorNote raw={connectError} title={$t('connect_failed')} /></div>{/if}
  <footer>
    <div class="flex items-center justify-between">
      <button class="tool" onclick={onServer}><Server size={16}/>{$t('deploy_tab')}</button>
      <button class="tool" onclick={onAlerts}><Bell size={16}/>{$t('alerts')}</button>
      {#if configured}
        <button class="tool" class:text-ok={connected} onclick={connected?onDisconnect:onConnect} disabled={connecting} aria-label={$t(connected?'disconnect':'connect')} title={$t(connected?'disconnect':'connect')}><Power size={17}/></button>
      {/if}
    </div>
    <div class="flex items-center justify-between">
      <label class="tool relative focus-within:ring-2">
        <span aria-hidden="true">{$locale.split('-')[0].toUpperCase()}</span>
        <select class="absolute inset-0 w-full cursor-pointer opacity-0" aria-label={$t('lang')} value={$locale} onchange={(e) => setLocale(e.currentTarget.value)}>
          {#each Object.entries(languages) as [code, name]}
            <option value={code}>{name}</option>
          {/each}
        </select>
      </label>
      <ThemeSwitch/>
      <button class="tool" onclick={onSetup}><Settings size={16}/><span>{$t('settings')}</span></button>
    </div>
  </footer>
</aside>
<style>
  .network{--panel:clamp(300px,31vw,384px);width:var(--panel);font-size:14px}
  .tool,.map-tools button,#create-chat button,.segments button{display:flex;align-items:center;justify-content:center;gap:7px;min-width:36px;min-height:36px;border-radius:11px;padding:0 8px;font-weight:550}
  .tool,.map-tools{color:var(--muted)}
  .tool select,.tool option{background-color:var(--canvas);color:var(--fg)}
  .tool select{color-scheme:light}
  :global(.dark) .tool select{color-scheme:dark}
  .tool.text-ok{color:var(--ok)}
  .tool:hover,.map-tools button:hover,#create-chat button:hover,.row:hover{background:var(--raised);color:var(--fg)}
  #create-chat{position:fixed;inset:64px auto auto calc(var(--panel) - 216px);width:200px;margin:0}
  #create-chat button{width:100%;justify-content:start;padding-left:14px;min-height:42px}
  .segments{margin:0 16px 8px;padding:3px;display:flex;gap:4px;background:var(--canvas);border:1px solid var(--line);border-radius:14px;color:var(--muted)}
  .segments button{flex:1}
  .segments [aria-pressed=true]{background:var(--raised);color:var(--accent)}
  .sky{flex:none;position:relative;isolation:isolate;width:100%;height:100%;min-height:336px;max-height:580px;margin:auto;user-select:none;--glow:color-mix(in srgb,var(--accent) 10%,transparent)}
  .sky.zoomed{width:145%;height:138%;max-height:none;min-height:470px}
  .sky:before{content:'';position:absolute;inset:0;background:radial-gradient(closest-side,var(--glow),transparent),radial-gradient(circle,color-mix(in srgb,var(--muted) 24%,transparent) 1px,transparent 1.1px) center/19px 19px;mask-image:radial-gradient(ellipse,black 28%,transparent 80%)}
  .rings{position:absolute;left:50%;top:48%;width:44%;aspect-ratio:1;translate:-50% -50%;border:1px solid var(--glow);border-radius:50%}
  .rings:before,.rings:after{content:'';position:absolute;inset:-31%;border:inherit;border-radius:inherit}
  .rings:after{inset:-53%}
  .node{position:absolute;translate:-50% -50%;display:grid;place-items:center;border-radius:16px;animation:appear .24s ease-out}
  .node.self{width:clamp(56px,6vw,76px)}
  .caption,.kind{position:absolute;top:calc(100% + 6px);max-width:100%;background:var(--surface);padding:1px 5px;border-radius:9px;display:flex;align-items:center;gap:3px;font-size:13px;font-weight:600;white-space:nowrap}
  .kind{top:calc(100% + 28px);font-size:11px;color:var(--muted);font-weight:500}
  .face{background:var(--surface);position:relative;width:clamp(42px,4.4vw,55px);aspect-ratio:1;border-radius:50%;transition:scale .18s}
  .zoomed .face{width:62px}
  .node:hover .face{scale:1.07}
  .face:has(.room){border-radius:33%}
  .node[aria-current] .face{outline:2px solid var(--accent);outline-offset:3px;box-shadow:0 0 24px var(--glow)}
  .room,.satellite{display:grid;place-items:center;width:100%;height:100%;border-radius:33%;color:var(--accent);background:color-mix(in srgb,currentColor 14%,var(--surface));border:1px solid color-mix(in srgb,currentColor 39%,transparent)}
  .channel{color:var(--key)}
  .satellite{position:absolute;left:3%;bottom:-3px;border-radius:50%;width:21px;height:21px;box-shadow:0 0 0 2px var(--surface)}
  .satellite.right{left:auto;right:3%}
  .solo .satellite{left:calc(50% - 78px);bottom:22%;width:27px;height:27px}
  .solo .satellite.right{left:auto;right:calc(50% - 78px)}
  .solo:has(.satellite):before{content:'';position:absolute;bottom:0;width:130px;height:100%;border-top:1px solid var(--key);border-radius:50%;opacity:.6}
  .dot,.badge{position:absolute;right:-2px;border-radius:20px;box-shadow:0 0 0 2px var(--surface)}
  .dot{bottom:0;width:12px;height:12px;background:var(--ok)}
  .dot.warning{background:var(--warn)}
  .badge{top:-5px;right:-6px;background:var(--mine-to);color:var(--on-mine);min-width:20px;line-height:20px;font-size:12px;font-weight:600;text-align:center;padding:0 4px}
  .map-tools{display:flex;justify-content:center;align-items:center;font-size:12px;gap:6px;margin:0 8px 3px}
  .map-tools button{min-height:30px}
  .row{display:flex;align-items:center;gap:14px;width:100%;padding:12px;text-align:left;border-radius:14px}
  .row[aria-current]{background:var(--raised)}
  footer{border-top:1px solid var(--line);padding:6px 12px 9px;font-size:13px}
  footer :global(.touch){min-height:32px;min-width:32px}
  @media(max-width:1060px){header p{font-size:11px}}
  @media(max-height:680px){
    .sky{min-height:305px}
    .face{width:40px}
    header{padding-block:8px}
    .segments button{min-height:30px}
    .node.self{width:50px}
    .kind{display:none}
    footer{padding-block:2px}
  }
  @keyframes appear{from{opacity:0;scale:.92}}
</style>
