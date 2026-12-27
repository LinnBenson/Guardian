export function entries(data,live){
 return data.nodes.filter(n=>!n.paused&&!data.stopped).flatMap(n=>n.rules
 .filter(r=>Object.hasOwn(live.states?.[n.name]?.RDPChecks||{},r.name))
 .map(r=>({ip:n.ip,port:r.remote,ok:live.states[n.name].RDPChecks[r.name]})))
}
export async function external(data,live,toast){
 const lines=entries(data,live).filter(x=>/^(?:\d{1,3}\.){3}\d{1,3}$/.test(x.ip)&&Number.isInteger(x.port)&&x.port>0&&x.port<=65535)
 .map(x=>"Test-NetConnection -ComputerName "+x.ip+" -Port "+x.port+" -InformationLevel Detailed | Select-Object RemoteAddress,RemotePort,TcpTestSucceeded")
 if(!lines.length)return toast('当前没有可检测的远程桌面入口')
 try{await navigator.clipboard.writeText(lines.join('\r\n'));toast('已复制 TCP 检查命令，请在其他网络的 Windows 电脑上用 PowerShell 执行')}catch{toast('无法访问剪贴板，请重试')}
}
export function auditRows(data,live,esc,btn,Copy){
 const h=live.health,d=live.diagnosis||{},rdp=entries(data,live)
 const codes={ok:'正常',running:'运行中',disabled:'已禁用',pending:'等待首次执行',unknown:'未确认',down:'未连接',none:'无物理默认路由',silent:'未确认 · 网关未响应',failed:'解析失败',late:'执行超时',clear:'未发现'}
 const state=x=>!d.Checked?'检查中':d.Failed?'诊断未完成':codes[x]||x?.replace(/^err /,'错误码 ')||'未确认'
 const time=t=>new Date(t*1000).toLocaleTimeString()
 const since=t=>t?'自 '+time(t)+' 起':'未触发'
 const ports=Object.values(live.ports||{}),bad=ports.filter(p=>p.Status!=='正常').length+Object.keys(live.failures||{}).length
 const group=(name,rows)=>'<h4>'+name+'</h4><div class="auditRows">'+rows.map(([label,v,warn])=>{
 const text=typeof v==='boolean'?v?'正常':'需关注':v
 return '<div class="'+(warn||v===false?'warn':'')+'"><span>'+label+'</span><b title="'+esc(text)+'">'+esc(text)+'</b></div>'
 }).join('')+'</div>'
 const saved=live.wireless?.Profiles||[],configured=data.wifi?.length?data.wifi:saved
 const usable=configured.filter(n=>saved.includes(n)).length
 const healthy=new Set(rdp.filter(r=>r.ok).map(r=>r.ip)).size
 const conflict=d.Conflict&&!['unknown','clear'].includes(d.Conflict)
 return group('服务与保活',[
 ['后台服务',h.Warming?'启动保护中':'已响应'],['开机启动',h.Auto],['服务权限',h.Admin],['配置恢复副本',live.mirror??'待检查'],
 ['SYSTEM 兜底',state(d.Task),d.Task&&!['ok','running'].includes(d.Task)],['登录界面任务',state(d.Desktop),d.Desktop&&!['ok','running'].includes(d.Desktop)]
 ])+group('连接与转发',[
 ['远程桌面 · '+h.Port,h.RDP],['本机回测 RDP',rdp.length?rdp.filter(x=>x.ok).length+' / '+rdp.length+' 通过':'暂无入口',rdp.some(x=>!x.ok)],
 ['本机转发',bad?bad+' 条异常':ports.length||data.forwards.some(f=>f.on)?'未发现异常':'暂无记录',bad>0],['活动远程会话',h.Session?'已开启保护':'无']
 ])+'<div class="outside">独立外网验证 · 在其他网络执行 TCP 检查'+btn('externalTest',Copy,'复制到另一台 Windows 电脑的 PowerShell 执行，仅检查端口连通性','复制命令','outline')+'</div>'+
 group('网络诊断'+(d.Checked?'　'+time(d.Checked):''),[
 ['物理网卡',state(d.Card)],['默认网关',state(d.Gateway)],['DNS 解析',state(d.DNS),d.DNS==='failed'],['互联网',h.Online],['Wi-Fi',h.Wifi?'已连接':'未使用或未连接'],['当前 IP 冲突',state(d.Conflict),conflict],
 ['本机地址',h.IP||'无'],...(d.Event?[['历史冲突 · '+d.EventTime,d.Peer||'未记录对端']]:[])
 ])+group('无人值守保障',[
 ['国内公网直连',h.DirectUnknown?'未识别物理网卡':h.Public?'已通过 · '+h.DirectVia:'未通过',!h.Public],['FRP 控制端口直连',h.Control?'可达':data.stopped?'已停用':'未确认'],['FRP 业务验证',data.stopped?'已停用':h.FRP?'至少一个节点通过':'未通过'],
 ['独立 RDP 地址',healthy+' 个可用',healthy<2],['服务可用 Wi-Fi',usable+' / '+configured.length,usable<configured.length||usable<2],
 ['网络恢复',h.Recovery||'检查中'],['网卡节能',d.Power==='enabled'?'允许系统关闭':d.Power==='disabled'?'未启用':d.Power==='error'?'设备查询失败':d.Power==='unsupported'?'驱动不支持':'未确认',d.Power==='enabled'],
 ['外部心跳',live.heartbeat?'已配置':'未配置'],['程序副本',state(d.Standby),d.Standby!=='ok']
 ])+group('重启保护',[
 ['策略状态',data.stopped||data.until?'已暂停':h.Pending?'等待最终复检':h.Blocked?'等待稳定恢复':h.Cooldown?'冷却 '+Math.ceil(h.Cooldown/60)+' 分钟':h.Session?'会话保护':data.opts[10]==='关闭'&&data.opts[11]==='关闭'?'已关闭':'监测中'],
 ['所有 RDP 失联 · '+data.opts[10],since(h.RemoteSince)],['互联网断开 · '+data.opts[11],since(h.NetSince)],['睡眠策略',h.Sleep||'待检查'],['后台私有内存',h.Resources?.MB?h.Resources.MB+' MB':'待检查',h.Resources?.Warning],['后台句柄 / 线程',h.Resources?h.Resources.Handles+' / '+h.Resources.Threads:'待检查',h.Resources?.Warning],['磁盘可用超过 1 GB',h.Disk],['内存使用低于 95%',h.Memory],['来电开机','需在 BIOS 确认']
 ])
}
