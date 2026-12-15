import * as T from 'three'
import { inflate } from './volume.js'
import {createCoat} from '../tofi-avatar/appearance.js'
import {performances,readableContour,deformPoint} from '../tofi-avatar/performances.js'
import curl from '../tofi-avatar/shapes/curl.js'
import loaf from '../tofi-avatar/shapes/loaf.js'
import tall from '../tofi-avatar/shapes/tall.js'
import rice from '../tofi-avatar/shapes/rice.js'
import bean from '../tofi-avatar/shapes/bean.js'
import puddle from '../tofi-avatar/shapes/puddle.js'
import stand from '../tofi-avatar/shapes/stand.js'

export const shapes={curl,loaf,tall,rice,bean,puddle,stand}
const {sin,cos,PI}=Math
const clamp=v=>Math.max(0,Math.min(v,1))
const tau=2*PI
const solids=new Map()
const paintCanvas=()=>{
  const c=document.createElement('canvas')
  c.width=1536;c.height=768
  return c
}
const textureCanvas=paintCanvas(), base=paintCanvas()
const texture=new T.CanvasTexture(textureCanvas)
texture.colorSpace=T.SRGBColorSpace
texture.anisotropy=4
texture.generateMipmaps=false
texture.minFilter=T.LinearFilter

function coatTexture(coat){
  const ctx=base.getContext('2d')
  for(const dx of [0,768]){
    ctx.setTransform(2.4,0,0,2.4,dx,0)
    ctx.fillStyle=coat.fill
    ctx.fillRect(0,0,320,320)
    for(const {fill,d} of coat.marks){
      ctx.fillStyle=fill
      ctx.fill(new Path2D(d))
    }
  }
}
function eyes(shape,coat,q){
  const ctx=textureCanvas.getContext('2d')
  ctx.resetTransform()
  ctx.drawImage(base,0,0)
  ctx.scale(2.4,2.4)
  const scale=performances[shape.key].eyeScale
  shape.eyes.forEach((eye,i)=>{
    const center=shape.eyeCenters[i]
    const ink=coat.eyeColors[i]
    const travel=q.g*(q.g<0?shape.gaze.left:shape.gaze.right)*.65
    const angle=eye.angle*PI/180
    ctx.save()
    ctx.translate(travel*cos(angle),travel*sin(angle))
    const contour=readableContour(eye,center,scale,q.o,q.lid,0)
    const path=new Path2D(contour.join(' '))
    ctx.fillStyle=ink
    ctx.strokeStyle=ink==='#FFFFFF'?'#000000':'#FFFFFF'
    ctx.lineJoin='round'
    ctx.lineWidth=1.8
    if(q.joy>.5){
      ctx.translate(...center)
      ctx.rotate(angle)
      ctx.beginPath()
      ctx.moveTo(-8,3);ctx.quadraticCurveTo(0,-9,8,3)
      ctx.strokeStyle=ink;ctx.lineWidth=4.8;ctx.lineCap='round';ctx.stroke()
    }else{
      ctx.stroke(path);ctx.fill(path)
    }
    ctx.restore()
  })
  texture.needsUpdate=true
}

// Body and tail share the same finish even when swapping shapes mid-animation.
export const flatInk={value:true}
function material(map,color='#ffffff'){
  return new T.ShaderMaterial({
    uniforms:{flatInk,image:{value:map},pigment:{value:new T.Color(color)}},
    defines:map?{PAINTED:1}:{},
    vertexShader:`
      varying vec3 N; varying vec2 coords;
      void main(){
        N=normalMatrix*normal;
        coords=uv;
        gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.);
      }`,
    fragmentShader:`
      uniform bool flatInk;
      uniform sampler2D image;
      uniform vec3 pigment;
      varying vec3 N;
      varying vec2 coords;
      void main(){
        vec3 base=pigment;
        #ifdef PAINTED
          base=texture2D(image,coords).rgb;
        #endif
        vec3 n=normalize(N);
        float diffuse=dot(n,normalize(vec3(-.48,.85,.53)));
        float shade=1.-smoothstep(-.18,-.13,diffuse);
        float glow=smoothstep(.87,1.,diffuse);
        vec3 c=base*mix(vec3(.84,.78,.85),vec3(1.06,1.055,1.035),smoothstep(-.48,.93,diffuse));
        c*=mix(vec3(1.),vec3(.86,.83,.89),shade);
        c+=glow*.048*sqrt(base);
        c+=.12*sqrt(base)*smoothstep(.68,.94,1.-abs(n.z))*smoothstep(-.14,.78,n.y);
        gl_FragColor=vec4(flatInk ? base : c,1.);
        #include <colorspace_fragment>
      }`
  })
}
const line=new T.ShaderMaterial({
  side:T.BackSide,
  vertexShader:`void main(){
    vec4 p=modelViewMatrix*vec4(position,1.);
    p.xyz+=normalize(normalMatrix*normal)*2.18;
    gl_Position=projectionMatrix*p;
  }`,
  fragmentShader:`void main(){gl_FragColor=vec4(.16,.17,.16,1.);}`
})
const bodyMaterial=material(texture)

