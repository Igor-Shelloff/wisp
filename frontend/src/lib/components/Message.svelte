<script lang="ts">
  import { locale, t } from '$lib/stores/i18n';
  import { tick } from 'svelte';
  import { Reply, Copy, Pin, PinOff, CheckSquare, Trash2, Download, Maximize2, Ellipsis } from '@lucide/svelte';
  import { api } from '$lib/services/api';

  let {
    m, myId, onPreview, onView, canReply, canReact,
    onReply,
    onPin,
    pinned,
    conversations,
    highlight = false,
    showAuthor = false,
    onDelete,
    onSelect,
    selectMode = false,
    selected = false,
    onToggle,
  }: {
    m: any;
    myId:string;
    onPreview:(id:string,src:string)=>void;
    onView:()=>void;
    canReply:boolean;
    canReact:boolean;
    onReply: (m: any) => void;
    onPin: () => void;
    pinned: boolean;
    conversations: any[];
    highlight?: boolean;
    showAuthor?: boolean;
    onDelete?: (m: any) => void;
    onSelect?: (m: any) => void;
    selectMode?: boolean;
    selected?: boolean;
    onToggle?: (m: any) => void;
  } = $props();
  let imgSrc = $state('');
  let copied = $state(false);
  let acknowledging = $state(false);
  let ackFailed = $state(false);
  async function acknowledge() {
    acknowledging = true;
    ackFailed = false;
    try { await api.acknowledgeNotice(m.id); }
    catch { ackFailed = true; }
    finally { acknowledging = false; }
  }
  let menuOpen = $state(false);
  let menuEl: HTMLDivElement | undefined = $state();
  let trigger: HTMLButtonElement;
  let reactionError = $state(false);
  const choices = ['🔥','👍','❤️','😂','✅'];
  const reactions = $derived(choices.map(emoji => ({
    emoji, count: Object.values(m.reactions ?? {}).filter(value=>value===emoji).length, mine: m.reactions?.[myId]===emoji
  })));
  async function react(emoji:string) {
    reactionError=false;
    try {await api.setReaction(m.id, m.reactions?.[myId]===emoji ? '' : emoji);}
    catch { reactionError=true; }
  }

  function formatTime(ts: number) {
    return new Date(ts * 1000).toLocaleTimeString($locale, {
      hour: '2-digit',
      minute: '2-digit',
    });
  }

  const previewID = $derived(m.isFile ? String(m.id) : '');
  $effect(() => {
    if (!previewID) return;
    const id=previewID;
    let live=true;
    api.attachmentPreview(id).then(src=>{
      if(live && src){imgSrc=src;onPreview(id,src)}
    }).catch(()=>{  });
    return ()=>{live=false};
  });

  const stateLabel = $derived(m.pending ? $t('msg_pending') : m.read ? $t('msg_read') : m.delivery === 'relay' ? $t('msg_relay') : m.delivery === 'device' ? $t('msg_device') : $t('msg_sent'));

  async function copyText() {
    try {
      await navigator.clipboard.writeText(m.text);
      copied = true;
      setTimeout(() => (copied = false), 1500);
    } catch (e) {
      console.error(e);
    }
  }

  let exportError = $state("");
  async function saveCopy() { exportError = ""; try { await api.exportAttachment(m.id); } catch (e) { exportError = String(e); } }
  function handleContextMenu(e:MouseEvent){
    if(selectMode) return;
    e.preventDefault();
    if(menuEl?.contains(e.target as Node))return;
    void openMenu(e);
  }
  async function openMenu(point?:MouseEvent){
    menuOpen=true;
    await tick();
    if(!menuEl || !menuOpen) return;
    menuEl.showPopover();
    positionMenu(point);
    menuEl.querySelector('button')?.focus({preventScroll:true});
  }
  function positionMenu(point?:MouseEvent){
    if(!menuEl || !trigger)return;
    const rect=trigger.getBoundingClientRect();
    let x=point?.clientX ?? (m.fromMe?rect.right-menuEl.offsetWidth:rect.left);
    const y=point?.clientY ?? rect.top;
    const below=(point?.clientY ?? rect.bottom)+6;
    const h=menuEl.offsetHeight;
    const top=below+h+8>innerHeight ? y-h-6 : below;
    if(top<8) x=rect.right+menuEl.offsetWidth+16<=innerWidth ? rect.right+6 : rect.left-menuEl.offsetWidth-6;
    menuEl.style.top=Math.max(8,Math.min(innerHeight-h-8,top))+'px';
    menuEl.style.left=Math.max(8,Math.min(innerWidth-menuEl.offsetWidth-8,x))+'px';
  }
  function closeMenu(){
    menuEl?.hidePopover();
    menuOpen=false;
  }
  function act(fn:()=>void){
    closeMenu();
    fn();
  }
  function onMenuKey(e:KeyboardEvent){
    if(!menuEl)return;
    const items=[...menuEl.querySelectorAll('button')];
    const i=items.indexOf(document.activeElement as HTMLButtonElement);
    if(e.key==='Escape'){
      closeMenu();
      trigger.focus({preventScroll:true});
    }else if(['ArrowDown','ArrowUp','ArrowLeft','ArrowRight','Tab'].includes(e.key)){
      const delta=e.shiftKey || e.key==='ArrowUp'||e.key==='ArrowLeft'?-1:1;
      items[(i+items.length+delta)%items.length].focus({preventScroll:true});
    }else return;
    e.stopPropagation();
    e.preventDefault();
  }
  $effect(()=>{
    if(!menuOpen)return;
    const parent = trigger.closest('[data-thread]');
    let initial = parent?.scrollTop;
    const resize=()=>{initial=parent?.scrollTop;positionMenu()};
    const scroll=(e:Event)=>{if(e.target===parent && parent?.scrollTop!==initial)closeMenu()};
    document.addEventListener('scroll',scroll,true);
    window.addEventListener('resize',resize);
    return ()=>{
      document.removeEventListener('scroll',scroll,true);
      window.removeEventListener('resize',resize);
    };
  });
  const menuItem='flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left text-sm font-medium hover:bg-raised';
