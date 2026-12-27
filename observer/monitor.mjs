import {createServer} from 'node:http'
import {createConnection,isIP} from 'node:net'
import {readFileSync} from 'node:fs'
import {pathToFileURL} from 'node:url'

// 外部只接收心跳。探测目标固定在管理员的本地文件中，HTTP 请求不能指定主机或端口。
export function heartbeat(key,beat){
 if(!/^[A-Za-z0-9_-]{32,128}$/.test(key||''))throw Error('请设置独立的随机心跳密钥')
 return createServer((req,res)=>{
  const ok=req.method==='GET'&&req.url==='/beat/'+key
  if(ok)beat()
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
  await send(ok)
  this.alerted=!ok
 }
}
async function main(){
 const entries=JSON.parse(readFileSync(process.argv[2],'utf8'))
 if(!Array.isArray(entries)||entries.length>32||entries.some(e=>!isIP(e.host)||!Number.isInteger(e.port)||e.port<1||e.port>65535||!e.name))throw Error('入口配置有误')
 const {GUARDIAN_KEY,GUARDIAN_BOT,GUARDIAN_CHAT}=process.env
 if(!!GUARDIAN_BOT!==!!GUARDIAN_CHAT)throw Error('通知配置不完整')
 let last=performance.now()
 heartbeat(GUARDIAN_KEY,()=>{last=performance.now()}).listen(8787,'127.0.0.1')
 const states=Array.from({length:entries.length+1},()=>new Monitor())
 async function notify(label,ok){
  const text='Guardian · '+label+(ok?' 已恢复':' 持续失联')
  console.log(new Date().toISOString(),text)
  if(!GUARDIAN_BOT)return
  const r=await fetch('https://api.telegram.org/bot'+GUARDIAN_BOT+'/sendMessage',{
   method:'POST',body:new URLSearchParams({chat_id:GUARDIAN_CHAT,text}),signal:AbortSignal.timeout(8000),redirect:'error'})
  if(!r.ok||!(await r.json()).ok)throw Error('通知失败')
 }
 async function tick(){
  const results=await Promise.all(entries.map(checkRDP))
  results.push(performance.now()-last<180000)
  await Promise.all(results.map((ok,i)=>states[i].sample(ok,up=>notify(entries[i]?.name||'设备心跳',up))
   .catch(()=>console.error('通知未送达，下轮重试'))))
  setTimeout(tick,30000)
 }
 await tick()
}
if(process.argv[1]&&import.meta.url===pathToFileURL(process.argv[1]).href)main().catch(()=>{console.error('启动失败，请检查入口文件、密钥和通知配置');process.exitCode=1})
