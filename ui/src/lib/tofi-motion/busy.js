import {motion} from './motion.js'
import {shapes} from './cat.js'
import {performances,deformPoint} from '../tofi-avatar/performances.js'

// The stage is 112 × 72. Keep the contact points and stroke widths legible
// even at 48 CSS pixels. The original model supplies the coat and eyes.
export const clips={
  type:{name:'双爪连敲',seconds:2.4},
  find:{name:'仔细查找',seconds:2.8},
  write:{name:'埋头赶稿',seconds:2.4},
  rush:{name:'飞奔送信',seconds:2}
}
const {sin,cos,abs,PI}=Math
const tau=PI*2
const ink='#373045',paper='#fffdf7',gold='#ffb936'
const clamp=(v,a,b)=>Math.max(a,Math.min(v,b))
const pulse=(t,p,w)=>Math.exp(-(((t-p)/w)**2))
const rangeCache=new Map()

function layout(shape){
  if(rangeCache.has(shape.key)) return rangeCache.get(shape.key)
  const path=document.createElementNS('http://www.w3.org/2000/svg','path')
  path.setAttribute('d',shape.body)
  const svg=document.createElementNS(path.namespaceURI,'svg')
  svg.style.cssText='position:fixed;visibility:hidden;pointer-events:none'
  svg.append(path)
  document.body.append(svg)
  const {x,y,width,height}=path.getBBox()
  svg.remove()
  const tail=performances[shape.key].limbs.tail
  const scale=Math.min(63/width,49/(tail ? height+38 : height))
  const result={scale,middle:x+width/2,floor:y+height}
  rangeCache.set(shape.key,result)
  return result
}

function poseFor(shape,id,t){
  const q=motion(shape.key,'work',t,true)
  const a=t*tau
  const beat=sin(a*6)
  const scan=sin(a-.45)
  const glance=pulse(t,.81,.08)
  const blink=pulse(t,.68,.028)
  const stride=cos(a*5)
  const rise=.5-.5*cos(a*10)
  q.o=1-blink;q.lid=blink
  q.t=2.3*sin(a*2)
  if(id==='type'){
    q.g=.65*sin(2*a)+.35*beat
    q.y=3+4*beat*beat-7*glance
    q.x=3*beat;q.r=2.5*beat
    q.tilt=.047*beat-.083*glance
    q.stretch=1-.043*beat*beat+.06*glance
    q.e=2*glance+1.1*cos(6*a)
  }else if(id==='find'){
    q.g=scan;q.x=8*scan;q.r=6*scan
    q.y=4*cos(2*a)-4
    q.tilt=-.095*sin(a-.75)
    q.stretch=1+.07*pulse(t,.32,.064)-.025*cos(a*2)
    q.e+=2*pulse(t,.32,.065)
  }else if(id==='write'){
    const line=t*2%1
    const track=line<.83 ? line/.83 : (1-line)/.17
    q.g=track*2-1;q.x=7*q.g
    q.y=5+2*cos(a*10)-7*pulse(line,.89,.068)
    q.r=4*q.g+2*sin(a*10)
    q.tilt=-.072*q.g+.021*sin(a*10)
    q.stretch=.98+.026*sin(a*10)
  }else{
    q.g=-1;q.x=-4;q.y=3*stride;q.r=3*stride
    q.stretch=.9+.17*rise
    q.tilt=.095+.043*stride
    q.pl=4*(1+stride);q.pr=4*(1-stride)
    q.t=-3+2*sin(a*5);q.e=-1.7*rise
  }
  return q
}

function tools(c){
  function stroke(color,width,...points){
    c.beginPath()
    for(let i=0;i<points.length;i+=2)c.lineTo(points[i],points[i+1])
    c.strokeStyle=color;c.lineWidth=width;c.stroke()
  }
  function paint(fill,width){
    c.fillStyle=fill;c.fill()
    if(width){c.lineWidth=width;c.strokeStyle=ink;c.stroke()}
  }
  function oval(x,y,w,h,color,line=0){
    c.beginPath();c.ellipse(x,y,w,h,0,0,tau);paint(color,line)
  }
  function rect(x,y,w,h,r,color,line=0){
    c.beginPath();c.roundRect(x,y,w,h,r);paint(color,line)
  }
  function sparks(x,y,size){
    c.save();c.translate(x,y);c.scale(size,size)
    c.beginPath();c.moveTo(0,-6)
    for(let i=0;i<4;i++){c.quadraticCurveTo(.9,-.9,5,0);c.rotate(PI/2)}
    paint(gold,0);c.restore()
  }
  return {stroke,oval,rect,sparks}
}

