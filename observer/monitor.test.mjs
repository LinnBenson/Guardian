import {test} from 'node:test'
import assert from 'node:assert/strict'
import {createServer} from 'node:net'
import {once} from 'node:events'
import {Monitor,checkRDP,heartbeat} from './monitor.mjs'
test('连续失败、通知去重和恢复',async()=>{
 const state=new Monitor(),events=[]
 for(const ok of [false,false,true,false,false,false,false,true,true])await state.sample(ok,value=>events.push(value))
 assert.deepEqual(events,[false,true])
})
test('心跳路径隔离和协议握手',async t=>{
 let beats=0
 const key='x'.repeat(32)
 const http=heartbeat(key,()=>beats++)
 const tcp=createServer(s=>s.once('data',()=>s.end(Buffer.from('0300000b06d00000000000','hex'))))
 for(const server of [http,tcp]){
  server.listen(0,'127.0.0.1')
  await once(server,'listening')
  t.after(()=>server.close())
 }
 for(const id of ['bad',key])await fetch('http://127.0.0.1:'+http.address().port+'/beat/'+id)
 assert.equal(beats,1)
 assert.equal(await checkRDP({host:'127.0.0.1',port:tcp.address().port}),true)
})
