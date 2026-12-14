<script lang="ts">
  import { onMount } from 'svelte';
  import { ChevronLeft, ChevronRight, Download, X, ZoomIn, ZoomOut } from '@lucide/svelte';
  import { api } from '$lib/services/api';
  import { t } from '$lib/stores/i18n';

  let { images, id = $bindable() }: {
    images: {id:string; name:string; src:string}[];
    id: string;
  } = $props();
  let dialog: HTMLDialogElement;
  let stage=$state<HTMLDivElement>();
  let zoom = $state(1);
  let error = $state('');
  const index = $derived(images.findIndex(m => m.id === id));
  const image = $derived(images[index]);
  onMount(() => {
    dialog.showModal();
    return () => dialog.close();
  });
  $effect(() => { if (!image) id=''; });
  function move(delta:number) {
    const next=images[index+delta];
    if (!next) return;
    id=next.id;
    error='';
    zoom=1;
  }
  function scale(delta:number) {
    if(!stage)return;
    const old=zoom;
    zoom=Math.min(4,Math.max(1,zoom+delta));
    const x=(stage.scrollLeft+stage.clientWidth/2)*zoom/old;
    const y=(stage.scrollTop+stage.clientHeight/2)*zoom/old;
    requestAnimationFrame(()=>stage?.scrollTo(x-stage.clientWidth/2,y-stage.clientHeight/2));
  }
  async function save(){
    const current=id;
    try { await api.exportAttachment(id); }
    catch(e){ if(current===id)error=String(e); }
  }
  function key(e:KeyboardEvent){
    if(e.key==='ArrowLeft') move(-1);
    else if(e.key==='ArrowRight') move(1);
    else if(e.key==='+') scale(.5);
    else if(e.key==='-') scale(-.5);
    else return;
    e.preventDefault();
  }
</script>

<svelte:window onkeydown={key}/>
<dialog bind:this={dialog} oncancel={()=>id=''} aria-label={$t('viewer')}>
  {#if image}
    <header class="flex items-center gap-2 px-4 py-2">
      <span class="min-w-0 flex-1 truncate text-sm font-medium">{image.name}</span>
      <span class="text-xs opacity-70">{index+1} / {images.length}</span>
      <button onclick={()=>scale(-.5)} disabled={zoom<=1} aria-label={$t('zoom_out')}><ZoomOut size={18}/></button>
      <button onclick={()=>scale(1-zoom)} class="text-xs">{zoom*100}%</button>
      <button onclick={()=>scale(.5)} disabled={zoom>=4} aria-label={$t('zoom')}><ZoomIn size={18}/></button>
      <button onclick={save} title={$t('export_file')} aria-label={$t('export_file')}><Download size={18}/></button>
      <button onclick={()=>id=''} aria-label={$t('dismiss')}><X size={20}/></button>
    </header>
    {#if error}<p role="alert" class="px-5 text-sm">{error}</p>{/if}
    <div class="min-h-0 flex-1 overflow-auto" bind:this={stage}>
      <img class="max-w-none object-contain" src={image.src} alt={image.name} style:width="{zoom*100}%" style:height="{zoom*100}%" />
    </div>
    {#if index>0}<button class="absolute top-1/2 left-4" onclick={()=>move(-1)} aria-label={$t('prev')}><ChevronLeft/></button>{/if}
    {#if index<images.length-1}<button class="absolute top-1/2 right-4" onclick={()=>move(1)} aria-label={$t('next')}><ChevronRight/></button>{/if}
  {/if}
</dialog>

<style>
  dialog[open]{display:flex;flex-direction:column;position:fixed;inset:0;width:100vw;height:100vh;max-width:none;max-height:none;background:#050914e8;color:white;padding:0 0 16px}
  dialog::backdrop{backdrop-filter:blur(10px)}
  button{display:grid;place-items:center;min-width:40px;height:40px;border-radius:14px;background:#253149cc}
  button:enabled:hover{background:#465576}
</style>
