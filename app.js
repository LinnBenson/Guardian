import {wifiPanel,editWifi} from './wifi.js'
import {auditRows,external} from './audit.js'
import * as order from './ordering.js'
import {version} from './package.json'
import {Info,GripVertical,Cable,createElement,Server,ArrowRightLeft,ScrollText,Settings,Plus,Minus,Square,X,Search,RefreshCw,Pencil,Ellipsis,Copy,Monitor,Terminal,Globe,CheckCircle2,ArrowRight,Activity,ShieldCheck,Bell,ChevronRight,Trash2,SlidersHorizontal,Clock,Power,Wifi,History,RotateCcw,Download,TriangleAlert,Play,Pause,CloudOff,Box} from 'lucide'
const $=q=>document.querySelector(q), root=$('main'),dlg=$('dialog'),host=window.chrome?.webview
const esc=s=>String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('"','&quot;').replaceAll('>','&gt;')
const icon=(i,z=18)=>createElement(i,{width:z,height:z,'stroke-width':1.75}).outerHTML
const btn=(a,i,label,t='',cls='')=>'<button type="button" data-a="'+a+'" class="'+cls+'" title="'+label+'" aria-label="'+label+'">'+icon(i)+(t?'<span>'+t+'</span>':'')+'</button>'
const clock=()=>new Date().toLocaleTimeString('zh-CN',{hour12:false})
let pane=0,checkTime=clock()
let flowPaused=false
try{flowPaused=localStorage.getItem('guardian.flowPaused')==='1'}catch{}
const healTabs=['守护状态','恢复策略','远程桌面','体检']
function option(i,label,key,values){
 const native=typeof key==='number',v=native?data.opts[key]:data.heal[key]
 const control=values?'<select aria-label="'+label+'" data-'+(native?'opt':'heal')+'="'+key+'">'+values.map(t=>'<option '+(v===t?'selected':'')+'>'+t+'</option>').join('')+'</select>':'<button role="switch" aria-label="'+label+'" aria-checked="'+v+'" data-a="'+(native?'opt':'heal-')+key+'"></button>'
 return '<div class="option">'+icon(i)+label+'<div class="push"></div>'+control+'</div>'
}
function health(){
 const onlineNodes=nodes().filter(active),waiting=nodes().filter(down),h=data.heal
 const state=live.health.RDP?'正常':'未通过'
 const broken=nodes().reduce((k,n)=>k+n.rules.filter(r=>problem(n,r)).length,0), badPorts=Object.values(live.ports||{}).filter(p=>p.Status!=='正常').length+Object.keys(live.failures||{}).length
 const alerts=live.health.Resources?.Warning||!live.health.RDP||broken>0||live.mirror===false||live.diagnosis?.Failed||['late','disabled'].includes(live.diagnosis?.Task)||waiting.length>0||!live.health.Online||live.health.RemoteSince>0||Object.keys(live.failures).length>0||Object.values(live.ports||{}).some(p=>p.Status!=="正常")
 const summary=data.stopped?'FRP 已停止':data.until?'维护中':alerts?'需要关注':'守护运行中'
 const tiles=[
 [Server,'FRP 节点',onlineNodes.length+' / '+nodes().length+' 在线',waiting.length?'重连中':onlineNodes.length?'正常':'待连接','nav0'],
 [ArrowRightLeft,'隧道',onlineNodes.reduce((s,n)=>s+n.rules.filter(r=>ruleUp(n,r)).length,0)+' 条通过检查',broken?broken+' 条异常':data.opts[8]?'监测中':'未监测',broken?'seeProblems':'nav1'],
 [Cable,'本机转发',(data.forwards.filter(r=>r.on).length+Object.keys(live.ports||{}).length)+' 条规则',badPorts?badPorts+' 条异常':h.forward||h.windows?'守护中':'未守护','nav2'],
 [Monitor,'远程桌面','RDP · '+live.health.Port,h.rdp?state:'未守护','pane2'],
 [Wifi,'网络',live.health.Online?'互联网可用':'互联网未验证',h.wifi?'守护中':'未守护','pane1'],
 [ShieldCheck,'后台守护','Guardian',h.watch?'守护中':'未守护','pane3']]
 const entries=data.logs.filter(l=>l[3]||/复检|恢复|重连|连接超时/.test(l[2])).slice(0,3)
 return '<div class="healthTop '+(alerts?'attention':'')+'"><b>'+icon(alerts?Activity:ShieldCheck,29)+'</b><div><h3>'+summary+'</h3><small>上次检查　'+checkTime+'</small></div><div class="push"></div>'+btn('inspect',RefreshCw,'立即检查','立即检查','outline')+'</div><div class="healthTiles">'+tiles.map(([i,name,sub,status,a],k)=>'<button data-a="'+a+'"><b class="tile c'+k%3+'">'+icon(i,20)+'</b><div>'+name+'<small>'+sub+'</small></div><em class="'+(/未|待/.test(status)?'off':/正常|守护中|监测中/.test(status)?'ok':'pending')+'">'+status+'</em>'+icon(ChevronRight,15)+'</button>').join('')+'</div><div class="healHistory"><h3>最近记录'+btn('nav4',ChevronRight,'查看日志','全部日志')+'</h3>'+entries.map(([t,n,m,w])=>'<div>'+icon(w?TriangleAlert:CheckCircle2,15)+'<small>'+esc(t)+'</small><span>'+esc(n)+'</span>'+esc(m)+'</div>').join('')+'</div>'
}
function policies(){
 const hours=['关闭','1 小时','2 小时','6 小时','24 小时']
 return '<h4>FRP 与网络</h4>'+option(RefreshCw,'节点断线自动重连',6)+option(RotateCcw,'frpc 异常退出后重启',7)+option(Activity,'隧道健康检查',8)+option(Clock,'检测间隔',9,['15 秒','30 秒','60 秒'])+option(Cable,'恢复 Guardian 转发监听','forward')+option(Monitor,'修复 Windows 端口转发','windows')+option(RefreshCw,'跟踪已匹配的 WSL 地址','wsl')+option(Wifi,'Wi-Fi 自动重连','wifi')+option(ShieldCheck,'守护进程异常恢复','watch')+'<h4>持续故障时重启电脑</h4>'+option(CloudOff,'全部远程入口持续失联',10,hours)+option(Globe,'互联网持续断开',11,hours)
}
function healing(){
 return '<article class="healing"><div class="head"><h2>自愈中心</h2><div class="switcher">'+healTabs.map((s,k)=>btn('pane'+k,[Activity,SlidersHorizontal,Monitor,CheckCircle2][k],s,s,k===pane?'current':'')).join('')+'</div></div><div class="scroll" id="healScroll">'+[health,policies,desktop,audit][pane]()+'</div></article>'
}
let live={},data,selected=0,tab=0,group=0,query='',toastTimer,waiting=false,signature='',connected=false
const nodes=()=>data.nodes,cur=()=>nodes()[selected],state=n=>live.states?.[n.name]||{},active=n=>!!state(n).Connected&&!n.paused&&!data.stopped,down=n=>!active(n)&&!n.paused&&!data.stopped
const localAddress=r=>{const t=r.host||'127.0.0.1';return (t.includes(':')?'['+t+']':t)+':'+r.local}
const checkedRDP=(n,r)=>Object.hasOwn(state(n).RDPChecks||{},r.name)
let problemsOnly=false, warningsOnly=false
function tunnelStatus(n,r){
 const s=state(n)
 if(data.stopped||n.paused)return ['off','已暂停',Pause]
 if(!active(n))return ['pending','节点未连接',TriangleAlert]
 if(!s.Registered?.[r.name])return ['pending','隧道未注册',TriangleAlert]
 if(checkedRDP(n,r))return s.RDPChecks[r.name]?['ok','RDP 协议正常',CheckCircle2]:['pending','RDP 未通过检查',TriangleAlert]
 if(!data.opts[8])return ['off','已注册 · 本机检测已关闭',Minus]
 if(s.Local?.[r.name]===false)return ['pending','本地目标无法连接',TriangleAlert]
 return s.Local?.[r.name]===true?['ok','本地目标可达',CheckCircle2]:['off','等待检测',Clock]
}
const problem=(m,r)=>tunnelStatus(m,r)[0]==='pending'
const ruleUp=(n,r)=>tunnelStatus(n,r)[0]==='ok'
function toast(t){$('aside').textContent=t;clearTimeout(toastTimer);toastTimer=setTimeout(()=>$('aside').textContent='',3600)}
let pendingEdit, originalConfig, draft
function rpc(op,extra={}){
 if(!host)return
 if(op==='put'||op==='retry'){
  waiting=true;root.inert=true
  pendingEdit={op,extra:structuredClone(extra),restore:draft}
 }
 host.postMessage('rpc:'+JSON.stringify({op,...extra}))
}
function remoteWarning(v){
 const edit=pendingEdit
 const warning=document.createElement('dialog')
 warning.innerHTML='<form><h3>远程连接可能中断</h3><p>受影响的节点：'+esc(v.affected.join('、'))+'</p><p>这些节点上的所有隧道都可能断开。如果你正通过其中一个节点连接，请先确认有其他可用入口。</p><p>启用中的节点会自动重连并复检。主动暂停或停止的节点将保持停用。</p><div class="end"><button type="button" class="outline" autofocus>取消</button><button type="button" class="primary">仍然执行</button></div></form>'
 document.body.append(warning)
 const [cancel,proceed]=warning.querySelectorAll('button')
 cancel.onclick=()=>warning.close()
 proceed.onclick=()=>warning.close('apply')
 warning.onclose=()=>{
  warning.remove()
  if(pendingEdit!==edit)return
  if(warning.returnValue==='apply'){
   host.postMessage('rpc:'+JSON.stringify({op:edit.op,...edit.extra,confirmation:v.confirmation}))
   return
  }
  pendingEdit=null;waiting=false;root.inert=false
  update({...live,config:structuredClone(originalConfig)})
  edit.restore?.()
 }
 warning.showModal()
}
function payload(){
 const {nodes,opts,heal,forwards,rev,bot,chat,pulse,stopped,wifi,notice}=data
 return {nodes:nodes.map(({name,ip,port,token,paused,rules})=>({name,ip,port,token,paused:!!paused,rules})),opts,heal,forwards,rev,bot,chat,pulse,stopped,wifi,notice}
}
function save(){
 if(!connected||waiting)return
 let next=payload()
 if(JSON.stringify(next)!==signature)rpc('put',{data:next})
}
function log(){}
// A poll must never replace the control between pointerdown and click.
const pressed=new Set()
document.addEventListener('pointerdown',e=>pressed.add(e.pointerId),true)
for(const type of ['pointerup','pointercancel'])document.addEventListener(type,e=>pressed.delete(e.pointerId),true)
window.addEventListener('blur',()=>pressed.clear())
let userWifi={names:[]},sharing=null
function refreshNetworks(){
 host?.postMessage('userWifi:')
 rpc('wifi')
}
function connectNetwork(i){
 const name=data.wifi?.[i],previous=live.wireless?.Current
 if(!name||!previous||name===previous||waiting||live.switching)return
 const message='<p>从「'+esc(previous)+'」切换到「'+esc(name)+'」。远程桌面可能短暂中断。</p><p>后台将验证目标 Wi-Fi 的互联网连接和原本可用的远程入口，失败时尝试返回原网络。原热点不可用时可能无法回退。此操作不会改变优先级。</p>'
 modal('确认切换 Wi-Fi',message,()=>{
  rpc('wifiConnect',{name,previous,data:{rev:data.rev}})
 },'确认切换')
}
function shareNetwork(i){
 const name=userWifi.names[i]
 if(!name||sharing||waiting)return
 if(!data.wifi?.includes(name)&&data.wifi?.length>=32)return toast('最多添加 32 个网络')
 modal('共享 Wi-Fi 配置','<p>将「'+esc(name)+'」设为本机所有用户可用，并加入连接优先级。其他账户也能使用此网络，移出优先级后仍会共享。</p>',()=>{
  const request=sharing={name,confirmed:false}
  setTimeout(()=>{
   if(sharing!==request)return
   sharing=null;root.inert=waiting
   toast(request.confirmed?'已共享，后台尚未确认，请刷新后检查优先级':'共享超时，请刷新检查网络配置')
  },35000)
  root.inert=true
  host.postMessage('userWifi:'+name)
 },'共享并添加')
}
function update(v){
 if(!v||typeof v!=='object')return
 if(v.userWifi){
  userWifi={names:v.names||[],problem:v.problem}
  if(v.problem){
   sharing=null;root.inert=waiting
   toast(v.problem)
  }else if(v.shared){
   // 服务异步刷新。只在回读到同名配置后写入优先级。
   if(sharing?.name===v.shared)sharing.confirmed=true
   rpc('wifi')
  }
  if(connected&&!pressed.size&&!dlg.open&&!order.busy())render(true)
  return
 }
 if(v.replyTo==='get'&&(pressed.size||pendingEdit))return
 if(v.portProxy){
 sysBusy=false;sysError=v.error||''
 if(v.error)toast(v.error)
 else{sysRules=v.rules;if(v.changed){rpc('ports');toast('Windows 规则已回读确认');setTimeout(()=>nativePort(),1300)}}
 if(tab===2&&systemMode&&!dlg.open&&!pressed.size){let scroll=$('.scroll')?.scrollTop||0;render(true);$('.scroll').scrollTop=scroll}
 return
 }
 if(v.error){
 if(v.confirmation&&pendingEdit)return remoteWarning(v)
 pendingEdit=null
 waiting=false;root.inert=false
 if(v.offline){connected=false;root.innerHTML='<div class="empty">后台服务未连接，正在重试…</div>';if(dlg.open)dlg.close()}
 else{toast(v.error);rpc('get')}
 return
 }
 if(!v.config||order.busy())return
 if(v.degraded){
 connected=false;waiting=false;root.inert=false;if(dlg.open)dlg.close()
 root.innerHTML='<header><b>Guardian</b><div class="push"></div>'+btn('min',Minus,'最小化')+btn('close',X,'关闭窗口')+'</header><div class="empty">'+icon(ShieldCheck,36)+'<h2>配置暂时不可用</h2><p>已暂停连接和自动修复，每 30 秒重新检查。</p><p>请检查数据目录权限或恢复有效的加密配置。</p></div>'
 return
 }
 const lastNotice=v.notices?.[0]
 if(connected&&lastNotice?.Title?.includes('通知测试')&&JSON.stringify(lastNotice)!==JSON.stringify(live.notices?.[0]))toast('Telegram 测试 · '+lastNotice.Result)
 if(connected&&!waiting&&(dlg.open||$('.menu')||document.activeElement?.matches('input,select')))return
 if(waiting&&pendingEdit&&v.replyTo!==pendingEdit.op)return
 const polling=connected&&!waiting&&v.replyTo==='get'&&data.rev===v.config.rev
 pendingEdit=null;originalConfig=structuredClone(v.config)
 waiting=false;root.inert=false;connected=true
 let restore=order.remember(),find=data?.find
 if(live.manualWifi?.Active&&v.manualWifi?.Finished&&!v.manualWifi.Active)toast(v.manualWifi.Message)
 live=v;data=v.config;if(data.heal.windows&&data.heal.wsl&&Object.keys(live.ports||{}).length)host.postMessage("discover");data.logs=v.logs||[];data.find=find
 data.nodes.forEach(n=>{n.code=n.name.slice(0,2);n.ms=state(n).MS||'—'})
 selected=Math.min(selected,Math.max(0,nodes().length-1))
 signature=JSON.stringify(payload());checkTime=v.health.Checked?new Date(v.health.Checked*1000).toLocaleTimeString():'检测中'
 host.postMessage(data.opts[3]?'tray':'windowClose')
 host.postMessage(!data.opts[1]?'autoOff':data.opts[2]?'autoHide':'autoShow')
 host.postMessage(data.opts[4]?'remember':'forget')
 render(polling);restore()
 if(sharing){
  root.inert=true
  if(sharing.confirmed&&live.wireless?.Profiles?.includes(sharing.name)){
   const name=sharing.name
   sharing=null;root.inert=false
   if(!data.wifi?.includes(name)){
    if(data.wifi?.length>=32)return toast('已共享，优先列表已满')
    ;(data.wifi??=[]).push(name)
    save();render()
   }
  }
 }
}
function desktop(){
 const h=live.health
 return '<div class="healthTop"><b>'+icon(Monitor,28)+'</b><div><h3>远程桌面</h3><small>TermService · TCP '+(h.Port||'—')+'</small></div><div class="push"></div><strong>'+(h.RDP?'协议正常':'未通过检查')+'</strong></div>'+option(ShieldCheck,'服务停止时尝试启动','rdp')+option(Activity,'故障判定','threshold',['连续 2 次','连续 3 次','连续 5 次'])+option(Clock,'重试冷却','cool',['1 分钟','5 分钟','10 分钟'])+'<p>检测到远程会话时跳过服务恢复。不会自动启用被禁用的远程桌面。</p>'+nodes().map(n=>'<div class="option">'+icon(Server)+esc(n.name)+'<div class="push"></div>'+(state(n).RDP?'RDP 协议正常':'未验证')+'</div>').join('')
}
function audit(){
 return '<div class="head"><h3>无人值守体检</h3><div class="push"></div>'+btn('inspect',RefreshCw,'刷新系统与连接状态','立即检查','outline')+btn('repair',RotateCcw,'修复已停止的进程和监听','安全修复','outline')+'</div>'+auditRows(data,live,esc,btn,Copy)
}
function credentials(){
 modal('连接 Telegram','<label>Bot Token<input type="password" autocomplete="off" name="bot" placeholder="'+(live.telegram?'留空保持原值':'填写机器人令牌')+'"></label><label>Chat ID<input name="chat" placeholder="'+(live.telegram?'留空保持原值':'填写接收方 ID')+'"></label><small>多个 ID 用英文逗号分隔。群组话题使用 ID:话题号。</small>',v=>{v.chat=v.chat.replaceAll('，',',').replace(/\s/g,'');v.bot=v.bot.trim();if(!live.telegram&&(!v.bot||!v.chat))return '请填写机器人令牌和接收方 ID';Object.assign(data,v);if(v.bot&&v.chat)data.opts[12]=true})
}

