import {createServer} from 'node:http'
import {createConnection,isIP} from 'node:net'
import {readFileSync} from 'node:fs'
import {pathToFileURL} from 'node:url'

// 外部只接收心跳。探测目标固定在管理员的本地文件中，HTTP 请求不能指定主机或端口。
export function heartbeat(key,beat){
 if(!/^[A-Za-z0-9_-]{32,128}$/.test(key||''))throw Error('请设置独立的随机心跳密钥')
 return createServer((req,res)=>{
  const ok=req.method==='GET'&&req.url==='/beat/'+key
  if(ok)beat(req.headers)
  res.writeHead(ok?204:404,{'Cache-Control':'no-store'}).end()
 })
}
export function checkRDP({host,port}){
 return new Promise(resolve=>{
  const s=createConnection({host,port})
  let buf=Buffer.alloc(0)
  const finish=ok=>{clearTimeout(timer);s.destroy();resolve(ok)}
  const timer=setTimeout(()=>finish(false),6000)
  s.once('connect',()=>s.write(Buffer.from('030000130ee000000000000100080003000000','hex')))
  s.on('data',chunk=>{
   buf=Buffer.concat([buf,chunk])
   if(buf.length<4)return
   const size=buf.readUInt16BE(2)
   if(buf[0]!==3||buf[1]!==0||size<11||size>256)return finish(false)
   if(buf.length>=size)finish(buf[5]===0xd0 && !(size>=19&&buf[11]===3))
  })
  s.on('error',()=>finish(false)).on('end',()=>finish(false))
 })
}
export class Monitor {
 failures=0
 alerted=false
 async sample(ok,send){
  this.failures=ok?0:this.failures+1
  if(!ok&&this.failures<3)return
  if(this.alerted===!ok)return
  this.alerted=!ok
  await send(ok)
 }
}
export function message(label,ok,since,date=new Date()){
 const escape=s=>String(s).replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;')
 const pad=n=>String(n).padStart(2,'0')
 const stamp=[date.getFullYear(),pad(date.getMonth()+1),pad(date.getDate())].join('.')+' '+[date.getHours(),date.getMinutes(),date.getSeconds()].map(pad).join(':')
 const elapsed=ok&&since?'\n持续时间：'+Math.max(0,Math.round((date.getTime()-since)/1000))+' 秒':''
 return '<b>'+(ok?'🟢 外部监测恢复':'🔴 外部监测失联')+'</b>\n\n设备：'+escape(process.env.GUARDIAN_ALIAS||'Guardian')+'\n检查项：'+escape(label)+elapsed+'\n\n<b>时间: '+stamp+'</b>'
}
async function main(){
 const entries=JSON.parse(readFileSync(process.argv[2],'utf8'))
 if(!Array.isArray(entries)||entries.length>32||entries.some(e=>!isIP(e.host)||!Number.isInteger(e.port)||e.port<1||e.port>65535||!e.name))throw Error('入口配置有误')
 const {GUARDIAN_KEY,GUARDIAN_BOT,GUARDIAN_CHAT}=process.env
 if(!!GUARDIAN_BOT!==!!GUARDIAN_CHAT)throw Error('通知配置不完整')
 let last=performance.now(),muteUntil=0,reported=false
 heartbeat(GUARDIAN_KEY,headers=>{
  last=performance.now()
  const until=Number(headers['x-guardian-maintenance']||0)
  muteUntil=until<0?Date.now()+240000:Math.min(Date.now()+14400000,until*1000)
  reported=headers['x-guardian-alert']==='remote'
 }).listen(8787,'127.0.0.1')
 const states=Array.from({length:entries.length+1},()=>new Monitor())
 async function notify(label,ok,since){
  const text=message(label,ok,since)
  console.log(new Date().toISOString(),text)
  if(!GUARDIAN_BOT)return
  const r=await fetch('https://api.telegram.org/bot'+GUARDIAN_BOT+'/sendMessage',{
   method:'POST',body:new URLSearchParams({chat_id:GUARDIAN_CHAT,text,parse_mode:'HTML'}),signal:AbortSignal.timeout(8000),redirect:'error'})
  if(!r.ok||!(await r.json()).ok)throw Error('通知失败')
 }
 async function tick(){
  if(Date.now()<muteUntil){setTimeout(tick,30000);return}
  const results=await Promise.all(entries.map(checkRDP))
  results.push(performance.now()-last<180000)
  await Promise.all(results.map(async(ok,i)=>{
   const state=states[i]
   if(i<entries.length&&!state.alerted&&(!results.at(-1)||reported)){state.failures=0;state.since=0;return}
   if(!ok&&!state.failures)state.since=Date.now()
   await state.sample(ok,up=>notify(entries[i]?.name||'设备心跳',up,state.since))
    .catch(()=>console.error('通知未送达，已跳过'))
  }))
  setTimeout(tick,30000)
 }
 await tick()
}
if(process.argv[1]&&import.meta.url===pathToFileURL(process.argv[1]).href)main().catch(()=>{console.error('启动失败，请检查入口文件、密钥和通知配置');process.exitCode=1})
