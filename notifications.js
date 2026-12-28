import groups from './engine/events.json' with {type:'json'}

const optional='latency first start service expiry adapter ip public signal cpu login logout denied nodes rules forwards'.split(' ')
const essential='all remote internet plan failed manual dirty denied recover reboot clock startup missing config'.split(' ')
const days=['星期日','星期一','星期二','星期三','星期四','星期五','星期六']
const reboot=['plan','cancel','failed','reboot']
const keys=Object.keys(Object.assign({},...Object.values(groups)))
const isOn=(data,k)=>data.notice.Events?.[k]??(!optional.includes(k)&&data.opts[k==='recover'?14:reboot.includes(k)?15:13])
const select=(label,key,options,value)=>'<label>'+label+'<select name="'+key+'">'+options.map(([k,s])=>'<option value="'+k+'" '+(k===value?'selected':'')+'>'+s+'</option>').join('')+'</select></label>'
const time=(s,k,value)=>'<label>'+s+'<input required type="time" name="'+k+'" value="'+value+'"></label>'
const toggle=(k,s,on)=>'<label class="tgCheck"><input type="checkbox" name="'+k+'" '+(on?'checked':'')+'>'+s+'</label>'

export function panel(data,button,row=(a,i,title,hint)=>title+hint,icons=[]){
 const n=data.notice
 const when=n.Period?(n.Period==='weekly'?days[n.Day]:'每天')+' '+(n.At||'09:00'):'未开启'
 const same=pred=>keys.every(k=>isOn(data,k)===pred(k))
 const mode=same(k=>!optional.includes(k))?'标准':same(k=>essential.includes(k))?'精简':same(()=>true)?'详细':'自定义'
 return '<div class="tgCard">'+row('tg-preset',icons[0],'通知范围',mode+' · 已开启 '+keys.filter(k=>isOn(data,k)).length+' 项')+
 '<details class="tgGroups"><summary>按事件自定义</summary>'+Object.entries(groups).map(([title,g],i)=>row('tg-'+i,icons[3],title,Object.keys(g).filter(k=>isOn(data,k)).length+' / '+Object.keys(g).length)).join('')+'</details></div>'+
 '<div class="tgCard tgSchedule">'+row('tg-schedule',icons[1],'运行报告',when)+(data.opts[12]?button('now','立即发送'):'')+'</div>'
}
export function configure(id,data,modal,esc){
 const n=data.notice
 if(id==='schedule')return modal('运行报告',select('发送周期','Period',[['','关闭'],['daily','每天'],['weekly','每周']],n.Period)+'<div data-visible="weekly">'+select('每周发送日','Day',days.map((s,i)=>[i,s]),n.Day)+'</div><div data-visible="enabled">'+time('发送时间','At',n.At||'09:00')+'</div><small>按设备本地时间发送。立即发送不影响定时计划。</small>',v=>{Object.assign(n,v,{Day:+v.Day})})
 if(id==='policy')return modal('推送偏好','<label>设备别名<input name="Alias" maxlength="48" placeholder="默认使用计算机名" value="'+esc(n.Alias||'')+'"></label>'+
 select('告警延迟','Delay',[0,60,180,300,900,1800,3600].map(x=>[x,x?x/60+' 分钟':'跟随健康检查']),n.Delay)+
 toggle('Merge','合并断网与多节点失联',!n.NoMerge)+
 toggle('Quiet','免打扰（紧急消息除外）',n.Quiet)+'<div class="tgTimes" data-visible="Quiet">'+time('开始','From',n.From||'22:00')+time('结束','To',n.To||'08:00')+'</div><small>每条消息仅发送一次，失败后只记录结果。</small>',v=>{
 if(v.Quiet&&v.From===v.To)return '请设置不同的起止时间'
 Object.assign(n,{Alias:v.Alias.trim(),Delay:+v.Delay,From:v.From,To:v.To,Quiet:!!v.Quiet,NoMerge:!v.Merge})
 })
 if(id==='more')return modal('隐私与查询',toggle('Private','隐藏计算机名、IP 和 Wi-Fi 名称',n.Private)+toggle('Query','允许私人会话只读查询',n.Query)+'<small>请使用独立 Bot。启用后通过 getUpdates 接收 /status、/nodes、/health，与 Webhook 和其他轮询程序冲突。</small>',v=>{
 Object.assign(n,{Private:!!v.Private,Query:!!v.Query})
 })
 if(id==='preset')return modal('通知范围',select('选择预设','preset',[['simple','精简 · 严重故障与恢复'],['standard','标准 · 重要异常与修复'],['detail','详细 · 全部事件']],'standard')+'<small>保存将覆盖自定义事件。详细模式包含每 15 分钟访问 api.ipify.org 检查公网地址，以及本机安全日志检查。</small>',v=>{
 n.Events=Object.fromEntries(keys.map(k=>[k,v.preset==='simple'?essential.includes(k):v.preset==='detail'||!optional.includes(k)]))
 })
 const [title,g]=Object.entries(groups)[+id]
 modal(title,'<div class="tgChoices">'+Object.entries(g).map(([k,s])=>toggle(k,s,isOn(data,k))).join('')+'</div>'+(g.public?'<small>公网地址检测开启后每 15 分钟请求 api.ipify.org。</small>':g.denied?'<small>登录失败检查读取本机安全日志，仅统计远程交互式失败。</small>':''),v=>{
 n.Events={...n.Events,...Object.fromEntries(Object.keys(g).map(k=>[k,!!v[k]]))}
 })
}
