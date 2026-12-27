import {ArrowUp,ArrowDown,Minus,Plus,Wifi,RefreshCw} from 'lucide'
export function wifiPanel(data,live,btn,esc,option){
 const w=live.wireless||{},saved=w.Profiles||[],order=data.wifi||[]
 function row(name,i,chosen){
 const status=w.Current===name?'已连接':saved.includes(name)?'':'Windows 配置不可用'
 const actions=chosen?
 (i?btn('wifiUp'+i,ArrowUp,'上移'):'')+(i+1<order.length?btn('wifiDown'+i,ArrowDown,'下移'):'')+btn('wifiRemove'+i,Minus,'从优先列表移除'):
 btn('wifiAdd'+i,Plus,'加入优先列表','添加','outline')
 return '<div class="option wifiRow">'+(chosen?'<b>'+(i+1)+'</b>':'')+'<span title="'+esc(name)+'">'+esc(name)+'</span><small>'+status+'</small><div class="push"></div>'+actions+'</div>'
 }
 return option(Wifi,'Wi-Fi 自动重连','wifi')+
 '<div class="wifiHeading">连接优先级<small>'+order.length+' / 32</small><div class="push"></div><small>'+esc(live.switching?'正在尝试恢复网络':!data.heal.wifi?'已关闭':data.stopped||data.until?'已暂停':w.Current?'当前连接 · '+w.Current:'')+'</small></div>'+
 '<div class="wifiHint">'+(order.length?'联网失败时从上往下尝试，恢复后停止。移除不会删除 Windows 中的网络。':'尚未指定优先网络，沿用系统自动重连。添加后仅尝试列表内的网络。')+'</div>'+
 order.map((n,i)=>row(n,i,true)).join('')+
 '<div class="wifiHeading">Windows 已保存的网络<div class="push"></div>'+btn('wifiRefresh',RefreshCw,'刷新 Wi-Fi 列表')+'</div>'+
 (w.Status?'<div class="wifiHint">'+esc(w.Status)+'</div>':'')+
 (saved.map((n,i)=>order.includes(n)?'':row(n,i,false)).join('')||'<div class="wifiHint">'+(saved.length?'已全部添加':w.Status?'请在 Windows 设置里检查 Wi-Fi 配置。':'正在读取网络…')+'</div>')
}
export function editWifi(data,live,a,i,toast){
 const arr=data.wifi??=[]
 if(a.startsWith('wifiAdd')){
 const name=live.wireless?.Profiles?.[i]
 if(!name||arr.includes(name))return
 if(arr.length>=32)return toast('最多添加 32 个网络')
 arr.push(name)
 }else if(i>=0&&i<arr.length){
 if(a.startsWith('wifiRemove'))arr.splice(i,1)
 else{
 const j=i+(a.startsWith('wifiUp')?-1:1)
 if(j>=0&&j<arr.length)[arr[i],arr[j]]=[arr[j],arr[i]]
 }
 }
}
