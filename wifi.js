import {Cable,Power,GripVertical,Trash2,createElement,Plus,Wifi,WifiSync,RefreshCw} from 'lucide'
export function privateNetworks(names,saved){
 return [...new Set(names)].filter(n=>!saved.includes(n))
}
export function wifiPanel(data,live,btn,esc,option,user){
 const w=live.wireless||{},saved=w.Profiles||[],order=data.wifi||[]
 const trial=live.manualWifi||{}
 const recent=trial.Active||trial.Finished>Date.now()/1000-120
 const personal=privateNetworks(user.names,saved)
 function row(name,i,chosen){
 const local=personal.includes(name)
 const share=local?btn('wifiShare'+user.names.indexOf(name),Plus,'设为所有用户可用',chosen?'共享':'添加','outline'):''
 const r=live.wifiHistory?.[name],remaining=Math.ceil((r?.RetryAfter-Date.now()/1000)/60)
 const history=r?.Attempts?' · 恢复成功 '+r.Success+'/'+r.Attempts+(r.LastSuccess?' · 最近成功 '+new Date(r.LastSuccess*1000).toLocaleString():''):''
 const status=trial.Active&&trial.Target===name?'切换中':local?'仅当前用户':w.Current===name?(live.health?.Online?'已连接':'已连接 · 联网待确认'):remaining>0?'冷却 '+remaining+' 分钟':saved.includes(name)?'':'Windows 配置不可用'
 const connected=w.Current===name
 const reason=live.switching?'正在切换 Wi-Fi':connected?'当前已连接':local?'请先共享此网络':!saved.includes(name)?'网络配置不可用':!w.Current?'无法确认可回退的原网络':''
 const link=chosen?btn('wifiConnect'+i,connected?Wifi:WifiSync,esc((reason||'连接并验证')+' · '+name),'','wifiConnect').replace('<button ',reason?'<button disabled ':'<button '):''
 const actions=share+link+(chosen?
 btn('wifiRemove'+i,Trash2,'从优先列表移除'):
 share?'':btn('wifiAdd'+i,Plus,'加入优先列表','添加','outline'))
 const handle='<button type="button" class="sortHandle" title="拖动排序 · Alt + ↑ / ↓" aria-label="调整 '+esc(name)+' 的连接优先级">'+createElement(GripVertical,{width:16,height:16}).outerHTML+'</button>'
 return (chosen?'<div class="option wifiRow priority" data-sort="'+esc(name)+'">'+handle+'<b>'+(i+1)+'</b>':'<div class="option wifiRow">')+'<span title="'+esc(name+history)+'">'+esc(name)+'</span><small>'+status+'</small><div class="push"></div>'+actions+'</div>'
 }
 const status=live.uplink||{}
 const policy=(i,name,key,state)=>option(i,name,key).replace('<div class="push">','<small class="linkState">'+esc(data.until||data.stopped?'已暂停':state||'检查中')+'</small><div class="push">')
 return policy(Cable,'有线网络优先','wired',status.Wired)+policy(Power,'自动开启 Wi-Fi','radio',status.Radio)+option(Wifi,'Wi-Fi 自动重连','wifi')+
 '<div class="wifiHint">连续至少 3 次失败且持续 45 秒才尝试切换。'+esc(trial.Active?'手动切换期间暂停自动切网。':live.health?.Recovery||'')+'</div>'+
 (recent?'<div class="wifiHint wifiResult'+(trial.Failed?' failed':'')+'" role="status">'+esc(trial.Message)+'</div>':'')+
 '<div class="wifiHeading">连接优先级<small>'+order.length+' / 32</small><div class="push"></div><small>'+esc(trial.Active?'手动切换中':live.switching?'正在尝试恢复网络':!data.heal.wifi?'已关闭':data.stopped||data.until?'已暂停':w.Current?'当前连接 · '+w.Current:'')+'</small></div>'+
 '<div class="wifiHint">'+(order.length?'拖动调整连接顺序。移除不会删除 Windows 保存的网络。':'尚未指定优先网络，沿用系统自动重连。添加后仅尝试列表内的网络。')+'</div>'+
 order.map((n,i)=>row(n,i,true)).join('')+
 '<div class="wifiHeading">Windows 已保存的网络<div class="push"></div>'+btn('wifiRefresh',RefreshCw,'刷新 Wi-Fi 列表')+'</div>'+
 (w.Status?'<div class="wifiHint">'+esc(w.Status)+'</div>':'')+
 (user.problem?'<div class="wifiHint">'+esc(user.problem)+'</div>':'')+
 (personal.filter(n=>!order.includes(n)).map(n=>row(n,0,false)).join('')+saved.map((n,i)=>order.includes(n)?'':row(n,i,false)).join('')||'<div class="wifiHint">'+(saved.length||personal.length?'已全部添加':w.Status?'请在 Windows 设置里检查 Wi-Fi 配置。':'正在读取网络…')+'</div>')
}
export function editWifi(data,live,a,i,toast){
 const arr=data.wifi??=[]
 if(a.startsWith('wifiAdd')){
 const name=live.wireless?.Profiles?.[i]
 if(!name||arr.includes(name))return
 if(arr.length>=32)return toast('最多添加 32 个网络')
 arr.push(name)
 }else if(a.startsWith('wifiRemove')&&i>=0&&i<arr.length)arr.splice(i,1)
}
