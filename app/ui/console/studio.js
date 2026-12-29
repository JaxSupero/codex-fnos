// Codex NAS web chat & authorized projects. Render server strings as text, not HTML.
'use strict';
function createCodexStudio({api,info,page,t,icon,box,btn,tiny,header,group,sub,chip,mono,noticeFor,
  selected,selectSpace,workspaces,navigate,refresh,start,openModal,installed,active,busy}) {
  const {h,ref,computed,watch,nextTick,onBeforeUnmount}=Vue;
  const roots=ref([]), rootsBusy=ref(false), rootError=ref(''), path=ref(''), pathBusy=ref(false), pathError=ref('');
  const uid=()=>info.value?.uid;
  const route=()=>info.value?.models?.active||'';
  const profile=computed(()=>info.value?.models?.profiles?.find(x=>x.id===route()));
  const current=ref(null), chats=ref([]), prompt=ref(''), loading=ref(false), sending=ref(false),
    writable=ref(false), panel=ref(false), problem=ref(''), feed=ref(null), input=ref(null), stopping=ref(false);
  const promptRoute=ref(null);
  const mismatch=computed(()=>!!current.value&&(current.value.profileId||'')!==route()||!!prompt.value.trim()&&promptRoute.value!==null&&promptRoute.value!==route());
  watch(prompt,(v,old)=>{if(!v.trim())promptRoute.value=null;else if(!old.trim())promptRoute.value=route();},{flush:'sync'});
  const workspaceDialog=ref(), removeTarget=ref(''),removeError=ref(''),trashOpen=ref(false);
  const label=name=>name?.startsWith('/')?name:`${info.value?.workspaceRoot||''}/${name||'default'}`;
  let generation=0, viewTicket=0, readTicket=0, listTicket=0, tick, stick=true, initialLoad=true;
  const running=computed(()=>!!current.value?.running);
  const directory=computed(()=>current.value?.workspace||selected.value);
  const elsewhere=computed(()=>info.value?.activeChat && info.value.activeChat!==current.value?.id && chats.value.some(x=>x.id===info.value.activeChat&&x.running));
  const btnIcon=(key,caption,fn,cls='',disabled=false)=>btn([icon(key),caption],fn,'mini '+cls,disabled);
  const chooseProject=name=>{if(name!==selected.value||current.value&&current.value.workspace!==name){selectSpace(name);newChat();}};
  const nextChat=()=>{newChat();navigate('chat');};
  // Start the fnOS host handshake at page load. Standalone tabs can still use
  // paths authorized in the desktop or through fnOS application settings.
  const inHost=/^https?:$/.test(location.protocol);
  const picker=inHost ? import('/app/codex-nas/static/vendor/trim.js').then(async({TrimApp})=>{
    const sdk=new TrimApp();await sdk.ready();return sdk.isStandaloneWeb?null:sdk;
  }).catch(()=>null):Promise.resolve(null);
  function limit(p,ms){let i;return Promise.race([p,new Promise(resolve=>{i=setTimeout(()=>resolve(null),ms);})]).finally(()=>clearTimeout(i));}
  async function getRoots(){
    if(!uid()||rootsBusy.value)return;
    const gen=generation;rootsBusy.value=true;rootError.value='';
    try{const data=await api('roots');if(gen===generation)roots.value=data.roots||[];}
    catch(e){if(gen===generation){roots.value=[];rootError.value=e.message;}}
    finally{if(gen===generation)rootsBusy.value=false;}
  }
  async function remember(p,gen){
    const data=await api('paths','POST',{path:p});if(gen!==generation)return;
    info.value.workspaces=[...new Set([...workspaces(),data.path])];
    chooseProject(data.path);path.value='';noticeFor(t('已添加并选择项目目录','Project added and selected'));
    await refresh();getRoots();
  }
  async function addPath(p,via='manual'){
    if(pathBusy.value||!uid())return;
    const gen=generation;pathBusy.value=true;pathError.value='';
    try{
      if(via!=='manual'){
        const sdk=await limit(picker,9000);if(gen!==generation)return;
        if(!sdk)throw Error(t('请从飞牛桌面打开应用选择目录，或在应用设置中授权后，填写下方绝对路径。','Open from the fnOS desktop to pick a folder, or grant access in app settings and enter its absolute path.'));
        const result=await limit(via==='grant'?sdk.authorizeUserFile(p):sdk.pickUserFile({directory:true,title:t('选择 Codex 项目目录','Choose project directory'),okText:t('确认授权','Allow'),sidebarGroup:['myFiles','otherShare','favorites']}),120000);
        if(gen!==generation)return;
        // Depending on the host, authorizeUserFile returns true or the granted paths.
        const picked=Array.isArray(result?.data)?result.data[0]:via==='grant'&&result?.data===true?p:null;
        if(!result||result.code!==0||!picked)throw Error(t('未取得目录授权。可从飞牛应用设置授权后刷新。','No folder grant was returned. Grant access in app settings and refresh.'));
        p=picked;path.value=p;
      }
      if(typeof p!=='string'||!p.startsWith('/'))throw Error(t('请输入完整绝对路径。','Enter an absolute path.'));
      await remember(p,gen);
    }catch(e){if(gen===generation)pathError.value=e.message||t('未能添加这个目录','Could not add this folder');}
    finally{if(gen===generation)pathBusy.value=false;}
  }
  function occupied(name){const v=info.value;return !!(v?.session?.active&&v.session.workspace===name||v?.activeWorkspace===name||running.value&&current.value.workspace===name);}
  function removeAsk(name){
    if(name==='default'||pathBusy.value||occupied(name))return;
    removeError.value='';removeTarget.value=name;
    nextTick(()=>{const d=workspaceDialog.value;if(d&&!d.open)d.showModal();});
  }
  function cancelRemove(){workspaceDialog.value?.close();removeTarget.value='';removeError.value='';}
  async function move(name,restore=false){
    if(!uid()||!name||name==='default'||pathBusy.value||occupied(name))return;
    const gen=generation,external=name.startsWith('/');pathBusy.value=true;removeError.value='';
    try{
      if(external)await api('paths','DELETE',{path:name});
      else await api(restore?'workspaces/restore':'workspaces',restore?'POST':'DELETE',{name});
      if(gen!==generation)return;
      if(!restore&&selected.value===name)selectSpace('default');
      cancelRemove();
      if(!external)trashOpen.value=true;
      await refresh();
      if(gen===generation)noticeFor(restore?t('已恢复工作区','Workspace restored'):external?t('已移除书签，NAS 文件未更改','Bookmark removed. NAS files unchanged.'):t('已移入回收站，可在目录页恢复','Moved to the recycle bin. Restore it from Directories.'));
    }catch(e){if(gen===generation){if(removeTarget.value)removeError.value=e.message;else noticeFor(e.message,true);}}
    finally{if(gen===generation)pathBusy.value=false;}
  }
  function removeDialog(){
    const name=removeTarget.value,ext=name.startsWith('/');
    return h('dialog',{ref:workspaceDialog,'aria-labelledby':'remove-title',onCancel:e=>{e.preventDefault();if(!pathBusy.value)cancelRemove();}},name?[box('dialog-body',[
      h('h2',{id:'remove-title'},ext?t('移除 NAS 目录？','Remove NAS folder?'):t('删除私有工作区？','Delete workspace?')),
      box('remove-target',mono(label(name))),
      sub(ext?t('只移除此书签，不删除文件，也不撤销飞牛授权。','Only this shortcut is removed. NAS files and access grants stay in place.'):t('工作区及文件会移入应用回收站，可随时恢复。原对话保留，恢复后可继续。','Files move to the app recycle bin. Chat history stays available and can resume after restoration.')),
      removeError.value?h('p',{class:'bad small',role:'alert'},removeError.value):null,
      box('dialog-foot',[btn(t('取消','Cancel'),cancelRemove,'',pathBusy.value),btn(ext?t('移除书签','Remove shortcut'):t('移入回收站','Move to bin'),()=>move(name),'danger',pathBusy.value||occupied(name))])])]:[]);
  }
  function pathForm(){
    const valid=path.value.startsWith('/'), locked=pathBusy.value||!info.value;
    return box('card projects-form',[
      box('project-title',[h('h2',t('使用已有 NAS 目录','Use an existing NAS folder')),btnIcon('folder',t('选择并授权','Choose & grant'),()=>addPath('','pick'),'primary',locked)]),
      sub(t('选择你信任的项目，或输入已授权目录下的完整路径。不会移动或复制文件。','Choose a trusted project, or enter an absolute path under an authorized folder. Files stay in place.')),
      h('form',{class:'path-entry',onSubmit:e=>{e.preventDefault();if(valid)addPath(path.value);}},[
        h('input',{class:'input mono',value:path.value,spellcheck:false,autocapitalize:'off',autocomplete:'off',placeholder:'/vol1/1000/projects/demo','aria-label':t('NAS 绝对路径','NAS absolute path'),onInput:e=>{path.value=e.target.value;pathError.value='';}}),
        group(tiny(t('申请授权','Request access'),()=>addPath(path.value,'grant'),locked||!valid),h('button',{type:'submit',class:'btn mini primary',disabled:locked||!valid},pathBusy.value?t('处理中…','Working…'):t('添加并选择','Add & select')))]),
      pathError.value?h('p',{role:'alert',class:'small bad'},pathError.value):null,
      box('project-title roots-title',[h('strong',t('飞牛已授权目录','Granted folders')),btnIcon('refresh',t('刷新','Refresh'),getRoots,'',rootsBusy.value)]),
      rootsBusy.value?sub(t('正在读取授权…','Checking grants…')):rootError.value?sub(rootError.value):!roots.value.length?sub(t('暂未发现可读目录。可在飞牛应用设置中为 Codex NAS 授权。','No readable directories. Grant access to Codex NAS in fnOS app settings.')):
        box('project-roots',roots.value.map(p=>box('grant-row',[mono(p),group(tiny(t('填入路径','Use path'),()=>{path.value=p+'/';pathError.value='';}),tiny(t('选用','Select'),()=>addPath(p),locked))])))
    ]);
  }
  function directories(){
    const trash=info.value?.trash||[];
    return [header('directory',[tiny(t('回收站','Bin')+' ('+trash.length+')',()=>trashOpen.value=!trashOpen.value,!info.value,'bin-toggle'),tiny(t('新建私有目录','New private folder'),()=>openModal('new'),!info.value)]),
      trashOpen.value?box('card recycle',[box('project-title',[h('h2',t('私有工作区回收站','Workspace recycle bin')),tiny(t('收起','Close'),()=>trashOpen.value=false)]),
        sub(trash.length?t('文件未被清空，恢复时不会覆盖同名目录。','Files are retained. Restoring will not replace existing folders.'):t('回收站是空的','The bin is empty.')),
        ...trash.map(name=>box('bin-row',[mono(name),tiny(t('恢复','Restore'),()=>move(name,true),pathBusy.value,'primary')],{key:name}))]):null,
      removeDialog(),pathForm(),
      box('project-title',[h('h2',t('我的工作区','My workspaces')),sub(t('选择后用于新对话和下次启动的终端。','For new chats and the next terminal.'))]),
      box('grid fade',workspaces().map(name=>{
        const picked=name===selected.value, external=name.startsWith('/');
        const used=occupied(name);
        return h('section',{key:name,class:['card lift directory',{picked}]},[
          box('dir-name',[icon('folder'),h('strong',external?name.split('/').pop():name)]),
          h('p',{class:'mono project-path'},label(name)),
          group(chip(external?t('NAS 路径','NAS path'):t('私有目录','Private')),used?chip(t('使用中','In use'),'success'):name==='default'?chip(t('默认 · 受保护','Protected')):null),
          box('dir-actions',[name!=='default'?tiny(external?t('移除书签','Remove bookmark'):t('删除','Delete'),()=>removeAsk(name),used||pathBusy.value||sending.value,external?'bookmark-remove':'danger trash-delete'):null,
            picked?tiny(t('开始新对话','New chat'),nextChat,false,'primary'):tiny(t('选择','Select'),()=>{chooseProject(name);noticeFor(t('已选为默认目录','Default workspace selected'));})])]);
      })),sub(t('私有工作区删除后可恢复；NAS 目录仅移除书签。使用中的工作区请先停止终端或结束回复。','Private workspaces can be restored. External folders are unlinked only. Stop active terminals and replies first.'))];
  }
  function scroll(force=false){nextTick(()=>{const el=feed.value;if(el&&(force||stick))el.scrollTop=el.scrollHeight;});}
  function clearView(){++viewTicket;clearTimeout(tick);loading.value=false;problem.value='';panel.value=false;stick=true;stopping.value=false;writable.value=false;}
  function newChat(){if(sending.value)return;clearView();current.value=null;prompt.value='';initialLoad=false;nextTick(()=>input.value?.focus());}
  async function list(){
    if(!uid())return;const id=++listTicket;
    try{const result=await api('chats');if(id!==listTicket)return;chats.value=result.chats||[];
      if(initialLoad&&page.value==='chat'&&!current.value&&!prompt.value&&!sending.value){
        initialLoad=false;const matches=r=>(r.profileId||'')===route()&&r.workspace===selected.value;const last=chats.value.find(r=>r.id===info.value.activeChat&&matches(r))||chats.value.find(matches);
        if(last)openChat(last.id);
      }
    }catch(e){if(id===listTicket)problem.value=e.message;}
  }
  function schedule(ms=450){clearTimeout(tick);if(page.value==='chat'&&!document.hidden&&running.value)tick=setTimeout(()=>readChat(current.value.id,viewTicket,true),ms);}
  async function readChat(id,ticket,updating){
    if(ticket!==viewTicket||!id)return;
    const seq=++readTicket;
    const prev=current.value;
    const since=updating && prev?.running && prev.id===id?'&rev='+prev.rev+'&count='+prev.messages.length:'';
    try{
      const data=await api('chat?id='+encodeURIComponent(id)+since);
      if(ticket!==viewTicket||seq!==readTicket)return;
      if(data.unchanged){schedule(700);return;}
      if(data.partial){
        if(!prev||prev.id!==data.id)return;
        data.messages=[...prev.messages.slice(0,-1),data.last];
      }
      if(data.id!==prev?.id||data.rev!==prev.rev){current.value=data;scroll(!updating);}
      if(!data.running){stopping.value=false;if(prev?.running){list();refresh();}}
      if(data.running)schedule();
    }catch(e){if(ticket===viewTicket&&seq===readTicket){problem.value=e.message;if(updating)schedule(2500);}}
    finally{if(ticket===viewTicket&&seq===readTicket)loading.value=false;}
  }
  function openChat(id){
    if(sending.value||!id)return;
    clearView();initialLoad=false;current.value=null;prompt.value='';loading.value=true;
    readChat(id,viewTicket,false);
  }
  async function removeChat(id){
    if(!confirm(t('移除这条网页对话记录？不会删除工作区文件或 Codex 本机的会话副本。','Remove the web history entry? This does not delete project files or the CLI’s own copy.')))return;
    const gen=generation;
    try{await api('chat','DELETE',{id});if(gen===generation){if(current.value?.id===id)newChat();list();}}
    catch(e){if(gen===generation)problem.value=e.message;}
  }
  async function send(){
    if(mismatch.value||!prompt.value.trim()||sending.value||running.value||loading.value||!installed.value||!uid())return;
    const text=prompt.value, old=current.value;
    if(new TextEncoder().encode(text).length>32768){problem.value=t('消息超过 32 KiB，请拆分发送。','Split messages larger than 32 KiB.');return;}
    const workspace=directory.value;
    if(!workspaces().includes(workspace)){problem.value=t('请先把原工作目录添加回来，或新建对话。','Restore this workspace or start a new chat.');return;}
    if(writable.value&&!confirm(t('允许 Codex 在本轮修改以下工作区的文件？\n','Allow file edits in this workspace for one turn?\n')+label(workspace)))return;
    const ticket=++viewTicket;initialLoad=false;sending.value=true;stick=true;problem.value='';
    try{
      const data=await api('chat','POST',{id:old?.id||'',rev:old?.rev||0,profileId:route(),workspace,prompt:text,writable:writable.value});
      if(ticket!==viewTicket)return;
      current.value=data;if(prompt.value===text)prompt.value='';writable.value=false;
      scroll(true);list();schedule(170);refresh();nextTick(resizeInput);
    }catch(e){if(ticket===viewTicket){problem.value=e.message;list();}}
    finally{if(ticket===viewTicket)sending.value=false;}
  }
  async function stop(){
    if(!running.value||stopping.value)return;
    const ticket=viewTicket;stopping.value=true;
    try{await api('chat/stop','POST',{id:current.value.id});}
    catch(e){if(ticket===viewTicket){problem.value=e.message;stopping.value=false;}}
    if(ticket===viewTicket)schedule(150);
  }
  function enter(){
    if(!uid())return;
    if(page.value==='directory')getRoots();
    if(page.value==='chat'){
      list();nextTick(resizeInput);
      if(current.value&&!sending.value)readChat(current.value.id,viewTicket,true);
      scroll(true);
    }else clearTimeout(tick);
  }
  function reset(){
    cancelRemove();trashOpen.value=false;++generation;++listTicket;clearView();current.value=null;chats.value=[];sending.value=false;prompt.value='';
    path.value='';pathError.value='';roots.value=[];rootError.value='';pathBusy.value=false;rootsBusy.value=false;initialLoad=true;
  }
  watch([page,uid],([tab,id],[prevTab,prevID])=>{if(id!==prevID)reset();enter();});
  watch(()=>info.value?.activeChat,(id,old)=>{if(page.value==='chat'&&id!==old&&uid())list();});
  watch(page,()=>{cancelRemove();trashOpen.value=false;});
  watch(route,()=>{writable.value=false;});
  const visible=()=>{if(!document.hidden)enter();};
  document.addEventListener('visibilitychange',visible);
  onBeforeUnmount(()=>{reset();document.removeEventListener('visibilitychange',visible);});
  function resizeInput(){const el=input.value;if(el){el.style.height='auto';el.style.height=Math.min(el.scrollHeight+2,175)+'px';}}
  function fill(s){prompt.value=s;nextTick(()=>{resizeInput();input.value?.focus();});}
  function intro(){
    const examples=[t('介绍这个项目的结构和入口','Explain this project and its entry points'),t('查看当前变更并提出建议','Review the current changes'),t('怎样在这里运行测试？','How do I run the tests?')];
    return box('studio-intro',[box('studio-logo',[icon('terminal')]),h('h2',t('今天想做什么？','What would you like to build?')),
      h('p',t('选择工作区，直接向 Codex 提问。','Select a workspace and ask Codex.')),
      box('suggestions',examples.map(s=>btn(s,()=>fill(s),'hint-prompt')))]);
  }
  // Only a small, non-HTML formatting subset. Never load model-supplied images.
  function messageBody(s){
    return s.split(/```/).map((part,i)=>{
      if(i%2){const code=part.replace(/^[\w.+-]{0,25}\r?\n/,'');return h('pre',{class:'code-snippet'},h('code',code));}
      return part.split(/(`[^`\n]{1,260}`|\*\*[^*\n]{1,400}\*\*)/g).map((text,j)=>j%2?(text.startsWith('`')?h('code',text.slice(1,-1)):h('strong',text.slice(2,-2))):text);
    });
  }
  async function copy(s){
    try{await navigator.clipboard.writeText(s);noticeFor(t('已复制','Copied'));}
    catch{noticeFor(t('请长按或选中文字复制','Select text to copy'),true);}
  }
  const shortName=s=>s?.split('/').pop()||'default';
  function history(){
    return box('thread-menu'+(panel.value?' show':''),[
      box('thread-title',[h('strong',t('历史对话','History')),tiny(t('关闭','Close'),()=>panel.value=false,false,'hide-wide')]),
      box('thread-scroll',chats.value.length?chats.value.map(row=>box('thread-row'+(row.id===current.value?.id?' selected':''),[
        h('button',{class:'thread-open',title:row.title,disabled:sending.value,onClick:()=>openChat(row.id)},[
          h('span',row.title),h('small',[(row.running?'● ':''),shortName(row.workspace),' · ',row.modelLabel||'Codex',' · ',new Date(row.updated).toLocaleDateString()])]),
        row.running?null:h('button',{type:'button',class:'thread-remove',title:t('移除网页记录','Remove entry'),'aria-label':t('移除网页记录','Remove entry'),disabled:sending.value,onClick:()=>removeChat(row.id)},'×')],{key:row.id})):sub(t('发送第一条消息后，对话会保存在这里。','Chats will appear here after you send a message.')))
    ]);
  }
  function thread(){
    const rec=current.value;
    if(loading.value)return sub(t('正在打开对话…','Opening…'));
    if(!rec)return intro();
    return box('thread-content',[
      ...rec.messages.map((m,i)=>m.text?h('article',{class:'bubble '+m.role,key:i},[
        m.role==='assistant'?box('author-line',[icon('terminal'),h('strong','Codex'),tiny(t('复制','Copy'),()=>copy(m.text),false,'text')]):null,
        h('div',{class:'bubble-text'},m.role==='assistant'?messageBody(m.text):m.text)]):null),
      rec.running?box('thinking',[h('span',{class:'pulse'}),rec.status||t('正在连接…','Connecting…')],{role:'status'}):null,
      rec.error?box('turn-warning',[h('span',rec.error),tiny(t('重新填入问题','Restore prompt'),()=>fill(rec.messages.filter(m=>m.role==='user').at(-1)?.text||''))],{role:'alert'}):null
    ]);
  }
  function projectBar(){
    const name=directory.value, fixed=!!current.value;
    return box('chat-project',[icon('folder'),fixed?h('span',{class:'mono chosen-path',title:label(name)},label(name)):
      h('select',{class:'workspace-picker','aria-label':t('本次对话的工作目录','Chat workspace'),value:name,disabled:sending.value||loading.value||!uid(),onChange:e=>selectSpace(e.target.value)},workspaces().map(x=>h('option',{value:x},x))),
      fixed?tiny(t('换目录开新对话','New workspace'),()=>{newChat();navigate('directory');},sending.value):tiny(t('添加路径','Add path'),()=>navigate('directory'),sending.value)]);
  }
  function chatControls(){
    const locked=mismatch.value||running.value||sending.value||loading.value||!uid()||!installed.value;
    const auth=!!profile.value||info.value?.hasAuthFile, login=info.value?.session?.mode==='login'&&active.value;
    const onKeydown=e=>{
      if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing&&e.keyCode!==229&&matchMedia('(pointer: fine)').matches){e.preventDefault();send();}
    };
    return box('chat-write',[
      !installed.value?box('studio-banner',[t('请先安装运行时','Install the runtime first'),tiny(t('安装 Codex','Install Codex'),()=>openModal('runtime'),!uid())]):
      !auth?box('studio-banner',[t('尚未检测到登录配置','No saved login'),login?tiny(t('查看验证码','Device code'),()=>navigate('terminal')):tiny(t('设备登录','Sign in'),()=>start('login'),active.value||busy.value||running.value)]):null,
      mismatch.value?box('studio-banner warn',[t('模型配置不同，旧对话不会发给新服务。请切回原配置或新建对话。','Different profile. Switch back or start a new chat. Previous messages will not be forwarded.'),tiny(t('新对话','New chat'),newChat,sending.value)]):null,
      elsewhere.value?box('studio-banner',[t('另一条对话正在回复','Another reply is running'),tiny(t('查看','Open'),()=>openChat(info.value.activeChat))]):null,
      problem.value?box('studio-banner bad',[h('span',problem.value),tiny(t('刷新','Refresh'),()=>{problem.value='';enter();})],{role:'alert'}):null,
      box('composer',[
        h('textarea',{placeholder:t('给 Codex 发送消息…','Message Codex…'),'aria-label':t('对话消息','Message'),ref:input,rows:2,maxlength:32768,value:prompt.value,
          disabled:!installed.value||sending.value||loading.value||!uid()||mismatch.value&&!prompt.value,onInput:e=>{prompt.value=e.target.value;resizeInput();},onKeydown}),
        box('composer-bottom',[
          h('label',{class:'edit-switch'},[h('input',{type:'checkbox',checked:writable.value,disabled:locked,onChange:e=>writable.value=e.target.checked}),t('本轮允许修改文件','Allow edits this turn')]),
          running.value?btn(stopping.value?t('停止中…','Stopping…'):t('停止回复','Stop'),stop,'mini danger',stopping.value):btn(sending.value?t('连接中…','Connecting…'):t('发送 ↑','Send ↑'),send,'primary send-chat',locked||!!elsewhere.value||!prompt.value.trim())
        ])]),
      h('small',{class:'composer-note'},t('默认只读 · 网页与终端对话独立 · 对话保存在 NAS','Read-only by default · Separate from terminal · Saved on NAS'))
    ]);
  }
  function chat(){
    return [header('chat',[
      tiny(t('历史','History'),()=>{panel.value=!panel.value;if(panel.value)list();},sending.value,'hide-wide'),
      tiny(t('＋ 新对话','＋ New chat'),newChat,sending.value,'primary')]),
      box('chat-layout',[
        panel.value?h('button',{class:'thread-mask','aria-label':t('关闭历史记录','Close history'),onClick:()=>panel.value=false}):null,
        history(),box('card chat-surface',[
          projectBar(),box('model-strip',[
            h('span',{title:profile.value?.baseUrl||''},[t('当前模型：','Model: '),h('strong',profile.value?profile.value.name+' · '+profile.value.model:t('Codex 默认','Codex default'))]),
            tiny(t('模型设置','Providers'),()=>navigate('settings'),sending.value,'text')]),box('chat-flow',[thread()],{ref:feed,onScroll:e=>{const el=e.target;stick=el.scrollHeight-el.scrollTop-el.clientHeight<75;}}),chatControls()])])];
  }
  return {chat,directories,newChat};
}
