// Vue 3 runtime only. All server strings become text nodes, never HTML.
(() => {
  'use strict';
  const {createApp, h, ref, shallowRef, nextTick, onMounted, onBeforeUnmount} = Vue;
  const base = '/app/codex-nas';
  const sections = ['概览', '工作区', '终端', '日志'];
  const modes = {codex: 'Codex', login: '设备登录', logout: '退出登录'};
  const keys = [['Esc','\x1b'],['Tab','\t'],['Ctrl+C','\x03'],['↑','\x1b[A'],['↓','\x1b[B'],['←','\x1b[D'],['→','\x1b[C'],['Enter','\r']];
  const paths = [
    'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
    'M3 6a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2zM3 10h18',
    'M4 5l7 7-7 7M12 19h8',
    'M5 3h14v18H5zM9 8h6M9 12h6M9 16h4',
    'M20 11a8 8 0 1 0-1 5M20 4v7h-7'
  ];
  const icon = i => h('svg',{viewBox:'0 0 24 24','aria-hidden':true},[h('path',{d:paths[i]})]);
  const box = (cls, children) => h('div',{class:cls},children);
  const hint = text => h('p',{class:'hint'},text);
  const pill = (label,ok) => h('span',{class:['pill',{ok}]},label);
  const button = (label,fn,disabled=false,cls='') => h('button',{type:'button',onClick:fn,disabled,class:cls},label);
  async function api(path, method='GET', data={}) {
    const ctrl = new AbortController(), timer = setTimeout(()=>ctrl.abort(),15000);
    try {
      const options = {method,cache:'no-store',redirect:'error',signal:ctrl.signal};
      if(method !== 'GET') {
        options.headers = {'Content-Type':'application/json','X-Codex-Request':'1'};
        options.body = JSON.stringify(data);
      }
      const r = await fetch(base+'/api/'+path,options);
      const text = await r.text();
      let result;
      try { result = text ? JSON.parse(text) : {}; }
      catch { throw Error('未收到有效响应，请检查 fnOS 登录状态。'); }
      if(!r.ok) throw Error(result.error || `请求失败 (${r.status})`);
      return result;
    } finally {clearTimeout(timer);}
  }
  createApp({setup(){
    const page=ref(0), state=ref(null), logs=ref([]), name=ref(''), selection=ref('default');
    const busy=ref(false), error=ref(''), message=ref(''), connected=ref(false), mount=ref(null);
    let socket, term, fit, observer, stopInput, updater;
    const send = payload => {if(socket && socket.readyState===WebSocket.OPEN) socket.send(JSON.stringify(payload));};
    const redraw = () => {if(fit && mount.value?.clientWidth){fit.fit();send({type:'resize',cols:term.cols,rows:term.rows});}};
    async function refresh(report=false){
      try {state.value=await api('state');if(!state.value.workspaces.includes(selection.value))selection.value='default';if(page.value===3)logs.value=(await api('logs')).lines;}
      catch(e){if(report || !state.value)error.value=e.message;}
    }
    function closeTerminal(){
      const old=socket;socket=null;if(old)old.close();connected.value=false;
      observer?.disconnect();stopInput?.dispose();term?.dispose();term=null;fit=null;
    }
    async function attach(id){
      if(!id)return;
      page.value=2;await nextTick();if(!mount.value)return;
      closeTerminal();
      term=new Terminal({cursorBlink:true,fontFamily:'ui-monospace,monospace',fontSize:13,scrollback:4000,theme:{background:'#0c1118',foreground:'#e4ecf8',cursor:'#67e8ba'}});
      fit=new FitAddon.FitAddon();term.loadAddon(fit);term.open(mount.value);
      // Terminal output is never converted to HTML. Do not let OSC-8 links navigate.
      term.options.linkHandler={activate:()=>{}};
      observer=new ResizeObserver(redraw);observer.observe(mount.value);redraw();
      const w=new WebSocket((location.protocol==='https:'?'wss://':'ws://')+location.host+base+'/ws?id='+encodeURIComponent(id));
      w.binaryType='arraybuffer';socket=w;
      stopInput=term.onData(data=>{for(let i=0;i<data.length;){let end=Math.min(i+5000,data.length);if(end<data.length && /[\uD800-\uDBFF]/.test(data[end-1]))end--;send({type:'input',data:data.slice(i,end)});i=end;}});
      w.onopen=()=>{if(socket===w){connected.value=true;redraw();}};
      w.onmessage=e=>{if(socket===w && e.data instanceof ArrayBuffer)term.write(new Uint8Array(e.data));};
      w.onerror=()=>{if(socket===w)error.value='终端连接失败，请确认飞牛网关支持 WebSocket。';};
      w.onclose=()=>{if(socket===w){connected.value=false;refresh();}};
    }
    async function act(fn){if(busy.value)return;busy.value=true;error.value='';message.value='';try{await fn();await refresh(true);}catch(e){error.value=e.message;}finally{busy.value=false;}}
    function start(mode){act(async()=>{const s=await api('session','POST',{mode,workspace:selection.value});await attach(s.id);});}
    function nav(i){if(page.value===2 && i!==2)closeTerminal();page.value=i;refresh(true);}
    onMounted(()=>{refresh(true);updater=setInterval(()=>refresh(),3000);});
    onBeforeUnmount(()=>{clearInterval(updater);closeTerminal();});
    return ()=>{
      const s=state.value, session=s?.session, active=session?.active;
      const panel=(label,body)=>h('section',{class:'card'},[h('h2',label),...body]);
      const lifecycle=()=>box('buttons',[
        button('设备登录',()=>start('login'),busy.value||!s?.installed||active),
        button('开始 Codex',()=>start('codex'),busy.value||!s?.installed||active,'primary'),
        button('退出登录',()=>{if(confirm('退出当前管理员的 Codex 登录？'))start('logout');},busy.value||!s?.installed||active),
        active?button('停止会话',()=>act(async()=>{await api('session','DELETE');}),busy.value,'danger'):null
      ]);
      let body;
      if(page.value===0)body=[
        box('hero',[box('eyebrow','FNOS / NATIVE APP'),h('h1','Codex NAS'),h('p','在飞牛桌面内运行官方 Codex CLI。无需 Docker，也不开放独立端口。')]),
        box('grid',[
          panel('运行时',[pill(s?.installed?`Codex ${s.release}`:s?.installing?'正在下载':'尚未安装',s?.installed),hint('由 NAS 从官方 npm 下载固定版本（约 156 MiB），校验摘要后安装。'),s?.installError?hint(s.installError):null,button('安装官方 Codex',()=>act(async()=>{await api('install','POST');message.value='下载已开始，可以留在此页查看状态。';}),!s||s.installed||s.installing||busy.value,'primary')]),
          panel('会话',[pill(active?'运行中':'空闲',active),hint(active?`${modes[session.mode] || session.mode} · ${session.workspace}`:'设备登录后，可在选定工作区中使用 Codex。'),session?button('打开终端',()=>attach(session.id)):button('进入终端',()=>nav(2))])
        ]),panel('Codex 操作',[hint('登录时，在终端中查看官方设备验证码，再用浏览器完成授权。'),lifecycle()])
      ];
      else if(page.value===1)body=[h('h1','工作区'),panel('选择工作区',[
        hint('工作区保存在当前管理员的应用私有目录；不自动开放 NAS 共享目录。'),
        box('workspaces',(s?.workspaces||[]).map(item=>button(item,()=>{selection.value=item;},false,selection.value===item?'primary':''))),
        h('form',{onSubmit:e=>{e.preventDefault();act(async()=>{const created=await api('workspaces','POST',{name:name.value.trim()});name.value='';state.value=await api('state');selection.value=created.name;});}},[
          h('label',{for:'new-workspace'},'新工作区名称'),box('buttons',[h('input',{id:'new-workspace',type:'text',maxlength:48,autocomplete:'off',value:name.value,onInput:e=>name.value=e.target.value}),h('button',{type:'submit',disabled:busy.value||!name.value.trim()},'创建')])
        ])
      ])];
      else if(page.value===2)body=[box('section-title',[h('h1','终端'),pill(connected.value?'已连接':active?'可连接':'未连接',connected.value)]),
        box('buttons',[h('label',{for:'worksel'},'工作区'),h('select',{id:'worksel',value:selection.value,onChange:e=>selection.value=e.target.value},(s?.workspaces||[]).map(x=>h('option',{value:x},x))),session?button('连接 / 回看',()=>attach(session.id),busy.value):null]),
        lifecycle(),
        session && !active && session.exitCode!==undefined?hint(`上次会话已结束（退出码 ${session.exitCode}）`):null,
        h('div',{class:'terminal',ref:mount,'aria-label':'Codex 交互终端'}),
        box('keypad',keys.map(([label,data])=>button(label,()=>send({type:'input',data}),!connected.value)))
      ];
      else body=[h('h1','日志'),panel('控制台事件',[hint('仅记录运行时安装及会话启停，不记录终端输出或登录验证码。'),h('pre',logs.value.join('\n')||'暂无事件'),button('刷新',()=>refresh(true))])];
      return h('div',{class:'shell'},[
        h('aside',[box('brand',[h('span',{class:'mark'},'▸_'),box('brand-text',[h('strong','Codex NAS'),h('small','飞牛应用控制台')])]),
          h('nav',{'aria-label':'主导航'},sections.map((label,i)=>h('button',{type:'button',class:{selected:page.value===i},'aria-current':page.value===i?'page':undefined,onClick:()=>nav(i)},[icon(i),h('span',label)]))),
          box('build-info',s?`控制台 ${s.version}`:'统一网关')]),
        h('main',[error.value?h('div',{class:'notice error',role:'alert'},error.value):null,message.value?h('div',{class:'notice',role:'status'},message.value):null,...body])
      ]);
    };
  }}).mount('#app');
})();
