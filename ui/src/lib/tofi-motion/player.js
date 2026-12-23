// The working cat for the chat header: the studio's title-bar animation (design/cat-motion/studio/family in
// sentiosurge/tofi) as one self-contained player. The cat is drawn by three.js into an offscreen square, then
// busy.js composes it with its prop (keyboard, loupe, pencil, letter) on a 112 × 72 stage.
import * as T from 'three'
import {normalizeConfig} from '../tofi-avatar/index.js'
import {createCoat} from '../tofi-avatar/appearance.js'
import {createCat,shapes} from './cat.js'
import {compose,clips} from './busy.js'

export {clips}
const STAGE_W=112,STAGE_H=72

// One renderer for the page: browsers drop old WebGL contexts past about 16, and the cat model (cat.js) keeps a
// shared coat texture anyway. Each player draws the cat through it, then copies it into its own 2D canvas.
let shared
function stage(){
  if(shared&&!shared.lost) return shared
  // Let the header keep its still avatar if the browser cannot provide WebGL.
  // Pass the same context to Three so probing support never costs a second one.
  const canvas=document.createElement('canvas')
  const options={alpha:true,antialias:true,preserveDrawingBuffer:true}
  const context=canvas.getContext('webgl2',options)
  if(!context)throw new Error('WebGL 2 unavailable')
  const renderer=new T.WebGLRenderer({canvas,context,...options})
  renderer.setSize(256,256,false)
  const scene=new T.Scene()
  const camera=new T.OrthographicCamera(-160,160,160,-160,1,1500)
  camera.position.z=800
  shared={renderer,scene,camera,cat:null,shape:null,lost:false,owner:null}
  const self=shared
  renderer.domElement.addEventListener('webglcontextlost',e=>{e.preventDefault();self.lost=true;self.onLost?.()})
  return shared
}

export function createWorkingCat(canvas,{config,clip='type',still=false,onLost}={}){
  const s=stage()
  s.onLost=onLost
  const ctx=canvas.getContext('2d')
  let look,action=clips[clip]?clip:'type',phase=.04,last=0,timer=0,destroyed=false
  const visible=()=>!document.hidden
  function size(){
    const r=canvas.getBoundingClientRect()
    const ratio=Math.min(window.devicePixelRatio||1,3)
    const w=Math.max(1,Math.round((r.width||STAGE_W)*ratio)),h=Math.max(1,Math.round((r.height||STAGE_H)*ratio))
    if(canvas.width!==w||canvas.height!==h){canvas.width=w;canvas.height=h}
    ctx.setTransform(canvas.width/STAGE_W,0,0,canvas.height/STAGE_H,0,0)
  }
  function renderCat(pose){s.cat.pose(pose);s.renderer.render(s.scene,s.camera)}
  function draw(){
    if(s.lost)return
    // Another player may have dressed the shared cat since this one last drew.
    if(s.owner!==api)wear()
    size();compose(ctx,s.renderer.domElement,renderCat,look,action,phase)
  }
  function wear(){
    if(!s.cat||s.shape!==look.shape){s.cat?.dispose();s.cat=createCat(look);s.shape=look.shape;s.scene.add(s.cat.root)}
    else s.cat.recolor(look)
    s.owner=api
  }
  function setConfig(next){
    look=normalizeConfig(next)
    look.fill=createCoat(shapes[look.shape],look.pattern,look.palette).fill
    s.owner=null
    draw()
  }
  function tick(now){
    timer=0
    if(destroyed||still||!visible())return
    if(now-last>=30){phase=(phase+Math.min(now-last,100)/(clips[action].seconds*1000))%1;last=now;draw()}
    timer=requestAnimationFrame(tick)
  }
  function resume(){
    cancelAnimationFrame(timer);timer=0
    last=performance.now()
    if(!destroyed&&!still&&visible())timer=requestAnimationFrame(tick)
  }
  document.addEventListener('visibilitychange',resume)
  const api={
    setConfig,
    play(next){if(clips[next]&&next!==action){action=next;phase=.04;draw()}},
    destroy(){
      destroyed=true
      cancelAnimationFrame(timer)
      document.removeEventListener('visibilitychange',resume)
      if(s.onLost===onLost)s.onLost=undefined
      if(s.owner===api)s.owner=null
    }
  }
  setConfig(config)
  resume()
  return api
}