</script>

{#snippet replyButton()}
  <div class="flex shrink-0 self-center gap-1" class:flex-row-reverse={!m.fromMe}>
    {#if canReply}<button type="button" class="action reply" onclick={() => onReply(m)} title={$t('reply')} aria-label={$t('reply')}><Reply size={16}/></button>{/if}
    <button type="button" class="action" bind:this={trigger} onclick={()=>menuOpen?closeMenu():openMenu()} title={$t('msg_more')} aria-label={$t('msg_more')} aria-haspopup="menu" aria-expanded={menuOpen}><Ellipsis size={17}/></button>
  </div>
{/snippet}

{#snippet meta()}
  <span class="ml-auto flex shrink-0 items-center gap-1 text-xs font-medium {m.fromMe ? 'text-on-mine' : 'text-muted'}">
    {#if m.fromMe}
      {#if m.pending || (!m.read && m.delivery === 'relay')}<span>{stateLabel}</span>{/if}
      <svg xmlns="http://www.w3.org/2000/svg" width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round" role="img" aria-label={stateLabel}>
        <title>{stateLabel}</title>
        {#if m.pending}
          <circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/>
        {:else if m.read}
          <path d="M18 6 7 17l-5-5"/><path d="m22 10-7.5 7.5L13 16"/>
        {:else}
          <polyline points="20 6 9 17 4 12"/>
        {/if}
      </svg>
    {/if}
    {formatTime(m.timestamp)}
  </span>
{/snippet}

<div
  id="msg-{m.id}"
  class="group relative flex w-full items-start gap-1 {m.fromMe ? 'justify-end' : 'justify-start'} {selectMode ? 'cursor-pointer' : ''}"
  role="group"
  oncontextmenu={handleContextMenu}
>
  {#if selectMode}
    <button type="button" class="absolute inset-0 z-10 rounded-bubble" aria-label={$t('select_message')} aria-pressed={selected} onclick={() => onToggle?.(m)}></button>
    <input
      type="checkbox"
      class="touch relative z-20 mr-auto size-5 shrink-0 self-center accent-accent"
      checked={selected}
      aria-label={$t('select_message')}
      onclick={(e) => e.stopPropagation()}
      onchange={() => onToggle?.(m)}
    />
  {/if}
  {#if m.fromMe && !selectMode}{@render replyButton()}{/if}

  <div class="bubble max-w-[75%] min-w-0 rounded-bubble px-3.5 py-2.5 {highlight || selected ? 'ring-2 ring-accent ring-offset-2 ring-offset-canvas' : ''} {m.fromMe ? 'bg-gradient-to-r from-mine-from to-mine-to text-on-mine' : 'bg-surface text-fg'}" class:media={!!imgSrc} class:mine={m.fromMe}>
    {#if showAuthor && !m.fromMe && m.authorName}
      <div class="mb-1 truncate text-xs font-bold text-accent">{m.authorName}</div>
    {/if}

    {#if m.replyToText}
      <div class="mb-2 line-clamp-2 border-l-2 pl-2 text-xs {m.fromMe ? 'border-on-mine text-on-mine' : 'border-line-strong text-muted'}">
        <span class="mb-0.5 block font-bold">{m.fromMe ? $t('you') : $t('peer_short')}</span>
        {#if m.replyToText === '@deleted'}<span class="italic">{$t('reply_deleted')}</span>{:else}{m.replyToText}{/if}
      </div>
    {/if}

    {#if m.isFile}
      {#if exportError}<p role="alert">{exportError}</p>{/if}
      {#if imgSrc}
        <button type="button" onclick={onView} class="photo" aria-label="{$t('viewer')} · {m.fileName}">
          <img src={imgSrc} alt={m.fileName}/>
          <span class="expand"><Maximize2 size={15}/></span>
          <span class="stamp">{@render meta()}</span>
        </button>
      {:else}
        <div class="mb-2 flex items-center gap-3">
          <div class="grid size-10 shrink-0 place-items-center rounded-control {m.fromMe ? 'bg-canvas/30' : 'bg-raised text-muted'}">
            <svg xmlns="http://www.w3.org/2000/svg" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M14.5 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7.5L14.5 2z"/><polyline points="14 2 14 8 20 8"/></svg>
          </div>
          <div class="line-clamp-1 text-sm font-semibold break-all">{m.fileName}</div>
        </div>
      {/if}
      {#if !imgSrc}<div class="flex items-center justify-between gap-3">
        <button type="button" onclick={saveCopy} class="text-xs font-semibold underline underline-offset-2 {m.fromMe ? 'text-on-mine' : 'text-accent'}">
          {$t('export_file')}
        </button>
        {@render meta()}
      </div>{/if}
    {:else}
      <div class="flex flex-wrap items-end justify-end gap-x-3">
        <span class="min-w-0 text-[0.9375rem] leading-relaxed break-words whitespace-pre-wrap">{m.text}</span>
        {@render meta()}
      </div>
    {/if}
    {#if m.requireAck}
      <div class="mt-2 border-t border-current/20 pt-2 text-xs">
        {#if m.fromMe}
          <details>
            <summary class="cursor-pointer font-semibold">{$t('ack_devices')} {m.acknowledged?.length ?? 0} / {m.recipients}</summary>
            {#each m.acknowledged ?? [] as id}
              <p class="mt-1">{conversations.find(c => c.peerId === id)?.peerName ?? id}</p>
            {/each}
          </details>
        {:else if m.ackState}
          <span>{$t(m.ackState === 'queued' ? 'ack_queued' : 'ack_sent')}</span>
        {:else}
          <button type="button" class="touch rounded-control bg-accent px-3 font-semibold text-canvas" disabled={acknowledging || selectMode} onclick={acknowledge}>{$t('ack_read')}</button>
          {#if ackFailed}<p role="alert">{$t('ack_failed')}</p>{/if}
        {/if}
      </div>
    {/if}
    {#if reactionError}<p class="text-xs" role="alert">{$t('reaction_failed')}</p>{/if}
    {#if reactions.some(r=>r.count)}
      <div class="mt-1 flex flex-wrap gap-1">
        {#each reactions.filter(r=>r.count) as r}
          <button type="button" disabled={!canReact||selectMode} class="rounded-full bg-canvas px-2 py-1 text-xs text-fg aria-pressed:ring-2 aria-pressed:ring-accent" aria-pressed={r.mine} onclick={()=>react(r.emoji)}>{r.emoji} {r.count}{#if r.mine && m.reactionPending}<span title={$t('msg_pending')}> ···</span>{/if}</button>
        {/each}
      </div>
    {/if}
  </div>

  {#if !m.fromMe && !selectMode}{@render replyButton()}{/if}

  {#if menuOpen && !selectMode}

    <div
      bind:this={menuEl}
      role="menu" tabindex="-1"
      aria-label={$t('msg_actions')}
      onkeydown={onMenuKey}
      popover="auto"
      ontoggle={(e)=>{if(e.newState==='closed')menuOpen=false}}
      class="fixed inset-auto m-0 max-h-[calc(100vh-16px)] w-60 overflow-auto rounded-card border border-line bg-surface p-1.5 text-fg shadow-xl"
    >
      {#if canReact}
        <div class="mb-1 flex justify-around border-b border-line pb-1">
          {#each reactions as r}
            <button type="button" class="size-10 rounded-xl text-xl hover:bg-raised aria-checked:bg-raised" role="menuitemcheckbox" aria-checked={r.mine} onclick={()=>act(()=>react(r.emoji))}>{r.emoji}</button>
          {/each}
        </div>
      {/if}
      {#if canReply}<button type="button" role="menuitem" class={menuItem} onclick={()=>act(()=>onReply(m))}><Reply size={16}/>{$t('reply')}</button>{/if}
      {#if m.isFile}
        <button type="button" role="menuitem" class={menuItem} onclick={()=>act(saveCopy)}><Download size={16}/>{$t('export_file')}</button>
      {:else if m.text}
        <button type="button" role="menuitem" class={menuItem} onclick={()=>act(copyText)}><Copy size={16}/>{$t('copy_text')}</button>
      {/if}
      <button type="button" role="menuitem" class={menuItem} onclick={()=>act(onPin)}>{#if pinned}<PinOff size={16}/>{:else}<Pin size={16}/>{/if}{$t(pinned?'unpin_here':'pin_here')}</button>
      {#if onSelect}<button type="button" role="menuitem" class={menuItem} onclick={()=>act(()=>onSelect?.(m))}><CheckSquare size={16}/>{$t('msg_select')}</button>{/if}
      {#if onDelete}<button type="button" role="menuitem" class="{menuItem} text-danger" onclick={()=>act(()=>onDelete?.(m))}><Trash2 size={16}/>{$t('msg_delete')}</button>{/if}
    </div>
  {/if}
  {#if copied}<span role="status" class="self-center text-xs text-muted">{$t('copied')}</span>{/if}
</div>

<style>
  .action{display:grid;place-items:center;width:34px;height:34px;border-radius:11px;color:var(--muted);transition:opacity .15s,background .15s}
  .action:hover,.action[aria-expanded=true]{background:var(--raised);color:var(--accent)}
  @media(hover:hover){
    .group:not(:hover,:focus-within,:last-child) .action:not([aria-expanded=true]),.group:not(:hover,:focus-within) .reply{opacity:0}
  }
  .bubble{border-bottom-left-radius:6px}
  .mine{border-bottom-left-radius:var(--radius-bubble);border-bottom-right-radius:6px}
  .media{padding:0;background:none;color:var(--fg);overflow-wrap:anywhere}
  .media :global(.text-on-mine){color:inherit}
  .photo{position:relative;display:block;max-width:100%;border-radius:var(--radius-bubble);overflow:hidden;cursor:zoom-in;background:var(--surface)}
  .photo img{display:block;max-width:min(100%,380px);max-height:min(42vh,360px);object-fit:contain}
  .photo{min-width:120px;min-height:84px}
  .photo img{margin:auto}
  .action[aria-expanded=true]{opacity:1}
  .expand,.stamp{position:absolute;right:9px;padding:5px 8px;border-radius:12px;background:#070c1bbf;color:white}
  .expand{top:9px;padding:8px}
  .stamp{bottom:9px}
  .stamp :global(span){color:white}
</style>