const search=()=>'<label class="search">'+icon(Search,16)+'<input id="search" type="search" aria-label="搜索" placeholder="搜索" value="'+esc(query)+'"></label>'

const nav=['节点','全部隧道','本机端口转发','自愈中心','连接日志','设置']
// Preserve focus, pointer targets and animations on periodic status updates.
function patchStatus(parent,next){
 const old=[...parent.childNodes]
 const fresh=[...next.childNodes]
 for(let i=0;i<Math.max(old.length,fresh.length);i++){
  const a=old[i],b=fresh[i]
  if(!a){parent.append(b);continue}
  if(!b){a.remove();continue}
  if(a.nodeName==="DETAILS"&&b.nodeName==="DETAILS")b.open=a.open
  if(a.isEqualNode(b))continue
  if(a.nodeName!==b.nodeName||a.nodeType!==1||a.dataset?.a!==b.dataset?.a||a.matches('svg,select,input')){
   a.replaceWith(b);continue
  }
  for(const key of a.getAttributeNames())if(!b.hasAttribute(key))a.removeAttribute(key)
  for(const attr of b.attributes)if(a.getAttribute(attr.name)!==attr.value)a.setAttribute(attr.name,attr.value)
  patchStatus(a,b)
 }
}
function render(polling=false){
 const expanded=!!$(".tgGroups")?.open,noticeScroll=$(".tgPage")?.parentElement.scrollTop||0
 let online=nodes().filter(active),count=ns=>ns.reduce((s,n)=>s+n.rules.length,0)
 const markup='<header><img src="icon.png"><b>Guardian</b><small class="adminTag">管理员</small><small class="modeTag">'+(live.health.ClientMissing?'frpc 文件异常':live.health.ClockUnsafe?'请检查系统时间':data.stopped?'FRP 已停用':data.until?'维护模式':'')+'</small><div class="push"></div>'+btn('min',Minus,'最小化')+btn('max',Square,'最大化或还原')+btn('close',X,'关闭窗口')+'</header><div class="workspace"><nav>'+[Server,ArrowRightLeft,Cable,ShieldCheck,ScrollText,Settings].map((i,k)=>btn('nav'+k,i,nav[k],'',k===tab?'chosen':'')).join('')+'</nav>'+[home,all,forwards,healing,logs,settings][tab]()+'</div><footer>'+icon(ShieldCheck,16)+(data.stopped?'已停止 ':data.until?'维护中 ':'服务运行中 ')+icon(Server,15)+online.length+' / '+nodes().length+icon(ArrowRightLeft,15)+online.reduce((total,n)=>total+n.rules.filter(r=>ruleUp(n,r)).length,0)+' / '+count(nodes())+'<div class="push"></div>'+btn('power',Power,data.stopped?'启动 FRP':'停止 FRP',data.stopped?'启动 FRP':'停止 FRP')+btn('maint',Clock,'维护模式',data.until?'恢复守护':'维护')+icon(Clock,14)+'<time>'+clock()+'</time>'+btn('notify',Bell,'通知设置')+'</footer>'
 if(polling===true){const t=document.createElement('template');t.innerHTML=markup;patchStatus(root,t.content)}else root.innerHTML=markup
 if(expanded&&$('.tgGroups')){$('.tgGroups').open=true;$('.tgPage').parentElement.scrollTop=noticeScroll}
 $('header').onmousedown=e=>{if(!e.target.closest('button')&&e.button===0)host?.postMessage('drag')}
 $('header').ondblclick=e=>{if(!e.target.closest('button'))host?.postMessage('max')}
 applyFilter()
 if($('#search'))$('#search').oninput=e=>{query=e.target.value;applyFilter()}
 for(const el of document.querySelectorAll('.tunnel>div:first-child,.tunnel>span:not(.check),.node div:not(.push) span,.head h2,.logs span'))if(!el.title)el.title=el.innerText
}
function applyFilter(){
 const text=query.trim().toLowerCase()
 document.querySelectorAll('[data-find]').forEach(el=>el.hidden=!el.dataset.find.toLowerCase().includes(text)||(tab===1&&problemsOnly&&el.dataset.level!=='pending')||(tab===4&&warningsOnly&&el.dataset.warn!=='true'))

}
function home(){let n=cur();return '<section><h3>节点 <small>'+nodes().length+'</small>'+btn('search',Search,'搜索节点')+'</h3>'+(query||data.find?search():'')+'<div class="scroll">'+nodes().map((m,i)=>'<button data-find="'+esc(m.name+' '+m.ip)+'" data-a="sel'+i+'" class="node '+(i===selected?'selected':'')+'"><b class="badge c'+i%3+'">'+esc(m.code)+'<i class="'+(active(m)?'':'warn')+'"></i></b><div><span>'+esc(m.name)+'</span><small>'+esc(m.ip)+'</small></div><div class="push latency">'+icon(Activity,16)+'<small>'+(data.stopped||m.paused?'暂停':down(m)?'未连接':+m.ms?m.ms+' ms':'检测中')+'</small></div></button>').join('')+'</div>'+btn('new',Plus,'添加节点','添加节点','outline')+'</section><article>'+(n?detail(n):'<div class="empty">'+icon(Server,40)+'还没有节点'+btn('new',Plus,'添加节点','添加节点','primary')+'</div>')+'</article>'}
function detail(n){
 let fail=!active(n)||!+n.ms,history=(state(n).History||[]).slice(-48),peak=Math.max(25,...history)
 return '<div class="head"><h2>'+esc(n.name)+'</h2><small>'+esc(n.ip)+':'+n.port+'</small>'+btn('addr',Copy,'复制服务器地址')+'<div class="push"></div>'+btn('retry',RefreshCw,'重连')+btn('edit',Pencil,'编辑节点')+btn('menu',Ellipsis,'节点操作')+'</div>'+connectionMap(n)+'<div class="toolbar"><h3>隧道 <small>'+n.rules.length+'</small></h3>'+btn('rule',Plus,'添加隧道','添加隧道','primary')+'</div>'+table(false)+'<div class="trend">'+icon(Activity)+'<div>延迟<b>'+(fail?'—':n.ms+' ms')+'</b></div><div class="bars">'+history.map(ms=>'<i title="'+(ms?ms+' ms':'未测得延迟')+'" style="height:'+(ms?Math.max(4,38*ms/peak):2)+'px"></i>').join('')+'</div>近期</div>'
}

