const storageKey='guardian.tunnelOrder.v1'
let ranks=new Map(), server='', drag
try{
 const saved=JSON.parse(localStorage.getItem(storageKey)||'[]')
 ranks=new Map(saved.map((key,i)=>[key,i]))
}catch{}
export const busy=()=>!!drag
export function remember(){
 const offsets=Array.from(document.querySelectorAll('.scroll,.servers'),el=>[el.scrollLeft,el.scrollTop])
 const focused=document.activeElement.closest('.sortHandle')?.closest('[data-sort]').dataset.sort
 return ()=>{
  document.querySelectorAll('.scroll,.servers').forEach((el,i)=>el.scrollTo(...(offsets[i]||[0,0])))
  if(focused)visible().find(el=>el.dataset.sort===focused)?.querySelector('.sortHandle').focus({preventScroll:true})
 }
}
export function ordered(nodes){
 return nodes.flatMap((m,i)=>m.rules.map((r,j)=>({m,i,r,j,key:JSON.stringify([m.name,r.name])})))
 .sort((a,b)=>(ranks.get(a.key)??Infinity)-(ranks.get(b.key)??Infinity))
}
export function currentServer(nodes){
 if(!nodes.some(m=>m.name===server))server=''
 return server
}
export function filters(nodes,esc){
 currentServer(nodes)
 const chip=(name,count)=>'<button data-server="'+esc(name)+'" aria-pressed="'+(server===name)+'">'+esc(name||'全部')+'<small>'+count+'</small></button>'
 return '<div class="servers" role="group" aria-label="按服务器筛选">'+chip('',nodes.reduce((n,m)=>n+m.rules.length,0))+nodes.map(m=>chip(m.name,m.rules.length)).join('')+'</div>'
}
const visible=()=>Array.from(document.querySelectorAll('[data-sort]:not([hidden])'))
export function setup(nodes,render,toast,saveWifi){
 document.addEventListener('click',e=>{
  const chip=e.target.closest('[data-server]')
  if(!chip)return
  server=chip.dataset.server
  const x=chip.parentElement.scrollLeft
  render()
  document.querySelector('.servers').scrollLeft=x
  document.querySelector('.servers [aria-pressed=true]').scrollIntoView({block:'nearest',inline:'nearest'})
 })
 function commit(rows,from,to){
  if(from===to||to<0||to>=rows.length||!rows[from].isConnected)return
  const keys=rows.map(el=>el.dataset.sort), subset=new Set(keys)
  keys.splice(to,0,...keys.splice(from,1))
  if(rows[from].classList.contains('priority')){
   saveWifi(keys)
   return
  }
  let index=0
  const next=ordered(nodes()).map(({key})=>subset.has(key)?keys[index++]:key)
  ranks=new Map(next.map((key,i)=>[key,i]))
  try{localStorage.setItem(storageKey,JSON.stringify(next))}catch{toast('当前排序仅在本次运行中有效')}
  const restore=remember()
  render()
  restore()
 }
 document.addEventListener('keydown',e=>{
  if(e.key==='Escape')return end()
  if(!e.altKey||!e.target.closest('.sortHandle')||drag||!['ArrowUp','ArrowDown'].includes(e.key))return
  e.preventDefault()
  const rows=visible(), from=rows.indexOf(e.target.closest('[data-sort]'))
  commit(rows,from,from+(e.key==='ArrowUp'?-1:1))
  document.activeElement.scrollIntoView({block:'nearest'})
 })
 function mark(){
  const {rows,from,y}=drag
  const at=rows.findIndex(row=>{const b=row.getBoundingClientRect();return y<b.top+b.height/2})
  const slot=at<0?rows.length:at
  drag.to=slot>from?slot-1:slot
  drag.marker?.classList.remove('beforeDrop','afterDrop')
  if(drag.to===from)return
  drag.marker=rows[drag.to]
  drag.marker.classList.add(drag.to<from?'beforeDrop':'afterDrop')
 }
 function scroll(){
  if(!drag)return
  const {box,y}=drag,b=box.getBoundingClientRect()
  const step=y<b.top+24?-7:y>b.bottom-24?7:0
  if(step){box.scrollTop+=step;mark()}
  drag.frame=requestAnimationFrame(scroll)
 }
 function end(save=false){
  if(!drag)return
  const {frame,marker,rows,from,to,handle,id}=drag
  drag=null
  cancelAnimationFrame(frame)
  marker?.classList.remove('beforeDrop','afterDrop')
  rows[from].classList.remove('sorting')
  if(handle.hasPointerCapture(id))handle.releasePointerCapture(id)
  if(save)commit(rows,from,to)
 }
 document.addEventListener('pointerdown',e=>{
  const handle=e.target.closest('.sortHandle')
  if(!handle||drag||e.button!==0)return
  const rows=visible(),from=rows.indexOf(handle.closest('[data-sort]'))
  if(rows.length<2)return
  handle.setPointerCapture(e.pointerId)
  drag={handle,id:e.pointerId,rows,from,to:from,y:e.clientY,box:handle.closest('.scroll')}
  rows[from].classList.add('sorting')
 })
 document.addEventListener('pointermove',e=>{
  if(!drag||drag.id!==e.pointerId)return
  drag.y=e.clientY
  mark()
  if(!drag.frame)scroll()
 })
 for(const type of ['pointerup','pointercancel','lostpointercapture']){
  document.addEventListener(type,e=>{if(drag?.id===e.pointerId)end(type==='pointerup')})
 }
 window.addEventListener('blur',()=>end())
}

export function resetFilter(name=''){server=name}
