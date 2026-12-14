<script lang="ts">
  import { Server, ShieldCheck, Activity, Mail, Users, Bell, Terminal, X, CircleCheck, CircleDashed, TriangleAlert } from '@lucide/svelte';
  import { clearDrafts } from '$lib/stores/drafts.svelte';

  import { onMount, untrack } from 'svelte';
  import { api, events } from '$lib/services/api';
  import { t, locale, setLocale, languages } from '$lib/stores/i18n';
  import Mascot from '$lib/components/Mascot.svelte';
  import Modal from '$lib/components/Modal.svelte';
  import TextField from '$lib/components/TextField.svelte';
  import Switch from '$lib/components/Switch.svelte';
  import ThemeSwitch from '$lib/components/ThemeSwitch.svelte';
  import ErrorNote from '$lib/components/ErrorNote.svelte';

  let { onDone, onCancel, configured, connected, health, relayReady, online, logs, showLogs, toggleLogs, initialMode = 'deploy' }: {
    onDone: () => void;
    onCancel: () => void;
    configured:boolean;
    connected:boolean;
    health:string;
    relayReady:boolean;
    online:number;
    logs: string[];
    showLogs: boolean;
    toggleLogs: () => void;
    initialMode?: Mode;
  } = $props();

  type Mode = 'deploy' | 'invite' | 'token' | 'security' | 'app' | 'alerts';
  type SecEvent = { kind: string; peerId: string; peerName: string; timestamp: number };
  let mode = $state<Mode>(untrack(() => initialMode));

  let host = $state('');
  let port = $state('22');
  let user = $state('root');
  let password = $state('');

  let name = $state('');

  let rememberCreds = $state(true);
  let autoConnect = $state(true);

  let deploySubmitted = $state(false);
  let inviteSubmitted = $state(false);
  let tokenSubmitted = $state(false);
  let grantSaved = $state(false);

  let securityEvents = $state<SecEvent[]>([]);
  let version = $state('');
  let notices = $state('');

  async function loadNotices(event: Event) {
    if (!(event.currentTarget as HTMLDetailsElement).open || notices) return;
    try {
      notices = await api.getLicenseNotices();
    } catch {
      notices = '';
    }
  }
  let closeToTray = $state(true);
  let autoStart = $state(false);
  let trayActive = $state(true);
  let autoStartError = $state('');

  let relay = $state<{ configured: boolean; addr: string; usingBackup?: boolean }>({ configured: false, addr: '' });
  let httpsOrigin=$state('');
  let legacyHistory=$state(false);
  let confirmLegacy=$state(false);
  async function saveOrigin(){relayError='';try{await api.setRelayHTTPS(httpsOrigin);relay=await api.getRelayStatus()}catch(e){relayError=String(e)}}
  async function clearLegacy(){try{await api.removeLegacyHistory();legacyHistory=await api.hasLegacyHistory()}catch(e){errorRaw=String(e)}finally{confirmLegacy=false}}
  let relayBusy = $state(false);
  let relayPct = $state(0);
  let relayStep = $state('');
  let relayError = $state('');
  let relaySubmitted = $state(false);
  let relayCheck = $state<'' | 'ok' | 'fail'>('');
  let relayChecking = $state(false);
  let relayCheckError = $state('');

  let repairBusy = $state(false);
  let repairOut = $state('');
  let repairError = $state('');
  let repairCopied = $state(false);

  let diag = $state<{ key: string; ok: boolean; detail: string }[] | null>(null);
  let diagBusy = $state(false);
  let diagCopied = $state(false);
  let alertPrefs = $state({DisableNotifications:false,NotificationPreview:false,SeparateNotifications:false,ShareTyping:false});
  let checkingNotification=$state(false);
  let notificationResult=$state('');
  let savingSettings=$state(false);
  let saveError=$state('');
  let logDialog: HTMLDialogElement;
  let scrollArea: HTMLDivElement;
  const deploySteps=['step_ssh','step_awg','step_client','step_done'] as const;
  const alertToggles = [
    {key:'DisableNotifications', label:'system_notifications', invert:true},
    {key:'NotificationPreview', label:'hide_preview', invert:true},
    {key:'SeparateNotifications', label:'combine', invert:true},
    {key:'ShareTyping', label:'share_typing', invert:false}
  ] as const;
  async function changeAlert(key:keyof typeof alertPrefs, value:boolean){
    if(savingSettings)return;
    savingSettings=true;
    saveError='';
    const prior=alertPrefs[key];
    alertPrefs[key]=value;
    notificationResult='';
    try{await saveSettings()}
    catch(e){alertPrefs[key]=prior;saveError=String(e)}
    finally{savingSettings=false}
  }
  async function testNotification(){
    checkingNotification=true;
    notificationResult='';
    try{await api.testNotification();notificationResult=$t('test_sent')}
    catch(e){notificationResult=$t('notification_failed')+' '+String(e)}
    finally{checkingNotification=false}
  }
  let logsCopied = $state(false);

  let tokenInput = $state('');
  let tokenPIN = $state('');

  type Device = Awaited<ReturnType<typeof api.listDevices>>[number];
  let devices = $state<Device[]>([]);
  let target = $state<Device | null>(null);
  let admin = $state(false);
  async function revoke() {
    if (!target || busy) return;
    busy = true;
    errorRaw = '';
    try {
      if(allDevices && target.employee) await api.revokeEmployee(target.employee,host.trim(),port,user,password);
      else await api.revokeDevice(target.id,host.trim(),port,user,password);
      devices = await api.listDevices();
      inviteToken = '';
    } catch (e) { errorRaw = String(e); }
    finally { devices = await api.listDevices(); busy = false; target = null; allDevices=false; }
  }

  let inviteName = $state('');
  let deviceRequest = $state('');
  let myRequest = $state('');
  let employee = $state('');
  let allDevices = $state(false);
  let reconfirm=$state(false);
  let reapplied=$state(false);
  async function restoreDenials(){
    busy=true; errorRaw=''; reapplied=false;
    try{await api.reapplyRevocations(host.trim(),port,user,password);reapplied=true}
    catch(e){errorRaw=String(e)}finally{busy=false;reconfirm=false}
  }
  const isInvitation = $derived(tokenInput.trim().startsWith('WISP-INVITE-1:'));
  let copiedRequest = $state(false);
  async function requestDevice(code = '') {
    if (busy) return;
    busy = true;
    errorRaw = '';
    copiedRequest = false;
    myRequest = '';
    try {
      myRequest = code ? await api.requestWithInvitation(code) : await api.newDeviceRequest();
      tokenInput = '';
      tokenSubmitted = false;
    } catch (e) { errorRaw = String(e); }
    finally { busy = false; }
  }

  async function copyRequest() {
    try {
      await navigator.clipboard.writeText(myRequest);
      copiedRequest = true;
      setTimeout(() => copiedRequest = false, 2000);
    } catch { (document.getElementById('my-request') as HTMLTextAreaElement)?.select(); }
  }
  let inviteToken = $state('');
  let copied = $state(false);

  let progress = $state(0);
  let step = $state('');
  let busy = $state(false);
  let errorRaw = $state('');
  let deployFinished = $state(false);
  let showResetModal = $state(false);

  let showWipeModal = $state(false);
  let wipeFiles = $state(false);
  let wipeUnderstood = $state(false);
  let wiping = $state(false);
  let wipeError = $state('');

  const deployView = $derived(busy || deployFinished || errorRaw !== '');

  onMount(() => {
    const u1 = events.onDeployProgress((d: any) => { progress = d.percent; step = d.step; });
    const u2 = events.onDeployError((e: string) => { errorRaw = e; busy = false; });
    const u4 = events.onRelayProgress((d: any) => { relayPct = d.percent; relayStep = d.step; });
    const u3 = events.onSecurityEvent(() => { if (mode === 'security') loadSecurity(); });

    (async () => {
      try {
        version = await api.getVersion();
        const statusRelay=await api.getRelayStatus(); relay=statusRelay; httpsOrigin=statusRelay.https; legacyHistory=await api.hasLegacyHistory();
        autoStart = await api.getAutoStart();
        const status = await api.getStatus();
        trayActive = !!status.trayActive;
        admin = !!status.isAdmin;
        if (admin) devices = await api.listDevices();
        const settings = await api.getAppSettings();
        if (settings) {
          for(const key of Object.keys(alertPrefs) as (keyof typeof alertPrefs)[]) alertPrefs[key]=!!settings[key];
          rememberCreds = settings.RememberCreds;
          autoConnect = settings.AutoConnect;
          closeToTray = settings.CloseToTray;
        }

        const creds = await api.getServerCreds();
        if (creds && creds.Host) {
          host = creds.Host;
          port = creds.Port;
          user = creds.User;
        }
      } catch (e) {
        console.error('Failed to load settings', e);
      }
    })();

    return () => { u1(); u2(); u3(); u4(); };
  });

  async function saveSettings() {
    await api.saveAppSettings({ RememberCreds: rememberCreds, AutoConnect: autoConnect, CloseToTray: closeToTray, ...alertPrefs });
  }
  async function toggleRemember(next: boolean) { rememberCreds = next; await saveSettings(); }
  async function toggleAuto(next: boolean) { autoConnect = next; await saveSettings(); }
  async function toggleTray(next: boolean) { closeToTray = next; await saveSettings(); }
  async function toggleAutoStart(next: boolean) {
    autoStartError = '';
    try {
      await api.setAutoStart(next);
      autoStart = next;
    } catch (e: any) {
      autoStartError = String(e?.message ?? e);
      autoStart = await api.getAutoStart();
    }
  }

  async function loadSecurity() {
    try { securityEvents = (await api.getSecurityLog()) ?? []; }
    catch (e) { console.error(e); securityEvents = []; }
  }
  $effect(() => { if (mode === 'security') loadSecurity(); });

  const need = (submitted: boolean, v: string) => (submitted && !v.trim() ? $t('field_required') : '');

  function resetDeploy() {
    deploySubmitted = false;
    errorRaw = '';
    deployFinished = false;
    progress = 0;
    step = '';
  }

  async function deploy() {
    if (busy) return;
    deploySubmitted = true;
    if (!host.trim() || !user.trim() || !password || !name.trim()) return;
    resetDeploy();
    busy = true;
    scrollArea.scrollTo(0,0);
    step = 'step_ssh';
    try {
      await api.deployServer(host.trim(), port, user.trim(), password, name.trim());
      deployFinished = true;

    } catch (e: any) {
      errorRaw = String(e?.message ?? e);
    } finally {
      busy = false;
    }
  }

  async function applyToken() {
    if (busy) return;
    if (!grantSaved && isInvitation) return requestDevice(tokenInput.trim());
    tokenSubmitted = true;
    if (!grantSaved && !tokenInput.trim()) return;
    busy = true;
    errorRaw = '';
    try {
      if (!grantSaved) {
        await api.applyToken(tokenInput, tokenPIN);
        grantSaved = true;
        tokenInput = tokenPIN = myRequest = '';
      }
      await api.connect();
      onDone();
    } catch (e: any) {
      errorRaw = String(e?.message ?? e);
    } finally {
      busy = false;
    }
  }

  async function createInvite() {
    if (busy) return;
    const request = deviceRequest.trim();
    inviteSubmitted = !!request;
    if (request && (!host.trim() || !user.trim() || !password || !inviteName.trim())) return;
    if (request && !request.startsWith('WISP-REQUEST-1:')) {
      errorRaw = 'invalid device request';
      return;
    }
    busy = true;
    errorRaw = '';
    inviteToken = '';
    copied = false;
    try {
      inviteToken = await api.createInvite(request
        ? { Name: inviteName.trim(), Request: request, Employee: employee, Host: host.trim(), Port: port, User: user, Password: password }
        : { Name: '', Request: '', Employee: '', Host: '', Port: '', User: '', Password: '' });
      if (request) {
        inviteName = deviceRequest = employee = '';
        inviteSubmitted = false;
      }
    } catch (e: any) {
      errorRaw = String(e?.message ?? e);
    } finally {
      busy = false;
      if (request) devices = await api.listDevices();
    }
  }

  async function installRelay() {
    if (relayBusy) return;
    relaySubmitted = true;
    if (!host.trim() || !user.trim() || !password) return;
    relayBusy = true;
    relayError = '';
    relayCheck = '';
    relayPct = 0;
    relayStep = 'relay_step_ssh';
    try {
      await api.installRelay(host.trim(), port, user.trim(), password);
      relay = await api.getRelayStatus();
      relayPct = 100;
      relayStep = 'relay_step_done';
    } catch (e: any) {
      relayError = String(e?.message ?? e);
    } finally {
      relayBusy = false;
    }
  }

  async function checkRelay() {
    relayChecking = true;
    relayCheck = '';
    relayCheckError = '';
    try {
      const r = await api.checkRelay();
      relayCheck = r.ok ? 'ok' : 'fail';
      relayCheckError = r.error || '';
    } catch (e: any) {
      relayCheckError = String(e?.message ?? e);
      relayCheck = 'fail';
    } finally {
      relayChecking = false;
    }
  }

  async function runRepair() {
    if (repairBusy) return;
    relaySubmitted = true;
    if (!host.trim() || !user.trim() || !password) return;
    repairBusy = true;
    repairError = '';
    repairOut = '';
    try {
      repairOut = await api.repairServer(host.trim(), port, user.trim(), password);
    } catch (e: any) {
      repairError = String(e?.message ?? e);
    } finally {
      repairBusy = false;
    }
  }

  async function copyRepair() {
    try {
      await navigator.clipboard.writeText(`Wisp ${version}\n${repairOut}`);
      repairCopied = true;
      setTimeout(() => (repairCopied = false), 2000);
    } catch (e) {
      console.error(e);
    }
  }

  async function runDiag() {
    diagBusy = true;
    diag=null;
    diagCopied = false;
    try {
      const r: any = await api.diagnose();
      diag = r?.items ?? [];
    } catch (e: any) {
      diag = [{ key: 'diag_app', ok: false, detail: String(e?.message ?? e) }];
    } finally {
      diagBusy = false;
    }
  }

  const supportReport = $derived(diag ? [`Wisp ${version}`, ...diag.map(i=>`${i.key} ${i.ok ? 'OK' : 'FAIL'}`)].join('\n') : '');
  async function copyDiag() {
    if (!supportReport) return;
    try {
      await navigator.clipboard.writeText(supportReport);
      diagCopied = true;
      setTimeout(() => (diagCopied = false), 2000);
    } catch (e) {
      console.error(e);
    }
  }

  async function copyLogs() {
    try {
      await navigator.clipboard.writeText(`Wisp ${version}\n${logs.join('\n')}`);
      logsCopied = true;
      setTimeout(() => (logsCopied = false), 2000);
    } catch (e) {
      console.error(e);
    }
  }

  async function copyToken() {
    try {
      await navigator.clipboard.writeText(inviteToken);
      copied = true;
      setTimeout(() => (copied = false), 2000);
    } catch (e) {
      console.error(e);
    }
  }

  function openWipe() {
    wipeFiles = false;
    wipeUnderstood = false;
    wipeError = '';
    showWipeModal = true;
  }

  async function confirmWipe() {
    if (wiping || !wipeUnderstood) return;
    wiping = true;
    try {
      await api.wipeAllData(wipeFiles);
      clearDrafts();
      try { localStorage.clear(); } catch {  }
      window.location.reload();
    } catch (e: any) {
      wipeError = String(e?.message ?? e);
      showWipeModal = false;
      wiping = false;
    }
  }

  async function confirmReset() {
    showResetModal = false;
    await api.resetConfig();
      clearDrafts();
    window.location.reload();
  }

  const tabs: { id: Mode; label: 'deploy_tab' | 'invite_tab' | 'token_tab' | 'security_tab' | 'app_tab' | 'alerts' }[] = [
    { id: 'deploy', label: 'deploy_tab' },
    { id: 'invite', label: 'invite_tab' },
    { id: 'token', label: 'token_tab' },
    { id: 'security', label: 'security_tab' },
    { id: 'alerts', label: 'alerts' },
    { id: 'app', label: 'app_tab' },
  ];

  function eventText(e: SecEvent) {
    return $t(('sec_' + e.kind) as any, { name: e.peerName });
  }
  function eventTone(kind: string) {
    if (kind === 'key_changed' || kind === 'mismatch') return 'bg-warn-soft text-warn';
    if (kind === 'verified' || kind === 'attested') return 'bg-ok-soft text-ok';
    return 'bg-raised text-muted';
  }
  function formatWhen(ts: number) {
    return new Date(ts * 1000).toLocaleString($locale, {
      day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit',
    });
  }

  export function selectTab(id: Mode) {
    scrollArea?.scrollTo(0,0);
    mode = id;
    if (!busy) errorRaw = '';
  }

  function onTabKey(e: KeyboardEvent) {
    if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
    e.preventDefault();
    const i = tabs.findIndex((x) => x.id === mode);
    const next = tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
    selectTab(next.id);
    queueMicrotask(() => document.getElementById('tab-' + next.id)?.focus());
  }

  const hostKeyChanged = $derived(/HOST KEY MISMATCH/i.test(errorRaw + ' ' + relayError + ' ' + repairError));
  async function trustNewHostKey() {
    try { await api.forgetServerHostKey(host.trim(), port); }
    catch (e) { console.error(e); }
    relayError = '';
    repairError = '';
    resetDeploy();
  }

  const stepLabel = $derived(step.startsWith('step_') ? $t(step as any) : step);
  const card = 'flex flex-col gap-4 rounded-card border border-line bg-surface p-6';
  const primaryBtn =
    'touch w-full rounded-control bg-gradient-to-r from-mine-from to-mine-to px-5 text-sm font-bold text-on-mine transition-opacity hover:opacity-90 disabled:opacity-60';
  const rowClass = 'flex items-center justify-between gap-4 py-1';
