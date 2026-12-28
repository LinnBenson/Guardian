import {test} from 'node:test'
import assert from 'node:assert/strict'
import {configure,panel} from './notifications.js'
test('通知分组与每周报告设置',()=>{
 const data={notice:{Day:0,Period:'',Delay:0},opts:Array(16).fill(true)}
 assert.match(panel(data,(_,s)=>s),/运行报告/)
 let fn
 for(const id of ['0','1','2','3','4','5','policy','preset','schedule']){
  configure(id,data,(t,h,f)=>{assert.ok(h.length);fn=f},String)
 }
 fn({Period:'weekly',At:'17:35',Day:'4'})
 assert.match(panel(data,(_,s)=>s),/星期四 17:35/)
})
test('预设与单独修改',()=>{
 const data={notice:{},opts:Array(16).fill(true)}
 configure('preset',data,(_,h,f)=>f({preset:'standard'}),String)
 assert.equal(data.notice.Events.public,false)
 configure('0',data,(_,h,f)=>f({all:'on'}),String)
 assert.equal(data.notice.Events.node,false)
 assert.equal(data.notice.Events.all,true)
 assert.equal(data.notice.Events.disk,true)
})

test('常用设置独立，单次投递无需补发选项',()=>{
 const data={notice:{Day:1,Period:'daily',Delay:0},opts:Array(16).fill(true)}
 let html=panel(data,(_,s)=>s)
 assert.match(html,/按事件自定义/)
 assert.match(html,/每天 09:00/)
 for(const id of ['policy','more','schedule']){
  configure(id,data,(_,body)=>{assert.doesNotMatch(body,/补发|重试|Retry|Repeat/);if(id==='schedule')assert.match(body,/data-visible="weekly"/)},String)
 }
})
