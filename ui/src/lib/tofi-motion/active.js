// The catalogue silhouettes describe resting poses. Keep the original facial
// landmarks in their own coordinate system while the spine and feet move.
import {createCoat} from '../tofi-avatar/appearance.js'
import {shapes} from './cat.js'

const {sin,cos,PI}=Math
const tau=PI*2
const ink='#292b29'
// 小饼's low outline is a resting pose. Unfold the two ears and the cheeks
// separately around the original eye centres as the head leaves the ground.
const flatFace=[35,239, 28,224,50,214,57,201, 60,186,73,178,86,186,
  94,163,107,157,121,176, 135,187,163,180,180,188,
  190,200,180,237,139,246, 92,256,51,250,35,239]
const roundFace=[69,214, 68,202,73,192,81,183, 81,151,91,145,114,164,
  121,162,130,162,138,163, 156,142,171,145,173,181,
  198,205,189,251,134,255, 101,257,71,244,69,214]
function puddleHead(k){
  const q=roundFace.map((v,i)=>flatFace[i]+(v-flatFace[i])*k)
  return new Path2D('M'+q.slice(0,2).join(' ')+'C'+q.slice(2).join(' ')+'Z')
}
const faces={
  // Source centre, scale, roll, and the ear-to-ear arc closed around the cheeks.
  curl:[104,190,.29,.23,'M43.111 190.631 C40.033 163.809 62.493 135.785 82.297 141.736 C86.552 143.015 88.885 144.459 97.956 151.422 C104.43 156.39 108.81 156.18 110.719 150.81 C112.72 145.18 114.24 142.46 116.68 140.21 C123.31 134.07 132.81 136.5 140.378 146.291 C149 158 163 186 163 202 C163 232 136 245 103 245 C64 245 46 217 43.111 190.631Z'],
  loaf:[111,182,.253,.025,'M45 204 C42 178 55 156 79 148 C80 128 77 110 91 114 C107 117 114 136 123 136 C133 136 139 118 150 123 C165 130 163 148 169 159 C191 193 178 237 116 237 C76 237 49 225 45 204Z'],
  tall:[151,120,.263,-.095,'M91 133 C91 112 98 102 104 87 C111 59 126 59 140 76 C148 87 153 85 162 67 C176 42 191 58 199 91 C204 111 214 115 214 137 C214 163 187 177 152 177 C113 177 91 163 91 133Z'],
  rice:[152,160,.24,0,'M76 186 C76 169 80 155 86 141 C97 112 102 86 118 91 C129 93 133 109 146 108 C159 107 168 90 179 99 C196 111 204 143 218 164 C246 209 205 225 155 225 C114 225 76 215 76 186Z'],
  bean:[203,117,.299,-.28,'M149 114 Q153 94 161 82 C174 70 191 55 199 68 C203 77 202 88 209 90 C220 87 236 54 245 74 C254 101 253 128 246 151 C237 170 210 175 185 169 C155 163 142 140 149 114Z'],
  puddle:[128,207,.29,.04,puddleHead(1)],
  stand:[114,157,.265,.08,'M52 170 C50 142 66 122 84 118 C84 102 88 92 96 94 C104 96 108 108 114 112 C122 110 130 110 138 112 C144 100 152 90 158 94 C164 100 164 116 162 128 C168 136 177 145 177 168 C177 200 147 211 116 211 C80 211 54 198 52 170Z']
}
const cache=new Map()
export function artwork({shape,pattern,palette}){
  const key=[shape,pattern,palette].join('/')
  if(cache.has(key))return cache.get(key)
  const [cx,cy,scale,roll,d]=faces[shape]
  const portrait=createCoat(shapes[shape],pattern,palette)
  const coat=createCoat(shapes.stand,pattern,palette)
  const marks=list=>list.map(({d,fill})=>({path:new Path2D(d),fill}))
  const art={...portrait,cx,cy,scale,roll,shape,head:new Path2D(d),portrait:marks(portrait.marks),
    // The extended torso uses the catalogue's side-view coat coordinates.
    back:marks(coat.marks),tip:coat.marks.find(m=>m.fill!==coat.fill&&m.fill!=='#FFFCF6')?.fill||coat.fill}
  cache.set(key,art)
  return art
}
function paint(c,path,art,marks,unfold){
  c.fillStyle=art.fill;c.fill(path)
  c.save();c.clip(path)
  if(art.shape==='puddle'){
    c.translate(132,221)
    c.scale(1+.06*unfold,1+.27*unfold)
    c.translate(-132,-221)
  }
  for(const mark of marks){c.fillStyle=mark.fill;c.fill(mark.path)}
  c.restore()
}
export function head(c,art,x,y,angle,hang,blink,unfold=1,smile=false){
  const {cx,cy,scale,roll,shape}=art
  const face=shape==='puddle'&&unfold<1?puddleHead(unfold):art.head
  c.save()
  c.translate(x,y)
  c.rotate(angle)
  if(!hang&&shape==='bean')c.scale(-1,1)
  c.rotate(roll)
  c.scale(scale,scale)
  c.translate(-cx,-cy)
  if(art.outline){
    c.save()
    if(unfold<1){
      // Only trace the exposed arc while the cheeks are part of the chest.
      c.beginPath();c.rect(cx-150,cy-140,300,128+105*unfold);c.clip()
    }
    c.strokeStyle=ink;c.lineWidth=2.2/scale;c.stroke(face)
    c.restore()
  }
  paint(c,face,art,art.portrait,unfold)
  shapes[shape].eyeCenters.forEach(([u,v],i)=>{
    c.save()
    c.translate(u+(hang?0:shape==='bean'?5:-5),v)
    c.rotate(-roll)
    c.beginPath()
    if(smile){
      c.moveTo(-2.35/scale,.5/scale)
      c.quadraticCurveTo(0,-3/scale,2.35/scale,.5/scale)
      c.strokeStyle=art.eyeColors[i];c.lineWidth=1.6/scale;c.stroke()
      c.restore()
      return
    }
    c.ellipse(0,0,2.5/scale,(3.28-2.65*blink)/scale,0,0,tau)
    c.lineWidth=.52/scale
    c.strokeStyle=art.eyeColors[i]==='#FFFFFF'?'#000':'#fff'
    c.stroke();c.fillStyle=art.eyeColors[i];c.fill()
    c.restore()
  })
  c.restore()
}
export function tail(c,art,points){
  const [x,y,...controls]=points
  const curve=new Path2D()
  curve.moveTo(x,y);curve.bezierCurveTo(...controls)
  if(art.outline){c.strokeStyle=ink;c.lineWidth=9;c.stroke(curve)}
  c.strokeStyle=art.fill;c.lineWidth=6.8;c.stroke(curve)
  if(art.tip===art.fill)return
  const [a,b,d,e,f,g]=controls
  // The last quarter follows the tangent of the same Bézier as the tail.
  const t=.76,u=1-t
  const tip=new Path2D()
  tip.moveTo(u**3*x+3*u*u*t*a+3*u*t*t*d+t**3*f,u**3*y+3*u*u*t*b+3*u*t*t*e+t**3*g)
  tip.bezierCurveTo(u*u*a+2*u*t*d+t*t*f,u*u*b+2*u*t*e+t*t*g,u*d+t*f,u*e+t*g,f,g)
  c.strokeStyle=art.tip;c.stroke(tip)
}
function trunk(c,art,d,x,y,w,h){
  // Paint in the same local space as the back patch on 踏踏.
  const path=new Path2D(d)
  if(art.outline){c.strokeStyle=ink;c.lineWidth=2.2;c.stroke(path)}
  c.fillStyle=art.fill;c.fill(path)
  c.save();c.clip(path)
  c.translate(x,y);c.scale(w/120,h/96);c.translate(-160,-140)
  for(const mark of art.back){c.fillStyle=mark.fill;c.fill(mark.path)}
  c.restore()
}
export function pad(c,art,x,y,angle,open){
  c.save();c.translate(x,y);c.rotate(angle)
  const oval=(x,y,w,h,color,line=false)=>{
    c.beginPath();c.ellipse(x,y,w,h,0,0,tau)
    c.fillStyle=color;c.fill()
    if(line){c.strokeStyle='#3c3249';c.lineWidth=1.05;c.stroke()}
  }
  oval(0,0,5.05,4.1+1.3*open,art.fill,true)
  c.globalAlpha*=open
  oval(0,1.35,2.55,1.9,'#f28793')
  for(const i of [-1,0,1])oval(i*2.3,-2.6+.8*i*i,.92,1.04,'#f28793')
  c.restore()
}
// Side-on gait, moving left. A contact, gather, push and flight have distinct
// shoulder, leading paw, belly, hind paw and rump contours. Feet are part of
// the outline and the airborne back extends between the two pairs.
const stride=[
  // front edge, front toes, underarm, belly, thigh, hind toes, leg, rump, back
  [38,34, 39,42,31,44,26,46, 19,49,21,57,29,56, 36,55,40,49,46,47,
   53,48,60,47,66,46, 71,45,77,51,82,52, 90,55,93,47,86,43,
   81,40,80,36,76,32, 72,28,67,27,61,27, 53,27,44,28,38,34],
  [37,34, 37,41,35,49,33,55, 30,63,40,65,43,58, 45,54,44,50,47,49,
   54,50,59,50,64,49, 68,49,70,51,76,51, 84,51,85,42,78,41,
   74,40,73,37,71,33, 68,28,63,26,57,26, 49,26,42,29,37,34],
  [36,35, 34,42,37,53,43,56, 50,61,54,54,49,49, 48,48,47,46,48,46,
   51,46,54,47,57,47, 59,47,57,48,56,50, 51,58,61,61,67,55,
   71,51,74,43,72,34, 71,28,65,23,57,23, 47,23,40,27,36,35],
  [38,31, 35,37,32,41,33,47, 34,55,43,54,43,48, 43,46,44,44,47,44,
   53,45,58,46,62,47, 66,48,66,53,66,57, 66,64,76,64,77,57,
   78,50,78,40,74,34, 70,28,65,26,58,25, 50,24,43,26,38,31]]