function table(full){
 let server=full&&order.currentServer(nodes())
 let rows=order.ordered(nodes()).filter(({m,i})=>full?(!server||m.name===server):i===selected).map(({m,i,r,j,key})=>{let id=i+'-'+j;const [level,msg,glyph]=tunnelStatus(m,r);return '<div data-level="'+level+'" class="line tunnel" data-sort="'+esc(key)+'" data-find="'+esc([m.name,m.ip,r.name,localAddress(r),r.remote].join(' '))+'"><div><b class="tile '+(r.local===22?'c1':'')+'">'+icon(r.local===22?Terminal:Monitor)+'</b>'+esc(r.name)+'</div><button type="button" class="sortHandle" title="拖动排序 · Alt + ↑ / ↓" aria-label="排序 '+esc(r.name)+'">'+icon(GripVertical,16)+'</button>'+(full?'<span>'+esc(m.name)+'</span>':'')+'<span title="'+esc(localAddress(r))+'">'+esc(localAddress(r))+'</span>'+icon(ArrowRight,16)+'<span>'+(full?esc(m.ip)+':':'')+r.remote+'</span>'+'<span class="check '+level+'" aria-label="'+msg+'" title="'+msg+'">'+icon(glyph,17)+'</span>'+'<div>'+btn('copy'+id,Copy,'复制远程地址')+btn('mod'+id,Pencil,'编辑隧道')+btn('del'+id,Trash2,'删除隧道')+'</div></div>'}).join('')
 return '<div class="grid '+(full?'full':'')+'"><div class="line labels"><span>服务</span>'+(full?'<span>节点</span>':'')+'<span>本地主机与端口</span><span></span><span>远端入口</span><span>状态</span><span></span></div><div class="scroll">'+(rows||'<p>暂无隧道</p>')+'</div></div>'
}
function filterButton(action,label,on){return '<button class="filterToggle" aria-pressed="'+on+'" data-a="'+action+'">'+icon(TriangleAlert,15)+label+'</button>'}
function all(){return '<article><div class="head"><h2>全部隧道</h2><div class="push"></div>'+filterButton('problems','只看异常',problemsOnly)+search()+btn(nodes().length?'rule':'new',Plus,'添加',nodes().length?'添加隧道':'添加节点','primary')+'</div>'+order.filters(nodes(),esc)+table(true)+'</article>'}
function logs(){return '<article><div class="head"><h2>连接日志</h2><div class="push"></div>'+filterButton('warnings','只看告警',warningsOnly)+search()+btn('export',Download,'导出日志','导出','outline')+'</div><div class="logs labels"><span>时间</span>状态<span>来源</span>事件</div><div class="scroll">'+data.logs.map(([t,n,m,w])=>'<div class="logs" data-warn="'+!!w+'" data-find="'+esc([t,n,m].join(' '))+'"><span>'+esc(t)+'</span><b class="tile '+(w?'warn':'c1')+'">'+icon(w?TriangleAlert:CheckCircle2)+'</b><span>'+esc(n)+'</span>'+esc(m)+'</div>').join('')+'</div></article>'}
const prefs=['常规','连接恢复','通知','Wi-Fi 信息','关于'],items=['开机启动 frpc','登录后显示托盘图标','启动时最小化','关闭窗口时收至托盘','记住窗口尺寸','日志保留','断线自动重连','frpc 异常退出后重启','隧道健康检查','检测间隔','全部远程入口失联后重启电脑','持续断网后重启电脑','Telegram 通知','节点离线','连接恢复','电脑重启']
function settings(){return '<section><h3>设置</h3>'+prefs.map((s,k)=>k===1?"":btn('pref'+k,[SlidersHorizontal,RefreshCw,Bell,Wifi,Info][k],s,s,group===k?'selected':'')).join('')+'</section><article><div class="head"><h2>'+prefs[group]+'</h2><div class="push"></div>'+(group===4||group===2?'':'<small>自动保存</small>')+'</div><div class="scroll">'+(group===2?telegramView(data,live,esc):group===4?about():group===3?wifiPanel(data,live,btn,esc,option,userWifi):'')+items.map((s,i)=>{if(i===0||i>=12||Math.floor(i/6)!==group)return '';let v=data.opts[i];return '<div class="option"><b class="tile c'+i%3+'">'+icon([Power,Box,Minus,X,Monitor,History,RefreshCw,RotateCcw,Activity,Clock,CloudOff,Globe,Bell,TriangleAlert,CheckCircle2,Power][i])+'</b>'+s+'<div class="push"></div>'+(typeof v==='boolean'?'<button role="switch" aria-label="'+s+'" aria-checked="'+v+'" data-a="opt'+i+'"></button>':'<select data-opt="'+i+'">'+(i===5?['3 天','7 天','30 天']:i===9?['15 秒','30 秒','60 秒']:['关闭','1 小时','2 小时','6 小时','24 小时']).map(o=>'<option '+(o===v?'selected':'')+'>'+o+'</option>').join('')+'</select>')+'</div>'}).join('')+'</div></article>'}