function paw(c,x,y,fill){
  const {oval,stroke}=tools(c)
  oval(x,y,5.1,4.1,fill,1.15)
  c.save();c.globalAlpha=.46
  for(const d of [-1,1])stroke(ink,.7,x+d*1.35,y+2.05,x+d*1.35,y+3.58)
  c.restore()
}
function keyboard(c,x,t,fill){
  const {stroke,rect}=tools(c)
  const beat=sin(t*tau*6)
  c.save();c.translate(x,57)
  rect(-22,1,44,9,2.7,'#8376c6',1.6)
  rect(-22,-1,44,8,2.7,'#e5e1ff',1.6)
  for(let i=-3;i<=3;i++){
    const down=beat*i>1.15
    rect(i*5.7-2,down?2.8:1.1,4,down?2.4:3.7,.9,down?gold:'#7970a3')
  }
  for(const d of [-1,1]){
    const press=d*beat
    const x=d*(9+1.9*cos(t*tau*2)),y=-3.1+press*3.6
    paw(c,x,y,fill)
    if(press>.38){
      c.save();c.translate(d*23,-5);c.scale(d,1);c.globalAlpha=press
      stroke(gold,2.4,0,0,4,-5)
      stroke(gold,2.2,3,4,9,2)
      c.restore()
    }
  }
  c.restore()
}

function search(c,x,y,t,fill){
  const {stroke,oval,sparks}=tools(c)
  const a=t*tau
  const scan=sin(a-.45)
  const cx=x+scan*8,cy=y+cos(2*a)*2
  const r=10.5+2.1*pulse(t,.32,.06)
  const dx=-10+5*scan,dy=14
  stroke(ink,5,cx,cy,cx+dx,cy+dy)
  stroke(gold,2.7,cx,cy,cx+dx,cy+dy)
  // The loupe samples the cat before the handle is drawn (see compose).
  c.save();c.beginPath();c.arc(cx,cy,r,0,tau);c.clip()
  c.fillStyle='#d6f2ff';c.fillRect(cx-r,cy-r,2*r,2*r)
  c.translate(cx,cy);c.scale(1.56,1.56)
  c.drawImage(lens,-cx,-cy,112,72)
  c.restore()
  c.beginPath();c.arc(cx,cy,r,0,tau);c.strokeStyle=ink;c.lineWidth=2.3;c.stroke()
  c.beginPath();c.arc(cx,cy,r-2.4,3.59,4.37);c.strokeStyle=paper;c.lineWidth=1.65;c.stroke()
  paw(c,cx+dx,cy+dy,fill)
  sparks(cx+r+5,cy-r-2,.53+.47*sin(a*4))
}
const lens=document.createElement('canvas')
lens.width=560;lens.height=360

function writing(c,x,t,fill,side){
  const {stroke,rect}=tools(c)
  const line=t*2%1
  const progress=line<.83?line/.83:(1-line)/.17
  const px=x-13+25*progress
  const py=60+1.25*sin(progress*tau*4.15)-4.3*pulse(line,.914,.05)
  c.save();c.translate(x,59);c.transform(1,0,-.24,1,0,0)
  rect(-19,-4,38,12,1.6,paper,1.5)
  const len=line<.83 ? progress : 1
  c.globalAlpha=line<.83 ? 1 : progress
  c.beginPath()
  for(let i=0;i<=40*len;i++) c.lineTo(-13+i*25/40,1+1.25*sin(i/40*tau*4.15))
  c.strokeStyle='#7562bd';c.lineWidth=1.55;c.stroke()
  c.restore()
  c.save();c.translate(px,py);c.scale(side,1);c.rotate(.85+.1*sin(t*tau*10))
  c.beginPath();c.moveTo(0,1);c.lineTo(-3.4,-6);c.lineTo(3.4,-6);c.closePath()
  c.fillStyle='#ffdfab';c.fill();c.strokeStyle=ink;c.lineWidth=1.4;c.stroke()
  rect(-3.6,-28,7.2,22,1,gold,1.5)
  rect(-3.6,-32,7.2,5.5,1.45,'#ff8580',1.5)
  stroke(paper,1.3,-1.7,-24,-1.7,-16)
  paw(c,1,-11,fill)
  c.restore()
}

