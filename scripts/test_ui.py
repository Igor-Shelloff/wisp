from pathlib import Path
import os
import re
import subprocess
import tempfile

DIST = Path(__file__).resolve().parents[1] / "frontend/dist"
MOCK = """
localStorage.setItem("locale", "en");
const results = [];
const calls = [];
const fixture = {peerId:'c:news',peerName:'Test Channel',online:true,isChannel:true,canPost:true,unread:1};
const post = {id:'post1',peerId:fixture.peerId,author:'member',authorName:'Test Member',
  text:'Sample post',timestamp:1770000000,requireAck:true};
const handlers = {
  GetStatus: () => ({configured:true,connected:true,id:'me',isAdmin:true}),
  GetConversations: () => [fixture,{peerId:'alice',peerName:'Поля',online:true,trust:'admin',fingerprint:'23fe'},
    {peerId:'bob',peerName:'Сёма',online:true,trust:'verified',fingerprint:'437f'},
    {peerId:'g:team',peerName:'Дизайн',isGroup:true,members:2,participants:['alice','bob']}],
  AttachmentPreview: () => 'data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==',
  GetAppSettings: () => ({}),
  GetLicenseNotices: () => 'Wisp Source Available License 1.0',
  GetRelayStatus: () => ({configured:true,addr:'test',https:''}),
  GetServerCreds: () => ({Host:'example.invalid',Port:'22',User:'test'}),
  ListDevices: () => [],
  CreateInvite: req => req.Request ? 'WISP-GRANT-1:reply' : 'WISP-INVITE-1:code',
  RequestWithInvitation: code => code === 'WISP-INVITE-1:code' ? 'WISP-REQUEST-1:sample' : '',
  NewDeviceRequest: () => 'WISP-REQUEST-1:direct',
  GetMessagesPage: () => ({messages:[{...post,id:'image',isFile:true,fileName:'photo.png',requireAck:false},...Array.from({length:12},(_,i)=>({...post,id:'txt'+i, requireAck:false})),post],more:false,firstUnread:'post1'}),
  ChatPreferences: () => ({pin:'',notifications:''}),
  SearchHistory: () => [],
};
window.go = {main:{App:new Proxy(handlers, {get(o,k) {
  return async (...args) => {calls.push([k,...args]); return o[k]?.(...args)};
}})}};
const subscriptions = new Map();
function emit(key, data) { for(const fn of subscriptions.get(key)||[]) fn(data); }
window.runtime = {EventsOnMultiple(key,fn) {
  if(!subscriptions.has(key))subscriptions.set(key,new Set());
  const set=subscriptions.get(key);
  set.add(fn);
  return ()=>set.delete(fn);
}};
window.addEventListener('error', e => results.push(e.message));
window.addEventListener('unhandledrejection', e => results.push(String(e.reason)));
"""
CHECK = """
const sleep = n => new Promise(resolve => setTimeout(resolve, n));
function ensure(ok, why) {if (!ok) throw Error(why)}
async function check() {
  await sleep(200);
  const el=sel=>document.querySelector(sel);
  ensure(el('.sky [data-peer="c:news"]') && el('.sky [data-peer="g:team"]'), 'rooms missing on map');
  const picker=el('aside select');
  ensure(picker && picker.options.length===6,'missing language picker');
  for(const lang of ['ru','de','es','fr','pt-BR','en']){
    picker.value=lang;
    picker.dispatchEvent(new Event('change',{bubbles:true}));
    await sleep(40);
    ensure(document.documentElement.lang===lang && localStorage.getItem('locale')===lang,'locale '+lang);
    ensure(calls.some(([k,v])=>k==='SetLanguage' && v===lang),'tray language '+lang);
  }
  const tabs=document.querySelectorAll('aside .segments button');
  tabs[1].click(); await sleep(40);
  for(const id of ['c:news','g:team','alice','bob'])
    ensure(document.querySelectorAll('[data-chat-list] [data-peer="'+id+'"]').length===1, 'duplicate or missing '+id);
  tabs[0].click(); await sleep(40);
  window.dispatchEvent(new KeyboardEvent('keydown', {code:'KeyK', ctrlKey:true}));
  await sleep(50);
  const files = document.querySelector('[role=dialog] input[type=checkbox]');
  ensure(files, 'search filters not found');
  files.click();
  await sleep(300);
  ensure(calls.some(([name,q,flag])=>name==='SearchHistory' && flag), 'files filter not applied');
  files.click();
  await sleep(60);
  document.querySelector('[role=combobox]').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));
  await sleep(100);
  ensure(document.querySelector('#msg-post1'), 'post missing');
  const sequence = calls.map(c=>c[0]);
  ensure(sequence.indexOf('MarkRead') > sequence.indexOf('GetMessagesPage'), 'read before load');
  const thread=el('[data-thread]');
  const y=thread.scrollTop, before=thread.scrollHeight;
  const more=el('#msg-post1 [aria-haspopup=menu]');
  more.click(); await sleep(70);
  const menu=el('[role=menu]:popover-open');
  ensure(menu,'menu not opened');
  const rect=menu.getBoundingClientRect();
  ensure(rect.bottom<=innerHeight && rect.top>=0 && rect.right<=innerWidth && rect.left>=0 && (rect.bottom<=more.getBoundingClientRect().top || rect.left>more.getBoundingClientRect().right || rect.right<more.getBoundingClientRect().left),'bad menu position '+[rect.top,rect.bottom,rect.right,more.getBoundingClientRect().top,y,thread.scrollTop,innerHeight,before,thread.scrollHeight,getComputedStyle(menu).position]);
  ensure(y===thread.scrollTop && before===thread.scrollHeight, 'opening menu scrolled the thread');
  menu.querySelector('[role=menuitemcheckbox]').click(); await sleep(50);
  ensure(calls.some(([name,id,v])=>name==='SetReaction'&&id==='post1'&&v==='🔥'),'no reaction');
  el('#msg-post1').dispatchEvent(new MouseEvent('contextmenu',{bubbles:true, cancelable:true,clientX:innerWidth-3,clientY:innerHeight-4}));
  await sleep(40);
  const popup=el('[role=menu]:popover-open');
  ensure(popup && popup.getBoundingClientRect().right<=innerWidth,'right-click menu clipped');
  popup.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true,cancelable:true}));
  await sleep(40);
  ensure(!el('[role=menu]')&&el('#msg-post1'),'escape closed chat or left menu open');
  el('#msg-image .photo').click(); await sleep(50);
  ensure(el('dialog[open] img')&&!calls.some(c=>c[0]==='ExportAttachment'),'image viewer');
  el('dialog[open] header button:last-child').click(); await sleep(40);
  const reads=()=>calls.filter(c=>c[0]==='MarkRead').length;
  const wasRead=reads();
  emit('window:visible',false);
  emit('message:received',{...post,id:'hidden'});
  await sleep(50);
  ensure(wasRead===reads(),'hidden read');
  emit('window:visible',true); await sleep(50);
  ensure(wasRead<reads(),'not read after restoring');
  const ack = Array.from(document.querySelectorAll('#msg-post1 button')).find(b=>/Ознакомился|Acknowledge/.test(b.textContent));
  ensure(ack, 'acknowledge button missing');
  ack.click();
  await sleep(50);
  ensure(calls.some(([name,id])=>name==='AcknowledgeNotice' && id==='post1'), 'acknowledgement missing');
  const prefs = document.querySelector('option[value=mute]')?.parentElement;
  ensure(prefs,'notification options missing');
  prefs.value='mentions';
  prefs.dispatchEvent(new Event('change', {bubbles:true}));
  await sleep(50);
  ensure(calls.some(([name,peer,mode])=>name==='SaveChatPreferences' && mode==='mentions'), 'mute settings not saved');
  const input = (id, value) => {
    const field = document.getElementById(id);
    ensure(field, 'field missing ' + id);
    field.value = value;
    field.dispatchEvent(new Event('input',{bubbles:true}));
  };
  const button = selector => {
    const b = document.querySelector(selector);
    ensure(b, 'missing ' + selector);
    b.click();
  };
  const settings = Array.from(document.querySelectorAll('button')).find(b => /^(Настройки|Settings)$/.test(b.textContent.trim()));
  ensure(settings,'settings missing');
  settings.click();
  await sleep(60);
  ensure(!el('[role=log]'),'log starts enabled');
  button('#tab-app'); await sleep(50);
  button('[data-notices] summary'); await sleep(70);
  ensure(el('[data-notices] textarea')?.value.includes('Wisp Source Available License'), 'license missing');
  button('#tab-alerts'); await sleep(50);
  button('#panel-alerts button:not([role=switch])'); await sleep(50);
  ensure(calls.some(c=>c[0]==='TestNotification'),'notification test unavailable');
  button('#tab-deploy'); await sleep(50);
  button('#panel-deploy section > button:last-child'); await sleep(50);
  ensure(el('dialog[open] [role=switch]')?.getAttribute('aria-checked')==='false','log not optional');
  button('dialog[open] [role=switch]'); await sleep(50);
  emit('log:line','test event'); await sleep(50);
  ensure(el('[role=log]')?.textContent.includes('test event'),'log missing');
  button('dialog[open] [role=switch]'); await sleep(50);
  ensure(!el('[role=log]'),'log remained');
  el('dialog[open]').close();
  button('#tab-invite');
  await sleep(50);
  button('#invite-submit');
  await sleep(50);
  const code=document.querySelector('#inv-token')?.value;
  ensure(code==='WISP-INVITE-1:code','no invitation without device request');
  button('#tab-token');
  await sleep(50);
  input('tok-input',code);
  await sleep(50);
  button('#panel-token [type=submit]');
  await sleep(50);
  const request = document.querySelector('#my-request')?.value;
  ensure(request==='WISP-REQUEST-1:sample', 'request was not created');
  ensure(!calls.some(([name])=>name==='ApplyToken' || name==='Connect'),'invitation gave access before approval');
  button('#tab-invite');
  await sleep(50);
  input('device-request',request);
  await sleep(50);
  input('inv-name','Test');
  input('inv-pass','fixture');
  await sleep(50);
  button('#invite-submit');
  await sleep(50);
  ensure(document.querySelector('#inv-token')?.value==='WISP-GRANT-1:reply', 'grant missing');
  ensure(calls.filter(([name])=>name==='CreateInvite').length===2,'duplicate approval');
  emit('notification:open','bob'); await sleep(70);
  ensure(el('main h2')?.textContent.includes('Сёма'),'notification did not route to chat');
  const normal=handlers.GetConversations();
  handlers.GetConversations=()=>normal.concat(Array.from({length:15},(_,i)=>({...normal[1],peerId:'user'+i,peerName:'Test '+i})));
  emit('peers:updated',[]); await sleep(60);
  ensure(el('.sky') && el('.map-tools button'),'map lost when busy');
  const pages=Array.from(document.querySelectorAll('.map-tools button'));
  const all=new Set();
  for(let i=0;i<5;i++){
    for(const node of document.querySelectorAll('.sky [data-peer]')){
      const r=node.getBoundingClientRect();
      ensure(r.left>=0 && r.right<=el('aside').getBoundingClientRect().right,'map node clipped');
      all.add(node.dataset.peer);
    }
    if(pages[1].disabled) break;
    pages[1].click(); await sleep(40);
  }
  ensure(all.size===19,'unreachable nodes '+all.size);
}
check().catch(e=>results.push(String(e))).finally(()=>{
  document.body.dataset.smoke = results.join(' / ') || 'PASS';
});
"""


