// Third-party model profiles. The API returns only display metadata and hasKey.
// The secret is read from the password field on submit and never put in storage.
'use strict';
function createModelSettings({api,page,info,t,box,btn,tiny,sub,group,chip,mono,icon,noticeFor,refresh}){
  const {h,ref,computed,watch,nextTick}=Vue;
  const edit=ref(null), dialog=ref(), pwd=ref(), failure=ref(''), pending=ref(false), phase=ref('');
  const db=computed(()=>info.value?.models||{active:'',profiles:[],rev:0});
  const current=computed(()=>db.value.profiles.find(p=>p.id===db.value.active));
  const locked=computed(()=>!info.value||pending.value||!!info.value.activeChat||!!info.value.session?.active);
  const original=()=>db.value.profiles.find(x=>x.id===edit.value?.id);
  let epoch=0;
  const close=()=>{epoch++;if(pwd.value)pwd.value.value='';dialog.value?.close();edit.value=null;failure.value='';phase.value='';pending.value=false;};
  watch([page,()=>info.value?.uid],close);
  function show(action,p){
    epoch++;failure.value='';phase.value=action;
    edit.value={rev:db.value.rev,id:p?.id||'',name:p?.name||'',baseUrl:p?.baseUrl||'',model:p?.model||'',effort:p?.effort||'',noKey:p?!p.hasKey:false};
    nextTick(()=>{if(dialog.value&&!dialog.value.open){dialog.value.showModal();dialog.value.querySelector('input')?.focus();}});
  }
  function sameBase(){return edit.value?.baseUrl.trim().replace(/\/+$/,'')===original()?.baseUrl;}
  async function apply(){
    if(locked.value||!edit.value)return;
    const ticket=epoch,d=edit.value,mode=phase.value,save=mode==='edit';
    failure.value='';
    const data=save?{...d,apiKey:d.noKey?'':pwd.value?.value.trim()||''}:{id:d.id,rev:d.rev};
    if(save&&!d.noKey&&!data.apiKey&&!(sameBase()&&original()?.hasKey)){
      failure.value=t('请填写此服务的 API Key，或选择免密。','Enter a key for this endpoint or select no authentication.');return;
    }
    pending.value=true;
    try{
      const updated=await api(mode==='select'?'models/select':'models',mode==='delete'?'DELETE':'POST',data);
      if(ticket!==epoch)return;
      info.value.models=updated;close();
      noticeFor(mode==='delete'?t('已移除模型配置','Profile removed'):t('模型设置已生效，请为新模型开启对话。','Settings applied. Start a new chat with this model.'));
      await refresh();
    }catch(e){if(ticket===epoch)failure.value=e.message;}
    finally{if(save)data.apiKey='';if(ticket===epoch)pending.value=false;}
  }
  function field(k,label,placeholder,max){
    const d=edit.value;
    return h('label',{class:'field'},[h('span',label),h('input',{class:'input',type:k==='baseUrl'?'url':'text',autocomplete:'off',autocapitalize:'off',spellcheck:false,
      disabled:pending.value,required:true,maxlength:max,placeholder,value:d[k],name:k,
      onInput:e=>{d[k]=e.target.value;failure.value='';if(k==='baseUrl'&&pwd.value)pwd.value.value='';}})]);
  }
  function editor(){
    const d=edit.value,prev=original(),keep=prev?.hasKey&&sameBase();
    const secretHint=keep?t('已保存，留空不变','Saved; leave blank to keep'):t('仅用于此服务','For this endpoint only');
    return [field('name',t('配置名称','Profile name'),t('例如：我的模型服务','E.g. My model service'),40),
      field('baseUrl',t('API 根地址 · Base URL','Base URL'),'https://api.example.com/v1',512),
      sub(t('填写根地址，不要加 /responses。远程地址须使用 HTTPS。','Use the API root without /responses. Use HTTPS for remote hosts.')),
      field('model',t('模型 ID','Model ID'),'provider/model-name',192),
      h('label',{class:'field'},[h('span',t('推理强度','Reasoning effort')),h('select',{value:d.effort,disabled:pending.value,onChange:e=>d.effort=e.target.value},
        ['','low','medium','high','xhigh'].map(v=>h('option',{value:v},v||t('默认 · 由 Codex 选择','Codex default'))))]),
      h('label',{class:'field'},[h('span','API Key'),h('input',{class:'input',type:'password',ref:pwd,autocomplete:'new-password',autocapitalize:'off',spellcheck:false,maxlength:4096,
        required:!d.noKey&&!keep,disabled:pending.value||d.noKey,placeholder:d.noKey?t('不发送密钥','No key sent'):secretHint})]),
      h('label',{class:'edit-switch'},[h('input',{type:'checkbox',checked:d.noKey,disabled:pending.value,onChange:e=>{d.noKey=e.target.checked;pwd.value.value='';}}),t('此服务不需要密钥（清除已存密钥）','No authentication (clears the saved key)')]),
      location.protocol==='http:'&&!d.noKey?h('p',{class:'warn small'},t('当前控制台使用 HTTP，请切换到 HTTPS 后再填写密钥。','This console uses HTTP. Switch to HTTPS before entering a key.')):null,
      prev&&(!sameBase()||prev.model!==d.model.trim())?h('p',{class:'small warn'},t('更换地址或模型 ID 后，原配置的网页对话将仅供查看。想保留续聊能力请新增配置。','Changing endpoint or model ID makes the old chats view-only. Add a separate profile to keep both.')):null,
      box('model-hint',t('启用后，问题与相关项目内容会发送到该服务。请只使用受信任的接口。','Prompts and relevant project content go to this service. Use only trusted endpoints.'))];
  }
  function modal(){
    const d=edit.value,del=phase.value==='delete',pick=phase.value==='select';
    const heading=del?t('删除模型配置？','Delete this profile?'):pick?t('切换模型？','Switch model?'):d?.id?t('编辑第三方模型','Edit custom model'):t('添加第三方模型','Add custom model');
    const stale=d&&d.rev!==db.value.rev;
    const submit=del?t('确认删除','Delete'):pick?t('确认切换','Switch'):t('保存并启用','Save & enable');
    return h('dialog',{class:'profile-dialog',ref:dialog,'aria-labelledby':'profile-title',onCancel:e=>{e.preventDefault();if(!pending.value)close();}},d?[
      h('form',{class:'dialog-body',autocomplete:'off',onSubmit:e=>{e.preventDefault();apply();}},[
        h('h2',{id:'profile-title'},heading),btn('×',close,'x',pending.value,{'aria-label':t('关闭','Close')}),
        ...(del||pick?[h('strong',d.name||t('Codex 默认配置','Codex default')),d.baseUrl?mono(d.baseUrl+' · '+d.model):null,
          sub(del?t('删除配置及已保存的密钥。原对话仍可查看；如果正在使用此配置，将切回默认。','Removes the saved profile and key. Its chats stay readable. An active profile reverts to the default.'):t('原对话不会发给新服务。可以在历史中查看，切回对应配置后继续。','Existing chats are not sent to the new service. Switch back to resume them.'))]:editor()),
        stale||failure.value?h('p',{class:'bad small',role:'alert'},stale?t('配置已变化，请关闭并重新打开。','Settings changed. Close and reopen.'):failure.value):null,
        box('dialog-foot',[btn(t('取消','Cancel'),close,'',pending.value),h('button',{type:'submit',class:'btn '+(del?'danger':'primary'),disabled:locked.value||stale},pending.value?t('处理中…','Working…'):submit)])
      ])]:[]);
  }
  function profileRow(p){
    const enabled=(p?.id||'')===db.value.active;
    return box('profile-row'+(enabled?' enabled':''),[
      box('profile-icon',[icon(p?'globe':'terminal')]),
      box('profile-text',[group(h('strong',p?.name||t('Codex 默认配置','Codex default')),enabled?chip(t('使用中','Active'),'success'):null),
        p?h('div',{class:'mono'},p.model+(p.effort?' · '+p.effort:'')):sub(t('使用原有 Codex 登录和配置','Original Codex login and config')),
        p?sub(p.baseUrl+' · '+(p.hasKey?t('密钥已保存','Key saved'):t('免密','No key'))):null]),
      group(p?tiny(t('编辑','Edit'),()=>show('edit',p),locked.value):null,
        p?tiny(t('删除','Delete'),()=>show('delete',p),locked.value,'danger'):null,
        !enabled?tiny(t('启用','Enable'),()=>show('select',p),locked.value,'primary'):null)
    ],{key:p?.id||'default'});
  }
  function settings(){
    return h('section',{class:'card profiles'},[
      box('project-title',[group(icon('globe'),h('h2',t('模型服务','Model providers'))),tiny(t('＋ 添加第三方模型','＋ Add provider'),()=>show('edit',null),locked.value||db.value.profiles.length>=12,'primary')]),
      sub(t('适用于网页对话和新启动的终端。第三方服务须兼容流式 OpenAI Responses API；最多保存 12 个配置。','For chat and new terminals. Up to 12 custom profiles with streaming OpenAI Responses API support.')),
      locked.value&&info.value&&!pending.value?h('p',{class:'small warn'},t('请先结束正在运行的终端和网页回复，再更改模型。','Stop active terminals and finish replies before making changes.')):null,
      profileRow(null),...db.value.profiles.map(profileRow),modal()
    ]);
  }
  return {current,settings};
}
