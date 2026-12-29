// Codex NAS 1.3 — Vue runtime adaptation of the dsh navigation and views.
// Original layout: shuangji66/dsh, Apache-2.0. See app/licenses/dsh-NOTICE.txt.
// Only trusted, bundled symbols contain markup. All server values use Vue text nodes.
(() => {
  'use strict';
  const {createApp, h, ref, computed, watch, nextTick, onMounted, onBeforeUnmount} = Vue;
  const base = '/app/codex-nas';
  const pages = [
    ['overview','overview','概览','Overview'],['chat','chat','对话','Chat'],['settings','settings','设置','Settings'],
    ['directory','folder','目录','Directories'],['plugins','plugin','插件','Plugins'],
    ['terminal','terminal','终端','Terminal'],['logs','logs','日志','Logs']
  ];
  const icon = key => h('span',{class:'icon','aria-hidden':'true',innerHTML:consoleArt[key]});
  const box = (cls,children,props={}) => h('div',{class:cls,...props},children);
  const title = s => h('h2',s);
  const sub = s => h('p',{class:'muted'},s);
  const mono = s => h('span',{class:'mono'},s);
  const group = (...items) => box('actions',items);
  const chip = (s,cls='') => h('span',{class:'chip '+cls},s);
  const btn = (label,fn,cls='',disabled=false,attrs={}) => h('button',{type:'button',class:'btn '+cls,onClick:fn,disabled,...attrs},label);
  const card = (...children) => h('section',{class:'card lift'},children);
  const row = (label,content) => box('row',[h('span',{class:'label'},label),content]);
  const pair = (label,desc,side) => box('pair',[box('pair-text',[title(label),sub(desc)]),side]);
  const cycle = (current,options) => options[(options.indexOf(current)+1)%options.length];
  const read = (k,def) => {try{return localStorage.getItem('codex-nas:'+k)??def;}catch{return def;}};
  const save = (k,v) => {try{localStorage.setItem('codex-nas:'+k,String(v));}catch{ /* Session-only preference. */ }};
  const stored = (k,options) => options.find(x=>x===read(k,'')) || options[0];
  const themes=['system','light','dark'], languages=['auto','zh','en'];
  const initial = new URL(location.href).searchParams.get('view');
  createApp({setup(){
    const page=ref(pages.some(p=>p[0]===initial)?initial:'overview');
    const info=ref(null), fault=ref(''), busy=ref(false), notice=ref(null), modal=ref('');
    const fold=ref(read('collapsed','false')==='true'), theme=ref(stored('theme',themes)), lang=ref(stored('lang',languages));
    const font=ref(stored('font',['13','12','14','15','16','18'])), blink=ref(read('blink','true')==='true');
    const darkMedia=matchMedia('(prefers-color-scheme: dark)'), prefersDark=ref(darkMedia.matches);
    const dark=computed(()=>theme.value==='dark'||(theme.value==='system'&&prefersDark.value));
    const en=computed(()=>lang.value==='en'||(lang.value==='auto'&&!/^zh/i.test(navigator.language)));
    const t=(zh,english)=>en.value?english:zh;
    const label=p=>t(p[2],p[3]);
    const selected=ref('default'), newName=ref(''), main=ref(), dialog=ref(), draft=ref({});
    const plugins=ref([]), loadingPlugins=ref(false), pluginError=ref(''), filter=ref('all'), query=ref('');
    const logs=ref([]), follow=ref(true), logEl=ref();
    const session=computed(()=>info.value?.session), active=computed(()=>!!session.value?.active);
    const installed=computed(()=>!!info.value?.installed);
    const termEl=ref(), link=ref('offline'), keyPage=ref(0), mods=ref({Ctrl:false,Alt:false,Shift:false});
    const attachedID=ref(''), pasteText=ref(''), timer=ref(0);
    let sock,term,fit,observer,loop,toastTimer,serial=0,pluginSerial=0,stamp=0,activeUID='',modalTarget='';
    const workspaces=()=>info.value?.workspaces || [];
    const idle=()=>t('未启动','Stopped');
    const modeName=mode=>({codex:'Codex CLI',login:t('设备登录','Device login'),logout:t('退出登录','Sign out')})[mode]||'Codex CLI';
    const nameTheme=key=>({light:t('浅色','Light'),dark:t('深色','Dark'),system:t('跟随系统','System')})[key];
    const nameLang=key=>({auto:t('自动','Auto'),zh:'中文',en:'English'})[key];
    const noticeFor=(text,error=false)=>{
      clearTimeout(toastTimer); notice.value={text,error};
      toastTimer=setTimeout(()=>notice.value=null,error?6000:3000);
    };
    async function api(path,method='GET',body={}){
      const ctrl=new AbortController(), timeout=setTimeout(()=>ctrl.abort(),15000);
      try {
        const options={method,mode:'same-origin',credentials:'same-origin',cache:'no-store',redirect:'error',signal:ctrl.signal};
        const site=location.origin;
        if(method!=='GET'){
          // fnOS may drop custom request headers. The proof stays in memory
          // and is returned only in the JSON body, never a URL or localStorage.
          if(!info.value?.csrf) throw Error(t('[FN-PAGE] 请从飞牛桌面重新打开控制台。','[FN-PAGE] Reopen the console from fnOS.'));
          options.headers={'Content-Type':'application/json'};
          options.body=JSON.stringify({site,csrf:info.value.csrf,data:body});
        }
        const query=path==='state'?'?site='+encodeURIComponent(site):'';
        const res=await fetch(base+'/api/'+path+query,options);
        let data;
        try{data=await res.json();}catch{throw Error(t('请重新登录飞牛后打开控制台。','Sign in to fnOS again.'));}
        if(!res.ok)throw Error(data.error||'HTTP '+res.status);
        return data;
      } finally {clearTimeout(timeout);}
    }
    async function act(fn){
      if(busy.value)return;
      busy.value=true;
      try{ await fn(); } catch(e){noticeFor(e.message,true);}
      finally {busy.value=false;await refresh();}
    }
    let pendingState=0;
    async function refresh(){
      const id=++serial; pendingState=id;
      try {
        const data=await api('state');
        if(id!==serial)return;
        if(!data.csrf)throw Error(t('[FN-PAGE] 未收到页面校验码，请刷新控制台并确认网关保留查询参数。','[FN-PAGE] Refresh the console and check that the gateway preserves query parameters.'));
        const first=!info.value, switched=activeUID!==data.uid;
        if(switched&&!first){closeModal();query.value='';filter.value='all';}
        const finished=info.value?.installing && !data.installing;
        if(switched){
          disposeTerminal(); plugins.value=[]; logs.value=[]; ++pluginSerial;loadingPlugins.value=false;
          activeUID=data.uid; selected.value=read('workspace:'+activeUID,'default');
        }
        if(!data.workspaces.includes(selected.value))selectSpace('default');
        if(attachedID.value && data.session?.id!==attachedID.value)disposeTerminal();
        info.value=data; stamp=Date.now(); timer.value=stamp; fault.value='';
        if(finished)noticeFor(data.installed?t('Codex 安装完成','Codex installed'):data.installError||t('安装失败','Install failed'),!data.installed);
        if(first && page.value==='terminal' && data.session?.active)attach(data.session.id);
        if((first||switched||finished) && page.value==='plugins' && data.installed)loadPlugins();
        if(page.value==='logs')await loadLogs(id);
      } catch(e){if(id===serial)fault.value=e.message;}
      finally {if(pendingState===id)pendingState=0;}
    }
    async function loadLogs(id){
      try {
        const data=await api('logs');
        if(id!==serial||page.value!=='logs')return;
        if(logs.value.join('\n')===data.lines.join('\n'))return;
        logs.value=data.lines;
        if(follow.value)scrollEnd();
      }catch(e){if(id===serial)fault.value=e.message;}
    }
    async function loadPlugins(){
      if(loadingPlugins.value||!installed.value)return;
      const id=++pluginSerial; loadingPlugins.value=true; pluginError.value='';
      try{const data=await api('plugins');if(id===pluginSerial)plugins.value=data.plugins||[];}
      catch(e){if(id===pluginSerial)pluginError.value=e.message;}
      finally{if(id===pluginSerial)loadingPlugins.value=false;}
    }
    const scrollEnd=()=>nextTick(()=>{if(logEl.value)logEl.value.scrollTop=logEl.value.scrollHeight;});
    const selectSpace=name=>{selected.value=name;save('workspace:'+activeUID,name);};
    function addSpace(){
      const name=newName.value.trim();
      if(!/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/.test(name)){noticeFor(t('目录名称格式不正确','Invalid directory name'),true);return;}
      act(async()=>{
        const result=await api('workspaces','POST',{name});
        info.value.workspaces=[...new Set([...workspaces(),result.name])];selectSpace(result.name);studio.newChat();
        closeModal(); noticeFor(t('已选择目录 ','Selected ')+result.name);
      });
    }
    function navigate(key){
      if(page.value===key)return;
      closeModal(); page.value=key; if(main.value)main.value.scrollTop=0;
      if(key==='plugins')loadPlugins();
      if(key==='logs'){follow.value=true;scrollEnd();}
      if(key==='settings')resetSettings();
      if(key==='terminal'){
        if(session.value?.active && !attachedID.value)attach(session.value.id);
        else nextTick(redraw);
      }
      refresh();
    }
    function openModal(name){
      newName.value='';pasteText.value='';notice.value=null;modalTarget=session.value?.id||'';
      modal.value=name;
      nextTick(()=>{const el=dialog.value;if(!el)return; if(!el.open)el.showModal();el.querySelector('input,textarea')?.focus();});
    }
    function closeModal(){dialog.value?.close();modal.value='';pasteText.value='';}
    function install(){
      act(async()=>{await api('install','POST');closeModal();noticeFor(t('下载已开始，可在概览查看安装状态。','Download started. Check Overview for status.'));});
    }
    async function launch(mode,workspace=selected.value){
      const result=await api('session','POST',{mode,workspace,profileId:mode==='codex'?(info.value?.models?.active||''):''});
      ++serial;info.value.session=result;stamp=Date.now();
      if(page.value!=='terminal'){page.value='terminal';if(main.value)main.value.scrollTop=0;}
      await attach(result.id);
    }
    function start(mode='codex'){
      if(!installed.value)return openModal('runtime');
      act(()=>launch(mode));
    }
    function stopOrRestart(restart){
      const prev=session.value;
      if(!prev?.active||modalTarget!==prev.id){closeModal();return;}
      closeModal();
      act(async()=>{
        const result=await api('session','DELETE',{id:prev.id});
        if(result.active)throw Error(t('会话仍在运行','Session is still running'));
        if(restart)await launch(prev.mode,prev.workspace);
        else noticeFor(t('已停止会话','Session stopped'));
      });
    }
    function resetSettings(){draft.value={theme:theme.value,lang:lang.value,font:font.value,blink:String(blink.value),space:selected.value};}
    function persist(){
      const d=draft.value;
      theme.value=d.theme;lang.value=d.lang;font.value=d.font;blink.value=d.blink==='true';
      if(workspaces().includes(d.space)&&selected.value!==d.space){selectSpace(d.space);studio.newChat();}
      save('font',font.value);save('blink',blink.value);noticeFor(t('设置已保存到当前浏览器','Settings saved in this browser'));
    }
    function exportLog(){
      const url=URL.createObjectURL(new Blob([logs.value.join('\n')+'\n'],{type:'text/plain;charset=utf-8'}));
      const a=document.createElement('a');a.href=url;a.download='codex-nas.log';a.click();setTimeout(()=>URL.revokeObjectURL(url),60000);
    }
    const send=payload=>{if(sock && sock.readyState===WebSocket.OPEN)sock.send(JSON.stringify(payload));};
    function redraw(){
      if(!fit||page.value!=='terminal'||!termEl.value?.clientWidth)return;
      fit.fit(); if(link.value==='online')send({type:'resize',cols:term.cols,rows:term.rows});
    }
    function disposeTerminal(){
      stopRepeat();const old=sock; sock=null;old?.close();observer?.disconnect();
      term?.dispose();term=null;fit=null;attachedID.value='';link.value='offline';
      mods.value={Ctrl:false,Alt:false,Shift:false};
    }
    function sendInput(data){
      if(link.value!=='online')return;
      const m=mods.value;
      if(m.Ctrl && /^[a-zA-Z@\[\\\]^_]$/.test(data))data=String.fromCharCode(data.toUpperCase().charCodeAt(0)&31);
      if(m.Alt)data='\x1b'+data;
      m.Ctrl=m.Alt=false;
      for(let i=0;i<data.length;){
        let end=Math.min(data.length,i+3500);
        if(end<data.length && /[\uD800-\uDBFF]/.test(data[end-1]))end--;
        send({type:'input',data:data.slice(i,end)}); i=end;
      }
    }
    async function attach(id){
      if(!id)return;
      disposeTerminal();attachedID.value=id;link.value='pending';await nextTick();
      if(!termEl.value||attachedID.value!==id)return;
      term=new Terminal({fontSize:+font.value,cursorBlink:blink.value,scrollback:4000,
        fontFamily:"ui-monospace, SFMono-Regular, Menlo, Consolas, 'Cascadia Mono', 'PingFang SC', 'Microsoft YaHei', monospace",
        theme:dark.value?consoleArt.DARK:consoleArt.LIGHT,linkHandler:{activate:()=>{}}});
      fit=new FitAddon.FitAddon();term.loadAddon(fit);term.open(termEl.value);
      observer=new ResizeObserver(redraw);observer.observe(termEl.value);redraw();
      const scheme=location.protocol==='https:'?'wss:':'ws:';
      const w=new WebSocket(scheme+'//'+location.host+base+'/ws?id='+encodeURIComponent(id)+'&site='+encodeURIComponent(location.origin));
      sock=w;w.binaryType='arraybuffer';term.onData(sendInput);
      w.onopen=()=>{if(sock===w)send({type:'authorize',csrf:info.value?.csrf});};
      w.onmessage=e=>{
        if(sock!==w)return;
        if(link.value==='pending'){
          if(e.data!=='{"type":"ready"}'){w.close();return;}
          link.value='online';redraw();
          if(page.value==='terminal'&&!matchMedia('(pointer: coarse)').matches)term.focus();
          return;
        }
        if(e.data instanceof ArrayBuffer)term.write(new Uint8Array(e.data));
      };
      w.onerror=()=>{if(sock===w)noticeFor(t('终端连接失败，请检查网关 WebSocket。','Terminal connection failed. Check the WebSocket gateway.'),true);};
      w.onclose=e=>{if(sock===w){
        if(e.code===1008)noticeFor(t('[FN-PAGE] 终端校验已失效，请刷新后重连。','[FN-PAGE] Refresh and reconnect.'),true);
        link.value='offline';refresh();
      }};
    }
    function insert(text){
      const id=modalTarget;closeModal();
      if(id===attachedID.value&&link.value==='online'&&text){term.paste(text);term.focus();}
    }
    function paste(){
      openModal('paste');
      // Paste manually into the confirmation field. Never read the system clipboard automatically.
    }
    let touchY,hold,repeatKey;
    function dragStart(e){touchY=e.touches[0]?.clientY;}
    function dragMove(e){
      if(!term||touchY==null||e.touches.length!==1)return;
      const delta=e.touches[0].clientY-touchY, lines=Math.trunc(delta/(+font.value+2));
      if(lines){term.scrollLines(-lines);touchY=e.touches[0].clientY;}
      if(e.cancelable)e.preventDefault();
    }
    const sequences={'ESC':'\x1b',Tab:'\t',Insert:'\x1b[2~','←':'\x1b[D','↑':'\x1b[A','→':'\x1b[C','↓':'\x1b[B',HM:'\x1b[H',ED:'\x1b[F',PU:'\x1b[5~',PD:'\x1b[6~'};
    const shifted={'.':'<',',':'>','/':'?',';':':','"':"'",'[':'{',']':'}','\\':'|','-':'_','=':'+','`':'~','←':'HM','→':'ED','↑':'PU','↓':'PD'};
    function stopRepeat(){clearTimeout(hold);clearInterval(repeatKey);}
    function softKey(k){
      const m=mods.value, v=m.Shift&&shifted[k]||k;
      const press=()=>{if(Object.hasOwn(m,k))m[k]=!m[k];else sendInput(sequences[v]||v);};
      return h('button',{key:k,type:'button',class:[m[k]?'held':v!==k?'upper':''],disabled:link.value!=='online',
        onPointerdown:e=>{e.preventDefault();stopRepeat();press();if('←↑↓→'.includes(k)){
          e.currentTarget.setPointerCapture?.(e.pointerId);hold=setTimeout(()=>repeatKey=setInterval(press,100),370);}},
        onClick:e=>{if(e.detail===0)press();},onPointerup:stopRepeat,onPointercancel:stopRepeat,onLostpointercapture:stopRepeat},v);
    }
    function keypad(){
      const pane=(id,a,b)=>box('keypane'+(keyPage.value===id?' visible':''),[box('keyrow',a.map(softKey)),box('keyrow',b.map(softKey))]);
      const arrow=()=>h('button',{class:'key-arrow',type:'button','aria-label':t('切换按键','Switch keys'),onPointerdown:e=>e.preventDefault(),onClick:()=>keyPage.value=1-keyPage.value},keyPage.value?'‹':'›');
      return box('keypad',[keyPage.value===1?arrow():null,
        pane(0,['ESC','↑','Tab','Ctrl','Alt','Shift','Insert'],['←','↓','→','/','-','=','"','.']),
        pane(1,[...'!@#$%^&*'],[',',';','[',']','\\','`','(',')']),keyPage.value===0?arrow():null]);
    }
    function visibleViewport(){
      const v=window.visualViewport,root=document.documentElement;
      const kb=v && v.scale<=1.05 && (innerHeight-v.height>95 || (document.activeElement?.matches('input,textarea') && innerHeight<450 && innerWidth<768));
      root.toggleAttribute('data-kb',!!kb);
      root.style.setProperty('--vh',kb?v.height+'px':'100dvh');
      root.style.setProperty('--offset',kb?v.offsetTop+'px':'0px');
    }
    function syncTheme(){prefersDark.value=darkMedia.matches;}
    function restore(){if(!document.hidden){refresh();visibleViewport();}}
    watch([theme,dark,lang,font,blink],()=>{
      const root=document.documentElement;
      root.classList.toggle('dark',dark.value);root.lang=en.value?'en':'zh-CN';
      document.querySelector('meta[name=theme-color]')?.setAttribute('content',dark.value?'#0b0b0f':'#fafafa');
      save('theme',theme.value);save('lang',lang.value);
      if(term){term.options.theme=dark.value?consoleArt.DARK:consoleArt.LIGHT;term.options.fontSize=+font.value;term.options.cursorBlink=blink.value;nextTick(redraw);}
    },{immediate:true});
    watch([page,en],()=>{
      document.title=label(pages.find(p=>p[0]===page.value));
      try{const url=new URL(location.href);if(/^https?:$/.test(url.protocol)&&url.searchParams.get('view')!==page.value){url.searchParams.set('view',page.value);history.replaceState(null,'',url);}}catch{}
      stopRepeat();nextTick(visibleViewport);
    },{immediate:true});
    watch(fold,v=>save('collapsed',v));
    watch(selected,value=>{if(page.value==='settings')draft.value.space=value;});
    onMounted(()=>{
      resetSettings();refresh();visibleViewport();
      loop=setInterval(()=>{if(document.hidden)return;timer.value=Date.now();if(timer.value-stamp>=2850&&!pendingState&&!busy.value)refresh();},1000);
      darkMedia.addEventListener('change',syncTheme);
      document.addEventListener('visibilitychange',restore);
      for(const ev of ['resize','scroll'])window.visualViewport?.addEventListener(ev,visibleViewport);
    });
    onBeforeUnmount(()=>{
      clearInterval(loop);clearTimeout(toastTimer);disposeTerminal();stopRepeat();
      darkMedia.removeEventListener('change',syncTheme);document.removeEventListener('visibilitychange',restore);
      for(const ev of ['resize','scroll'])window.visualViewport?.removeEventListener(ev,visibleViewport);
    });
    function nav(mobile){
      return h('nav',{class:mobile?'bottom-nav':'rail-nav','aria-label':t('主导航','Navigation')},pages.map(p=>{
        const chosen=page.value===p[0];
        return h('button',{type:'button',key:p[0],title:label(p),'aria-label':label(p),'aria-current':chosen?'page':null,
          onClick:()=>navigate(p[0])},[icon(p[1]),h('span',{class:'caption'},label(p))]);
      }));
    }
    function sidebar(){
      const tip=fold.value?t('展开侧栏','Expand sidebar'):t('收起侧栏','Collapse sidebar');
      const toggle=()=>fold.value=!fold.value;
      const pref=(art,txt,fn)=>h('button',{type:'button',title:txt,'aria-label':txt,onClick:fn},[icon(art),h('span',{class:'caption'},txt)]);
      return h('aside',[
        box('brand-row',[h('button',{type:'button',class:'brand',title:tip,'aria-label':tip,onClick:toggle},[
          box('mark',[icon('terminal')]),h('span',{class:'caption'},'Codex NAS')]),
          fold.value?null:h('button',{type:'button',class:'collapse',title:tip,onClick:toggle,'aria-label':tip},icon('chevronLeft'))]),
        nav(false),box('rail-footer',[
          pref(({system:'monitor',light:'sun',dark:'moon'})[theme.value],nameTheme(theme.value),()=>{theme.value=cycle(theme.value,themes);draft.value.theme=theme.value;}),
          pref('globe',nameLang(lang.value)+(lang.value==='auto'?' · '+t('中文','EN'):''),()=>{lang.value=cycle(lang.value,languages);draft.value.lang=lang.value;})])
      ]);
    }
    function header(key,actions){
      const p=pages.find(n=>n[0]===key);
      return box('top-wrap',[h('header',{class:'card bar'},[h('h1',[icon(p[1]),label(p)]),group(...actions)])]);
    }
    function uptime(n){
      if(!Number.isFinite(n))return '—';
      const s=Math.max(0,Math.floor(n+(timer.value-stamp)/1000));
      const units=[[86400,t('天','d')],[3600,t('时','h')],[60,t('分','m')],[1,t('秒','s')]];
      const pos=units.findIndex(([unit])=>s>=unit || unit===1);
      return units.slice(pos,pos+2).map(([unit,tag],i)=>Math.floor((i?s%units[pos][0]:s)/unit)+tag).join(' ');
    }
    const tiny=(s,fn,disabled=false,style='')=>btn(s,fn,'mini '+style,disabled);
    function runButton(){
      return btn(t('启动终端','Start CLI'),()=>start(),'start',busy.value||!installed.value);
    }
    function installButton(){return btn(info.value?.installing?t('下载中…','Downloading…'):t('安装官方 Codex','Install Codex'),install,'primary',!info.value||info.value.installing||busy.value);}
    const openTerminal=()=>navigate('terminal');
    function metric(key,value,low,high,fmt){
      const valid=Number.isFinite(value);
      const tone=!valid||low==null?'':value<low?' good':value<high?' warn':' bad';
      return box('metric',[box('metric-key',key),box('mono metric-val'+tone,valid?fmt(value):'—')]);
    }
    const models=createModelSettings({api,page,info,t,box,btn,tiny,sub,group,chip,mono,icon,noticeFor,refresh});
    const studio=createCodexStudio({api,info,page,t,icon,box,btn,tiny,header,group,sub,chip,mono,noticeFor,selected,selectSpace,workspaces,navigate,refresh,start,openModal,installed,active,busy});
    function overview(){
      const s=info.value, x=active.value?session.value:null, auth=!!s?.hasAuthFile;
      const req=!installed.value, wait=s?.installing, idleStatus=req?(wait?t('安装中','Installing'):t('未安装','Not installed')):idle();
      const badge=x?chip(x.mode==='codex'?t('运行中','Running'):modeName(x.mode),'success'):chip(s?idleStatus:'—');
      const actions=x?[btn(t('停止','Stop'),()=>openModal('stop'),'danger',busy.value),
        x.mode==='codex'?btn(t('重启','Restart'),()=>openModal('restart'),'warning',busy.value):btn(t('查看终端','Terminal'),openTerminal)]:[runButton()];
      const version=(label,v,action)=>row(label,group(btn(v,action,'text version'),btn(icon('refresh'),()=>act(async()=>{await refresh();if(!fault.value)noticeFor(t('已刷新本机状态','Local status refreshed'));}),'symbol',busy.value,{'aria-label':t('刷新本机状态','Refresh local status'),title:t('刷新本机状态','Refresh local status')})));
      const account=x&&x.mode==='login'?tiny(t('查看验证码','View code'),openTerminal):auth?tiny(t('退出登录','Sign out'),()=>openModal('logout'),req||!!x||busy.value,'danger'):tiny(t('设备登录','Sign in'),()=>start('login'),req||!!x||busy.value);
      return [header('overview',[tiny(t('打开对话','Chat'),()=>navigate('chat'),false,'primary'),h('a',{class:'btn mini',target:'_blank',rel:'noopener noreferrer',href:base+'?view=chat'},t('标签页进入','Open in tab'))]),
        box('grid two fade',[
          card(pair('OpenAI Codex',t('终端进程与资源占用','CLI terminal and resource usage'),badge),
            box('metrics',[
              metric(t('CPU 使用率','CPU usage'),x?.cpuPercent,20,50,v=>v.toFixed(1)+'%'),
              metric(t('内存占用','Memory'),x?.memoryMB,500,1000,v=>Math.round(v*10)/10+' MB'),
              metric(t('进程 PID','Process PID'),x?.pid,null,null,String),
              metric(t('运行时间','Uptime'),x?.uptimeSeconds,null,null,uptime)
            ]),box('run-actions',actions)),
          card(pair(t('部署版本','Deployed versions'),t('点击版本号查看详情','Click a version for details')),
            box('rows',[
              version(t('Codex 服务版本','Codex CLI'),s?(req?idleStatus:s.release):'—',()=>openModal('runtime')),
              version(t('控制台版本','Console'),s?.version||'—',()=>openModal('about')),
              row(t('当前模型','Current model'),btn(models.current.value?.model||t('Codex 默认','Codex default'),()=>navigate('settings'),'text version model-link'))
            ]),s?.installError?h('p',{class:'bad small'},s.installError):null,
            wait?box('progress',box('indeterminate',''),{role:'progressbar','aria-label':t('安装中','Installing')}):null,
            box('version-action',[req?installButton():group(tiny(t('进入终端','Terminal'),openTerminal),tiny(t('网页对话','Web chat'),()=>navigate('chat'),false,'primary'))])),
          models.current.value?card(pair(t('第三方模型','Custom provider'),t('仅用于当前管理员的 Codex','For the current administrator'),tiny(t('管理','Manage'),()=>navigate('settings'))),box('account',[box('avatar',[icon('globe')]),box('account-text',[h('strong',models.current.value.name),sub(models.current.value.baseUrl),sub(t('已启用 · 无需设备登录','Enabled · No device login required'))])])):card(pair(t('OpenAI 账号','OpenAI account'),t('使用设备验证码登录 Codex','Sign in to Codex with a device code'),account),
            box('account',[box('avatar',[icon('user')]),box('account-text',[
              h('strong',auth?t('已保存登录配置','Login configuration saved'):t('未检测到登录配置','No saved login')),
              sub(auth?t('实际登录状态以 Codex 为准。','Check your active login in Codex.'):req?t('请先安装 Codex 运行时。','Install the runtime to sign in.'):x?t('请先结束当前会话。','End the current session first.'):t('登录时请勿分享验证码。','Keep your device code private.'))])])),
          card(pair(t('登录列表','Sign-in list'),t('仅显示当前管理员的网关访问和终端状态','Gateway and terminal for the current administrator')),
            box('gateway',[group(chip(t('网关访问','Gateway'),'tint'),h('strong',s?.username||('UID '+(s?.uid??'—')))),
              box('gw-line',[t('工作目录：','Directory: '),btn(x?.workspace||selected.value,()=>navigate('directory'),'text version')]),
              box('gw-line',[t('终端状态：','Terminal: '),h('span',x?(x.connected?t('已连接','Connected'):t('等待连接','Detached')):idle())])]))
        ])];
    }
    function field(key,txt,items,describe=x=>x){
      return h('label',{class:'field'},[h('span',txt),h('select',{value:draft.value[key],onChange:e=>draft.value[key]=e.target.value},items.map(k=>h('option',{value:k},describe(k))))]);
    }
    function settings(){
      const block=(name,...items)=>card(h('h2',{class:'divider'},name),...items);
      return [header('settings',[tiny(t('关于','About'),()=>openModal('about')),tiny(t('保存偏好','Save preferences'),persist,!info.value)]),models.settings(),
        box('grid two fade',[
          block(t('控制台','Console'),field('theme',t('外观主题','Theme'),themes,nameTheme),field('lang',t('界面语言','Language'),languages,nameLang)),
          block(t('终端','Terminal'),field('font',t('字体大小','Font size'),['12','13','14','15','16','18'],x=>x+' px'),field('blink',t('光标闪烁','Blink cursor'),['true','false'],v=>v==='true'?t('开启','On'):t('关闭','Off'))),
          block(t('工作区','Workspace'),field('space',t('默认工作目录','Default directory'),workspaces()),group(tiny(t('添加 NAS 路径','Add NAS folder'),()=>navigate('directory'))),sub(t('默认目录保存在本浏览器，仅用于新对话和下次启动的终端。','Your local default applies to new chats and new terminals.'))),
          block(t('运行环境','Runtime'),box('rows',[row(t('访问方式','Access'),t('飞牛统一网关','fnOS gateway')),row(t('终端沙箱','Terminal sandbox'),mono('workspace-write')),row(t('对话默认沙箱','Default chat sandbox'),mono('read-only')),row(t('审批策略','Approvals'),mono('on-request')),row(t('下载源','Source'),mono('registry.npmjs.org'))]))
        ])];
    }
    function pluginPage(){
      const list=plugins.value.filter(x=>(filter.value==='all'||(filter.value==='on'?x.enabled===true:x.enabled===false))&&[x.name,x.marketplace].join(' ').toLowerCase().includes(query.value.trim().toLowerCase()));
      const controls=[tiny(t('刷新','Refresh'),loadPlugins,loadingPlugins.value||!installed.value)];
      const noData=(!installed.value||loadingPlugins.value||pluginError.value);
      const message=!installed.value?t('请先安装 Codex，再查看已安装的插件。','Install Codex to see installed plugins.'):loadingPlugins.value?t('正在读取插件…','Reading plugins…'):pluginError.value||(!plugins.value.length?t('暂无已安装的插件','No installed plugins'):t('没有匹配的插件','No matching plugins'));
      return [header('plugins',controls),
        !noData&&plugins.value.length?box('filterbar',[group(...[['all',t('全部','All')],['on',t('已启用','Enabled')],['off',t('已停用','Disabled')]].map(([key,name])=>{
          const count=key==='all'?plugins.value.length:plugins.value.filter(p=>p.enabled===(key==='on')).length;
          return (count||filter.value===key)?btn(name+' '+count,()=>filter.value=key,'filter'+(filter.value===key?' chosen':'')):null;
        })),box('search',[icon('search'),h('input',{type:'search',value:query.value,onInput:e=>query.value=e.target.value,placeholder:t('搜索插件','Search plugins')})])]):null,
        noData||!list.length?box('card empty',[icon('plugin'),h('p',message),!installed.value?tiny(t('部署版本','Runtime'),()=>openModal('runtime')):null]):
          box('grid fade',list.map(x=>card(pair(x.name||t('未命名','Untitled'),x.marketplace||'Codex',x.enabled==null?null:chip(x.enabled?t('已启用','Enabled'):t('已停用','Disabled'),x.enabled?'success':'')),mono(x.version||'—')))),
        sub(t('只读列表。插件的安装与管理请在 Codex 终端中进行。','Read-only list. Manage plugins from the Codex terminal.'))];
    }
    function logPage(){
      return [header('logs',[tiny(t('导出','Export'),exportLog,!logs.value.length)]),
        box('card log-box',[
          box('log-head',[mono(t('控制台事件 · 内存日志','Console · Event log')),btn(t('自动滚动：','Auto-scroll: ')+(follow.value?t('开','On'):t('关','Off')),()=>{follow.value=!follow.value;if(follow.value)scrollEnd();},'text')]),
          h('pre',{ref:logEl,class:'log-viewer',onScroll:e=>{const el=e.target; if(el.scrollHeight-el.clientHeight-el.scrollTop>24)follow.value=false;}},logs.value.length?logs.value.map(line=>h('span',{class:/失败|错误|error/i.test(line)?'bad':''},line+'\n')):t('暂无日志','No events yet'))
        ])];
    }
    function terminalPage(){
      const x=session.value, ready=link.value==='online', pending=link.value==='pending';
      const reconnect=()=>{if(x?.id)attach(x.id);};
      const controls=[tiny(t('对话','Chat'),()=>navigate('chat'),false,'primary'),tiny(t('快捷指令','Shortcuts'),()=>openModal('quick'),!ready),tiny(t('粘贴','Paste'),paste,!ready),tiny(t('重连','Reconnect'),reconnect,!x?.active||pending),tiny(t('清空','Clear'),()=>term?.clear(),!attachedID.value)];
      const summary=!installed.value?t('尚未安装 Codex','Codex is not installed'):pending?t('正在连接…','Connecting…'):x?.active?t('会话已断开，可手动重连。','Disconnected. Reconnect to continue.'):x?t('上次会话已结束','Session ended')+' · '+(x.exitCode??'—'):t('当前没有运行中的会话','No active session');
      const lead=box('terminal-empty',[icon('terminal'),h('strong',summary),
        installed.value?group(mono(x?.active?x.workspace:selected.value),!x?.active?tiny(t('切换目录','Directories'),()=>navigate('directory')):null):null,
        group(...(!installed.value?[installButton()]:x?.active?[btn(t('重连','Reconnect'),reconnect,'primary',pending)]:[
          runButton(),!models.current.value&&!info.value?.hasAuthFile?btn(t('设备登录','Sign in'),()=>start('login'),'',busy.value):null,
          x?.mode==='codex'?btn(t('回看','Replay'),reconnect):null]))]);
      return [box('term-inner',[header('terminal',controls),
        box('card terminal-box',[
          box('term-host',[],{ref:termEl,'aria-label':'Codex CLI',onTouchstart:dragStart,onTouchmove:dragMove,onTouchend:()=>touchY=undefined}),
          !attachedID.value?lead:!ready?box('term-status',[h('span',summary),x?.active?null:tiny(t('返回','Back'),disposeTerminal)]):null
        ])]),keypad()];
    }
    function overlay(){
      const key=modal.value,s=info.value;
      let heading='',content=[],confirmButton;
      const ok=(text,fn,disabled=false,style='primary')=>btn(text,fn,style,busy.value||disabled);
      const plain=(zh,enText)=>h('p',{class:'explain'},t(zh,enText));
      switch(key){
        case 'runtime':
          heading=t('Codex 服务版本','Codex CLI');
          content=[box('rows',[row('OpenAI Codex',mono(s?.release||'—')),row(t('平台','Platform'),mono('linux-x64 · musl')),row(t('官方源','Official registry'),mono('registry.npmjs.org')),row(t('归档大小','Archive size'),mono('156 MiB'))]),
            plain('运行时由 NAS 下载，校验 SHA-512 和版本后安装。','The NAS checks the archive SHA-512 and CLI version before installing.'),
            s?.installError?h('p',{class:'bad'},s.installError):null];
          if(!installed.value)confirmButton=installButton();break;
        case 'about':
          heading=t('关于控制台','About');content=[group(box('mark',[icon('terminal')]),h('strong','Codex NAS '+(s?.version||''))),
            plain('非官方飞牛原生应用。界面参考 shuangji66/dsh，使用 Apache-2.0 许可。','An unofficial native fnOS app. UI adapted from shuangji66/dsh under Apache-2.0.'),
            h('a',{class:'external',target:'_blank',rel:'noreferrer',href:'https://github.com/JaxSupero/codex-fnos'},'GitHub · JaxSupero/codex-fnos ↗')];break;
        case 'logout':
          heading=t('退出登录？','Sign out?');content=[plain('即将退出当前管理员的 Codex 账号，工作目录不会被删除。','Sign out of Codex for this administrator without deleting workspace files.')];
          confirmButton=ok(t('退出登录','Sign out'),()=>{closeModal();start('logout');},active.value,'danger');break;
        case 'stop':case 'restart':{
          const restart=key==='restart';
          heading=restart?t('重启 Codex？','Restart Codex?'):t('停止当前会话？','Stop this session?');
          content=[plain('正在执行的任务会被中断，未保存的终端输入将丢失。','Running work will be interrupted and unsaved terminal input lost.')];
          confirmButton=ok(restart?t('重启','Restart'):t('停止','Stop'),()=>stopOrRestart(restart),false,'danger');break;}
        case 'new':
          heading=t('新建目录','New directory');
          content=[h('input',{class:'input',type:'text',autocapitalize:'off',spellcheck:false,autocomplete:'off',maxlength:48,value:newName.value,placeholder:t('工作目录名称','Directory name'),
            onInput:e=>newName.value=e.target.value,onKeydown:e=>{if(e.key==='Enter'&&!e.isComposing)addSpace();}}),
            sub(t('1–48 个字符，支持英文、数字、连字符和下划线。请以字母或数字开头。','1–48 letters, digits, hyphens or underscores. Start with a letter or digit.'))];
          confirmButton=ok(t('创建并选择','Create and select'),addSpace,!newName.value.trim());break;
        case 'quick':
          heading=t('快捷指令','Shortcuts');
          content=[sub(t('点击填入终端，按回车执行。','Insert into the terminal, then press Enter.')),
            box('commands',[['/status',t('会话状态','Status')],['/model',t('选择模型','Select model')],['/diff',t('查看变更','Changes')],['/plugins',t('插件管理','Plugins')],['/resume',t('恢复会话','Resume')],['/help',t('帮助','Help')]].map(([cmd,txt])=>btn([mono(cmd),txt],()=>insert(cmd))))];break;
        case 'paste':
          heading=t('粘贴到终端','Paste into terminal');
          content=[h('textarea',{class:'input mono',rows:5,placeholder:t('在此粘贴内容','Paste here'),maxlength:12000,value:pasteText.value,onInput:e=>pasteText.value=e.target.value}),sub(t('发送前请核对内容，换行可能触发命令。','Review before sending. Newlines can submit commands.'))];
          confirmButton=ok(t('粘贴','Paste'),()=>insert(pasteText.value),!pasteText.value||link.value!=='online');break;
      }
      return h('dialog',{ref:dialog,'aria-labelledby':'modal-title',onCancel:()=>{modal.value='';pasteText.value='';},onClick:e=>{if(e.target===dialog.value)closeModal();}},key?[box('dialog-body',[
        h('h2',{id:'modal-title'},heading),btn('×',closeModal,'x',false,{'aria-label':t('关闭','Close')}),...content,
        notice.value?.error?h('p',{class:'bad small',role:'alert'},notice.value.text):null,
        box('dialog-foot',[btn(confirmButton?t('取消','Cancel'):t('关闭','Close'),closeModal),confirmButton])])]:[]);
    }
    return ()=>{
      const key=page.value;
      const view=({overview,settings,chat:studio.chat,directory:studio.directories,plugins:pluginPage,logs:logPage})[key];
      return box('shell'+(fold.value?' folded':''),[sidebar(),nav(true),
        h('main',{ref:main},[
          fault.value?box('fault',[h('span',fault.value),tiny(t('重试','Retry'),refresh)],{role:'alert'}):null,
          view?box('page '+key,view(),{key}):null,
          box('terminal-page',terminalPage(),{key:'terminal',hidden:key!=='terminal'})
        ]),overlay(),notice.value?h('div',{class:['toast',{negative:notice.value.error}],role:'status',onClick:()=>notice.value=null},notice.value.text):null]);
    };
  }}).mount('#app');
})();