def main():
    edge = Path(os.environ["ProgramFiles(x86)"]) / "Microsoft/Edge/Application/msedge.exe"
    code = next((DIST / "assets").glob("index-*.js")).read_text(encoding="utf-8")
    styles = next((DIST / "assets").glob("index-*.css")).read_text(encoding="utf-8")
    page = '<!doctype html><meta charset="utf-8"><style>' + styles + '</style><div id="app"></div><script>' + MOCK + '</script>'
    page += '<script type="module">' + code.replace("</script", "<\\/script") + '</script><script>' + CHECK + '</script>'
    with tempfile.TemporaryDirectory() as tmp:
        doc = Path(tmp) / "smoke.html"
        doc.write_text(page, encoding="utf-8")
        for size in ("900,600", "1190,790", "1920,1080"):
            run = subprocess.run([edge, "--headless", "--no-first-run", "--disable-background-networking",
                                  "--disable-sync", "--disable-extensions", "--disable-gpu",
                                  "--user-data-dir=" + str(Path(tmp) / "profile"),
                                  "--window-size=" + size, "--virtual-time-budget=5100", "--dump-dom", doc.as_uri()],
                                 capture_output=True, timeout=40, check=True)
            result = re.search('data-smoke="([^"]*)"', run.stdout.decode("utf-8", "replace"))
            if not result or result[1] != "PASS":
                raise RuntimeError(result[1] if result else "Edge returned no smoke-test result")
            print(size, "PASS - map, list, overlay, image, reactions, notifications, logs, search, unread, acknowledgement, notification preferences, invite, request, grant")


if __name__ == "__main__":
    main()
