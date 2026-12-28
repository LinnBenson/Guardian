import {createElement,Send,ChevronRight,Clock,SlidersHorizontal,History,ShieldCheck,Radio,Settings2,Bell} from 'lucide'
import {panel,configure} from './notifications.js'

const icon=(i,size=18)=>createElement(i,{width:size,height:size,'stroke-width':1.8,'aria-hidden':true}).outerHTML
const button=(a,t,cls='outline',disabled=false)=>'<button type="button" data-a="'+a+'" class="'+cls+'" '+(disabled?'disabled':'')+'>'+t+'</button>'
const row=(a,i,title,hint)=>button(a,icon(i)+'<span><strong>'+title+'</strong><small>'+hint+'</small></span>'+icon(ChevronRight,16),'tgRow')
export function telegramView(data,live,esc){
 const on=data.opts[12],ready=live.telegram,n=data.notice
 const state=!ready?'先连接机器人，接收设备提醒':on?'已启用 · '+esc(n.Alias||'使用电脑名称'):'已配置 · 推送已关闭'
 const intro='<div class="tgIntro"><b>'+icon(Send,21)+'</b><div><strong>Telegram</strong><small>'+state+'</small></div><button type="button" role="switch" aria-label="Telegram 通知" aria-checked="'+on+'" data-a="opt12"></button></div>'
 const actions=button('credentials',ready?'更改连接':'连接机器人',ready?'outline':'primary')+button('test','发送测试','outline',!ready||!on)
 const last=live.notices?.[0]
 const history=row('tg-history',History,'发送记录',last?esc(last.Time+' · '+last.Result):'暂无发送记录')
 return '<div class="tgPage"><div class="tgCard tgTop">'+intro+'<div class="tgActions">'+actions+'</div></div>'+
 panel(data,(id,label)=>button('tg-'+id,label,'outline',id==='now'&&!on),row,[Bell,Clock,SlidersHorizontal,ChevronRight])+
 '<div class="tgCard">'+history+row('tg-policy',Settings2,'推送偏好',n.Quiet?'静默时段 '+esc(n.From)+' – '+esc(n.To):'设备名称、告警延迟与免打扰')+
 row('tg-more',ShieldCheck,'隐私与查询',n.Query?'已允许私人会话查询':'隐藏敏感信息、机器人查询')+
 row('tg-pulse',Radio,'外部监测',live.heartbeat?'已填写心跳地址':'可选 · 断电或离线时由外部服务告警')+'</div></div>'
}

export function openForm(id,data,modal,esc,dlg){
 if(id==='pulse'){
 modal('外部监测','<p>每分钟向独立监测服务发送心跳。设备断电时，由监测服务负责告警。</p><label>心跳地址<input type="password" autocomplete="off" name="pulse" placeholder="HTTPS 地址，留空保持原值"></label><label class="tgCheck"><input type="checkbox" name="clear">清除当前地址</label>',v=>{data.pulse=v.clear?'-':v.pulse.trim()})
 }else configure(id,data,modal,esc)
 const f=dlg.querySelector('form')
 f.classList.add('tgForm')
 const visibility=()=>{
 for(const el of f.querySelectorAll('[data-visible]')){
 const show=el.dataset.visible==='Quiet'?f.elements.Quiet.checked:el.dataset.visible==='weekly'?f.elements.Period.value==='weekly':!!f.elements.Period.value
 el.hidden=!show
 }
 }
 f.addEventListener('change',visibility)
 visibility()
}