function modal(title,body,fn,label='保存',restore){
 dlg.innerHTML='<form><h3>'+esc(title)+btn('cancel',X,'取消')+'</h3>'+body+'<output></output><div class="end">'+btn('cancel',X,'取消','取消','outline')+'<button class="primary">'+label+'</button></div></form>'
 dlg.querySelector('form').onsubmit=e=>{e.preventDefault();const values=Object.fromEntries(new FormData(e.target))
 if(values.name!=null&&!/^[\p{L}\p{N}_ .-]{1,48}$/u.test(values.name.trim())){ $('output').textContent='名称请使用文字、数字、空格、点、横线或下划线';return }
 let error=fn(values);if(error){$('output').textContent=error;return}dlg.close();draft=restore&&(()=>restore(values));try{save()}finally{draft=null}render()}
 dlg.showModal()
}
const input=(s,k,v='',num=false)=>'<label>'+s+'<input required name="'+k+'" value="'+esc(v)+'" '+(num?'type="number" min="1" max="65535"':'maxlength="48" pattern=".*\\S.*"')+'></label>'
function targetInput(value='127.0.0.1'){
 const hosts=[...new Set(['127.0.0.1','localhost','::1',...(live.health.IP||'').split(', ').filter(Boolean),...nodes().flatMap(n=>n.rules.map(r=>r.host).filter(Boolean))])]
 return '<label>本地主机<input name="host" required spellcheck="false" maxlength="253" list="local-targets" placeholder="IP 或主机名" value="'+esc(value)+'"></label><datalist id="local-targets">'+hosts.map(v=>'<option value="'+esc(v)+'"></option>').join('')+'</datalist>'
}
function validateHost(v){
 let text=v.host.trim()
 if(text.startsWith('[')&&text.endsWith(']')&&text.includes(':'))text=text.slice(1,-1)
 if(!text||/[\\/\s?#@]/.test(text))return '请填写 IP 或主机名，不要包含协议、路径或端口'
 if(text.includes(':')){try{const ip=new URL('http://['+text+']/');text=ip.hostname.slice(1,-1)}catch{return 'IPv6 地址无效，请将端口单独填写'}}
 else if(/^[\d.]+$/.test(text)){if(text.split('.').length!==4||text.split('.').some(x=>!x||String(+x)!==x||+x>255))return 'IPv4 地址无效'}
 else if(!text.split('.').every(x=>/^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/i.test(x)))return '主机名格式无效'
 if(['::','0.0.0.0','255.255.255.255'].includes(text))return '请填写具体的目标地址'
 v.host=text
}
function nodeForm(n){modal(n?'编辑节点':'添加节点',input('名称','name',n?.name)+input('服务器 IPv4','ip',n?.ip||'')+input('控制端口','port',n?.port||7000,true)+'<label>FRP 令牌<input name="token" type="password" autocomplete="off" placeholder="新增、改名或修改地址时必填"></label>',v=>{

 v.ip=v.ip.trim()
 if(new TextEncoder().encode(v.token).length>1024)return '令牌长度不能超过 1024 字节'
 if(!n&&nodes().length>=32)return '最多添加 32 个节点'
 if((!n||n.name!==v.name.trim()||n.ip!==v.ip||n.port!==+v.port)&&!v.token)return '新增节点、改名或修改服务器地址时，请填写 FRP 令牌'
 if(n?.rules.some(r=>r.remote===+v.port))return '远端端口不能与控制端口相同'
 if(v.ip.split('.').length!==4||!v.ip.split('.').every(t=>/^(0|[1-9]\d{0,2})$/.test(t)&&+t<=255))return '请填写有效的 IPv4 地址'
 if(nodes().some(a=>a!==n&&(a.name===v.name.trim()||a.ip===v.ip&&a.port===+v.port)))return '节点名称或地址重复'
 let m=n||{rules:[]}
 Object.assign(m,{token:v.token||undefined,name:v.name.trim(),ip:v.ip,port:+v.port,code:n?.code||v.name.trim().slice(0,2).toUpperCase()})
 if(!n)selected=nodes().push(m)-1
 tab=0;query='';log(n?'已更新节点':'已添加节点')
})}
function ruleForm(i,j){let r=nodes()[i]?.rules[j];modal(r?'编辑隧道':'添加隧道','<label>节点<select name="node">'+nodes().map((m,k)=>'<option value="'+k+'" '+(k===i?'selected':'')+'>'+esc(m.name)+'</option>').join('')+'</select></label>'+input('服务','name',r?.name??'')+targetInput(r?.host||'127.0.0.1')+input('本机端口','local',r?.local??'',true)+input('远端端口','remote',r?.remote??'',true),v=>{
 let error=validateHost(v);if(error)return error
 let m=nodes()[v.node];if((!r||i!==+v.node)&&m.rules.length>=128)return '单个节点最多 128 条隧道';if(m.port===+v.remote||m.rules.some(x=>x!==r&&(x.remote===+v.remote||x.name===v.name.trim())))return '名称或远端端口已占用'
 let obj={name:v.name.trim(),host:v.host,local:+v.local,remote:+v.remote}
 if(r&&i===+v.node)Object.assign(r,obj);else{if(r)nodes()[i].rules.splice(j,1);m.rules.push(obj)}
 selected=+v.node;query='';problemsOnly=false;if(tab===1&&order.currentServer(nodes()))order.resetFilter(m.name);log('已保存隧道 · '+obj.name,m)
},'保存',values=>{
 ruleForm(i,j)
 for(const [key,value] of Object.entries(values))dlg.querySelector('form').elements.namedItem(key).value=value
})
 if(!r)dlg.querySelector('[name=local]').focus()
}
let suppressMenu=false
document.addEventListener('pointerdown',e=>{suppressMenu=!!(e.target.closest('[data-a=menu]')&&$('.menu:popover-open'))},true)
window.addEventListener('resize',()=>$('.menu:popover-open')?.hidePopover())
function menu(point){
 if(!point&&suppressMenu){suppressMenu=false;return}
 const pop=document.createElement('div'),trigger=$('[data-a=menu]')
 const rect=trigger.getBoundingClientRect()
 pop.className='menu';pop.popover='auto';pop.setAttribute('role','menu')
 pop.innerHTML=btn('edit',Pencil,'编辑节点','编辑节点')+btn('retry',RefreshCw,'重连','重连')+btn('pause',cur().paused?Play:Pause,'切换连接',cur().paused?'恢复连接':'暂停连接')+btn('remove',Trash2,'删除节点','删除节点')
 document.body.append(pop)
 const choices=[...pop.querySelectorAll('button')]
 choices.forEach(b=>b.setAttribute('role','menuitem'))
 pop.showPopover()
 const w=pop.offsetWidth,h=pop.offsetHeight
 const x=point?.clientX??rect.right-w,y=point?.clientY??rect.bottom+5
 pop.style.left=Math.max(8,Math.min(x,innerWidth-w-10))+'px'
 pop.style.top=Math.max(8,Math.min(y,innerHeight-h-10))+'px'
 choices[0].focus()
 pop.onkeydown=e=>{
  const i=choices.indexOf(document.activeElement)
  const next={ArrowDown:(i+1)%choices.length,ArrowUp:(i+choices.length-1)%choices.length,Home:0,End:choices.length-1}[e.key]
  if(next!==undefined){e.preventDefault();choices[next].focus()}
  if(e.key==='Escape')trigger.focus()
  if(e.key==='Tab')pop.hidePopover()
 }
 pop.ontoggle=e=>{if(e.newState==='closed')pop.remove()}
}

async function copy(s){try{await navigator.clipboard.writeText(s);toast('已复制 '+s)}catch{toast(s)}}
let systemMode=true,sysRules=null,sysBusy=false,sysError=''
function nativePort(op='list',before=null,after=null){
 if(sysBusy)return
 sysBusy=true;host.postMessage('ports:'+JSON.stringify({op,before,after}))
}
function systemPanel(){
 const addr=(ip,p)=>ip.includes(':')?'['+ip+']:'+p:ip+':'+p
 const rows=(sysRules||[]).map((r,i)=>{
 const report=live.ports?.[[r.kind,r.bind,r.port].join('|')]
 const valid=report&&report.Dest===r.dest&&report.To===r.to
 const status=valid?report.Status:(r.listening?'已监听':'检查中')
 const info=valid?[report.WSL,report.Recovery,report.PID?'PID '+report.PID:'',status==='目标离线'?'入口已监听，目标 TCP 无响应':''].filter(Boolean).join(' · '):''
 const from=esc(addr(r.bind,r.port)),to=esc(addr(r.dest,r.to))
 return '<div class="line" data-find="'+from+' '+to+'"><div><b class="tile">'+icon(Cable)+'</b>'+esc(r.kind)+'</div><span title="'+from+'">'+from+'</span>'+icon(ArrowRight,16)+'<span title="'+to+'">'+to+(valid&&report.WSL?'<small class="wslTag">'+esc(report.WSL)+'</small>':'')+'</span><span title="'+esc(info)+'" class="'+(status==='正常'?'ok':'pending')+'">'+esc(status)+'</span><div>'+btn('sysCopy'+i,Copy,'复制监听地址')+btn('sysEdit'+i,Pencil,'编辑 Windows 转发')+btn('sysDel'+i,Trash2,'删除 Windows 转发')+'</div></div>'
 }).join('')
 return '<div class="grid"><div class="line labels"><span>类型</span><span>监听地址</span><span></span><span>转发目标</span><span>状态</span><span></span></div><div class="scroll">'+rows+'<div class="empty">'+icon(Cable,34)+(sysError?esc(sysError):!sysRules?'读取中…':rows?'没有匹配的规则':'暂无 Windows 规则')+'</div></div></div><div class="localNote">'+icon(Monitor,16)+'Windows PortProxy · TCP　'+(sysRules?.length??0)+' 条规则<div class="push"></div><button data-a="heal-windows" role="switch" aria-label="Windows 转发自愈" title="持续未监听时逐级重新应用、重建规则。目标可达且通过连接保护检查后，必要时重启 IP Helper，至少间隔 30 分钟，每 24 小时最多 6 次。" aria-checked="'+!!data.heal.windows+'"></button>自动修复 '+btn('sysFix',RefreshCw,'修复未监听的 Windows 入口','立即修复','outline')+'</div>'
}
function nativeEditor(old){
 const ip=(title,key,v,ro=false)=>'<label>'+title+'<input name="'+key+'" required maxlength="48" value="'+esc(v)+'" '+(ro?'readonly':'')+'></label>'
 const kind=old?ip('类型','kind',old.kind,true):'<label>类型<select name="kind">'+['v4tov4','v4tov6','v6tov4','v6tov6'].map(k=>'<option>'+k+'</option>').join('')+'</select></label>'
 modal(old?'编辑 Windows 转发':'添加 Windows 转发',kind+ip('监听地址','bind',old?.bind??'127.0.0.1',!!old)+(old?ip('监听端口','port',old.port,true):input('监听端口','port','',true))+ip('目标地址','dest',old?.dest??'')+input('目标端口','to',old?.to??'',true)+'<small>直接写入 Windows。所有网卡监听可能开放局域网访问，不会自动修改防火墙。</small>',v=>{
 const rule={...v,port:+v.port,to:+v.to}
 if(!Number.isInteger(rule.port)||rule.port<1||rule.port>65535)return '端口范围 1–65535'
 if(!old&&data.forwards.some(f=>f.on&&f.port===rule.port))return 'Guardian 已使用此端口'
 if(old&&rule.dest===old.dest&&rule.to===old.to)return
 nativePort(old?'set':'add',old,rule)
 },'应用到系统')
 if(!old)dlg.querySelector('[name=kind]').onchange=e=>{dlg.querySelector('[name=bind]').value=e.target.value.startsWith('v6')?'::1':'127.0.0.1'}
}
function portHeader(){
 return '<article class="local"><div class="head"><h2>本机转发</h2><div class="switcher">'+btn('sysWindows',Monitor,'Windows 系统转发','Windows',systemMode?'current':'')+btn('sysGuardian',ShieldCheck,'Guardian 转发','Guardian',systemMode?'':'current')+'</div><div class="push"></div>'+search()+(systemMode?btn('sysRefresh',RefreshCw,'刷新系统规则'):'')+btn(systemMode?'sysAdd':'localNew',Plus,'添加转发','添加转发','primary')+'</div>'
}
function forwards(){
 if(systemMode)return portHeader()+systemPanel()+'</article>'
 const rows=data.forwards.map((r,i)=>{
 const addr=r.bind+':'+r.port,target=r.dest+':'+r.to
 return '<div class="line" data-find="'+esc([r.name,addr,target].join(' '))+'"><div><b class="tile">'+icon(Cable)+'</b>'+esc(r.name)+(live.failures?.[r.port]?' ⚠':'')+'</div><span title="'+addr+' · 活动连接 '+(live.activeForwards?.[r.port]??0)+' / 128">'+addr+'</span>'+icon(ArrowRight,16)+'<span title="'+target+'">'+target+'</span><button role="switch" aria-label="启用 '+esc(r.name)+'" aria-checked="'+r.on+'" data-a="localToggle'+i+'"></button><div>'+btn('localCopy'+i,Copy,'复制监听地址')+btn('localEdit'+i,Pencil,'编辑转发')+btn('localDel'+i,Trash2,'删除转发')+'</div></div>'
 }).join('')
 return portHeader()+'<div class="grid"><div class="line labels"><span>名称</span><span>本机监听</span><span></span><span>转发目标</span><span>启用</span><span></span></div><div class="scroll">'+rows+'<div class="empty">'+icon(Cable,34)+(rows?'没有匹配的转发规则':'还没有转发规则')+'</div></div></div><div class="localNote">'+icon(Monitor,16)+'独立于 FRP 节点 · TCP 监听</div></article>'
}
function forwardForm(i){
 const r=data.forwards[i]
 modal(r?'编辑本机转发':'添加本机转发',input('规则名称','name',r?.name)+
 '<label>监听地址<select name="bind"><option>127.0.0.1</option><option '+(r?.bind==='0.0.0.0'?'selected':'')+'>0.0.0.0</option></select></label>'+
 input('监听端口','port',r?.port||'',true)+input('目标 IPv4','dest',r?.dest||'127.0.0.1')+input('目标端口','to',r?.to||'',true)+
 '<small id="scope"></small>',v=>{
 const next={name:v.name.trim(),bind:v.bind,port:+v.port,dest:v.dest.trim(),to:+v.to,on:r?.on??true}
 if(!next.name)return '请输入名称'
 if(next.dest.split('.').length!==4||!next.dest.split('.').every(t=>/^(0|[1-9]\d{0,2})$/.test(t)&&+t<=255)||next.dest==='0.0.0.0')return '请填写有效的目标 IPv4'
 const rest=data.forwards.filter(t=>t!==r)
 if(sysRules?.some(t=>t.port===next.port))return 'Windows 转发已配置该端口';if(rest.some(t=>t.port===next.port))return '该监听端口已被其他转发规则使用'
 if(rest.some(t=>t.name===next.name))return '规则名称已存在'
 const seen=new Set([next.port])
 for(let t=next;t&&t.dest.startsWith('127.');t=rest.find(a=>a.port===t.to)){
 if(seen.has(t.to))return '检测到本机转发循环'
 seen.add(t.to)
 }
 if(r)data.forwards[i]=next;else data.forwards.push(next)
 log('已保存转发 · '+next.name,{name:'本机'})
 })
 const bind=dlg.querySelector('[name=bind]')
 bind.onchange=()=>$('#scope').textContent=bind.value==='0.0.0.0'?'所有网卡 · 可能允许其他设备访问':'仅本机访问 · TCP'
 bind.onchange()
}
if(host){
 host.addEventListener('message',e=>document.body.classList.toggle('maximized',e.data==='full'))
 ;['w','e','n','nw','ne','s','sw','se'].forEach((dir,i)=>{
 const grip=document.createElement('div')
 grip.className='grip '+dir
 grip.onmousedown=e=>{if(!e.button){e.preventDefault();host.postMessage('size:'+(10+i))}}
 document.body.append(grip)
 })
}

function act(a){
 if(a==='toggleFlow'){
  flowPaused=!flowPaused
  try{localStorage.setItem('guardian.flowPaused',flowPaused?'1':'0')}catch{}
  render(true)
  return
 }
 if(['min','max','close'].includes(a)){host?.postMessage(a);return}
 if(dlg.open)dlg.close()
 let n=cur(),p=parseInt(a.match(/\d+/)?.[0]),j=+a.split('-')[1]
 if(a.startsWith("tg-"))return openNotice(a.slice(3))
 if(a==='problems'||a==='warnings'){
 if(a==='problems')problemsOnly=!problemsOnly;else warningsOnly=!warningsOnly
 render();return
 }
 if(a==='seeProblems'){tab=1;query='';problemsOnly=true;order.resetFilter();render();return}
 if(a==='nav1')problemsOnly=false
 if(a.startsWith('nav')||a==='search'||a.startsWith('sel')||a==='sysWindows'||a==='sysGuardian')query=''
 const scroll=$('#healScroll')?.scrollTop||0
 if(a.startsWith('sys')){
 let r=sysRules?.[p]
 if(a==='sysWindows'||a==='sysGuardian'){systemMode=a==='sysWindows';if(systemMode)nativePort();render();return}
 if(a==='sysRefresh'){rpc('ports');return nativePort()}
 if(a==='sysFix'){if(data.until)return toast('维护期间暂停自愈');rpc('fixPorts');toast('已请求修复未监听的系统规则');setTimeout(()=>{nativePort();rpc('get')},3000);return}
 if(sysBusy)return toast('正在读取 Windows 规则')
 if(a==='sysAdd'||a.startsWith('sysEdit'))return nativeEditor(r)
 if(a.startsWith('sysCopy'))return copy((r.bind.includes(':')?'['+r.bind+']':r.bind)+':'+r.port)
 if(a.startsWith('sysDel'))return modal('删除 Windows 转发','<p>'+esc(r.bind)+':'+r.port+' → '+esc(r.dest)+':'+r.to+'</p><small>此操作会移除该系统规则，可能中断依赖它的连接。</small>',()=>nativePort('delete',r),'确认删除')
 }
 if(a.startsWith('pane'))pane=p
 else if(a.startsWith('heal-')){
  const key=a.slice(5);data.heal[key]=!data.heal[key]

 }
 else if(a==='externalTest')return external(data,live,toast)
 else if(a==='inspect'){rpc('inspect');toast('已请求立即检测');return}
 else if(a.startsWith('local')){
 const r=data.forwards[p]
 if(a==='localNew'||a.startsWith('localEdit'))return forwardForm(p)
 if(a.startsWith('localCopy'))return copy(r.bind+':'+r.port)
 if(a.startsWith('localDel'))return modal('删除本机转发','<p>'+esc(r.name)+' · '+r.port+'</p>',()=>{data.forwards.splice(p,1);log('已删除转发 · '+r.name,{name:'本机'})},'确认删除')
 r.on=!r.on;log((r.on?'已启用':'已停用')+'转发 · '+r.name,{name:'本机'})
 }
 else if(a.startsWith('nav')){tab=p;if(p===3)pane=0;if(p===2&&systemMode){nativePort();rpc('ports')}}
 else if(a.startsWith('sel'))selected=p
 else if(a.startsWith('pref')){group=p;if(p===3)refreshNetworks()}
 else if(a.startsWith('wifiConnect'))return connectNetwork(p)
 else if(a.startsWith('wifiShare'))return shareNetwork(p)
 else if(a==='wifiRefresh'){refreshNetworks();toast('正在刷新 Windows 网络');return}
 else if(a.startsWith('wifi'))editWifi(data,live,a,p,toast)
 else if(a.startsWith('opt')){if(p===12&&!live.telegram&&!data.opts[p])return credentials();data.opts[p]=!data.opts[p];if(p===4)host?.postMessage(data.opts[p]?'remember':'forget')}
 else if(a.startsWith('mod'))return ruleForm(p,j)
 else if(a.startsWith('copy'))return copy(nodes()[p].ip+':'+nodes()[p].rules[j].remote)
 else if(a.startsWith('del'))return modal('删除隧道','<p>'+esc(nodes()[p].rules[j].name)+' · '+nodes()[p].rules[j].remote+'</p>',()=>{nodes()[p].rules.splice(j,1);log('已删除隧道',nodes()[p])},'确认删除')
 else switch(a){
 case 'search':data.find=!data.find;break
 case 'addr':return copy(n.ip+':'+n.port)
 case 'new':return nodeForm()
 case 'edit':return nodeForm(n)
 case 'rule':return ruleForm(tab===1&&order.currentServer(nodes())?nodes().findIndex(m=>m.name===order.currentServer(nodes())):selected)
 case 'menu':return menu()
 case 'pause':if(!n.paused)return modal('暂停节点','<p>此节点的全部远程入口将断开。</p>',()=>{n.paused=true},'暂停');n.paused=false;log(n.paused?'连接已暂停':'连接已恢复');break
 case 'retry':return modal('重新连接','<p>将短暂中断该节点的所有隧道。</p>',()=>{rpc('retry',{name:n.name})},'重新连接')
 case 'remove':return modal('删除节点','<p>删除 '+esc(n.name)+' 和 '+n.rules.length+' 条隧道？</p>',()=>{log('已删除节点');nodes().splice(selected,1);selected=Math.max(0,selected-1)},'确认删除')
 case 'notify':tab=5;group=2;break
 case 'power':return modal(data.stopped?'启动 FRP':'停止 FRP','<p>'+(data.stopped?'恢复所有未暂停节点。':'所有 FRP 入口会断开，重启后仍保持停止。')+'</p>',()=>{data.stopped=!data.stopped},'确认')
 case 'credentials':return credentials()
 case 'repair':rpc('repair');toast('已请求安全修复');return
 case 'test':rpc('test');toast('请在发送记录查看结果');return
 case 'maint':return modal('维护模式','<label>暂停自愈<select name="minutes"><option value="0">恢复守护</option><option value="15">15 分钟</option><option value="60">1 小时</option><option value="240">4 小时</option><option value="-1">至下次开机</option></select></label>',v=>{rpc('maintenance',{minutes:+v.minutes})})

 case 'export':{let link=document.createElement('a');link.href=URL.createObjectURL(new Blob([data.logs.map(l=>l.slice(0,3).join('  ')).join('\n')],{type:'text/plain'}));link.download='Guardian.log';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),2000);return}
 }
 save();render();if(tab===3&&!a.startsWith("pane"))$("#healScroll").scrollTop=scroll;if(a==='search')$('#search')?.focus()
}
document.onclick=e=>{let a=e.target.closest('[data-a]')?.dataset.a;if(a){e.target.closest('.menu')?.hidePopover();act(a)}else if(e.target===dlg)dlg.close()}
document.oncontextmenu=e=>{let b=e.target.closest('.node');if(b){e.preventDefault();act(b.dataset.a);menu(e)}}
document.onchange=e=>{if(e.target.dataset.heal){data.heal[e.target.dataset.heal]=e.target.value;save()}if(e.target.dataset.opt){data.opts[e.target.dataset.opt]=e.target.value;save()}}
root.innerHTML='<div class="empty">正在连接 Guardian 服务…</div>'
host?.addEventListener('message',e=>update(e.data))
rpc('get')
nativePort()
setInterval(()=>{if(!pressed.size&&!waiting&&!dlg.open&&!$('.menu')&&!document.activeElement?.matches('input,select'))rpc('get')},5000)
setInterval(()=>{if($('time'))$('time').textContent=clock()},1000)
order.setup(nodes,render,toast,keys=>{if(!waiting&&connected){data.wifi=keys;save()}})