function delivery(c,x,y,t,fill){
  const {stroke,oval,rect}=tools(c)
  c.save();c.translate(x,y);c.rotate(-.16+.13*sin(5*t*tau))
  rect(-12,-7.5,24,15,2,paper,1.6)
  stroke(ink,1.45,-11,-6,0,2,11,-6)
  oval(0,2,2.5,2.5,'#f87a53')
  oval(10,5,4.2,3.6,fill,1.35)
  c.restore()
}

// Keep props anchored to the same moving head for each of the seven silhouettes.
export function compose(c,model,renderCat,config,id,t){
  const shape=shapes[config.shape]
  const {scale:baseScale,middle,floor}=layout(shape)
  const fill=config.fill
  const q=poseFor(shape,id,t)
  const a=t*tau
  const rush=id==='rush'
  // Leave room above the ears at full extension during the flight phase.
  const scale=rush ? baseScale*.89 : baseScale
  const mirror=rush&&shape.eyeCenters[0][0]+shape.eyeCenters[1][0]>320
  if(mirror) q.g=1
  renderCat(q)
  const lowEyes=(floor-Math.max(...shape.eyeCenters.map(p=>p[1])))*scale
  const bottom=rush ? Math.min(56,43+lowEyes)-4*(.5-.5*cos(10*a))
    : id==='find' ? 60 : Math.min(55,40+lowEyes)
  const dx=(rush?50+3*sin(2*a):56)-(middle-160)*scale
  const dy=bottom-(floor-160)*scale
  const left=dx-160*scale, top=dy-160*scale
  const eyes=shape.eyeCenters.map(([x,y])=>deformPoint(shape,performances[shape.key],x,y,q))
  const ex=(eyes[0][0]+eyes[1][0])/2-160,ey=(eyes[0][1]+eyes[1][1])/2-160
  const faceX=dx+scale*(ex*cos(q.tilt)/Math.sqrt(q.stretch)+ey*q.stretch*sin(q.tilt))
  const faceY=dy+scale*(ey*q.stretch*cos(q.tilt)-ex*sin(q.tilt)/Math.sqrt(q.stretch)-q.jump-100*(q.stretch-1))
  const {stroke,oval}=tools(c)
  c.save()
  c.clearRect(0,0,112,72)
  c.lineCap=c.lineJoin='round'
  if(rush){
    for(let i=0;i<3;i++){
      const p=(5*t+i*.28)%1
      const x=70+18*p
      c.globalAlpha=sin(p*PI)
      stroke(i===1?'#ed9d25':'#9984d4',2.8,x,30+8*i,x+8+6*(i%2),30+8*i)
    }
    c.globalAlpha=1
    // Sweep the feet forward under the body, then kick back on push-off.
    if(!performances[shape.key].limbs.tail) for(const d of [-1,1]){
      const step=d*sin(5*a)
      const foot=dx+d*8+step*6
      const h=bottom+2+d*2*cos(5*a)
      stroke(ink,7.9,dx+d*6,bottom-7,foot,h)
      stroke(fill,5.9,dx+d*6,bottom-7,foot,h)
    }
    const puff=(t*5)%1
    c.globalAlpha=1-puff
    oval(72+puff*17,60-4*puff,2+puff,2+puff,'#a595c6')
    c.globalAlpha=1
  }
  c.save()
  if(mirror){c.translate(2*dx,0);c.scale(-1,1)}
  c.drawImage(model,left,top,320*scale,320*scale)
  c.restore()
  if(id==='type')keyboard(c,clamp(faceX*.6+22,39,72),t,fill)
  if(id==='find'){
    const ctx=lens.getContext('2d')
    ctx.clearRect(0,0,560,360);ctx.drawImage(c.canvas,0,0,560,360)
    search(c,faceX,faceY,t,fill)
  }
  if(id==='write')writing(c,clamp(faceX*.7+17,36,69),t,fill,ex>10?-1:1)
  if(rush)delivery(c,(mirror?2*dx-faceX:faceX)-7,Math.min(56,faceY+15),t,fill)
  c.restore()
}