export function createCat(config){
  const shape=shapes[config.shape],perf=performances[shape.key]
  if(!solids.has(shape.key)) solids.set(shape.key,inflate(shape))
  const source=solids.get(shape.key)
  const root=new T.Group(), body=new T.Mesh(source.clone(),bodyMaterial)
  root.name=shape.key;body.name='Body'
  root.add(body)
  const outline=new T.Mesh(body.geometry,line)
  outline.name='Outline'
  body.add(outline)
  const tail=perf.limbs.tail
  let coat,lastEyes
  function recolor({pattern,palette}){
    coat=createCoat(shape,pattern,palette)
    coatTexture(coat)
    outline.visible=!!coat.outline
    lastEyes=null
  }
  recolor(config)
  function pose(q){
    const src=source.attributes.position, dst=body.geometry.attributes.position
    for(let i=0;i<src.count;i+=2){
      const x=src.getX(i)+160, y=160-src.getY(i)
      const [px,py]=deformPoint(shape,perf,x,y,q)
      const z=src.getZ(i)*(1+q.b*.008)
      dst.setXYZ(i,px-160,160-py,z)
      dst.setXYZ(i+1,px-160,160-py,-z)
    }
    dst.needsUpdate=true
    const key=[q.o,q.g,q.lid,q.joy].map(x=>Math.round(x*100)).join('/')
    if(lastEyes!==key){eyes(shape,coat,q);lastEyes=key}
    root.rotation.set(q.pitch,q.turn,q.tilt,'YXZ')
    root.scale.set(1/Math.sqrt(q.stretch),q.stretch,1/Math.sqrt(q.stretch))
    root.position.y=q.jump+100*(q.stretch-1)
    if(tail) moveTail(q)
  }
  const tailGroup=new T.Group()
  if(tail) root.add(tailGroup)
  function moveTail(q){
    const pts=[]
    let [x,y]=deformPoint(shape,perf,...tail.root,q)
    pts.push(new T.Vector3(x-160,160-y,0))
    tail.up.forEach((a,i)=>{
      const f=i/(tail.up.length-1)
      const wave=sin(q.phase*2-i*.55)*(3+f*16)+sin(q.phase-i*.3)*f*8+q.t*(1+f*2)
      const k=clamp((q.k-(tail.up.length-1-i)*.05)/.6)
      const angle=(a+(tail.sleep[i]-a)*k+wave*(1-q.k)*(1-k))*PI/180
      x+=tail.seg*cos(angle);y+=tail.seg*sin(angle)
      pts.push(new T.Vector3(x-160,160-y,q.k*f*19))
    })
    const tip=coat.marks.find(m=>m.fill!==coat.fill)?.fill||coat.fill
    const path=new T.CatmullRomCurve3(pts)
    const tube=new T.TubeGeometry(path,32,tail.w,20)

    const colours=[coat.fill,tip]
    tube.clearGroups()
    tube.addGroup(0,26*120,0);tube.addGroup(26*120,6*120,1)
    if(!tailGroup.children.length){
      const rod=new T.Mesh(tube,colours.map(c=>material(null,c)))
      const end=new T.Mesh(new T.SphereGeometry(tail.w,24,16),rod.material[1])
      for(const mesh of [rod,end]){
        mesh.add(new T.Mesh(mesh.geometry,line))
        tailGroup.add(mesh)
      }
    }else{
      const [rod,end]=tailGroup.children
      rod.geometry.dispose()
      rod.geometry=rod.children[0].geometry=tube
      rod.material.forEach((m,i)=>m.uniforms.pigment.value.set(colours[i]))
    }
    tailGroup.children[1].position.copy(pts.at(-1))
    tailGroup.children.forEach(o=>o.children[0].visible=!!coat.outline)
  }
  function dispose(){
    body.geometry.dispose()
    if(tailGroup.children.length){
      tailGroup.children[0].material.forEach(m=>m.dispose())
      tailGroup.children.forEach(o=>o.geometry.dispose())
    }
    root.removeFromParent()
  }
  return {root,pose,dispose,recolor}
}