function about(){
 return '<div class="aboutHero"><img src="icon.png" alt=""><div><div class="aboutName">Guardian <span>v'+esc(version)+'</span></div><p>FRP 连接管理与无人值守</p></div></div>'+
 [[Monitor,'运行平台','Windows · x64'],[Box,'应用版本',version],[Cable,'内置 frpc','0.62.0']].map(([i,label,value])=>'<div class="option aboutRow">'+icon(i)+label+'<div class="push"></div><span>'+esc(value)+'</span></div>').join('')
}
function connectionMap(n){
 const paused=n.paused||data.stopped, online=active(n)
 const mode=paused?'idle':online?'live':'lost'
 const labels=['本机','frpc',paused?'已停止':online?'frps'+(+n.ms?' · '+n.ms+' ms':''):'未连接']
 // 保持动画延迟固定，轮询更新延迟文字时不重设动画时间轴。
 const toggle=mode==='live'?btn('toggleFlow',flowPaused?Play:Pause,flowPaused?'播放连接动画':'暂停连接动画','','flowToggle'):''
 const rail='<svg class="signalRail" aria-hidden="true" viewBox="0 0 200 60" preserveAspectRatio="none">'+
 [17,43].map((y,i)=>{
  const d='M0 30 H14 C40 30 36 '+y+' 60 '+y+' H140 C164 '+y+' 160 30 186 30 H200'
  return '<path d="'+d+'"/><path class="packet p'+i+'" pathLength="100" d="'+d+'"/>'
 }).join('')+'<path d="M0 30H200"/><path class="packet core" pathLength="100" d="M0 30H200"/></svg>'
 return '<div class="path signalMap '+mode+(flowPaused?' still':'')+'">'+
 [Monitor,Server,Globe].map((i,k)=>'<div class="station"><b>'+icon(i,24)+'</b><span>'+labels[k]+'</span></div>').join(rail)+toggle+'</div>'
}

import {telegramView,openForm} from './telegram-view.js'
function openNotice(id){
 if(id==='now'){rpc('report');toast('请在发送记录查看结果');return}
 if(id==='history'){
 const rows=(live.notices||[]).map(x=>'<details><summary>'+esc(x.Time+' · '+x.Title+' · '+x.Result)+'</summary><p>'+esc(x.Body)+'</p></details>').join('')
 dlg.innerHTML='<div class="tgHistory"><h3>发送记录'+btn('cancel',X,'关闭')+'</h3>'+(rows||'暂无发送记录')+'</div>'
 dlg.showModal()
 return
 }
 openForm(id,data,modal,esc,dlg)
}