</script>

{#snippet hostKeyAction()}
  {#if hostKeyChanged}
    <div class="mt-3 border-t border-line pt-3">
      <p class="text-xs text-muted">{$t('host_rebuilt_note')}</p>
      <button type="button" onclick={trustNewHostKey} class="touch mt-2 rounded-control bg-warn px-4 text-sm font-bold text-canvas transition-opacity hover:opacity-90">
        {$t('host_rebuilt_btn')}
      </button>
    </div>
  {/if}
{/snippet}

<div class="flex h-full min-h-0 flex-col bg-canvas text-fg">
  <div bind:this={scrollArea} class="flex min-h-0 flex-1 flex-col overflow-y-auto p-gutter">
    <div class="mx-auto flex w-full max-w-3xl flex-col pb-4">

      <div class="mb-4 flex shrink-0 items-center justify-between">
        <h1 class="text-2xl font-extrabold tracking-tight">{$t('settings')}</h1>
        <button
          type="button"
          class="touch flex items-center gap-2 rounded-control px-3 text-sm font-semibold text-muted transition-colors hover:bg-raised hover:text-fg"
          onclick={onCancel}
        >
          <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m15 18-6-6 6-6" /></svg>
          {$t('back')}
        </button>
      </div>

      <div class="mb-4 grid shrink-0 grid-cols-3 min-[1160px]:grid-cols-6 gap-1 rounded-control border border-line bg-surface p-1" role="tablist">
        {#each tabs as tab (tab.id)}
          <button
            type="button"
            role="tab"
            id="tab-{tab.id}"
            aria-selected={mode === tab.id}
            aria-controls="panel-{tab.id}"
            tabindex={mode === tab.id ? 0 : -1}
            class="touch focus-inset rounded-lg text-[13px] font-semibold transition-colors {mode === tab.id ? 'bg-raised text-fg' : 'text-muted hover:text-fg'}"
            onclick={() => selectTab(tab.id)}
            onkeydown={onTabKey}
          >
            {$t(tab.label)}
          </button>
        {/each}
      </div>

      {#if mode === 'deploy'}
        <div id="panel-deploy" role="tabpanel" aria-labelledby="tab-deploy">
          {#if configured && !deployView}
            <section class="{card} mb-4" aria-label={$t('connection_status')}>
              <div class="flex items-center justify-between gap-2">
                <h2 class="flex items-center gap-2 font-semibold"><Server size={18}/>{$t('connection_status')}</h2>
                <button type="button" class="rounded-xl bg-raised px-3 py-2 text-sm text-accent" onclick={runDiag} disabled={diagBusy}>{$t(diagBusy?'diag_running':'diag_run')}</button>
              </div>
              <div class="divide-y divide-line rounded-xl bg-canvas px-4">
                {#each [
                  {label:$t('tunnel'), icon:ShieldCheck, state:!connected?$t('net_offline'):health==='lost'?$t('net_link_lost'):health==='ok'?$t('established'):$t('connecting'), ok:connected && health==='ok'},
                  {label:$t('relay_title'), icon:Mail, state:relay.usingBackup?$t('using_https'):relay.configured||relayReady?$t('configured_ok'):$t('relay_status_off'),ok:relay.configured||relayReady},
                  {label:$t('online_peers'), icon:Users, state:String(online),ok:online>0}
                ] as item}
                  {@const Icon=item.icon}
                  <div class="flex items-center gap-3 py-3 text-sm"><Icon class="shrink-0 text-muted" size={17}/>{item.label}<span class="ml-auto text-right {item.ok?'text-ok':'text-muted'}">{item.state}</span></div>
                {/each}
              </div>
              {#if diag}
                <div aria-live="polite">
                  {#each diag as item}
                    <details class="py-1 text-sm">
                      <summary class={item.ok?'text-ok':'text-warn'}>{$t(item.key as any)} · {$t(item.ok?'diag_ok':'diag_bad')}</summary>
                      <p class="pl-4 text-xs break-words text-muted">{item.detail}</p>
                    </details>
                  {/each}
                </div>
              {/if}
              <button type="button" class="flex items-center gap-2 text-sm text-muted hover:text-accent" onclick={()=>logDialog.showModal()}><Terminal size={16}/>{$t('logs_title')}</button>
            </section>
          {/if}
          {#if deployView}
            <div class="flex flex-col items-center rounded-card border border-line bg-surface p-5 text-center" aria-live="polite">
              <Mascot emotion={errorRaw ? 'sad' : deployFinished ? 'happy' : 'thinking'} size="size-20" animate={busy && !errorRaw} />
              <ol class="mt-3 w-full max-w-md space-y-2 text-left text-sm">
                {#each deploySteps as label,i}
                  {@const active=deploySteps.findIndex(v=>v===step)}
                  <li class="flex items-center gap-3 {deployFinished||i<active?'text-ok':i===active?'text-fg':'text-muted'}">
                    {#if deployFinished||i<active}<CircleCheck size={17}/>
                    {:else if i===active && errorRaw}<TriangleAlert size={17} class="text-warn"/>
                    {:else if i===active}<Activity size={17} class="text-accent"/>
                    {:else}<CircleDashed size={17}/>{/if}
                    {$t(label)}
                  </li>
                {/each}
              </ol>

              {#if errorRaw}
                <ErrorNote raw={errorRaw} title={$t('error_title')} class="mt-4 w-full max-w-md" action={hostKeyAction} />
                <button type="button" onclick={resetDeploy} class="touch mt-4 rounded-control border border-line bg-surface px-6 text-sm font-semibold transition-colors hover:bg-raised">
                  {$t('retry')}
                </button>
              {:else}
                <div
                  class="mt-6 h-2 w-full max-w-md overflow-hidden rounded-full bg-raised"
                  role="progressbar"
                  aria-label={$t('deploy_progress')}
                  aria-valuemin="0"
                  aria-valuemax="100"
                  aria-valuenow={progress}
                >
                  <div class="h-full rounded-full bg-gradient-to-r from-accent to-mine-to transition-all duration-300" style="width: {progress}%"></div>
                </div>
                <p class="mt-3 text-sm font-semibold">{stepLabel} · {progress}%</p>
                {#if busy}<p class="mt-1 text-xs text-muted">{$t('deploy_wait')}</p>{/if}
                {#if deployFinished}
                  <button type="button" onclick={onDone} class="touch mt-4 rounded-control bg-fg px-8 text-sm font-bold text-canvas transition-opacity hover:opacity-90">
                    {$t('ok')}
                  </button>
                {/if}
              {/if}
            </div>
          {:else}
            <form novalidate class={card} onsubmit={(e) => { e.preventDefault(); deploy(); }}>
              <p class="text-sm text-muted">{$t('server_intro')}</p>
              <TextField id="srv-host" label={$t('server_ip')} bind:value={host} placeholder="203.0.113.10" required error={need(deploySubmitted || relaySubmitted, host)} />
              <div class="grid grid-cols-2 gap-4">
                <TextField id="srv-port" label={$t('ssh_port')} bind:value={port} />
                <TextField id="srv-user" label={$t('ssh_user')} bind:value={user} required error={need(deploySubmitted || relaySubmitted, user)} />
              </div>
              <TextField id="srv-pass" type="password" label={$t('ssh_pass')} bind:value={password} hint={$t('ssh_pass_hint')} autocomplete="current-password" required error={need(deploySubmitted || relaySubmitted, password)} />
              <TextField id="srv-name" label={$t('my_name')} bind:value={name} placeholder={$t('name_placeholder')} hint={$t('name_hint')} maxlength={32} required error={need(deploySubmitted, name)} />
              <button type="submit" disabled={busy} class="{primaryBtn} mt-2">{$t('deploy_btn')}</button>

              <div class="mt-2 flex flex-col gap-3 rounded-control border border-line bg-canvas p-4">
                <div>
                  <div class="font-bold">{$t('relay_title')}</div>
                  <p class="mt-1 text-xs leading-snug text-muted">{$t('relay_desc')}</p>
                  <p class="mt-2 text-xs font-semibold {relay.configured ? 'text-ok' : 'text-muted'}">
                    {relay.usingBackup ? $t('using_https') : relay.configured ? $t('relay_status_on', { addr: relay.addr }) : $t('relay_status_off')}
                  </p>
                </div>

                {#if admin && relay.configured}
                <TextField id="relay-https" label={$t('https_origin')} hint={$t('https_hint')} bind:value={httpsOrigin} />
                <button type="button" class={primaryBtn} onclick={saveOrigin}>{$t('save_origin')}</button>
              {/if}
              {#if relayBusy}
                  <div aria-live="polite">
                    <div class="h-2 w-full overflow-hidden rounded-full bg-raised" role="progressbar" aria-valuemin="0" aria-valuemax="100" aria-valuenow={relayPct} aria-label={$t('relay_title')}>
                      <div class="h-full rounded-full bg-gradient-to-r from-accent to-mine-to transition-all duration-300" style="width: {relayPct}%"></div>
                    </div>
                    <p class="mt-2 text-xs font-semibold">{$t(relayStep as any)}</p>
                  </div>
                {/if}

                {#if relayError}<ErrorNote raw={relayError} title={$t('error_title')} action={hostKeyAction} />{/if}

                <div class="flex flex-wrap gap-2">
                  <button type="button" onclick={installRelay} disabled={relayBusy} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60">
                    {relay.configured ? $t('relay_update') : $t('relay_install')}
                  </button>
                  {#if relay.configured}
                    <button type="button" onclick={checkRelay} disabled={relayChecking} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60">
                      {$t('relay_check')}
                    </button>
                  {/if}
                </div>
                {#if relayCheck}
                  <p class="text-xs font-semibold {relayCheck === 'ok' ? 'text-ok' : 'text-warn'}" role="status">
                    {relayCheck === 'ok' ? $t('relay_ok') : $t('relay_unreachable')}
                  </p>
                  {#if relayCheck === 'fail' && relayCheckError}
                    <p class="break-words font-mono text-[11px] text-muted">{relayCheckError}</p>
                  {/if}
                {/if}
              </div>

              <div class="mt-2 flex flex-col gap-3 rounded-control border border-line bg-canvas p-4">
                <div>
                  <div class="font-bold">{$t('repair_title')}</div>
                  <p class="mt-1 text-xs leading-snug text-muted">{$t('repair_desc')}</p>
                </div>
                {#if repairBusy}<p class="text-xs font-semibold" aria-live="polite">{$t('repair_running')}</p>{/if}
                {#if repairError}<ErrorNote raw={repairError} title={$t('error_title')} action={hostKeyAction} />{/if}
                <div class="flex flex-wrap gap-2">
                  <button type="button" onclick={runRepair} disabled={repairBusy} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60">
                    {$t('repair_btn')}
                  </button>
                  {#if repairOut}
                    <button type="button" onclick={copyRepair} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised">
                      {repairCopied ? $t('diag_copied') : $t('repair_copy')}
                    </button>
                  {/if}
                </div>
                {#if repairOut}
                  <p class="text-xs font-semibold text-ok" role="status">{$t('repair_done')}</p>
                  <pre class="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-control bg-surface p-3 font-mono text-[11px] leading-snug">{repairOut}</pre>
                {/if}
              </div>
            </form>
          {/if}
        </div>
      {/if}

      {#if mode === 'invite'}
        <div id="panel-invite" role="tabpanel" aria-labelledby="tab-invite">
        <form novalidate class={card} onsubmit={(e) => { e.preventDefault(); createInvite(); }}>
          <p class="text-sm text-muted">{$t('invite_desc')}</p>
          <TextField id="device-request" label={$t('device_request_optional')} bind:value={deviceRequest} placeholder="WISP-REQUEST-1:…" disabled={busy} />
          {#if deviceRequest.trim()}
          <TextField id="inv-name" label={$t('invite_name')} bind:value={inviteName} placeholder={$t('name_placeholder')} hint={$t('invite_name_hint')} maxlength={32} required error={need(inviteSubmitted, inviteName)} />
          <label class="text-sm">{$t('employee_group')}
            <select class="w-full rounded-control border border-line bg-surface p-2" bind:value={employee}>
              <option value="">{$t('new_employee')}</option>
              {#each devices.filter((d,i,all)=>d.employee && !d.revoked && all.findIndex(x=>x.employee===d.employee && !x.revoked)===i) as d}
                <option value={d.employee}>{d.name} · {d.employee?.slice(-8)}</option>
              {/each}
            </select>
          </label>
          {/if}
          {#if deviceRequest.trim() || devices.length}
            <p class="text-xs font-semibold text-muted">{$t('ssh_for_devices')}</p>
          <TextField id="inv-host" label={$t('server_ip')} bind:value={host} required={!!deviceRequest.trim()} error={need(inviteSubmitted, host)} />
          <div class="grid grid-cols-2 gap-4">
            <TextField id="inv-port" label={$t('ssh_port')} bind:value={port} />
            <TextField id="inv-user" label={$t('ssh_user')} bind:value={user} required={!!deviceRequest.trim()} error={need(inviteSubmitted, user)} />
          </div>
          <TextField id="inv-pass" type="password" label={$t('ssh_pass')} bind:value={password} hint={$t('ssh_pass_hint')} autocomplete="current-password" required={!!deviceRequest.trim()} error={need(inviteSubmitted, password)} />
          {/if}
          <button type="submit" id="invite-submit" disabled={busy} class="{primaryBtn} mt-2">
            {deviceRequest.trim() ? $t('approve_device') : $t('create_invite')}
          </button>

          {#if errorRaw}<ErrorNote raw={errorRaw} title={$t('error_title')} action={hostKeyAction} />{/if}

          {#if inviteToken && !deviceRequest.trim()}
            <div class="flex flex-col gap-2 rounded-control border border-line bg-canvas p-3" role="status">
              <label for="inv-token" class="text-sm font-semibold">{$t(inviteToken.startsWith('WISP-INVITE-1:') ? 'offer_created' : 'grant_created')}</label>
              <textarea id="inv-token" readonly rows="3" value={inviteToken}
                onfocus={(e) => e.currentTarget.select()}
                class="w-full resize-none rounded-control border border-line bg-surface p-3 font-mono text-xs text-fg"></textarea>
              <button type="button" onclick={copyToken} class="touch self-start rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised" aria-live="polite">
                {copied ? $t('copied') : $t('copy')}
              </button>
            </div>
          {/if}
        </form>
          {#if admin && devices.length}
            <section class="{card} mt-4">
              <h3 class="font-bold">{$t('devices')}</h3>
              {#each devices as d (d.id)}
                <div class="flex items-center justify-between gap-3 border-t border-line py-2">
                  <div><strong>{d.name}</strong><p class="text-xs text-muted">{d.ip || $t('device_pending')} · {d.id.slice(-8)}</p></div>
                  {#if d.revoked}<span>{$t('revoked')}</span>
                  {:else}<button type="button" class="touch text-danger" disabled={busy || !password || !host.trim()} onclick={() => {allDevices=false; target=d}}>{$t('revoke')}</button>{#if d.employee}<button type="button" class="touch text-danger" disabled={busy || !password || !host.trim()} onclick={() => {allDevices=true;target=d}}>{$t('revoke_employee')}</button>{/if}{/if}
                </div>
              {/each}
            </section>
          {/if}
          {#if devices.some(d=>d.revoked)}
            <button type="button" class={primaryBtn} disabled={busy || !password || !host.trim()} onclick={()=>reconfirm=true}>{$t('reapply_access')}</button>
            {#if reapplied}<p role="status">{$t('reapplied')}</p>{/if}
          {/if}
          <Modal show={reconfirm} title={$t('reapply_access')} message={$t('reapply_hint')} confirmText={$t('reapply_access')} onConfirm={restoreDenials} onClose={()=>{if(!busy)reconfirm=false}} confirmDisabled={busy}/>
          <Modal show={!!target} title={$t('revoke')} message={$t(allDevices ? 'revoke_employee_note' : 'revoke_note', {name: target?.name ?? ''}) + (target?.legacy ? ' ' + $t('revoke_legacy') : '')} confirmText={$t('revoke')} onConfirm={revoke} onClose={() => { if (!busy) target=null; }} confirmDisabled={busy} isDestructive />
        </div>
      {/if}

      {#if mode === 'token'}
        <div id="panel-token" role="tabpanel" aria-labelledby="tab-token">
        <form novalidate class={card} onsubmit={(e) => { e.preventDefault(); applyToken(); }}>
          {#if grantSaved}
            <p class="text-sm text-muted">{$t('grant_saved')}</p>
            <button type="submit" class={primaryBtn} disabled={busy}>{$t('connect')}</button>
          {:else}
          <p class="text-sm text-muted">{$t('token_desc')}</p>
          {#if myRequest}
            <label for="my-request" class="text-sm font-semibold">{$t('return_request')}</label>
            <textarea id="my-request" class="w-full rounded-control bg-surface p-2 font-mono text-xs" rows="3" readonly value={myRequest} onfocus={(e) => e.currentTarget.select()}></textarea>
            <button type="button" class={primaryBtn} onclick={copyRequest}>{copiedRequest ? $t('copied') : $t('copy_request')}</button>
          {/if}
          <div class="flex flex-col gap-1.5">
            <label for="tok-input" class="text-sm font-semibold">{$t('token_label')}</label>
            <textarea
              id="tok-input"
              bind:value={tokenInput}
              placeholder="WISP-INVITE-1:… / WISP-GRANT-1:…"
              rows="4"
              spellcheck="false"
              aria-invalid={tokenSubmitted && !tokenInput.trim() ? 'true' : undefined}
              class="w-full resize-none rounded-control border {tokenSubmitted && !tokenInput.trim() ? 'border-danger' : 'border-line focus:border-accent'} bg-surface px-4 py-3 font-mono text-xs text-fg outline-none transition-colors placeholder:text-muted focus:ring-2 focus:ring-accent/30"
            ></textarea>
            {#if tokenSubmitted && !tokenInput.trim()}
              <p class="text-xs font-semibold text-danger" role="alert">{$t('field_required')}</p>
            {/if}
          </div>
          {#if tokenInput.trim().startsWith("WISPv1:")}<TextField id="tok-pin" type="password" label={$t('pin_optional')} bind:value={tokenPIN} hint={$t('pin_hint_use')} autocomplete="off" />{/if}
          {#if tokenInput.trim()}
            <button type="submit" disabled={busy} class="{primaryBtn} mt-2">{$t(isInvitation ? 'new_request' : 'apply_token')}</button>
          {:else}
            <button type="button" disabled={busy} class="{primaryBtn} mt-2" onclick={() => requestDevice()}>{$t(myRequest ? 'renew_request' : 'request_without_code')}</button>
          {/if}
          {/if}
          {#if errorRaw}<ErrorNote raw={errorRaw} title={$t('error_title')} />{/if}
        </form>
        </div>
      {/if}

      {#if mode === 'security'}
        <div id="panel-security" role="tabpanel" aria-labelledby="tab-security" class="flex flex-col gap-4 rounded-card border border-line bg-surface p-6">
          {#if legacyHistory}<button class="touch self-start text-danger" onclick={()=>confirmLegacy=true}>{$t('legacy_cleanup')}</button>{/if}
          <Modal show={confirmLegacy} title={$t('legacy_cleanup')} message={$t('legacy_cleanup_hint')} confirmText={$t('legacy_cleanup')} onConfirm={clearLegacy} onClose={()=>confirmLegacy=false} isDestructive />
          {#if errorRaw}<ErrorNote raw={errorRaw} title={$t('error_title')} />{/if}
          <p class="text-sm text-muted">{$t('sec_intro')}</p>
          {#if securityEvents.length === 0}
            <p class="py-6 text-center text-sm text-muted">{$t('sec_empty')}</p>
          {:else}
            <ul class="flex flex-col divide-y divide-line">
              {#each securityEvents as e}
                <li class="flex items-center gap-3 py-3">
                  <span class="grid size-9 shrink-0 place-items-center rounded-full {eventTone(e.kind)}" aria-hidden="true">
                    <svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.25" stroke-linecap="round" stroke-linejoin="round">
                      {#if e.kind === 'verified' || e.kind === 'attested'}
                        <polyline points="20 6 9 17 4 12" />
                      {:else if e.kind === 'key_changed' || e.kind === 'mismatch'}
                        <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3" /><path d="M12 9v4" /><path d="M12 17h.01" />
                      {:else}
                        <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2" /><circle cx="9" cy="7" r="4" /><line x1="19" x2="19" y1="8" y2="14" /><line x1="22" x2="16" y1="11" y2="11" />
                      {/if}
                    </svg>
                  </span>
                  <span class="min-w-0 flex-1 text-sm font-medium">{eventText(e)}</span>
                  <time class="shrink-0 text-xs text-muted">{formatWhen(e.timestamp)}</time>
                </li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}

      {#if mode==='alerts'}
        <div id="panel-alerts" role="tabpanel" aria-labelledby="tab-alerts" class={card}>
          <h2 class="flex items-center gap-2 text-lg font-semibold"><Bell size={20}/>{$t('alerts')}</h2>
          <div class="flex items-center gap-3 rounded-xl border border-line bg-canvas p-4">
            <Mascot emotion="happy" size="size-10"/>
            <span class="flex-1"><strong>Wisp</strong><span class="block text-sm">{$t(alertPrefs.DisableNotifications?'alerts_off':alertPrefs.NotificationPreview?'alert_example':alertPrefs.SeparateNotifications?'alert_one':'alert_many')}</span></span>
            <span class="text-xs text-muted">{$t('example')}</span>
          </div>
          {#each alertToggles as item}
            <div class={rowClass}>
              <span class="text-sm font-semibold">{$t(item.label)}</span>
              <Switch checked={item.invert?!alertPrefs[item.key]:alertPrefs[item.key]} label={$t(item.label)} onToggle={value=>changeAlert(item.key,item.invert?!value:value)}/>
            </div>
          {/each}
          {#if saveError}<ErrorNote raw={saveError} title={$t('error_title')}/>{/if}
          <button type="button" class={primaryBtn} disabled={checkingNotification||savingSettings||alertPrefs.DisableNotifications} onclick={testNotification}>{$t('test_alert')}</button>
          <p role="status" class="text-sm text-muted">{notificationResult || $t('alert_help')}</p>
        </div>
      {/if}

      {#if mode === 'app'}
        <div id="panel-app" role="tabpanel" aria-labelledby="tab-app" class="flex flex-col gap-4 rounded-card border border-line bg-surface p-6">

          <div class={rowClass}>
            <div class="font-bold">{$t('lang')}</div>
            <select class="touch rounded-control border border-line bg-canvas px-3" aria-label={$t('lang')} value={$locale} onchange={(e) => setLocale(e.currentTarget.value)}>
              {#each Object.entries(languages) as [code, name]}
                <option value={code}>{name}</option>
              {/each}
            </select>
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div class="font-bold">{$t('theme_label')}</div>
            <ThemeSwitch />
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold">{$t('remember_creds')}</div>
              <div class="mt-1 text-xs text-muted">{$t('remember_creds_desc')}</div>
            </div>
            <Switch checked={rememberCreds} label={$t('remember_creds')} onToggle={toggleRemember} />
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold">{$t('auto_connect')}</div>
              <div class="mt-1 text-xs text-muted">{$t('auto_connect_desc')}</div>
            </div>
            <Switch checked={autoConnect} label={$t('auto_connect')} onToggle={toggleAuto} />
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold">{$t('close_to_tray')}</div>
              <div class="mt-1 text-xs text-muted">{$t('close_to_tray_desc')}</div>
              {#if !trayActive}<div class="mt-1 text-xs font-semibold text-warn">{$t('tray_unavailable')}</div>{/if}
            </div>
            <Switch checked={closeToTray} label={$t('close_to_tray')} onToggle={toggleTray} />
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold">{$t('autostart')}</div>
              <div class="mt-1 text-xs text-muted">{$t('autostart_desc')}</div>
            </div>
            <Switch checked={autoStart} label={$t('autostart')} onToggle={toggleAutoStart} />
          </div>
          {#if autoStartError}
            <ErrorNote raw={autoStartError} title={$t('autostart_failed')} />
          {/if}

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold">{$t('show_logs')}{#if showLogs}<span class="ml-1.5 text-xs text-ok">●</span>{/if}</div>
              <div class="mt-1 text-xs text-muted">{$t('logs_desc')}</div>
            </div>
            <button type="button" class="touch shrink-0 rounded-xl bg-raised px-3 text-sm font-semibold" onclick={()=>logDialog.showModal()}>{$t('logs_title')}</button>
          </div>

          <div class="h-px bg-line"></div>

          <div class="flex flex-col gap-3">
            <div>
              <div class="font-bold">{$t('diag_title')}</div>
              <div class="mt-1 text-xs text-muted">{$t('diag_desc')}</div>
            </div>
            <div class="flex flex-wrap gap-2">
              <button type="button" onclick={runDiag} disabled={diagBusy} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised disabled:opacity-60">
                {diagBusy ? $t('diag_running') : $t('diag_run')}
              </button>
              {#if diag}
                <button type="button" onclick={copyDiag} class="touch rounded-control border border-line bg-surface px-5 text-sm font-semibold transition-colors hover:bg-raised">
                  {diagCopied ? $t('diag_copied') : $t('diag_copy')}
                </button>
              {/if}
            </div>
            {#if diag}
              <details class="my-2 text-sm"><summary>{$t('support_preview')}</summary><pre class="whitespace-pre-wrap">{supportReport}</pre></details>
              <ul class="flex flex-col gap-2" aria-live="polite">
                {#each diag as item (item.key)}
                  <li class="flex gap-3 rounded-control border border-line bg-canvas p-3 text-sm">
                    <span class="mt-0.5 shrink-0 font-bold {item.ok ? 'text-ok' : 'text-danger'}" aria-hidden="true">{item.ok ? '✓' : '✗'}</span>
                    <div class="min-w-0">
                      <div class="font-semibold">
                        {$t(item.key as any)}:
                        <span class={item.ok ? 'text-ok' : 'text-danger'}>{item.ok ? $t('diag_ok') : $t('diag_bad')}</span>
                      </div>
                      <div class="mt-0.5 break-words text-xs text-muted">{item.detail}</div>
                    </div>
                  </li>
                {/each}
              </ul>
            {/if}
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold text-danger">{$t('reset_config')}</div>
              <div class="mt-1 text-xs text-muted">{$t('reset_config_desc')}</div>
            </div>
            <button
              type="button"
              onclick={() => (showResetModal = true)}
              class="touch shrink-0 rounded-control bg-danger-soft px-5 text-sm font-bold text-danger transition-opacity hover:opacity-80"
            >
              {$t('reset_server_confirm')}
            </button>
          </div>

          <div class="h-px bg-line"></div>

          <div class={rowClass}>
            <div>
              <div class="font-bold text-danger">{$t('wipe_row_title')}</div>
              <div class="mt-1 text-xs text-muted">{$t('wipe_row_desc')}</div>
            </div>
            <button
              type="button"
              onclick={openWipe}
              class="touch shrink-0 rounded-control bg-danger px-5 text-sm font-bold text-canvas transition-opacity hover:opacity-90"
            >
              {$t('wipe_btn')}
            </button>
          </div>

          {#if wipeError}
            <ErrorNote raw={wipeError} title={$t('wipe_failed')} />
          {/if}

          <div class="flex min-w-0 flex-col gap-2 text-xs text-muted">
            <p>Wisp · {$t('app_version')} {version} · © 2026 Igor Shilov</p>
            <details ontoggle={loadNotices} data-notices>
              <summary class="cursor-pointer py-1 text-fg">{$t('app_licenses')}</summary>
              {#if notices}
                <textarea readonly aria-label={$t('app_licenses')} rows="10" value={notices} class="mt-2 w-full resize-y rounded-control bg-canvas p-3 font-mono leading-relaxed select-text"></textarea>
              {:else}
                <p>LICENSE · THIRD_PARTY_NOTICES.txt</p>
              {/if}
            </details>
          </div>
        </div>
      {/if}
    </div>
  </div>

  <dialog bind:this={logDialog} aria-label={$t('logs_title')} class="fixed inset-0 m-auto w-[min(760px,90vw)] rounded-card border border-line bg-surface p-5 text-fg shadow-xl backdrop:bg-canvas/75">
    <header class="flex items-center justify-between gap-2">
      <h2 class="text-lg font-semibold">{$t('logs_title')}</h2>
      <button type="button" class="touch grid place-items-center rounded-control hover:bg-raised" onclick={()=>logDialog.close()} aria-label={$t('dismiss')}><X size={18}/></button>
    </header>
    <div class={rowClass}>
      <div><p class="font-semibold">{$t('show_logs')}</p><p class="text-xs text-muted">{$t('logs_desc')}</p></div>
      <Switch checked={showLogs} label={$t('show_logs')} onToggle={toggleLogs}/>
    </div>
    {#if showLogs}
      <div class="my-3 max-h-[45vh] overflow-auto rounded-control bg-canvas p-3 font-mono text-xs break-all text-muted" role="log">
        {#each logs as line}<div class="mb-1.5 border-b border-line pb-1">{line}</div>{:else}{$t('waiting_events')}{/each}
      </div>
      <button type="button" disabled={!logs.length} onclick={copyLogs} class="touch rounded-control bg-raised px-4 text-sm font-semibold" aria-live="polite">{logsCopied?$t('copied'):$t('copy_logs')}</button>
    {/if}
  </dialog>

  <Modal
    show={showResetModal}
    title={$t('reset_server_title')}
    message={$t('reset_server_msg')}
    confirmText={$t('reset_server_confirm')}
    onConfirm={confirmReset}
    onClose={() => (showResetModal = false)}
    isDestructive={true}
  />

  <Modal
    show={showWipeModal}
    title={$t('wipe_title')}
    message={$t('wipe_msg')}
    confirmText={wiping ? $t('wiping') : $t('wipe_confirm')}
    confirmDisabled={!wipeUnderstood || wiping}
    onConfirm={confirmWipe}
    onClose={() => { if (!wiping) showWipeModal = false; }}
    isDestructive={true}
  >
    <div class="flex flex-col gap-1">
      <label class="flex min-h-11 cursor-pointer items-start gap-3 py-1 text-sm">
        <input type="checkbox" bind:checked={wipeFiles} class="mt-0.5 size-5 shrink-0 accent-accent" />
        <span>
          {$t('wipe_files')}
          <span class="mt-0.5 block text-xs text-muted">{$t('wipe_files_hint')}</span>
        </span>
      </label>
      <label class="flex min-h-11 cursor-pointer items-start gap-3 py-1 text-sm">
        <input type="checkbox" bind:checked={wipeUnderstood} class="mt-0.5 size-5 shrink-0 accent-accent" />
        <span class="font-semibold">{$t('wipe_understand')}</span>
      </label>
    </div>
  </Modal>
</div>