export function courier(c,config,t){
  const art=artwork(config)
  const u=(t*4%1)*4,i=Math.floor(u),s=u-i
  // A periodic cubic keeps the paws moving through contact.
  const p=stride[i].map((a,j)=>{
    const b=stride[(i+1)%4][j]
    const atA=(b-stride[(i+3)%4][j])*.5
    const atB=(stride[(i+2)%4][j]-a)*.5
    return a+(b-a)*s*s*(3-2*s)+s*(1-s)*((1-s)*atA-s*atB)
  })
  const phase=tau*4*t
  const dy=2.4*sin(phase-.6)
  const x=31-1.6*cos(phase),y=29+dy
  c.save()
  c.clearRect(0,0,112,72);c.lineJoin=c.lineCap='round'
  for(let j=0;j<3;j++){
    const f=(4*t+.32*j)%1
    c.globalAlpha=sin(f*PI);c.strokeStyle=j===1?'#eea52a':'#967cdb'
    c.lineWidth=2.15;c.beginPath();c.moveTo(83+12*f,35+j*8);c.lineTo(91+12*f,35+j*8);c.stroke()
  }
  c.globalAlpha=1
  tail(c,art,[67,35,87,36+6*sin(phase),83,13+6*sin(phase-.6),98,19+6*sin(phase-1.3)])
  trunk(c,art,'M'+p.slice(0,2).join(' ')+'C'+p.slice(2).join(' ')+'Z',46,p.at(-7)-1,31,21)
  head(c,art,x,y,.035*sin(phase),false,Math.max(0,1-Math.abs(t-.65)*35))
  c.restore()
  // Keep the upper corner under the muzzle even on the low-set rice face.
  const jaw={curl:17.6,loaf:17.5,tall:17.2,rice:20,bean:17,puddle:17.3,stand:17}
  return [x-13,y+jaw[art.shape]]
}

// The handoff follows the gathered stride, before 小饼 settles back down.
const planted=[
  36,35, 35,43,37,47,37,54, 37,61,48,61,48,55, 48,52,48,50,50,50,
  55,51,62,51,66,50, 68,50,67,52,67,55, 67,61,78,61,78,54,
  78,48,84,44,81,36, 79,29,73,26,64,26, 51,26,40,27,36,35]
export function handoff(c,config,t){
  const art=artwork(config)
  const k=Math.min(1,t/.28),u=k*k*(3-2*k)
  const p=planted.map((v,i)=>stride[2][i]+u*(v-stride[2][i]))
  const wag=sin(t*6)
  c.save();c.clearRect(0,0,112,72)
  c.lineJoin=c.lineCap='round'
  const tip=[72,39,89,39,96,17,86+3*wag,12+2*wag]
  const start=[67,35,87,36,83,16,98,25]
  tail(c,art,start.map((v,i)=>v+u*(tip[i]-v)))
  trunk(c,art,'M'+p.slice(0,2).join(' ')+'C'+p.slice(2).join(' ')+'Z',46,p.at(-7)-1,31,21)
  head(c,art,32.6+5*u,30.35-(4+wag)*u,.05*wag,false,0,1,u>.6)
  c.restore()
}
